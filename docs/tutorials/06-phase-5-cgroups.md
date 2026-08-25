# Phase 5 (part 2): cgroup Resource Limits Tutorial

**What We're Building**: Enforcement. Namespaces (part 1) control what a pod can *see*; **cgroups** control what it can *use*. This part wires `resources.limits` from the PodSpec into cgroup v2 `memory.max`/`cpu.max`, starts pod processes *inside* their cgroup atomically, and reports **OOMKilled** when the kernel enforces a memory limit — the mechanism behind every `OOMKilled` you'll ever debug. Completes Phase 5.

**Time**: ~60 minutes

**What You'll Learn**:
- cgroup v2: the unified hierarchy, controllers, delegation, and the "no internal processes" rule
- `clone3(CLONE_INTO_CGROUP)` — atomic cgroup placement from Go
- Why **swap makes memory limits soft** (and why Kubernetes runs swap-off)
- OOM-kill detection via `memory.events`; CPU throttling via `cpu.max`/`cpu.stat`
- Two bugs found by real verification that unit tests alone would never catch

---

## Part A: The API

Containers now declare limits, exactly like Kubernetes:

```json
{"name": "main", "image": "memhog", "command": ["/src/bin/memhog-linux", "64"],
 "resources": {"limits": {"memory": "32Mi", "cpu": "500m"}}}
```

`pkg/api/quantity.go` parses the quantities (tested on every platform): `ParseMemory` handles `Ki/Mi/Gi` binary suffixes or plain bytes; `ParseCPU` handles millicores (`"500m"`) or whole cores (`"2"`). Limits are per-container and summed to a **pod-level** cgroup, mirroring Kubernetes' pod cgroup. (`requests` — the scheduler's half of resources — arrive in Phase 7.)

---

## Part B: cgroup v2 Mechanics

Everything lives under one filesystem: `/sys/fs/cgroup`. Directories are cgroups; files are knobs. Our layout:

```
/sys/fs/cgroup/
├── cgroup.subtree_control   ← "+cpu +memory": delegate controllers to children
├── init/                    ← where we evacuate the node's own processes
└── minernetes/              ← the kubelet's subtree
    ├── cgroup.subtree_control
    └── <pod-uid>/           ← one cgroup per pod
        ├── memory.max       ← the memory limit, in bytes
        ├── memory.swap.max  ← 0 (see Part C!)
        ├── cpu.max          ← "50000 100000" = half a core
        ├── memory.events    ← oom_kill counter lives here
        └── cpu.stat         ← nr_throttled lives here
```

### The "no internal processes" rule

The classic cgroup v2 stumbling block, hit immediately in our Docker node: **a cgroup that has member processes may not delegate domain controllers to children.** All the node's processes start out in the *root* cgroup, so writing `+cpu +memory` to the root's `subtree_control` fails until the root is empty. The standard dance (`enableRootControllers` in `cgroups_linux.go`):

1. `mkdir /sys/fs/cgroup/init`
2. Move every PID from the root's `cgroup.procs` into `init/cgroup.procs` (one PID per write)
3. *Now* write `+cpu +memory` to the root's `subtree_control`

If any of this fails (macOS, unprivileged container, cgroup v1), the kubelet logs `resource limits NOT enforced` and runs anyway — except when a pod explicitly *asks* for limits we can't create a cgroup for, which fails the pod rather than silently running it unconstrained.

### Atomic placement: `CLONE_INTO_CGROUP`

The naive flow — start the process, then write its PID into `cgroup.procs` — has a window where a memory bomb allocates *before* the limit applies. The kernel closed this with `clone3(CLONE_INTO_CGROUP)`, and Go exposes it directly:

```go
cgroupFile, _ := os.Open(cgroupDir)
cmd.SysProcAttr.UseCgroupFD = true
cmd.SysProcAttr.CgroupFD = int(cgroupFile.Fd())
```

