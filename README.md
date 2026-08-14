# minernetes — A Minimal Kubernetes Implementation in Go

A from-scratch learning project to understand Kubernetes internals by building a simplified version. The CLI is called **minectl** (our `kubectl`, named like Minecraft). The goal is understanding, not production-readiness.

## Project Goals

- **Learn Go**: memory management, I/O operations, concurrency, networking, channels, interfaces
- **Learn Kubernetes**: control plane architecture, reconciliation loops, declarative state management
- **Learn Linux**: namespaces, cgroups, filesystem operations, networking, process isolation

## Technology Topics

### Go
- **Memory & GC**: pointers, value vs reference semantics, garbage collection, memory layout
- **I/O & Filesystem**: reading/writing files, buffering, os.File, io.Reader/io.Writer interfaces
- **Concurrency**: goroutines, mutexes, channels, select, context cancellation, WaitGroups
- **Networking**: TCP/UDP sockets, HTTP server/client, DNS resolution, packet I/O
- **Channels**: send/receive, buffered/unbuffered, select patterns, worker pools
- **Interfaces & Abstractions**: defining and composing interfaces, dependency injection
- **Reflection**: runtime type inspection, JSON marshaling, dynamic behavior
- **Package Structure**: encapsulation, public/private, package-level state management

### Kubernetes
- **Control Plane Architecture**: API server, etcd, scheduler, controller-manager
- **API Server**: request pipeline (authN → authZ → admission → validate), HTTP server
- **etcd / State Storage**: key-value store, watch mechanism, consistency guarantees
- **Scheduler**: filtering nodes, scoring placement decisions, binding Pods to nodes
- **Controllers & Reconciliation Loops**: watching state, comparing desired vs actual, idempotent reconciliation
- **Kubelet**: Pod lifecycle, container runtime integration (CRI), probes, status reporting
- **kube-proxy / Networking**: load balancing, iptables-like rule management, Service-to-Pod routing
- **Persistence**: volumes, claims, mount points, storage abstraction
- **Custom Resources**: API extensibility, operator patterns
- **Networking Model**: flat network (Pod-to-Pod reachability), CNI abstractions

### Linux
- **Process Isolation**: processes, signals, lifecycle (fork/exec/wait), SIGTERM/SIGKILL, grace periods
- **Namespaces**: network (IP per container), PID (process tree isolation), mount (filesystem views), UTS (hostname), IPC (shared memory)
- **cgroups (Control Groups)**: CPU limits, memory limits, OOM killing, resource accounting
- **Filesystem**: VFS abstraction, inodes, overlayfs layers, mount points, chroot/pivot_root
- **Networking (kernel)**: veth pairs, bridge devices, iptables rules, netlink interface, packet flow
- **System Calls**: open/read/write/close, ioctl, clone/unshare (namespaces), eBPF
- **Device Files**: /dev structure, character/block devices, pseudo-filesystems (/proc, /sys)

## Architecture Overview

```
┌─────────────────────────────────────────────────────┐
│              MINERNETES CONTROL PLANE                │
│                                                     │
│  minectl-api ─── state store (simple KV)            │
│      │                                              │
│      ├── scheduler    (Pod → Node placement)        │
│      └── controllers  (reconciliation loops)        │
└─────────────────────────────────────────────────────┘
              ▲
              │ HTTP
    ┌─────────┼─────────┐
    ▼         ▼         ▼
┌────────┐ ┌────────┐ ┌────────┐
│ minelet│ │ minelet│ │ minelet│
│(kubelet)│ │(kubelet)│ │(kubelet)│
│         │ │         │ │         │
│ Pod mgmt│ │ Pod mgmt│ │ Pod mgmt│
└────────┘ └────────┘ └────────┘
```

## Learning Path

Work happens in phases; each phase lives on its own git branch (`phase-1`, `phase-2`, ...) and `main` always points at the latest completed phase.

1. **Phase 1: Project Setup** — Go module, directory layout, Makefile, scaffolding
2. **Phase 2: API Server** — HTTP server, routing, handlers, graceful shutdown
3. **Phase 3: State & Resources** — In-memory KV store with watch; Pod/Node/Service types; CRUD wired end to end
4. **Phase 4: Kubelet Basics** — Process lifecycle (fork/exec/wait, signals), pod status reporting
5. **Phase 5: Isolation** — Linux namespaces and cgroups
6. **Phase 6: Networking** — Pod IPs, veth/bridge basics, Service load balancing
7. **Phase 7: Scheduling & Controllers** — Filtering/scoring, Deployment/ReplicaSet reconciliation
8. **Phase 8: minectl CLI** — `minectl apply/get/delete` against the API server, YAML parsing
9. **Phase 9: Polish** — Testing, error handling, persistence (optional), CRDs (optional)

Detailed implementation specs live in [.claude/specs/](./.claude/specs/) — start with [the roadmap](./.claude/specs/00-roadmap.md). Step-by-step tutorials documenting what was actually built are in [docs/tutorials/](./docs/tutorials/).

## Project Structure

```
.
├── cmd/
│   ├── minectl/       # Control plane: CLI + API server entry point
│   └── minelet/       # Node agent (our kubelet)
├── pkg/
│   ├── api/           # Resource types (Pod, Node, Service) and helpers
│   ├── server/        # HTTP API server
│   ├── store/         # KV store (etcd analog)
│   ├── client/        # Typed HTTP client for the API server
│   ├── kubelet/       # Node agent logic: reconcile loop + process runtime
│   └── util/          # Shared utilities
├── docs/tutorials/    # Step-by-step build tutorials (one per phase)
├── .claude/specs/     # Implementation specs (the plan)
├── hack/              # Scripts and helpers
└── Makefile           # Build automation
```

## Getting Started

```bash
make build                 # build ./bin/minectl
make server                # run the API server on :8080
curl localhost:8080/healthz
make test                  # run all tests
```

See [CLAUDE.md](./CLAUDE.md) for the full development workflow.

## Key Concepts

### Reconciliation Loop (The Heart of Everything)

Every Kubernetes controller runs this pattern forever:

```go
for {
    // 1. Watch for changes to a resource
    // 2. Compare desired state (spec) vs actual state (status)
    // 3. Take action to close the gap
    // 4. Update status
}
```

### Stateless Hub-and-Spoke

All components communicate through the central API server, never directly with each other. The API server is stateless; all state lives in the KV store. This allows:

- Any component can crash and restart without losing state
- Multiple instances of the same component can run for HA
- Components don't need to know about each other
- New components can be added without changing existing ones

## Design Constraints

- **Stdlib only** (until a phase genuinely needs more — e.g., YAML parsing in Phase 8). Learning value comes from building, not importing.
- **Single machine first.** Multi-node is a later concern.
- **Simplified on purpose.** No auth, no rate limiting, no HA. Every simplification is called out in the tutorials.

## References

- [Kubernetes Architecture Overview](https://kubernetes.io/docs/concepts/overview/components/)
- [Borg, Omega, and Kubernetes](https://research.google/pubs/pub43438/) — the Google research paper
- Linux namespaces and cgroups: man pages for `namespaces(7)`, `cgroups(7)`
- Container internals: [OCI Image Spec](https://github.com/opencontainers/image-spec), [OCI Runtime Spec](https://github.com/opencontainers/runtime-spec)
