# Phase 4: The Kubelet (minelet) Tutorial

**What We're Building**: The node agent — **minelet** — that closes the declarative loop. Until now a Pod was a JSON object at rest; after this phase, creating a Pod makes a real OS process run, deleting it kills that process with a grace period, and `Status.Phase` tells the truth: Pending → Running → Succeeded/Failed.

**Time**: ~90 minutes

**What You'll Learn**:
- Process lifecycle in Go: `exec.Cmd`, `Start`/`Wait`, zombie reaping
- Signals and process groups: SIGTERM → grace period → SIGKILL (`Setpgid`, `kill(-pgid)`)
- Level-triggered reconciliation — the pattern at the heart of Kubernetes
- An HTTP client package (hub-and-spoke: components never touch the store)
- The `/status` subresource: why the kubelet writes Status and only Status
- `signal.NotifyContext` for shutdown; happens-before via channel close

---

## Overview

```
┌────────────────────────────┐        ┌──────────────────────────────┐
│  API server (minectl)      │  HTTP  │  minelet (node agent)         │
│                            │◀───────│                              │
│  store:                    │        │  every 2s: reconcile          │
│   /pods/default/sleeper ───┼── list ─▶  compare API pods vs local   │
│     spec: sleep 300        │        │   processes; fix differences  │
│     status: Running  ◀─────┼─ PUT ──│                              │
│   /nodes/node-1            │ status │  pods map[UID]*runningPod     │
└────────────────────────────┘        │    └─ *exec.Cmd (real PID!)   │
                                      └──────────────────────────────┘
```

Two processes, talking only HTTP. The minelet never imports the store — that's the hub-and-spoke rule, and it's why we build `pkg/client` this phase.

**Design decisions** (spec 06 has the full rationale):

- **A container is a process.** No container runtime yet (isolation is Phases 5–6), so `ContainerSpec` gains `Command []string` and the minelet runs it with `os/exec`. `Image` stays decorative. The lifecycle machinery we build — start, wait, signal, grace — is exactly what a real runtime sits on.
- **Poll, don't watch.** The minelet lists all pods every sync interval. Watches-over-HTTP come in Phase 7; polling is honest level-triggered reconciliation and much simpler.
- **Single node, no scheduler.** The minelet runs every pod it sees. `spec.nodeName` stays untouched — that's the Phase 7 scheduler's field to write.

---

## Step 1: API Additions

**File**: `pkg/api/types.go`

```go
type ContainerSpec struct {
	Name    string   `json:"name"`
	Image   string   `json:"image"`
	Command []string `json:"command,omitempty"`
}

type PodSpec struct {
	Containers []ContainerSpec `json:"containers"`
	NodeName   string          `json:"nodeName,omitempty"`

	// TerminationGracePeriodSeconds is how long the kubelet waits
	// between SIGTERM and SIGKILL when stopping the pod (default 5).
	TerminationGracePeriodSeconds *int64 `json:"terminationGracePeriodSeconds,omitempty"`
}
```

`TerminationGracePeriodSeconds` is `*int64`, not `int64` — a pointer distinguishes "not set, use the default" (nil) from "explicitly zero" (kill immediately). Same reason `StartTime` is a pointer.

---

## Step 2: The Status Subresource and Node Endpoints

**File**: `pkg/server/handlers.go`

Four new routes:

```go
mux.HandleFunc("PUT /pods/{namespace}/{name}/status", s.handleUpdatePodStatus)
mux.HandleFunc("POST /nodes", s.handleRegisterNode)
mux.HandleFunc("GET /nodes", s.handleListNodes)
mux.HandleFunc("GET /nodes/{name}", s.handleGetNode)
```

### Why a separate `/status` endpoint?

Real Kubernetes splits pod updates into subresources: users write Spec, the kubelet writes Status through `/status`, and neither can clobber the other. We do the same — the handler replaces **only** Status:

```go
// Copy-on-write: the store hands out shared pointers, so mutating
// pod in place would race with concurrent readers encoding it.
updated := *pod
updated.Status = status
s.store.Set(key, &updated)
```

