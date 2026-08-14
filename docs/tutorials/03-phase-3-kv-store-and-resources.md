# Phase 3: KV Store & API Resource Types Tutorial

**What We're Building**: A thread-safe in-memory key-value store with a watch mechanism (our etcd), the Pod/Node/Service resource types, and the API server wired to real storage — full pod CRUD over HTTP.

**Time**: ~60 minutes

**What You'll Learn**:
- The Metadata/Spec/Status resource convention and why it exists
- Thread-safe concurrent access with `sync.RWMutex`
- A watch mechanism with channels — and two real concurrency bugs we designed out
- Interfaces for swappable storage backends
- Generating IDs with `crypto/rand` (stdlib only — no uuid dependency)
- Wiring handlers to storage; JSON request/response patterns

---

## Overview: The State Storage Layer

```
┌─────────────────────────────────────────┐
│        API Server (HTTP Routes)         │
│   GET/POST /pods, GET/DELETE /pods/...  │
└────────────────────┬────────────────────┘
                     │
        ┌────────────▼────────────┐
        │   Store interface       │
        │ Get / Set / Delete /    │
        │ Watch / List            │
        └────────────┬────────────┘
                     │
        ┌────────────▼──────────────┐
        │  MemoryStore (RWMutex)    │
        │  /pods/default/nginx → *Pod│
        │  /nodes/node-1       → *Node│
        └───────────────────────────┘
```

In real Kubernetes, etcd is the single source of truth and only the API server touches it. Our `MemoryStore` plays etcd's role: hierarchical keys, watch notifications, and (in our case) none of the Raft complexity. The API server stays stateless — restart it and nothing is lost as long as the store survives.

---

## Step 1: Resource Types

**File**: `pkg/api/types.go`

Every resource follows the same three-part convention:

- **Metadata** — identity: name, namespace, UID, creation time, labels
- **Spec** — *desired* state, written by the user
- **Status** — *actual* state, written by the system

This split is the foundation of the reconciliation model: controllers exist to make Status converge to Spec. It's worth internalizing now, because every later phase builds on it.

Key excerpts (see the file for the full definitions):

```go
// ObjectMetadata is common metadata for all resources.
type ObjectMetadata struct {
	Name      string            `json:"name"`
	Namespace string            `json:"namespace,omitempty"` // empty for cluster-wide resources
	UID       string            `json:"uid"`
	CreatedAt time.Time         `json:"createdAt"`
	Labels    map[string]string `json:"labels,omitempty"`
}

// Pod is a group of containers scheduled together on one node.
type Pod struct {
	Metadata ObjectMetadata `json:"metadata"`
	Spec     PodSpec        `json:"spec"`
	Status   PodStatus      `json:"status"`
}

type PodSpec struct {
	Containers []ContainerSpec `json:"containers"`
	NodeName   string          `json:"nodeName,omitempty"` // set by the scheduler (Phase 7)
}

type PodStatus struct {
	Phase      string      `json:"phase"` // Pending, Running, Succeeded, Failed
	HostIP     string      `json:"hostIP,omitempty"`
	PodIP      string      `json:"podIP,omitempty"`
	StartTime  *time.Time  `json:"startTime,omitempty"`
	Conditions []Condition `json:"conditions,omitempty"`
}
```

Details worth noticing:

- **Phases are constants** (`api.PodPending` etc.), not scattered string literals.
- **`StartTime *time.Time`** — a pointer, so an unstarted pod omits the field entirely instead of emitting Go's zero time (`0001-01-01T00:00:00Z`) into JSON. `omitempty` doesn't treat a zero `time.Time` struct as empty; it does treat a nil pointer as empty.
- **`Node` has no namespace** — it's cluster-wide, which is why `Namespace` carries `omitempty`.
- **`PodSpec.NodeName`** is already there, empty: it's the field the Phase 7 scheduler will write, exactly like real Kubernetes binds a pod by setting `spec.nodeName`.

---

## Step 2: Resource Helpers

**File**: `pkg/api/resource.go`

### UIDs without a dependency

The obvious move is importing a uuid package. We don't need it — 16 random bytes from `crypto/rand`, hex-encoded, is a perfectly good unique ID and keeps the project stdlib-only:

