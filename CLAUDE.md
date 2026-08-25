# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What This Project Is

**minernetes** is a from-scratch, learning-focused reimplementation of Kubernetes in Go. The CLI binary is named **minectl** (analogous to kubectl). Nothing here uses real Kubernetes libraries — no client-go, no controller-runtime, no kubebuilder. Everything (API server, KV store, scheduler, kubelet, controllers) is hand-built to teach Go, Kubernetes internals, and Linux systems programming.

Module path: `github.com/pedrosantosbr/minernetes`. GitHub repo: https://github.com/pedrosantosbr/minernetes

## Commands

```bash
make build        # build ./bin/minectl and ./bin/minelet
make server       # build and run the API server on :8080
make minelet      # build and run the node agent (needs a running server)
make node-shell   # privileged Linux "node" container (Docker) — lab bench
make node-minelet # run the minelet inside the Linux node against the host's server
make test-linux   # full test suite on Linux (required for pkg/kubelet isolation code)
make test         # run all tests
make test-race    # run all tests with the race detector
make test-store   # single package: go test -v ./pkg/store
make test-server  # single package: go test -v ./pkg/server
make coverage     # tests with coverage summary
make fmt          # gofmt -s (and goimports if installed)
make clean        # remove ./bin
```

Run a single test: `go test -run TestName ./pkg/<package>`

## Git Workflow (important)

- Work happens in **phases**; each completed phase gets a branch: `phase-1`, `phase-2`, `phase-3`, ...
- `main` always points at the latest completed phase; phase branches are permanent snapshots ("what did the code look like at the end of phase N?").
- Flow: implement + test on `main`, commit, then `git branch phase-N` to mark the snapshot.
- Each phase's commit includes its tutorial in `docs/tutorials/` — tutorials document **only code that actually exists and was verified**. Never document unimplemented code as done.
- Git identity: `pedro357bm@gmail.com` (already set in local config).

## Architecture

Hub-and-spoke, mirroring real Kubernetes:

- `pkg/server` — stateless HTTP API server. The only component that touches the store. Pod CRUD, the `/status` subresource (kubelet's reporting channel; copy-on-write, never touches Spec), and node registration (upsert keeping UID).
- `pkg/store` — `Store` interface + in-memory implementation (`MemoryStore`). Keys are etcd-style paths: `/pods/<namespace>/<name>`, `/nodes/<name>`. Has a `Watch(ctx, key)` mechanism (channel of events) that will drive reconciliation loops in later phases.
- `pkg/api` — resource types following the Kubernetes Metadata/Spec/Status convention, plus constructors (`NewPod`) and key helpers (`ResourceKey`).
- `pkg/client` — typed HTTP client for the API server. Components (minelet, future scheduler/controllers/CLI) use this, never the store directly.
- `pkg/kubelet` — the node agent's logic: level-triggered reconcile-by-polling (list all pods each tick, fix differences), pods as real OS processes (`runtime.go`: exec/Wait, process groups, SIGTERM→grace→SIGKILL), phase reporting. Pods keyed by UID. A container = a process running `ContainerSpec.Command` (no images). On Linux, pods run in their own UTS/PID/mount namespaces via the re-exec init pattern (`container_linux.go` + `podinit_linux.go`; `MaybePodInit` dispatch must be called by every binary that starts containers, including TestMain). Platform-split with build tags; macOS falls back to plain processes. Namespaces are Linux-only, so isolation changes MUST be verified with `make test-linux` (Docker provides the kernel — see hack/node; it is the node, never the runtime). Beware the PID 1 signal quirk: pod commands are PID 1 of their namespace and ignore SIGTERM unless they install a handler. Resource limits (`resources.limits` per container, parsed by `pkg/api/quantity.go`) are enforced by a cgroup v2 pod cgroup under `/sys/fs/cgroup/minernetes/<uid>` (`cgroups_linux.go`): processes are born inside it via `CLONE_INTO_CGROUP`, `memory.swap.max` is set to 0 (with swap available, memory limits are soft — the kernel swaps instead of OOM-killing), and OOM kills are detected from `memory.events` BEFORE the cgroup is removed. The manager needs the privileged node (`--privileged`); when unavailable the kubelet runs without enforcement and pods that request limits fail only if cgroup creation itself fails. Pod networking (`network_linux.go` + `ipam.go`): each pod's sandbox (container[0]) gets CLONE_NEWNET; the minelet builds a veth pair into the `mn0` bridge and pushes the peer in by PID, while pod-init blocks on a sync pipe (fd 3 via ExtraFiles) until the veth arrives, then configures lo/eth0/default-route from inside and execs. IPs come from `-pod-cidr` (default 10.42.1.0/24; .1 = bridge gateway), are reported in `status.podIP`, and the node advertises `spec.podCIDR`. All interface ops shell out to `ip` (iproute2 — required in the node image). Gotchas already learned: fresh netns contains DOWN fallback tunnel devices (assert on UP links); veth names = 15-char cap, derived from UID[:8].
- `cmd/minectl` — control-plane binary; subcommands via `os.Args[1]` (`server`, `version`, `help`). Phase 8 adds `apply`, `get`, `delete`.
- `cmd/minelet` — node agent binary (`-name`, `-server`, `-sync`, `-grace`), graceful shutdown via `signal.NotifyContext`.

The core idea every phase builds toward: **declarative desired state + reconciliation loops**. Objects have `spec` (desired) and `status` (actual); controllers watch the store and close the gap.

## Code Conventions

- **Stdlib only.** Do not add dependencies without discussing it first. UIDs come from `crypto/rand`, not a uuid package. YAML (Phase 8) is the first justified exception.
- **Go 1.22+ ServeMux routing**: register handlers as `mux.HandleFunc("GET /pods/{namespace}/{name}", ...)` and read path params with `r.PathValue("namespace")`. No router libraries.
- **HTTP tests use `net/http/httptest`** (`httptest.NewServer(srv.Handler())`), never a fixed port.
- Concurrency-sensitive code must pass `make test-race`.
- The API server intentionally sets no `WriteTimeout` — watch/streaming endpoints in later phases hold responses open.
- This is a teaching codebase: prefer the clear version over the clever one, and when code has a known simplification (e.g., TOCTOU between Get and Set on create), call it out in the phase tutorial rather than silently shipping it.

## Documentation Structure

- `.claude/specs/` — the **plan**: numbered specs (00-roadmap through 05, more added as phases begin). Written before implementing.
- `docs/tutorials/` — the **record**: video-tutorial-style walkthroughs of what was actually built, one per phase, with real verified outputs. Keep these in sync with the code; if the code changes, the tutorial changes in the same commit.
- Phase numbering is canonical in `README.md` (Phase 1 = setup, 2 = API server, 3 = state & resources, 4 = kubelet, 5 = isolation, 6 = networking, 7 = scheduling/controllers, 8 = CLI, 9 = polish). Specs and tutorials must use this numbering.
