# Spec 07: Pod Namespace Isolation (Phase 5, part 1)

**Objective**: Give each pod its own Linux namespaces so a "container" starts being a container: its own hostname (UTS), its own process tree where it is PID 1 (PID), and its own mount table with a fresh `/proc` (mount). Develop and verify inside a Docker "node", since macOS has no namespaces.

**Deliverable**: On Linux, every pod the minelet starts runs in fresh UTS+PID+mount namespaces with hostname = pod name and `ps` showing only its own processes. macOS builds keep working (plain processes, build-tagged).

---

## The Dev Environment: Docker as the Node

We do NOT use Docker as the container runtime — that would outsource exactly what we're trying to learn. Docker provides the **Linux kernel** and plays the role of a cluster node (the k3d model):

```
macOS host (the "cloud")                Docker container (the "node", --privileged)
┌─────────────────────────┐            ┌────────────────────────────────┐
│  minectl server :8080   │◀── HTTP ───│  minelet                       │
└─────────────────────────┘            │   └─ creates namespaces for    │
     host.docker.internal              │      pods with raw syscalls    │
                                       └────────────────────────────────┘
```

- `hack/node/Dockerfile`: `golang` base + procps/curl for demos. The repo is volume-mounted at `/src` — edit on macOS, build/run instantly on Linux, no image rebuilds.
- Makefile targets: `node-shell` (privileged lab bench), `node-minelet` (runs the node agent against the host's API server), `test-linux` (full suite on Linux).
- `--privileged` is required to create namespaces; a named volume caches Go builds.

## Design

### Platform seam via build tags

`startContainer` keeps its shared logic (validate → start → reap → stop); only *how the command is built* differs per OS:

- `container_linux.go` (`//go:build linux`) — wrap the command in a re-exec with `Cloneflags: CLONE_NEWUTS | CLONE_NEWPID | CLONE_NEWNS`.
- `container_other.go` (`//go:build !linux`) — plain `exec.Command` + `Setpgid` (Phase 4 behavior).

Isolation is automatic on Linux (like Kubernetes: namespaced by default, host* opt-outs can come later). `startContainer` gains a `podName` parameter — it becomes the hostname.

### The re-exec init pattern (how runc does it)

Namespace *creation* happens at clone time (kernel-side, via `Cloneflags`), but namespace *setup* — setting the hostname, remounting /proc — must run **inside** the new namespaces, before the user's command. No hook in `exec.Cmd` runs there, so we use the standard trick: the child re-executes our own binary with a hidden `pod-init` argument:

```
minelet ──clone(NEWUTS|NEWPID|NEWNS)──▶ minelet pod-init --hostname sleeper -- sleep 300
                                          (PID 1 in the new namespaces)
                                          1. Sethostname("sleeper")
                                          2. mount / MS_REC|MS_PRIVATE   (don't leak mounts to host)
                                          3. mount fresh proc on /proc
                                          4. exec("sleep", "300")        (replaces init; stays PID 1)
```

`kubelet.MaybePodInit()` dispatches this: called first thing by `cmd/minelet/main.go` AND by the test binary's `TestMain` — otherwise tests re-execing themselves would recursively run the test suite.

Container stdout/stderr now pass through to the minelet's terminal (interim logging; also makes namespace demos visible).

### The PID 1 signal quirk (must teach + test)

The exec'd command is PID 1 of its PID namespace, and PID 1 is special: **signals with no installed handler are not delivered** (from the parent namespace only SIGKILL/SIGSTOP always work). Consequences:

- `sleep 30` as a pod now *ignores* SIGTERM → our stop() escalates to SIGKILL after the grace period. This is why images ship tini/dumb-init in real life.
- Phase 4's `TestStopHonorsSIGTERM` must switch to a command that installs a TERM trap (`sh -c 'trap "exit 0" TERM; ...'`), or it fails on Linux.
- A Linux-only test pins the quirk: isolated handler-less `sleep` survives SIGTERM and dies only via SIGKILL after grace.

### What we deliberately skip (for later)

- **Network namespaces** — Phase 6 (needs veth/bridge work to be useful).
- **Filesystem isolation** (pivot_root/overlayfs) — pods still see the node's filesystem; mount ns only isolates the *mount table*.
- **cgroups** — spec 08, Phase 5 part 2.
- **UID namespaces** — pods run as the minelet's user (root in the node container).

## Testing (Linux-only tests tagged `//go:build linux`)

- hostname inside pod == pod name; node hostname unaffected
- `$$` inside pod == 1 (PID namespace)
- `/proc/1/comm` inside pod == the pod's own command (proc remounted, PID ns real)
- `/proc` lists only a handful of PIDs
- isolated handler-less process ignores SIGTERM (stop takes ≥ grace)
- entire existing suite passes on Linux via `make test-linux` (and still on macOS)

## Gotchas

1. Re-exec via `os.Executable()`, not `os.Args[0]` — correct even under `go run`/test binaries.
2. `MS_REC|MS_PRIVATE` on `/` before mounting /proc — without it, on shared-propagation hosts the remount can leak into the node's own mount namespace.
3. `kill(-pgid, ...)` from the minelet still works — the minelet lives in the parent PID namespace and sees the real PID; Setpgid composes fine with Cloneflags.
4. Files written by pods are still visible to tests: a new mount ns copies the mount table, but it's the same filesystem underneath — `t.TempDir()` works across the boundary.