```go
// GenerateUID creates a unique identifier from 16 random bytes
// (stdlib only — no uuid dependency needed for a learning project).
func GenerateUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand only fails if the OS entropy source is broken;
		// nothing sensible to do but crash loudly.
		panic(fmt.Sprintf("failed to read random bytes: %v", err))
	}
	return hex.EncodeToString(b)
}
```

### Store keys mirror etcd's layout

```go
// ResourceKey: ResourceKey(ResourceTypePod, "default", "nginx") -> "/pods/default/nginx"
// ClusterResourceKey: ClusterResourceKey(ResourceTypeNode, "node-1") -> "/nodes/node-1"
```

Namespaced resources get `/{plural}/{namespace}/{name}`; cluster-wide resources get `/{plural}/{name}`. Real etcd under Kubernetes uses `/registry/pods/default/nginx` — same idea.

### Constructors own the system fields

`NewPod(namespace, name, containers)` fills in UID, CreatedAt, empty labels, and `Status.Phase = Pending`. Users supply identity + spec; the system supplies everything else. The HTTP handler enforces this too (Step 5).

---

## Step 3: The Store Interface

**File**: `pkg/store/store.go`

```go
// Event represents a change in the store.
type Event struct {
	Key    string // the key that changed
	Value  any    // new value (nil if deleted)
	Action string // ActionSet or ActionDelete
}

type Store interface {
	Get(key string) (any, bool)
	Set(key string, value any)
	Delete(key string)
	Watch(ctx context.Context, key string) <-chan Event
	List(prefix string) map[string]any
}
```

Why an interface? The API server programs against `store.Store`, not `*MemoryStore`. When we add a disk-backed store later (Phase 9), no handler changes — we swap the implementation at the `main.go` wiring point. That's dependency injection, Go style: implicit interface satisfaction, no framework.

`Watch` is the mechanism the whole reconciliation model hangs on: a controller subscribes to a key and gets an `Event` on every change. (`any` is the modern spelling of `interface{}`, since Go 1.18.)

---

## Step 4: MemoryStore — Concurrency Done Carefully

**File**: `pkg/store/memory.go`

### RWMutex for read-heavy workloads

```go
type MemoryStore struct {
	mu       sync.RWMutex
	data     map[string]any
	watchers map[string][]chan Event // key -> subscriber channels
}

// compile-time proof that MemoryStore satisfies Store
var _ Store = (*MemoryStore)(nil)
```

`Get`/`List` take `RLock()` (many readers in parallel); `Set`/`Delete`/watch registration take `Lock()` (exclusive). The `var _ Store = ...` line is a standard Go trick: if `MemoryStore` ever stops satisfying the interface, the package fails to compile right there.

### The watch mechanism — and two bugs we designed out

This is the most instructive code in the phase. A naive implementation has two real races; here's how ours avoids them.

**Bug 1 — the startup race.** If `Watch` registered the subscriber inside a goroutine, this common calling pattern would be flaky:

```go
ch := s.Watch(ctx, key)
s.Set(key, value)        // might run before the goroutine registered!
<-ch                     // ...and then this blocks forever
```

Our `Watch` registers the subscriber **synchronously, before returning**; only the *cleanup* lives in a goroutine:

```go
func (s *MemoryStore) Watch(ctx context.Context, key string) <-chan Event {
	ch := make(chan Event, 16) // buffered so slow readers don't stall writers

	s.mu.Lock()
	s.watchers[key] = append(s.watchers[key], ch)
	s.mu.Unlock()

	// Cleanup goroutine: on cancel, unregister and close the channel.
	go func() {
		<-ctx.Done()
		s.mu.Lock()
		defer s.mu.Unlock()
		// ...remove ch from s.watchers[key]...
		close(ch)
	}()
	return ch
}
```

**Bug 2 — send on a closed channel.** Suppose `Set` copied the watcher list, released the lock, and *then* sent events. Between the copy and the send, a canceled watch could close its channel — and sending on a closed channel panics. The fix is subtle and tidy: our sends are **non-blocking** (`select` with `default`), and a non-blocking send can't deadlock — so it's safe to do **while holding the lock**, which serializes sends against `close`:

```go
// Caller must hold mu.
func (s *MemoryStore) notifyLocked(key string, ev Event) {
	for _, ch := range s.watchers[key] {
		select {
		case ch <- ev:
		default: // watcher not draining: it misses this event
		}
	}
}
```

