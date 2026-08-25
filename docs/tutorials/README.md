# minernetes Tutorials — Step-by-Step Implementation Guides

This directory contains detailed step-by-step tutorials for implementing minernetes (CLI: minectl), structured like video tutorials. Each tutorial walks through the code, explains concepts, and provides hands-on examples.

**These tutorials are the record, not the plan**: they describe only code that actually exists in the repository, with real verified outputs. The plan lives in `.claude/specs/`. Each phase's tutorial is committed together with that phase's code, and the end state of phase N is snapshotted on branch `phase-N`.

## Quick Navigation

| Phase | Topic | Duration | Files |
|-------|-------|----------|-------|
| 1 | [Project Setup & Go Module](./01-phase-1-overview.md) | 30 min | Directory structure, Makefile, Go module |
| 2 | [HTTP API Server](./02-phase-2-api-server.md) | 45 min | HTTP server, handlers, graceful shutdown |
| 3 | [KV Store & API Resources](./03-phase-3-kv-store-and-resources.md) | 60 min | Thread-safe store, Pod/Node/Service types |
| 4 | [The Kubelet (minelet)](./04-phase-4-kubelet.md) | 90 min | Processes, signals, grace periods, reconcile loop |
| 5a | [Namespace Isolation](./05-phase-5-namespaces.md) | 90 min | UTS/PID/mount namespaces, re-exec init, PID 1 quirk, Docker-as-node |
| 5b | [cgroup Resource Limits](./06-phase-5-cgroups.md) | 60 min | cgroup v2, CLONE_INTO_CGROUP, OOMKilled, swap, CPU throttling |
| 6a | [Pod Networking](./07-phase-6-pod-networking.md) | 90 min | netns, veth, bridge, IPAM, status.podIP, sync pipe |
| 6b | Multi-Node Networking | 60 min | (Coming Soon) |

## How to Use These Tutorials

Each tutorial follows this structure:

### 1. **Overview**
A high-level diagram showing what you're building and how it fits into minectl.

### 2. **Step-by-Step Instructions**
Numbered steps that walk you through:
- What you're doing (the action)
- Why you're doing it (the reasoning)
- How to do it (the code)

### 3. **Explanations**
Detailed explanations of key concepts, patterns, and Go idioms used.

### 4. **Testing & Verification**
Commands to test your implementation and verify it works.

### 5. **Commit Instructions**
Git commands to save your work to a branch (e.g., `phase-1`, `phase-2`, `phase-3`).

## Learning Path

Follow these tutorials in order:

1. **Phase 1** (30 min) — Set up the project structure
2. **Phase 2** (45 min) — Build the HTTP API server
3. **Phase 3** (60 min) — Implement the KV store and resource types
4. Continue with phases 4-10...

**Total Time**: ~20-40 hours (depending on depth and your Go experience)

## Key Learning Outcomes

By the end of these tutorials, you'll understand:

### Go Fundamentals
- Project structure and package organization
- Concurrency with goroutines, channels, mutexes
- Error handling and graceful shutdown
- HTTP server implementation
- JSON marshaling/unmarshaling

### Kubernetes Architecture
- API server design (stateless, request pipeline)
- State storage (KV store, watch mechanism)
- Resource types (Metadata, Spec, Status)
- Reconciliation loops (watch → compare → act)

### Linux Concepts
- Processes and signals
- Namespaces and isolation
- cgroups and resource limits
- Networking and sockets

## Running the Code

Each tutorial includes commands to build and test. General workflow:

```bash
# After implementing a phase:
make clean
make build
make test

# For manual testing:
make server    # Run the API server
curl http://localhost:8080/healthz  # Test in another terminal

# When ready to commit (work on main, snapshot with a branch):
git add -A
git commit -m "phase-X: <description>"
git branch phase-X
```

## Reference Materials

- **Go**:
  - Official Tour: https://tour.golang.org/
  - Effective Go: https://golang.org/doc/effective_go
  - Go Code Review Comments: https://github.com/golang/go/wiki/CodeReviewComments

- **Kubernetes**:
  - API Conventions: https://kubernetes.io/docs/concepts/overview/working-with-objects/
  - kubectl Explained: https://kubernetes.io/docs/reference/generated/kubectl/kubectl-commands/

- **Linux**:
  - Namespaces: `man 7 namespaces`
  - cgroups: `man 7 cgroups`
  - Signals: `man 7 signal`

## Troubleshooting

### Build Errors

**`go: command not found`**
- Install Go: https://golang.org/dl/

**`make: command not found`**
- macOS: `brew install make`
- Linux: `apt install make` or `yum install make`

**Port Already in Use**
- Change port: `make server -port 8081`
- Or kill the process: `lsof -i :8080`

### Test Failures

Run with verbose output:
```bash
go test -v ./pkg/store
```

Check for race conditions:
```bash
go test -race ./...
```

## Contributing

These tutorials are learning guides. If you find issues or have improvements:
1. Test your changes
2. Commit with a message: `"docs: fix phase 2 tutorial"`
3. Push to the repository

## Feedback

As you work through these tutorials:
- Take notes on concepts that were unclear
- Track the time for each phase
- Note any tools or resources you found helpful
- This feedback helps improve future versions

---

**Ready to start?** Begin with [Phase 1: Project Setup](./01-phase-1-overview.md).