The child is *born inside* the cgroup, limits already active — and it composes cleanly with our namespace `Cloneflags` from part 1 (one `clone3` call does both). The dir fd must stay open across `Start` and be closed after; `startContainer` owns that.

### CPU limits

`cpu.max` takes `"<quota> <period>"` in microseconds: with a 100ms period, quota `50000` means "50ms of CPU per 100ms" — half a core. Millicores map directly: quota = millicores × 100. When the quota is exhausted, the kernel *throttles* the cgroup — the process simply doesn't run until the next period. `cpu.stat`'s `nr_throttled` counts how often; our test asserts it goes nonzero under a busy loop with a 100m cap (robust where wall-clock assertions would flake).

---

## Part C: The Swap Surprise (best lesson of the phase)

The first OOM test **failed in the most instructive way possible**. A pod allocating 64MiB under a 32Mi `memory.max`… completed successfully. The cgroup's own accounting told the story:

```
memory.peak:   33554432     ← pegged at exactly memory.max
memory.events: max 123      ← the limit was hit 123 times!
               oom_kill 0   ← …and nobody was killed
```

The limit was *enforced* — 123 times — but each time, instead of OOM-killing, the kernel **swapped pages out**. With swap available, anonymous memory has somewhere to go, so `memory.max` becomes a soft limit: the pod doesn't die, it just gets *slow*. This is **exactly why Kubernetes historically requires swap to be disabled** on nodes, and why its NodeSwap feature still defaults pods to zero swap.

The fix is what Kubernetes itself does — deny swap per pod:

```go
os.WriteFile(filepath.Join(dir, "memory.swap.max"), []byte("0"), 0)
```

With `memory.swap.max=0`, hitting `memory.max` leaves the kernel no escape hatch: the OOM killer fires. The test went from an 11-second timeout to passing in **0.08s** — memhog now dies mid-allocation.

### Detecting the OOM kill

The killed process just sees `signal: killed` — indistinguishable from any SIGKILL. The *cause* lives in the cgroup: `memory.events`' `oom_kill` counter. `failureReason()` checks it first and reports the label kubectl users know:

```
OOMKilled: container "main" exceeded the pod memory limit
```