That copy is load-bearing. The store returns `*api.Pod` pointers shared with every concurrent reader; if we wrote `pod.Status = status` in place, a `GET /pods` handler JSON-encoding that same pointer on another goroutine would be a data race (`make test-race` would catch it). Clone, modify the clone, store the clone.

### Node registration is an upsert

`POST /nodes` creates the node — or, if it exists, **keeps its UID and CreatedAt** and replaces the rest. A kubelet that restarts re-registers without becoming a "new" node. First registration returns 201, re-registration 200; there's a test asserting the UID survives.

---

## Step 3: The HTTP Client

**File**: `pkg/client/client.go`

One generic round-trip helper, typed methods on top:

```go
func (c *Client) do(method, path string, in, out any) error {
	// marshal in (if any) → http.NewRequest → Do
	// status >= 400: decode {"error": "..."} and return it as a Go error
	// decode response into out (if any)
}

c.ListPods()  c.CreatePod(pod)  c.DeletePod(ns, name)
c.UpdatePodStatus(ns, name, status)
c.RegisterNode(node)  c.GetNode(name)  c.GetPod(ns, name)
```

Notes:
- The `http.Client` has a 10s timeout — a hung server must never hang the kubelet's reconcile loop forever.
- Server error bodies (`{"error": "pod already exists"}`) become real Go errors: `POST /pods: pod already exists (status 409)`.
- Phase 8's `minectl apply/get/delete` will reuse this exact package.

---

## Step 4: The Process Runtime

**File**: `pkg/kubelet/runtime.go` — the Linux lessons live here.

### Starting: fork/exec + immediate reaping

```go
cmd := exec.Command(spec.Command[0], spec.Command[1:]...)
// Own process group, so stop() can signal the whole tree: a shell's
// children die with it instead of being orphaned.
cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

if err := cmd.Start(); err != nil { ... }

rc := &runningContainer{name: spec.Name, cmd: cmd, done: make(chan struct{})}
go func() {
	rc.err = cmd.Wait()
	close(rc.done)
}()
```

Three things happening:

1. **`Setpgid: true`** puts the child in its own *process group*. When we later signal `-pgid` (negative = "the whole group"), a shell and all its children die together. Without this, killing `sh -c "..."` leaves its children orphaned and running.
2. **The `Wait` goroutine reaps immediately.** On Unix, an exited child stays a *zombie* until its parent calls `wait(2)`. Calling `cmd.Wait()` the moment we start means no zombies, ever.
3. **`rc.err` before `close(rc.done)`** is a deliberate happens-before edge: any goroutine that has observed `done` closed may safely read `err`. Reading it earlier is a data race — this ordering is the whole synchronization story, no mutex needed.

```go
func (rc *runningContainer) exited() bool {
	select {
	case <-rc.done:
		return true
	default:
		return false
	}
}
```

The non-blocking `select` on a possibly-closed channel — the idiomatic "has this finished?" check.

### Stopping: SIGTERM → grace → SIGKILL

```go
func (rc *runningContainer) stop(grace time.Duration) {
	if rc.exited() {
		return
	}
	pgid := rc.cmd.Process.Pid // == pgid because of Setpgid
	_ = syscall.Kill(-pgid, syscall.SIGTERM)

	select {
	case <-rc.done:
	case <-time.After(grace):
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		<-rc.done
	}
}
```

This is **exactly the contract Kubernetes gives your pods**: a polite SIGTERM (which a process may catch to flush buffers and drain connections), a grace period, then an uncatchable SIGKILL. We met this contract from the *sender's* side in Phase 2's graceful HTTP shutdown; now we implement it as the *enforcer*.

---

## Step 5: The Kubelet Reconcile Loop

**File**: `pkg/kubelet/kubelet.go`

State: `pods map[string]*runningPod`, **keyed by UID**, not name — delete a pod and recreate it with the same name, and the kubelet correctly sees two different pods (stop the old process, start a new one).

