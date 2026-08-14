# Phase 5 (part 1): Pod Namespace Isolation Tutorial

**What We're Building**: Real isolation. Each pod now runs in its own Linux **UTS, PID, and mount namespaces**: its own hostname (the pod name), its own process tree where it is PID 1, and a private `/proc` so `ps` shows only its own processes. Plus the dev environment that makes this possible on a Mac: **Docker as the node**.

**Time**: ~90 minutes

**What You'll Learn**:
- What Linux namespaces actually are and how to create them from Go (`Cloneflags`)
- The **re-exec init pattern** — how runc really bootstraps containers
- Mount propagation (`MS_PRIVATE`) and why /proc must be remounted
- The **PID 1 signal quirk** — why containers ship tini/dumb-init
- Cross-platform Go with build tags (`//go:build linux`)
- Using Docker as a Linux kernel provider, k3d-style — *not* as a runtime

---

## Part A: The Docker Node Environment

macOS has no namespaces — they're Linux kernel features. But Docker Desktop runs a real Linux VM, so a privileged container gives us a real kernel. Crucially, Docker is **not our container runtime** (that would outsource exactly what we're learning) — it plays the role of a *cluster node*, the way k3d uses containers as nodes:

```
macOS host (the "cloud")                Docker container (the "node", --privileged)
┌─────────────────────────┐            ┌────────────────────────────────┐
│  minectl server :8080   │◀── HTTP ───│  minelet                       │
└─────────────────────────┘            │   └─ creates namespaces for    │
     host.docker.internal              │      pods with raw syscalls    │
                                       └────────────────────────────────┘
```

**`hack/node/Dockerfile`** is tiny: `golang:1.26-bookworm` + `procps`/`curl` for demos. The trick is in how we run it — the repo is **volume-mounted at `/src`**, so code edited on macOS runs on Linux instantly, with a named volume caching Go builds:

```makefile
node-shell:    # privileged Linux shell — the lab bench
	docker run --rm -it --privileged \
		-v $(CURDIR):/src -v minernetes-gocache:/root/.cache \
		--add-host=host.docker.internal:host-gateway \
		$(NODE_IMAGE) bash

node-minelet:  # run the node agent against the host's API server
	... go run ./cmd/minelet -name docker-node-1 -server http://host.docker.internal:8080

test-linux:    # the full test suite, on a real kernel
	... go test ./...
```

`--privileged` is required: creating namespaces needs capabilities a default container doesn't have. `host.docker.internal` lets the containerized minelet reach the API server on your Mac — control plane and worker are now genuinely different machines.

---

## Part B: What Is a Namespace?

A namespace virtualizes one global kernel resource for a group of processes. The ones we take on this phase:

| Namespace | Flag | What the pod gets |
|-----------|------|-------------------|
| UTS | `CLONE_NEWUTS` | Its own hostname — settable without touching the node's |
| PID | `CLONE_NEWPID` | Its own process tree; the first process is **PID 1** |
| Mount | `CLONE_NEWNS` | Its own copy of the mount table — we can remount /proc privately |

(Network namespaces wait for Phase 6, when veth pairs make them useful; filesystem isolation via pivot_root and cgroups are also later.)

Namespaces are created **at process-creation time**: Go exposes this as `SysProcAttr.Cloneflags`, which become flags to the kernel's `clone(2)` syscall.

---

## Part C: The Re-Exec Init Pattern

Here's the problem that shapes the whole design. Creating namespaces is easy — one field:

```go
cmd.SysProcAttr = &syscall.SysProcAttr{
	Cloneflags: syscall.CLONE_NEWUTS | syscall.CLONE_NEWPID | syscall.CLONE_NEWNS,
}
```

But *setup* — setting the hostname, remounting /proc — must run **inside** the new namespaces, after clone and before the user's command. `exec.Cmd` has no "run this function in the child" hook (a `fork` without `exec` is unsafe in a multithreaded Go runtime). The standard solution, used by runc/libcontainer: **the child re-executes our own binary** with a magic argument, and that invocation does the setup:

```
minelet ──clone(NEWUTS|NEWPID|NEWNS)──▶ /proc/self/exe pod-init --hostname sleeper -- sleep 300
                                          (this IS the minelet binary, now PID 1 in new namespaces)
                                          1. Sethostname("sleeper")
                                          2. mount / MS_REC|MS_PRIVATE
                                          3. mount fresh proc on /proc
                                          4. exec("sleep","300")   ← replaces init, stays PID 1
```

### The dispatch (`pkg/kubelet/podinit.go`)

```go
func MaybePodInit() {
	if len(os.Args) > 1 && os.Args[1] == podInitCommand {
		podInit(os.Args[2:])
		os.Exit(1) // unreachable: podInit execs or exits
	}
}
```

