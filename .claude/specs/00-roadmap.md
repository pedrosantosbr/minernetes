# minernetes Implementation Roadmap

This directory contains step-by-step implementation specifications for building a minimal Kubernetes clone in Go (project **minernetes**, CLI **minectl**).

**Git convention**: each completed phase is snapshotted on a branch (`phase-1`, `phase-2`, ...); `main` tracks the latest phase. The canonical phase numbering below matches README.md and the branch names.

## Phase Overview

Each phase builds on the previous one. Complete phases in order to maintain logical dependencies.

### Phase 1: Project Setup
- **01-go-basics.md** — Go fundamentals needed: goroutines, channels, interfaces, error handling (self-assessment, no code)
- **02-project-setup.md** — Module structure, package layout, build automation

### Phase 2: API Server
- **03-api-server-basics.md** — Stateless HTTP server, routing, handlers, graceful shutdown

### Phase 3: State Management & Resources
- **04-kv-store.md** — In-memory key-value store with thread safety, watch mechanism
- **05-api-resources.md** — Pod, Node, Service types; CRUD operations wired through the store

### Phase 4: Kubelet Basics (minelet)
- **06-kubelet-basics.md** — The node agent: process lifecycle (exec/wait, SIGTERM→grace→SIGKILL, process groups), reconcile-by-polling, pod phase transitions (Pending→Running→Succeeded/Failed), status reporting, node registration

### Phase 5: Isolation (two parts)
- **07-namespaces.md** — Docker-as-node dev environment; UTS/PID/mount namespaces via re-exec init; the PID 1 signal quirk
- **08-cgroups.md** — cgroup v2 subtree per pod; resources.limits → memory.max/cpu.max; CLONE_INTO_CGROUP; OOM-kill detection

### Phase 6: Networking (two parts)
- **09-pod-networking.md** — network namespaces, veth pairs, bridge, per-pod IPs, status.podIP (single node)
- **10-multi-node-networking.md** — (to write) second node container, pod CIDRs per node, cross-node routes

### Later specs (written as their phases begin)

### Phase 5: Resource Isolation
- **11-cgroups.md** — CPU/memory limits, applying constraints, OOM behavior
- **12-filesystem-isolation.md** — Simple chroot or overlayfs-like layering

### Phase 6: Networking (Simplified)
- **13-pod-networking-simple.md** — Pod IP assignment, basic Pod-to-Pod reachability on same node
- **14-service-abstraction.md** — ClusterIP, load balancing logic (simplified iptables simulation)

### Phase 7: Scheduling & Controllers
- **15-scheduler.md** — Pod filtering, scoring, node selection, binding
- **16-deployment-controller.md** — Create ReplicaSets from Deployments
- **17-replicaset-controller.md** — Create/scale Pods, handle desired vs actual

### Phase 8: CLI & User Interface
- **18-minectl-cli.md** — Command-line tool: `minectl apply`, `minectl get`, `minectl delete`, etc.
- **19-yaml-parsing.md** — Parse Pod/Deployment YAML, convert to API objects

### Phase 9: Integration & Polish
- **20-testing.md** — Unit tests, integration tests, test helpers
- **21-error-handling.md** — Graceful shutdown, error recovery, logging

### Phase 10: Optional Advanced Topics
- **22-persistence.md** — Store state to disk, restore on restart
- **23-custom-resources.md** — Custom resource definitions (CRDs), operators
- **24-webhooks.md** — Validating/mutating webhooks, admission control

## How to Use

1. Read the spec in order. Each spec includes:
   - **Objective**: What you're building and why
   - **Concepts**: Key ideas and links to learning resources
   - **Design**: High-level design and architecture decisions
   - **Implementation Steps**: Code outline and milestones
   - **Testing**: How to verify it works
   - **Gotchas**: Common mistakes and edge cases

2. Implement against the spec. The spec is a guide, not a recipe — adjust as needed for Go idioms and your learning pace.

3. Test before moving to the next phase. Working code is more important than perfect code.

4. Commit often. Use meaningful commit messages that reference the spec phase.

## Key Assumptions

- **Simplified**: This is a learning project. We simplify aggressively (e.g., no persistence by default, no true container isolation initially, single-machine clusters).
- **Single Node First**: Start with everything on one machine. Multi-node comes later.
- **No Production Safety**: No rate limiting, no audit logging, minimal error recovery.
- **Go-Idiomatic**: Write Go code the Go way, not translated Kubernetes code.

## Success Criteria

By the end:
- [ ] You can `minectl apply -f deployment.yaml` and it starts Pods
- [ ] `minectl get pods` shows running Pods with status
- [ ] Pods respect CPU/memory limits (basic cgroups)
- [ ] Replicasets scale Pods up/down
- [ ] You understand how Kubernetes thinks (declarative state, reconciliation loops)
- [ ] You've practiced Go concurrency, Linux process management, and networking

## Estimated Time

Rough guide (varies by pace and depth):
- Phases 1–3: 4–6 hours (foundations, state, abstractions)
- Phases 4–5: 6–10 hours (containers, processes, cgroups)
- Phases 6–7: 6–10 hours (networking simplified, scheduling)
- Phase 8: 2–4 hours (CLI)
- Phase 9–10: 4–8 hours (testing, polish, optional features)

**Total: 20–40 hours** for a solid foundation, depending on how deep you go.

## Getting Help

Specs reference:
- [Official Kubernetes docs](https://kubernetes.io/docs/)
- [Linux man pages online](https://man7.org/)
- Go documentation: `go doc`, [pkg.go.dev](https://pkg.go.dev)
- The original architecture context in the root README.md

Ask questions in code comments; they help future-you understand your choices.