```
reconcile():
  pods := client.ListPods()                      // full state, every tick
  1. local pod whose UID vanished from the API   → stop (grace), forget
  2. API pod Pending, not running locally        → start all containers
  3. API pod Running, not running locally        → report Failed
       ("container process not found on node")
  4. local pod whose containers all exited       → Succeeded / Failed, forget
```

Case 3 is the level-triggered payoff: if the minelet crashes and restarts, it finds pods the API *claims* are Running but that have no process — and repairs the record instead of leaving lies in the store. Nobody sent it an event; comparing full desired-vs-actual state found the drift. That's the design idea the entire project orbits.

Other details worth reading in the file:

- **All-or-nothing start**: if container 3 of 3 fails to start, containers 1–2 are stopped before reporting Failed — no half-running pods.
- **Errors are logged, not fatal**: a failed `ListPods` or status PUT doesn't kill the loop; the next tick retries. Transient failure is normal life for a distributed component.
- **Terminal phases forget the pod** and the start rule only matches `Pending` — otherwise a Succeeded pod would restart on every tick.
- **No mutex on the map** — reconcile and shutdown both run on the `Run` goroutine, and the comment says so. Locks guard actual concurrent access, not hypothetical future access.
- Phase derivation: any container still running → Running; all exited zero → Succeeded; else Failed.

`Run(ctx)` registers the Node (hostname + CPU count from `runtime.NumCPU()`), then ticks; on ctx cancel it stops all pods in parallel (`sync.WaitGroup`) before returning.

### The binary

**File**: `cmd/minelet/main.go`

```go
ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
defer stop()

k := kubelet.New(*name, client.New(*server), *sync, *grace)
err := k.Run(ctx)
```

`signal.NotifyContext` is the modern version of Phase 2's manual `signal.Notify` channel dance: Ctrl+C cancels the context, the kubelet's `Run` sees `ctx.Done()`, stops every pod gracefully, and returns. Flags: `-name` (default: hostname), `-server`, `-sync 2s`, `-grace 5s`.

---

## Step 6: Tests

**Runtime** (`runtime_test.go`, 6 tests) — real processes:
- exit 0 → `succeeded()`; exit 3 → failure; no command / nonexistent binary → start errors
- `stop` on `sleep 30` returns fast (SIGTERM honored)
- `stop` on a TERM-ignoring shell (`trap "" TERM; while :; do sleep 1; done`) takes ≥ grace, then dies — the SIGKILL path

That last test taught a real lesson in test-writing: the first version was **flaky by design** — `stop()` could fire before the shell had *installed* its trap, so SIGTERM sometimes won. The fix: the script touches a ready-file *after* `trap`, and the test polls for it before stopping. When you're testing signal behavior, you must synchronize with the target's setup, not hope you lost the race.

**Kubelet integration** (`kubelet_test.go`, 7 tests) — no mocks: a real `MemoryStore`, the real server over `httptest`, the real client, real processes.

```go
srv := server.NewServer(":0", store.NewMemoryStore())
ts := httptest.NewServer(srv.Handler())
c := client.New(ts.URL)
k := New("test-node", c, time.Second, 2*time.Second)
t.Cleanup(k.stopAll) // never leak processes out of a test
```

Covered: node registration keeps UID across restarts; Pending→Running with StartTime; one-shot→Succeeded (and the kubelet forgets it); exit 3→Failed; bad binary→Failed with a reason in Conditions; delete-while-running stops the process; API-says-Running-but-no-process→Failed.

**Server** (`nodes_test.go`, 3 tests): status update changes Status but *never* Spec; 404 for unknown pod; node upsert semantics (201→200, stable UID).

---

## Step 7: Verify — the Whole Loop, Live

All outputs below are real. Terminal 1: `./bin/minectl server`. Terminal 2: `./bin/minelet -name node-1 -sync 1s`. Terminal 3:

