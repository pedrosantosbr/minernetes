# Spec 06: Kubelet Basics — the minelet

**Objective**: Build the node agent (**minelet**) that turns Pod objects into real OS processes: start them, watch them exit, kill them with a grace period when their Pod is deleted, and report phase transitions back to the API server. This is the first component that closes the declarative loop — after this phase, `POST /pods` makes something actually *run*.

**Deliverable**: A `minelet` binary that registers itself as a Node, reconciles pods against local processes on a timer, and drives `Status.Phase` through Pending → Running → Succeeded/Failed.

---

## Design Decisions

### Containers are processes (for now)

We have no container runtime — building isolation is Phases 5–6. So in Phase 4 a "container" is a plain OS process:

- `ContainerSpec` gains `Command []string`. A container with a command runs `exec.Command(cmd[0], cmd[1:]...)`.
- `Image` stays declarative-only. A container without a command fails with a clear error ("image-only containers need a real container runtime").
- Namespaces/cgroups come later; the *lifecycle* (start, wait, signal, grace period) is this phase's lesson and carries over unchanged.

### Poll, don't watch (yet)

The store's `Watch` isn't exposed over HTTP, and building streaming watches is real work (Phase 7, for controllers). The minelet **polls**: every sync interval it lists all pods and reconciles. This is honest level-triggered reconciliation — compare full desired state vs actual state, fix the difference — and it's why a missed event or a crashed kubelet self-heals on the next tick.

### Single-node simplification

There is no scheduler yet, so `spec.nodeName` stays untouched (it's Phase 7's field to write). The minelet simply runs **every** pod it sees. When the scheduler exists, the only change is a filter: `nodeName == self`.

### The kubelet writes Status, and only Status

New API server endpoint: `PUT /pods/{namespace}/{name}/status` replaces a pod's Status (never Spec). Same contract as real Kubernetes: users own Spec, the system owns Status.

### Process groups + SIGTERM→grace→SIGKILL

Each container process starts with `Setpgid: true` (its own process group), and signals go to the **group** (`kill(-pgid, sig)`) so children die with their parent. Termination is the same contract Kubernetes gives your pods: SIGTERM, wait up to the grace period (`spec.terminationGracePeriodSeconds`, default 5s), then SIGKILL.

---

## Components

### API additions (`pkg/api`)
- `ContainerSpec.Command []string`
- `PodSpec.TerminationGracePeriodSeconds *int64`

### API server additions (`pkg/server`)
- `PUT /pods/{namespace}/{name}/status` — replace Status only. **Copy-on-write**: clone the stored pod, set Status on the clone, `Set` the clone. Mutating the stored `*Pod` in place would race with concurrent readers encoding it.
- `POST /nodes` — upsert by name (UID/CreatedAt survive re-registration), `GET /nodes`, `GET /nodes/{name}`.

### HTTP client (`pkg/client`)

The minelet must not import the store — hub-and-spoke means components speak HTTP to the API server. A small typed client (also reused by the Phase 8 CLI):

```go
c := client.New("http://localhost:8080")
c.ListPods() / c.CreatePod(pod) / c.DeletePod(ns, name)
c.UpdatePodStatus(ns, name, status)
c.RegisterNode(node) / c.GetNode(name)
```

### Process runtime (`pkg/kubelet/runtime.go`)

```go
startContainer(spec) (*runningContainer, error)  // exec.Start + goroutine cmd.Wait() → close(done)
rc.exited() bool      // non-blocking select on done
rc.succeeded() bool   // exited && Wait error == nil
rc.stop(grace)        // SIGTERM group → wait done or grace → SIGKILL group → wait done
```

### The kubelet (`pkg/kubelet/kubelet.go`)

State: `pods map[podUID]*runningPod` — keyed by UID so delete-and-recreate with the same name is two different pods. Reconcile runs on a single goroutine (the Run loop), so no mutex — documented as a constraint.

```
reconcile():
  pods := client.ListPods()
  1. local pod whose UID is gone from the API      → stop (grace), forget
  2. API pod Pending, not running locally          → start all containers
       any container fails to start → stop the started ones, report Failed
       all started                  → report Running (+ StartTime)
  3. API pod Running, not running locally          → report Failed
       ("container process not found on node" — kubelet restarted and
        lost the process; level-triggered repair, no orphaned Running pods)
  4. local pod whose containers all exited         → report Succeeded (all exit 0)
                                                     or Failed (any non-zero), forget
```

`Run(ctx)`: register the Node, then tick every sync interval; on ctx cancel (SIGTERM/Ctrl+C) stop all local pods in parallel before exiting.

### Binary (`cmd/minelet`)

```
minelet -name node-1 -server http://localhost:8080 -sync 2s -grace 5s
```

Defaults: hostname, localhost:8080. Uses `signal.NotifyContext` for shutdown.

---

## Testing

- **runtime**: success/failure exit codes; start error for a nonexistent binary; `stop` on `sleep 30` returns fast (SIGTERM honored); `stop` on a TERM-ignoring script (`trap "" TERM; while :; do sleep 1; done`) takes ≥ grace then dies (SIGKILL path).
- **kubelet integration**: real `MemoryStore` + real server via `httptest` + real client + real processes. Pending→Running; quick-exit → Succeeded; `exit 3` → Failed; bad binary → Failed with reason; delete while running → process stopped; API-Running-but-not-local → Failed.
- **server**: status endpoint replaces Status only (404 unknown pod); node upsert keeps UID across re-registration.
- Entire suite must pass `make test-race`.

## Gotchas

1. `cmd.Wait` result is read after `done` closes — the channel close is the happens-before edge; reading it earlier is a data race.
2. Signal the process **group** (`-pgid`), or shell children survive their parent's SIGTERM.
3. Status updates must copy-on-write in the server — the store hands out shared pointers.
4. Reporting terminal phases must *forget* the pod locally, and the start rule must only match `Pending` — otherwise Succeeded pods restart forever.
5. Container stdout/stderr go to /dev/null this phase; log capture is future work.