The `default` branch encodes a genuine design decision: a slow watcher **misses events** rather than stalling every writer. That sounds lossy, but it's exactly how Kubernetes thinks — watches are *hints*, and controllers are **level-triggered**: they periodically re-List and compare full desired-vs-actual state, so a missed event is corrected at the next resync. We'll lean on this in Phase 7.

### List matches on path boundaries

```go
// "/pods/default" matches "/pods/default/nginx"
// but NOT "/pods/default-other/app".
if !strings.HasSuffix(prefix, "/") {
	prefix += "/"
}
```

Naive prefix matching (`strings.HasPrefix(k, "/pods/default")`) would also match `/pods/default-other/app` — a namespace-leak bug. Normalizing the prefix to end with `/` makes matching respect path segments. There's a test for exactly this case.

---

## Step 5: Wiring the Server to the Store

**Files**: `pkg/server/server.go`, `pkg/server/handlers.go`, `cmd/minectl/main.go`

`NewServer` now takes the store (and `main.go` passes one in):

```go
func NewServer(addr string, st store.Store) *Server { ... }

// main.go:
srv := server.NewServer(fmt.Sprintf(":%d", port), store.NewMemoryStore())
```

Two new routes join Phase 2's three:

```go
mux.HandleFunc("GET /healthz", s.handleHealthz)
mux.HandleFunc("GET /pods", s.handleListPods)
mux.HandleFunc("POST /pods", s.handleCreatePod)
mux.HandleFunc("GET /pods/{namespace}/{name}", s.handleGetPod)
mux.HandleFunc("DELETE /pods/{namespace}/{name}", s.handleDeletePod)
```

### Create: validate, then let the server own system fields

```go
func (s *Server) handleCreatePod(w http.ResponseWriter, r *http.Request) {
	var req api.Pod
	if err := readJSONBody(r, &req); err != nil { /* 400 */ }
	if req.Metadata.Name == "" { /* 400: metadata.name is required */ }
	if req.Metadata.Namespace == "" {
		req.Metadata.Namespace = "default" // same default as kubectl
	}
	if len(req.Spec.Containers) == 0 { /* 400 */ }

	// The server owns system fields (UID, CreatedAt, Status) — clients
	// only supply identity and Spec, mirroring real Kubernetes.
	pod := api.NewPod(req.Metadata.Namespace, req.Metadata.Name, req.Spec.Containers)
	key := api.ResourceKey(api.ResourceTypePod, pod.Metadata.Namespace, pod.Metadata.Name)

	if _, exists := s.store.Get(key); exists { /* 409 Conflict */ }
	s.store.Set(key, pod)
	respondJSON(w, http.StatusCreated, pod)
}
```

Note we build a *fresh* pod via `api.NewPod` instead of storing the client's object — a client can't smuggle in its own UID or a `Status.Phase` of "Running". Spec is yours; Status is ours.

**Known simplification (called out on purpose)**: `Get`-then-`Set` is a TOCTOU race — two concurrent creates of the same pod could both pass the existence check. Real etcd solves this with transactions. With a single API server and a learning-project scope, we accept it and document it.

### List: empty slice, not nil

```go
pods := make([]*api.Pod, 0, len(items))
```

A nil slice JSON-encodes as `null`; a zero-length slice encodes as `[]`. Clients should get `{"pods": []}`, not `{"pods": null}`.

---

## Step 6: Tests

**Store** (`pkg/store/memory_test.go`) — 8 tests: get/set, delete, watch delivers set and delete events, multiple subscribers, cancel closes the channel (and a write after cancel must not panic — regression test for Bug 2), List boundary matching, and two concurrency stress tests driven by `sync.WaitGroup` (not `time.Sleep`):

```go
func TestConcurrentAccess(t *testing.T) {
	s := NewMemoryStore()
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(2)
		go func(j int) { defer wg.Done(); s.Set(fmt.Sprintf("/test/%d", j), j) }(i)
		go func(j int) { defer wg.Done(); s.Get(fmt.Sprintf("/test/%d", j)) }(i)
	}
	wg.Wait()
	// ...assert all 100 keys landed
}
```

The race detector is the real referee here — `make test-race` runs everything with `-race`, and `TestConcurrentWatchAndWrite` specifically hammers watch-cancel against concurrent writes to exercise the send-vs-close serialization.