```bash
$ curl -s localhost:8080/nodes
{"nodes":[{"metadata":{"name":"node-1","uid":"f3ca6f9c..."},"status":{"addresses":[{"type":"Hostname","address":"Mac"}],"capacity":{"cpu":"18"},"conditions":[{"type":"Ready","status":"True"}]}}]}

$ curl -s -X POST localhost:8080/pods -d '{"metadata":{"name":"sleeper"},"spec":{"containers":[{"name":"main","image":"busybox","command":["sleep","300"]}]}}'
$ curl -s -X POST localhost:8080/pods -d '{"metadata":{"name":"oneshot"},"spec":{"containers":[{"name":"main","image":"busybox","command":["sh","-c","echo hello; exit 0"]}]}}'

# ~2 seconds later:
$ curl -s localhost:8080/pods | ...phases...
sleeper -> Running
oneshot -> Succeeded

$ pgrep -fl "sleep 300"        # the pod is a REAL process
83739 sleep 300

$ curl -s -X DELETE localhost:8080/pods/default/sleeper
{"status":"deleted"}
$ pgrep -fl "sleep 300"
(gone — SIGTERM worked)
```

And the minelet's own log tells the story:

```
minelet "node-1" registered, syncing every 1s
starting pod default/sleeper (1 container(s))
pod default/sleeper -> Running
starting pod default/oneshot (1 container(s))
pod default/oneshot -> Running
pod default/oneshot -> Succeeded
pod default/sleeper deleted; stopping (grace 5s)
shutting down: stopping 0 pod(s)
```

Test suite:

```bash
$ go test ./...          # all packages ok
$ go test -race ./...    # all packages ok
ok  	github.com/pedrosantosbr/minernetes/pkg/kubelet	2.231s
ok  	github.com/pedrosantosbr/minernetes/pkg/server	1.841s
```

---

## Step 8: Commit and Mark the Phase 4 Snapshot

```bash
git add -A
git commit -m "phase-4: implement the minelet — pods become real processes"
git branch phase-4
```

---

## Key Concepts Recap

| Concept | Where | Why it matters |
|---------|-------|----------------|
| Process groups | `Setpgid` + `kill(-pgid)` | Kill the tree, not just the parent |
| SIGTERM→grace→SIGKILL | `rc.stop()` | The exact contract k8s gives pods; we now enforce it |
| Zombie reaping | `Wait` goroutine | An unreaped child is a zombie; reap immediately |
| Happens-before via close | `rc.err` then `close(done)` | Lock-free result publication, race-detector clean |
| Level-triggered reconcile | `reconcile()` | Full-state comparison self-heals: crashes, missed events, lost processes |
| Status subresource | `PUT .../status` | Users own Spec, kubelet owns Status; copy-on-write in the server |
| Keyed by UID | `pods` map | Same name ≠ same pod across delete/recreate |
| Hub-and-spoke client | `pkg/client` | Components speak HTTP to the API server, never to the store |

## Files Created/Modified This Phase

```
pkg/api/types.go          (modified: Command, TerminationGracePeriodSeconds)
pkg/server/server.go      (modified: 4 new routes)
pkg/server/handlers.go    (modified: status subresource, node endpoints)
pkg/server/nodes_test.go  (new: 3 tests)
pkg/client/client.go      (new: typed HTTP client)
pkg/kubelet/runtime.go    (new: process start/wait/stop)
pkg/kubelet/kubelet.go    (new: reconcile loop, node registration)
pkg/kubelet/runtime_test.go (new: 6 tests)
pkg/kubelet/kubelet_test.go (new: 7 integration tests)
cmd/minelet/main.go       (new: the node agent binary)
Makefile                  (modified: builds both binaries; make minelet)
```

## Next Phase

**Phase 5: Isolation** — Linux namespaces and cgroups. Our "containers" are bare processes that can see the whole filesystem, the whole process tree, and use unlimited resources. Next we give them their own UTS/PID/mount namespaces and cgroup limits — the actual substance of what a container *is*. (Linux-specific: we'll develop inside a Linux VM or container since macOS has no namespaces.)