Called first thing by `cmd/minelet/main.go` — **and** by the kubelet package's `TestMain`. That second one is easy to miss and essential: on Linux, `startContainer` re-execs `os.Executable()`, and during tests that's the *test binary*. Without the TestMain hook, every container started by a test would recursively run the entire test suite.

(`os.Executable()`, not `os.Args[0]` — correct even for `go run` temp binaries and test binaries.)

### Inside the namespaces (`podinit_linux.go`)

```go
// 1. UTS namespace: the pod gets its own hostname (= pod name).
syscall.Sethostname([]byte(hostname))

// 2. Make our mount view private before touching anything: on hosts
// with shared mount propagation, the /proc remount below would
// otherwise propagate back into the node's mount namespace.
syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, "")

// 3. Fresh /proc for the new PID namespace. Without this, ps reads the
// inherited /proc and still sees the node's whole process tree even
// though the PID namespace is real.
syscall.Mount("proc", "/proc", "proc", MS_NOSUID|MS_NODEV|MS_NOEXEC, "")

// 4. Become the container: exec replaces pod-init with the user's
// command, inheriting PID 1 and the prepared namespaces.
syscall.Exec(path, command, os.Environ())
```

Step 3 is the subtle one: a PID namespace changes *which processes exist* for the pod, but `ps` doesn't ask the kernel directly — it reads `/proc`. The new mount namespace *copies* the old mount table, including the node's /proc. Remounting proc gives the pod a /proc that reflects *its* PID namespace. (And step 2 ensures that remount can't leak back to the node.)

### The platform seam

`startContainer` keeps all its Phase 4 logic (validate → start → reap via `Wait` goroutine → stop). Only command construction is platform-split with build tags:

- **`container_linux.go`** (`//go:build linux`) — the re-exec wrapper above, plus `Setpgid`.
- **`container_other.go`** (`//go:build !linux`) — plain `exec.Command` + `Setpgid`, so macOS `make test` keeps passing; isolation is exercised via `make test-linux`.

`startContainer` also gained a `podName` parameter (it becomes the hostname), and containers' stdout/stderr now pass through to the minelet's terminal — interim logging that also makes the demos visible.

---

## Part D: The PID 1 Signal Quirk

This phase surfaces one of the most famous container gotchas. **PID 1 is special**: the kernel does not deliver signals to it unless it has *installed a handler* for them (from the parent namespace, only SIGKILL/SIGSTOP always get through).

Our pod command is exec'd as PID 1 of its namespace. So:

- `sleep 300` as a pod **ignores SIGTERM** — it never installed a handler. Deleting the pod now rides out the full grace period, then SIGKILL wins. You can see it in the minelet log: `stopping (grace 5s)` … five seconds pass … gone.
- This is exactly why real images ship **tini** or **dumb-init** as PID 1, and why `docker run --init` exists.

Two consequences in our code:

1. **Phase 4's `TestStopHonorsSIGTERM` broke on Linux** — its `sleep 30` stopped dying to SIGTERM the moment isolation landed. The fix: the test command now installs a trap (`sh -c 'trap "exit 0" TERM; ...'`) and, to avoid racing the trap installation, touches a ready-file the test waits for before signaling.
2. **A Linux-only test pins the quirk** rather than working around it:

```go
// TestIsolatedPidOneIgnoresSIGTERM — a handler-less PID 1 survives
// SIGTERM; stop() must ride out the grace period and SIGKILL:
rc, _ := startContainer("stubborn-by-design", ...{"sleep", "30"}...)
start := time.Now()
rc.stop(500 * time.Millisecond)
if time.Since(start) < 500*time.Millisecond {
	t.Errorf("SIGTERM was delivered to a handler-less PID 1 ...")
}
```

It passes in exactly 0.50s — the grace period, to the millisecond.

A second cross-platform behavior shift worth noticing: **"binary not found" moved from start-time to run-time.** On macOS, `exec.Command("/nonexistent")` fails at `Start()`. On Linux, `Start()` launches the *re-exec wrapper* (the minelet binary — which exists), and the failure surfaces when pod-init can't resolve the command and exits 1. Real container runtimes behave the same way: a missing entrypoint is a runtime failure, not a create failure. `TestStartContainerBadBinary` accepts both paths, and the kubelet now reports failure reasons derived from container exit errors (`container "main": exit status 1`).

---

## Part E: Verify

All outputs below are real.

### Tests — full suite on Linux, race detector included

```bash
$ make test-linux            # inside the privileged Docker node
ok  	github.com/pedrosantosbr/minernetes/pkg/api
ok  	github.com/pedrosantosbr/minernetes/pkg/kubelet	5.226s
ok  	github.com/pedrosantosbr/minernetes/pkg/server
ok  	github.com/pedrosantosbr/minernetes/pkg/store

$ go test -race ./...        # also inside the node
ok  	github.com/pedrosantosbr/minernetes/pkg/kubelet	6.277s   (all ok)

--- PASS: TestPodHasOwnHostname (0.00s)
--- PASS: TestPodIsPidOne (0.00s)
--- PASS: TestPodProcIsRemounted (0.00s)
--- PASS: TestPodSeesOnlyItsOwnProcesses (0.00s)
--- PASS: TestIsolatedPidOneIgnoresSIGTERM (0.50s)   ← the grace period, exactly
```

(macOS `make test` stays green throughout — the build tags keep isolation code out of the mac build.)

### Live: the inspector pod

Terminal 1 (mac): `make server`. Terminal 2 (mac): `make node-minelet`. Then:

```bash
$ curl -s localhost:8080/nodes
docker-node-1  [{'type': 'Hostname', 'address': '08f30e615b6e'}]   ← the container is the node

$ curl -s -X POST localhost:8080/pods -d '{"metadata":{"name":"inspector"},"spec":{"containers":[{"name":"main","image":"busybox","command":["sh","-c","echo hostname: $(hostname); echo my pid: $$; echo processes:; ps -o pid,comm"]}]}}'
```

The minelet's terminal (stdout passthrough):

```
starting pod default/inspector (1 container(s))
pod default/inspector -> Running
hostname: inspector          ← UTS namespace: hostname = pod name
my pid: 1                    ← PID namespace: the pod IS PID 1
processes:
  PID COMMAND
    1 sh                     ← mount namespace + fresh /proc:
    9 ps                       only the pod's own processes exist
pod default/inspector -> Succeeded
```

And the node is untouched:

```bash
$ docker exec mn-node hostname
08f30e615b6e                 ← not "inspector"
```

Compare with Phase 4, where the same `ps` would have printed the node's entire process table and `hostname` the node's name. Three syscalls' worth of setup, and a process now lives in its own little world.

---

## Step: Commit (phase 5 continues)

Phase 5 = isolation = namespaces **and cgroups**. This commit lands part 1; the `phase-5` branch gets created when part 2 (spec 08, cgroup CPU/memory limits) completes.

```bash
git add -A
git commit -m "phase-5: pod namespace isolation (UTS, PID, mount) via re-exec init"
```

---

## Key Concepts Recap

| Concept | Where | Why it matters |
|---------|-------|----------------|
| `Cloneflags` | `container_linux.go` | Namespaces are created at clone time, by the kernel |
| Re-exec init | `podinit*.go` + `MaybePodInit` | Setup must run *inside* the namespaces; runc's own pattern |
| TestMain dispatch | `main_test.go` | The test binary re-execs itself — without the hook, infinite tests |
| `MS_REC\|MS_PRIVATE` | `podinit_linux.go` | Mount changes must not propagate back to the node |
| /proc remount | `podinit_linux.go` | `ps` reads /proc, not the kernel; PID ns alone isn't enough |
| PID 1 signal quirk | `TestIsolatedPidOneIgnoresSIGTERM` | Handler-less PID 1 ignores SIGTERM; why tini exists |
| Build tags | `*_linux.go` / `*_other.go` | One codebase, honest per-platform behavior |
| Docker-as-node | `hack/node/`, Makefile | A kernel for development — not a runtime doing our homework |

## Files Created/Modified This Phase (part 1)

```
hack/node/Dockerfile             (new: the Linux node image)
Makefile                         (modified: node-image/node-shell/node-minelet/test-linux)
pkg/kubelet/podinit.go           (new: pod-init dispatch)
pkg/kubelet/podinit_linux.go     (new: in-namespace setup + exec)
pkg/kubelet/podinit_other.go     (new: non-Linux stub)
pkg/kubelet/container_linux.go   (new: re-exec wrapper with Cloneflags)
pkg/kubelet/container_other.go   (new: plain process fallback)
pkg/kubelet/runtime.go           (modified: platform seam; podName param)
pkg/kubelet/kubelet.go           (modified: pass pod name; failureReason)
pkg/kubelet/main_test.go         (new: TestMain pod-init hook)
pkg/kubelet/isolation_linux_test.go (new: 5 Linux-only tests)
pkg/kubelet/runtime_test.go      (modified: TERM-trap test, both-path bad-binary test)
cmd/minelet/main.go              (modified: MaybePodInit first)
```

## Next: Phase 5, part 2 — cgroups

Namespaces control what a pod can *see*; **cgroups** control what it can *use*. Next we create a cgroup v2 subtree per pod, wire `resources.limits` (memory, CPU) from the PodSpec into `memory.max` / `cpu.max`, and watch the kernel OOM-kill a pod that exceeds its memory limit — the mechanism behind every `OOMKilled` you'll ever debug.