Order matters: the reason is read **before** the cgroup is removed — the evidence goes with it (that's why reconcile reports the phase before `cleanup(rp)`).

### `hack/memhog`

A 40-line Go program that allocates N MiB and sleeps — the OOM killer needs a victim. One detail that matters: it **touches every page** (`b[j] = 1` every 4096 bytes). Untouched allocations are never committed by the kernel, and uncommitted memory can't trigger an OOM.

---

## Part D: Lifecycle Wiring

- `startPod`: parse limits (unparseable → pod **Failed** with `invalid memory quantity "12Q"` — never run a pod with limits you couldn't understand) → create the pod cgroup → every container starts inside it.
- `cleanup(rp)`: removes the pod cgroup on delete, on terminal phase, and on kubelet shutdown. `rmdir` returns EBUSY until the kernel reaps every member process, so it retries briefly.
- **Registration retries**: the live demo exposed that the minelet gave up if the API server wasn't reachable at boot — one refused connection and it exited. A node agent that quits on a transient error isn't a node agent; `registerNodeWithRetry` now retries every 2s for up to a minute. (Found by running the real system, not by unit tests.)

A leaked-process lesson from the same debugging session: the failing OOM test left its memhog sleeping for a minute, and that *zombie workload made an unrelated test fail* two tests later. Fix: `t.Cleanup(func() { rc.stop(time.Second) })` on anything a test starts. Tests that leak processes poison their neighbors.

---

## Part E: Verify

All outputs below are real.

### Tests (Linux node; cgroup tests skip gracefully where cgroups aren't usable)

```bash
$ make test-linux
ok  	github.com/pedrosantosbr/minernetes/pkg/api
ok  	github.com/pedrosantosbr/minernetes/pkg/kubelet	7.012s
ok  	github.com/pedrosantosbr/minernetes/pkg/server
ok  	github.com/pedrosantosbr/minernetes/pkg/store

--- PASS: TestPodCgroupFiles (0.00s)        memory.max/cpu.max contents exact
--- PASS: TestOOMKill (0.08s)               ← was an 11s timeout before swap.max=0
--- PASS: TestCPUThrottling (1.59s)         nr_throttled > 0 under a 100m cap
--- PASS: TestPodOOMKilledEndToEnd (0.16s)  API → kubelet → cgroup → OOM → status
--- PASS: TestBadLimitsRejected (0.00s)

$ go test -race ./...    # all ok
```

### Live: bloater vs wellbehaved

Server on the Mac, minelet in the Docker node, memhog prebuilt to `bin/memhog-linux`. Two pods, same 32Mi limit — one wants 64MiB, one wants 8MiB:

```bash
$ curl -s localhost:8080/pods | ...
bloater: Failed  reason: OOMKilled: container "main" exceeded the pod memory limit
wellbehaved: Running
```

The minelet log tells the story — note bloater never prints its success line (killed mid-allocation), while wellbehaved settles in:

```
starting pod default/bloater (1 container(s))
pod default/bloater -> Running
starting pod default/wellbehaved (1 container(s))
pod default/wellbehaved -> Running
memhog: allocated 8 MiB, sleeping        ← only wellbehaved gets here
pod default/bloater -> Failed
```

And on the node, only the surviving pod's cgroup remains (bloater's was cleaned up):

```
memory.max=33554432 swap.max=0 current=14127104
```

---

## Step: Commit and Mark the Phase 5 Snapshot

Phase 5 (Isolation) is complete — namespaces + cgroups:

```bash
git add -A
git commit -m "phase-5: cgroup resource limits — OOMKilled and CPU throttling"
git branch phase-5
```

---

## Key Concepts Recap

| Concept | Where | Why it matters |
|---------|-------|----------------|
| No-internal-processes rule | `enableRootControllers` | THE cgroup v2 gotcha; the /init evacuation dance |
| `CLONE_INTO_CGROUP` | `buildContainerCmd` | Born inside the limit — no unprotected window |
| Swap makes limits soft | `memory.swap.max=0` | Peak pegged at max, 123 hits, zero kills — until swap was denied |
| `memory.events` | `oomKilled()` | The only place the OOM cause is recorded; read before rmdir |
| `cpu.max` quota/period | `createPodCgroup` | 500m = "50ms per 100ms"; throttling, not killing |
| Fail on bad limits | `startPod` | Never run a pod with limits you couldn't parse or enforce |
| Registration retry | `registerNodeWithRetry` | Transient errors are normal life; found live, not by tests |
| Test process hygiene | `t.Cleanup(stop)` | A leaked workload made an unrelated test fail |

## Files Created/Modified This Phase (part 2)

```
pkg/api/types.go             (modified: ResourceRequirements on ContainerSpec)
pkg/api/quantity.go          (new: ParseMemory/ParseCPU)
pkg/api/quantity_test.go     (new)
pkg/kubelet/cgroups_linux.go (new: manager, delegation, OOM detection)
pkg/kubelet/cgroups_other.go (new: non-Linux stubs)
pkg/kubelet/cgroups_linux_test.go (new: 5 tests incl. OOM + throttling)
pkg/kubelet/container_linux.go (modified: CLONE_INTO_CGROUP)
pkg/kubelet/container_other.go (modified: signature)
pkg/kubelet/runtime.go       (modified: cgroupDir param, fd lifecycle)
pkg/kubelet/kubelet.go       (modified: limits parsing, cgroup lifecycle,
                              OOM-aware failureReason, registration retry)
hack/memhog/main.go          (new: the OOM killer's victim)
```

## Next Phase

**Phase 6: Networking** — the biggest missing namespace: `CLONE_NEWNET`. Pods get their own network namespace, a veth pair into a bridge on the node, their own IP, and pod-to-pod reachability — the flat-network model that Services (and kube-proxy-style load balancing) build on.
