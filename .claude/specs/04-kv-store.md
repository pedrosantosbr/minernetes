# Spec 04: In-Memory Key-Value Store with Watch Mechanism

**Objective**: Build a thread-safe key-value store that can be watched for changes. This is where all minectl state lives (replacing etcd for now).

**Deliverable**: A `Store` interface and an in-memory implementation with watch support.

---

## Design

### What We're Building

A simple key-value store with:
- **Get/Set/Delete** operations
- **Thread-safe** (multiple goroutines can access concurrently without data races)
- **Watch mechanism** (clients can subscribe to key changes)

This mimics etcd's core behavior without the Raft complexity.

```
┌─────────────────────────────────────┐
│      In-Memory KV Store              │
│                                     │
│  Map[string]Value  ← thread-safe    │
│                                     │
│  Watchers:                          │
│  - Pod changes → notify subscribers │
│  - Service changes → notify         │
│  - Node changes → notify            │
└─────────────────────────────────────┘
```

### Data Format

Keys are paths (like etcd):
```
/pods/default/nginx        → Pod object
/services/default/web      → Service object
/nodes/node-1              → Node object
```

Values are JSON-encoded API objects (we'll define these in Spec 5).

### Concurrency Model

Multiple goroutines will:
- Read keys simultaneously (common case)
- Write keys (rare but possible during creation)
- Watch for changes (controllers need this)

We'll use a `sync.RWMutex` (reader-writer lock):
- Multiple readers can hold the lock simultaneously
- Writers get exclusive access
- This is more efficient than a plain `Mutex` for read-heavy workloads

---

## Implementation Steps

### Step 1: Define the Store Interface

**pkg/store/store.go** — The public API:

```go
package store

import "context"

// Event represents a change in the store.
type Event struct {
	Key    string      // the key that changed
	Value  interface{} // new value (nil if deleted)
	Action string      // "set" or "delete"
}

// Store defines the interface for a key-value store.
type Store interface {
	// Get returns the value for a key. Returns (nil, false) if not found.
	Get(key string) (interface{}, bool)

	// Set stores a value at a key.
	Set(key string, value interface{})

	// Delete removes a key from the store.
	Delete(key string)

	// Watch returns a channel that receives events for a given key.
	// ctx can be used to cancel the watch.
	Watch(ctx context.Context, key string) <-chan Event

	// List returns all keys matching a prefix (e.g., "/pods/default" returns all pods in default ns).
	List(prefix string) map[string]interface{}
}
```

### Step 2: Implement In-Memory Store

**pkg/store/memory.go** — Thread-safe in-memory implementation:

```go
package store

import (
	"context"
	"sync"
)

// MemoryStore is an in-memory key-value store.
type MemoryStore struct {
	mu        sync.RWMutex
	data      map[string]interface{}
	watchers  map[string][]chan Event // key → list of subscriber channels
}

// NewMemoryStore creates a new in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		data:     make(map[string]interface{}),
		watchers: make(map[string][]chan Event),
	}
}

// Get retrieves a value by key.
func (s *MemoryStore) Get(key string) (interface{}, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	value, exists := s.data[key]
	return value, exists
}

// Set stores a value at a key and notifies watchers.
func (s *MemoryStore) Set(key string, value interface{}) {
	s.mu.Lock()
	s.data[key] = value

	// Notify all watchers of this key
	watchers := s.watchers[key]
	s.mu.Unlock()

	// Send events outside the lock to avoid deadlocks
	// (if a watcher tries to do a Get, it won't block waiting for the lock)
	for _, ch := range watchers {
		select {
		case ch <- Event{Key: key, Value: value, Action: "set"}:
		default:
			// Channel full or closed; skip (watcher not reading)
		}
	}
}

// Delete removes a key and notifies watchers.
func (s *MemoryStore) Delete(key string) {
	s.mu.Lock()
	delete(s.data, key)

	// Notify watchers
	watchers := s.watchers[key]
	s.mu.Unlock()

	for _, ch := range watchers {
		select {
		case ch <- Event{Key: key, Value: nil, Action: "delete"}:
		default:
		}
	}
}

// Watch returns a channel that receives events for a key.
func (s *MemoryStore) Watch(ctx context.Context, key string) <-chan Event {
	ch := make(chan Event, 10) // buffered so we don't block the store

	go func() {
		defer close(ch)

		s.mu.Lock()
		s.watchers[key] = append(s.watchers[key], ch)
		s.mu.Unlock()

		// Wait for context cancellation
		<-ctx.Done()

		// Clean up the watcher
		s.mu.Lock()
		watchers := s.watchers[key]
		for i, w := range watchers {
			if w == ch {
				s.watchers[key] = append(watchers[:i], watchers[i+1:]...)
				break
			}
		}
		s.mu.Unlock()
	}()

	return ch
}

// List returns all key-value pairs under a path prefix.
// Matching is on path-segment boundaries: "/pods/default" matches
// "/pods/default/nginx" but NOT "/pods/default-other/app".
func (s *MemoryStore) List(prefix string) map[string]interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}

	result := make(map[string]interface{})
	for k, v := range s.data {
		if strings.HasPrefix(k, prefix) {
			result[k] = v
		}
	}

	return result
}
```

**Key points**:
- `RWMutex`: Multiple readers, exclusive writers. Improves performance for read-heavy workloads.
- Watcher channels are buffered (size 10) to avoid blocking the store.
- Events sent in a `select` with `default` to skip slow readers (non-blocking).
- `Watch()` cleans up when the context is canceled (memory leak prevention).
- `List()` does simple prefix matching (good enough for learning).

### Step 3: Add Tests

**pkg/store/memory_test.go**:

```go
package store

import (
	"context"
	"testing"
	"time"
)

func TestGetSet(t *testing.T) {
	s := NewMemoryStore()

	// Set a value
	s.Set("/pods/default/nginx", "nginx-pod")

	// Get it back
	value, exists := s.Get("/pods/default/nginx")
	if !exists {
		t.Error("expected pod to exist")
	}
	if value != "nginx-pod" {
		t.Errorf("expected 'nginx-pod', got %v", value)
	}

	// Get non-existent key
	_, exists = s.Get("/pods/default/nonexistent")
	if exists {
		t.Error("expected pod to not exist")
	}
}

func TestDelete(t *testing.T) {
	s := NewMemoryStore()
	s.Set("/pods/default/nginx", "nginx-pod")
	s.Delete("/pods/default/nginx")

	_, exists := s.Get("/pods/default/nginx")
	if exists {
		t.Error("expected pod to be deleted")
	}
}

func TestWatch(t *testing.T) {
	s := NewMemoryStore()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Start watching
	ch := s.Watch(ctx, "/pods/default/nginx")

	// Set a value
	s.Set("/pods/default/nginx", "nginx-pod")

	// Receive event
	select {
	case event := <-ch:
		if event.Key != "/pods/default/nginx" {
			t.Errorf("expected key /pods/default/nginx, got %s", event.Key)
		}
		if event.Value != "nginx-pod" {
			t.Errorf("expected value 'nginx-pod', got %v", event.Value)
		}
		if event.Action != "set" {
			t.Errorf("expected action 'set', got %s", event.Action)
		}
	case <-time.After(1 * time.Second):
		t.Error("expected to receive event, got timeout")
	}
}

func TestWatchMultipleSubscribers(t *testing.T) {
	s := NewMemoryStore()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Two subscribers to the same key
	ch1 := s.Watch(ctx, "/pods/default/nginx")
	ch2 := s.Watch(ctx, "/pods/default/nginx")

	s.Set("/pods/default/nginx", "nginx-pod")

	// Both should receive the event
	select {
	case <-ch1:
	case <-time.After(1 * time.Second):
		t.Error("ch1 timeout")
	}

	select {
	case <-ch2:
	case <-time.After(1 * time.Second):
		t.Error("ch2 timeout")
	}
}

func TestList(t *testing.T) {
	s := NewMemoryStore()
	s.Set("/pods/default/nginx", "nginx-pod")
	s.Set("/pods/default/redis", "redis-pod")
	s.Set("/pods/other/app", "app-pod")

	// List pods in default namespace
	pods := s.List("/pods/default")
	if len(pods) != 2 {
		t.Errorf("expected 2 pods, got %d", len(pods))
	}

	// Verify keys
	if _, ok := pods["/pods/default/nginx"]; !ok {
		t.Error("expected nginx pod in results")
	}
	if _, ok := pods["/pods/default/redis"]; !ok {
		t.Error("expected redis pod in results")
	}
	if _, ok := pods["/pods/other/app"]; ok {
		t.Error("unexpected app pod in results")
	}
}

func TestConcurrentAccess(t *testing.T) {
	s := NewMemoryStore()

	// 100 concurrent writers + 100 concurrent readers.
	// Run with `go test -race` — the race detector is what actually
	// proves this safe, not the absence of a panic.
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(2)
		go func(j int) {
			defer wg.Done()
			s.Set(fmt.Sprintf("/test/%d", j), j)
		}(i)
		go func(j int) {
			defer wg.Done()
			_, _ = s.Get(fmt.Sprintf("/test/%d", j))
		}(i)
	}
	wg.Wait()
}
```

### Step 4: Update Makefile

Add targets for running a specific package's tests:

```makefile
test-store:
	$(GO) test -v ./pkg/store

test-api:
	$(GO) test -v ./pkg/api
```

### Step 5: Manual Testing

```bash
# Build and test
make test

# Expected output:
# ok  	github.com/pedrosantosbr/minernetes/pkg/store	0.123s
```

---

## Design Patterns

### 1. Lock Ordering

Always acquire locks in the same order to prevent deadlocks. Here we use a single `mu`, so this is simple. As the system grows, be careful.

### 2. Buffered Channels for Watchers

```go
ch := make(chan Event, 10)
```

Buffered channels prevent the store from blocking on slow watchers. If a watcher can't keep up, its channel fills but doesn't block everyone else.

### 3. Select with Default (Non-blocking Send)

```go
select {
case ch <- event:
default:
    // channel full, skip
}
```

This is non-blocking: if the channel is full, we skip the send rather than block. Useful for loosely-coupled systems.

### 4. Context for Cancellation

```go
<-ctx.Done()  // wait for context cancellation
```

This allows `Watch()` callers to cancel with `ctx.Cancel()`. When the context is done, the goroutine cleans up the watcher and exits.

---

## Thread Safety

This implementation is safe for concurrent access:

- All map accesses are protected by `mu`
- Writes are exclusive (Lock)
- Reads can be concurrent (RLock)
- Watchers are notified outside the lock (prevents deadlocks)

Test this with `-race`:
```bash
go test -race ./pkg/store
```

If there are data races, the Go race detector will catch them.

---

## Limitations

This is a learning implementation. Production systems (like etcd) have:
- Persistence (writes to disk)
- Replication (Raft consensus)
- Transactions (atomic multi-key updates)
- TTL (keys expire after a time)
- Snapshots/restore (for crash recovery)

We'll ignore these for now. Focus on understanding the basic API and concurrency patterns.

---

## Checklist

- [ ] `pkg/store/store.go` defines the `Store` interface
- [ ] `pkg/store/memory.go` implements `MemoryStore`
- [ ] Tests in `pkg/store/memory_test.go` pass
- [ ] `make test` passes all store tests
- [ ] `go test -race ./pkg/store` shows no races
- [ ] You understand how `RWMutex` and watchers work

---

## Next

Move to **05-api-resources.md** to define Pod, Node, and Service types, and integrate them with the store and API server.

---

## Gotchas

1. **Goroutine leaks**: If a watcher context is never canceled, the goroutine lives forever. Always cancel contexts.

2. **Channel deadlock**: Sending on a channel inside a lock while another goroutine tries to acquire that lock will deadlock. We send outside the lock to avoid this.

3. **Buffered channel capacity**: Too small and watchers miss events; too large and memory bloats. `buffer=10` is arbitrary but reasonable for testing.

4. **Prefix matching**: Naive prefix matching would make `/pods/default` also match `/pods/default-other/app`. That's why `List` normalizes the prefix to end with `/` before matching — path-segment boundaries, not raw string prefixes.

5. **Race detector**: Always run tests with `-race` in concurrent systems. `go test -race ./...` catches many subtle bugs.
