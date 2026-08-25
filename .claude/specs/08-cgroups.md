# Spec 08: cgroup Resource Limits (Phase 5, part 2)

**Objective**: Namespaces control what a pod can *see*; cgroups control what it can *use*. Wire `resources.limits` from the ContainerSpec into cgroup v2 `memory.max` / `cpu.max`, start container processes *inside* their cgroup atomically, and report `OOMKilled` when the kernel enforces the memory limit. Completes Phase 5 → the `phase-5` branch lands with this.

---

## API

```go
type ContainerSpec struct {
	...
	Resources ResourceRequirements `json:"resources,omitempty"`
}

type ResourceRequirements struct {
	// Limits are enforced by cgroups on the node. Requests (for
	// scheduling) arrive with the Phase 7 scheduler.
	Limits ResourceList `json:"limits,omitempty"` // {"memory": "64Mi", "cpu": "500m"}
}
```

Quantity parsing lives in `pkg/api/quantity.go` (platform-independent, tested on macOS too):
- `ParseMemory`: `"128Mi"`, `"1Gi"`, `"64Ki"`, or plain bytes → int64 bytes
- `ParseCPU`: `"500m"` (millicores) or whole cores `"2"` → int64 millicores

## cgroup v2 mechanics (`pkg/kubelet/cgroups_linux.go`)

One cgroup **per pod** (like Kubernetes' pod-level cgroup); limits are the sum across containers. Layout: `/sys/fs/cgroup/minernetes/<pod-uid>/`.

### Manager setup (once, at kubelet start)

1. Verify cgroup v2: `/sys/fs/cgroup/cgroup.controllers` exists and lists `cpu` + `memory`.
2. Enable controllers for children at the root: if `cgroup.subtree_control` lacks them, first satisfy the **"no internal processes" rule** — a cgroup with member processes cannot delegate domain controllers, and in the Docker node ALL processes sit in the root cgroup. The standard dance: create `/sys/fs/cgroup/init/`, move every PID from the root's `cgroup.procs` into it, then write `+cpu +memory` to the root's `subtree_control`.
3. `mkdir /sys/fs/cgroup/minernetes` and enable `+cpu +memory` in its `subtree_control` too.

If any step fails (macOS, non-privileged container, cgroup v1 host), the kubelet runs **without** a manager: pods still run, limits are logged as unenforced. Tests skip when the manager is unavailable.

### Per-pod cgroup

- `memory.max` ← summed memory limit in bytes.
- `cpu.max` ← `"<quota> <period>"` with period 100000µs; quota = millicores × 100 (so `500m` → `50000 100000`, i.e. half a core).
- **Processes start inside the cgroup atomically** via `SysProcAttr{UseCgroupFD: true, CgroupFD: fd}` — Go's wrapper for `clone3(CLONE_INTO_CGROUP)`. No started-then-moved window where a memory bomb could allocate unlimited before the write to `cgroup.procs`. Composes fine with our namespace `Cloneflags`.
- Cleanup: `rmdir` the pod cgroup after its processes are gone (retry briefly — reaping isn't instant). Runs on delete, on terminal phase, and on kubelet shutdown.

### OOM detection

When the pod exceeds `memory.max`, the kernel's OOM killer SIGKILLs a process in the cgroup; our `Wait` sees `signal: killed`. To report the *cause*, read the pod cgroup's `memory.events` — a nonzero `oom_kill` counter means the failure reason becomes `OOMKilled: ...` (the same label kubectl shows). Read it **before** removing the cgroup.

## Wiring changes

- `startContainer(podName, cgroupDir, spec)` — new middle param, empty = no cgroup. `buildContainerCmd` (linux) opens the dir fd and sets `UseCgroupFD`; returns the `*os.File` for the caller to close after `Start`.
- `runningPod` gains `cgroupDir`; `failureReason()` checks `oomKilled(cgroupDir)` first (non-Linux stub returns false).
- `Kubelet.New` tries `newCgroupManager()`; nil manager → warn once, run unlimited.
- If limits are requested but the pod cgroup can't be created → pod Failed (don't silently ignore a limit the user asked for). No limits + no manager → run with a warning.

## `hack/memhog` (test & demo helper)

A ~20-line Go program: allocate N MiB (touching every page so they're really resident), print, sleep. Tests build it with `go build`; the OOM demo runs it as a pod with a smaller `memory.max` and watches the kernel kill it.

## Testing (Linux-only, skip when manager unavailable)

- Manager setup: pod cgroup created; `memory.max`/`cpu.max` contents exactly right; removal works.
- **OOM**: pod with 32Mi limit running `memhog 64` → Failed with `OOMKilled` in the condition reason; cgroup removed afterward.
- **CPU throttling**: pod with `cpu: 100m` busy-looping for ~1.5s → `cpu.stat` shows `nr_throttled > 0` (robust, unlike wall-clock asserts).
- Integration: limits flow API server → kubelet → cgroup files.
- Full suite still green on macOS (parser tests run there; cgroup tests skip) and on Linux with `-race`.

## Gotchas

1. The "no internal processes" rule is THE classic cgroup v2 stumbling block — root-with-procs cannot delegate controllers; hence the `/init` migration dance.
2. `memory.max` counts tmpfs/page-cache pages charged to the cgroup, not just heap.
3. Read `memory.events` before `rmdir` — the evidence disappears with the cgroup.
4. `rmdir` fails with EBUSY until every process is reaped; retry, don't error immediately.
5. Go allocations must *touch* pages (`b[j] = ...`) or the kernel never commits them and no OOM happens.