**API** (`pkg/api/types_test.go`) — constructors set system fields; `GenerateUID` produces 1000 unique 32-char IDs; store keys format correctly; a Pod survives a JSON round trip.

**Server** (`pkg/server/server_test.go`) — validation table test (bad JSON / missing name / missing containers → 400) plus the full lifecycle: create → get → list → duplicate returns 409 → delete → 404.

---

## Step 7: Verify

All outputs below are real.

```bash
$ go test ./...
ok  	github.com/pedrosantosbr/minernetes/pkg/api	0.382s
ok  	github.com/pedrosantosbr/minernetes/pkg/server	0.716s
ok  	github.com/pedrosantosbr/minernetes/pkg/store	0.978s

$ go test -race ./...
ok  	github.com/pedrosantosbr/minernetes/pkg/api	1.389s
ok  	github.com/pedrosantosbr/minernetes/pkg/server	1.579s
ok  	github.com/pedrosantosbr/minernetes/pkg/store	1.869s
```

Live, end to end (`./bin/minectl server -port 8092` in one terminal):

```bash
$ curl -s -X POST localhost:8092/pods -d '{"metadata":{"name":"nginx","namespace":"default"},"spec":{"containers":[{"name":"app","image":"nginx:latest"}]}}'
{"metadata":{"name":"nginx","namespace":"default","uid":"f60ab2b9474222cbdf41debbf75a0ef4","createdAt":"2026-08-14T13:25:54.517342+01:00"},"spec":{"containers":[{"name":"app","image":"nginx:latest"}]},"status":{"phase":"Pending"}}

$ curl -s localhost:8092/pods
{"pods":[{"metadata":{"name":"nginx", ... "status":{"phase":"Pending"}}]}

$ curl -s -X POST localhost:8092/pods -d '...same body...'      # → 409
{"error":"pod already exists"}

$ curl -s -X DELETE localhost:8092/pods/default/nginx
{"status":"deleted"}

$ curl -s localhost:8092/pods/default/nginx                     # → 404
{"error":"pod not found"}
```

The pod comes back with a server-assigned UID and `"phase":"Pending"` — a pod is Pending until a kubelet (Phase 4) actually runs it. We've built the *declarative* half; making Status true is the rest of the project.

---

## Step 8: Commit and Mark the Phase 3 Snapshot

```bash
git add -A
git commit -m "phase-3: implement KV store, resource types, and pod CRUD"
git branch phase-3
```

---

## Key Concepts Recap

| Concept | Where | Why it matters |
|---------|-------|----------------|
| Metadata/Spec/Status | `pkg/api/types.go` | Spec = desired, Status = actual; controllers close the gap |
| RWMutex | `MemoryStore` | Many concurrent readers, exclusive writers |
| Watch registration before return | `Watch()` | Kills the subscribe/publish startup race |
| Non-blocking send under lock | `notifyLocked()` | Deadlock-free AND serialized against `close` — no panic |
| Level-triggered thinking | dropped events | Watches are hints; re-List corrects misses (Kubernetes' own design) |
| Path-boundary List | `List()` | `/pods/default` must not match `/pods/default-other` |
| Interface + injection | `Store` / `NewServer` | Swap storage backends without touching handlers |
| Server owns system fields | `handleCreatePod` | Clients can't forge UIDs or Status |

## Files Created/Modified This Phase

```
pkg/api/types.go          (rewritten: real resource types)
pkg/api/resource.go       (new: UIDs, keys, constructors)
pkg/api/types_test.go     (rewritten: 5 real tests)
pkg/store/store.go        (rewritten: Store interface + Event)
pkg/store/memory.go       (new: MemoryStore implementation)
pkg/store/memory_test.go  (new: 9 tests incl. race stress; replaces placeholder)
pkg/server/server.go      (modified: store injection, POST/DELETE routes)
pkg/server/handlers.go    (rewritten: CRUD against the store)
pkg/server/server_test.go (rewritten: validation + lifecycle tests)
cmd/minectl/main.go       (modified: constructs MemoryStore)
```

## Next Phase

**Phase 4: Kubelet Basics** — the node agent (our "minelet"): running real processes with fork/exec/wait, SIGTERM-then-SIGKILL termination with grace periods, and reporting `Status.Phase` transitions (Pending → Running → Succeeded/Failed) back through the API server. The declarative loop starts closing.
