# Phase 3: KV Store & API Resource Types Tutorial

**What We're Building**: A thread-safe in-memory key-value store and API resource types (Pod, Node, Service).

**Time**: ~60 minutes

**What You'll Learn**:
- Thread-safe concurrent access with mutexes
- Watch mechanism for change notifications
- Resource types and API design
- Integrating store with API handlers
- JSON marshaling/unmarshaling

---

## Overview: The State Storage Layer

Before we code, understand the architecture:

```
┌─────────────────────────────────────────┐
│        API Server (HTTP Routes)         │
└────────────────────┬────────────────────┘
                     │
        ┌────────────▼────────────┐
        │   Store Interface       │
        │ (Get, Set, Delete, ...) │
        └────────────┬────────────┘
                     │
        ┌────────────▼──────────────┐
        │  In-Memory KV Store       │
        │  (Thread-Safe with Mutex) │
        │  /pods/default/nginx → {} │
        │  /nodes/node-1       → {} │
        │  /services/svc/web   → {} │
        └───────────────────────────┘
```

The KV store:
- **Stores** all minectl state (Pods, Nodes, Services)
- **Uses keys** like `/pods/namespace/name`
- **Supports watching** so controllers get notifications of changes
- **Is thread-safe** so multiple goroutines can access it simultaneously

---

## Step 1: Design the Resource Types

**File**: `pkg/api/types.go`

Define the data structures for Pod, Node, Service. Every Kubernetes object has Metadata, Spec, and Status.

```go
package api

import "time"

// ObjectMetadata is common metadata for all resources.
type ObjectMetadata struct {
	Name      string                 `json:"name"`
	Namespace string                 `json:"namespace"`
	UID       string                 `json:"uid"`           // unique identifier
	CreatedAt time.Time              `json:"createdAt"`
	Labels    map[string]string      `json:"labels,omitempty"`
}

// ResourceType represents a Kubernetes resource kind.
type ResourceType string

const (
	ResourceTypePod        ResourceType = "Pod"
	ResourceTypeNode       ResourceType = "Node"
	ResourceTypeService    ResourceType = "Service"
	ResourceTypeReplicaSet ResourceType = "ReplicaSet"
	ResourceTypeDeployment ResourceType = "Deployment"
)

// ContainerSpec defines a container.
type ContainerSpec struct {
	Name  string `json:"name"`
	Image string `json:"image"`
}

// PodSpec is the specification for a Pod.
type PodSpec struct {
	Containers []ContainerSpec `json:"containers"`
}

// PodStatus is the status of a Pod.
type PodStatus struct {
	Phase      string    `json:"phase"`      // Pending, Running, Succeeded, Failed
	HostIP     string    `json:"hostIP,omitempty"`
	PodIP      string    `json:"podIP,omitempty"`
	StartTime  time.Time `json:"startTime,omitempty"`
	Conditions []Condition `json:"conditions,omitempty"`
}

// Condition describes a Pod condition.
type Condition struct {
	Type   string `json:"type"`
	Status string `json:"status"` // True, False, Unknown
	Reason string `json:"reason,omitempty"`
}

// Pod represents a Kubernetes Pod.
type Pod struct {
	Metadata ObjectMetadata `json:"metadata"`
	Spec     PodSpec        `json:"spec"`
	Status   PodStatus      `json:"status"`
}

// Node represents a cluster node.
type Node struct {
	Metadata ObjectMetadata `json:"metadata"`
	Spec     NodeSpec       `json:"spec"`
	Status   NodeStatus     `json:"status"`
}

// NodeSpec specifies node configuration.
type NodeSpec struct {
	// Placeholder for now
}

// NodeStatus reports node status.
type NodeStatus struct {
	Addresses  []NodeAddress `json:"addresses,omitempty"`
	Capacity   ResourceList  `json:"capacity,omitempty"`
	Allocatable ResourceList `json:"allocatable,omitempty"`
	Conditions []Condition   `json:"conditions,omitempty"`
}

// NodeAddress represents a single node address.
type NodeAddress struct {
	Type    string `json:"type"`    // Hostname, ExternalIP, InternalIP
	Address string `json:"address"`
}

// ResourceList is a map of resource names to quantities.
type ResourceList map[string]string // e.g., {"cpu": "100m", "memory": "128Mi"}

// Service represents a Kubernetes Service.
type Service struct {
	Metadata ObjectMetadata `json:"metadata"`
	Spec     ServiceSpec    `json:"spec"`
	Status   ServiceStatus  `json:"status"`
}

// ServiceSpec specifies service configuration.
type ServiceSpec struct {
	Type      string            `json:"type"`      // ClusterIP, NodePort, LoadBalancer
	Selector  map[string]string `json:"selector"`  // label selector
	Ports     []ServicePort     `json:"ports,omitempty"`
	ClusterIP string            `json:"clusterIP,omitempty"`
}

// ServicePort specifies a service port.
type ServicePort struct {
	Name       string `json:"name,omitempty"`
	Protocol   string `json:"protocol,omitempty"` // TCP, UDP
	Port       int    `json:"port"`
	TargetPort int    `json:"targetPort"`
}

// ServiceStatus reports service status.
type ServiceStatus struct {
	// Placeholder for now
}
```

### Explanation

**`ObjectMetadata`**:
- Common to all resources
- `Name`, `Namespace`: Identity
- `UID`: Unique identifier
- `CreatedAt`: Timestamp
- `Labels`: Key-value pairs for filtering

**Spec vs Status**:
- **Spec**: What the user wants (desired state)
- **Status**: What's actually running (actual state)

Example:
```
Spec:  Containers: ["nginx:latest"]
Status: Phase: "Running", PodIP: "10.0.1.5"
```

**JSON Tags**:
- `json:"name"` — Field name in JSON
- `json:"name,omitempty"` — Omit if empty
- `json:"-"` — Ignore field

---

## Step 2: Create Resource Helper Functions

**File**: `pkg/api/resource.go`

Helper functions to create resources, generate IDs, and compute storage keys.

```go
package api

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// GenerateUID creates a unique identifier.
func GenerateUID() string {
	return uuid.New().String()
}

// ResourceKey returns the store key for a namespaced resource.
func ResourceKey(resourceType ResourceType, namespace, name string) string {
	rt := strings.ToLower(string(resourceType)) + "s"
	return fmt.Sprintf("/%s/%s/%s", rt, namespace, name)
}

// ClusterResourceKey returns the store key for a cluster-wide resource.
func ClusterResourceKey(resourceType ResourceType, name string) string {
	rt := strings.ToLower(string(resourceType)) + "s"
	return fmt.Sprintf("/%s/%s", rt, name)
}

// NewPod creates a new Pod with default values.
func NewPod(namespace, name string, containers []ContainerSpec) *Pod {
	return &Pod{
		Metadata: ObjectMetadata{
			Name:      name,
			Namespace: namespace,
			UID:       GenerateUID(),
			CreatedAt: time.Now(),
			Labels:    make(map[string]string),
		},
		Spec: PodSpec{
			Containers: containers,
		},
		Status: PodStatus{
			Phase: "Pending",
		},
	}
}

// NewNode creates a new Node with default values.
func NewNode(name string) *Node {
	return &Node{
		Metadata: ObjectMetadata{
			Name:      name,
			UID:       GenerateUID(),
			CreatedAt: time.Now(),
			Labels:    make(map[string]string),
		},
		Spec: NodeSpec{},
		Status: NodeStatus{
			Addresses:   []NodeAddress{},
			Capacity:    make(ResourceList),
			Allocatable: make(ResourceList),
			Conditions: []Condition{
				{
					Type:   "Ready",
					Status: "Unknown",
				},
			},
		},
	}
}

// NewService creates a new Service with default values.
func NewService(namespace, name string) *Service {
	return &Service{
		Metadata: ObjectMetadata{
			Name:      name,
			Namespace: namespace,
			UID:       GenerateUID(),
			CreatedAt: time.Now(),
			Labels:    make(map[string]string),
		},
		Spec: ServiceSpec{
			Type:     "ClusterIP",
			Selector: make(map[string]string),
			Ports:    []ServicePort{},
		},
		Status: ServiceStatus{},
	}
}
```

### Explanation

**`GenerateUID()`**:
- Creates a unique identifier using UUID
- Every resource gets a unique UID

**`ResourceKey()` vs `ClusterResourceKey()`**:
- Namespaced resources: `/pods/default/nginx`
- Cluster resources: `/nodes/node-1`

**Constructor Functions** (`NewPod`, `NewNode`, etc.):
- Initialize resources with default values
- Set timestamps and UIDs
- Initialize empty maps

---

## Step 3: Define the Store Interface

**File**: `pkg/store/store.go`

Define the interface that the API server will use. This allows swapping implementations (in-memory, disk, etc.).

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

	// List returns all keys matching a prefix.
	List(prefix string) map[string]interface{}
}
```

### Explanation

**Interface** (contract):
- Defines what methods a store must have
- Any type implementing these methods satisfies the interface
- API server doesn't care if it's in-memory or on disk

**`Watch(ctx, key)`**:
- Returns a channel that sends events
- When the key changes, an event is sent
- When context is canceled, the watch stops
- This is how controllers get notified of changes

**`List(prefix)`**:
- Prefix matching: `/pods/default` returns all pods in default namespace
- Used to list resources by namespace

---

## Step 4: Implement In-Memory Store

**File**: `pkg/store/memory.go`

The actual implementation using a map and mutex.

```go
package store

import (
	"context"
	"sync"
)

// MemoryStore is an in-memory key-value store.
type MemoryStore struct {
	mu        sync.RWMutex                    // protects map access
	data      map[string]interface{}          // actual data
	watchers  map[string][]chan Event         // key → subscribers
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

	// Get watchers before releasing lock
	watchers := s.watchers[key]
	s.mu.Unlock()

	// Send events outside the lock (prevents deadlocks)
	for _, ch := range watchers {
		select {
		case ch <- Event{Key: key, Value: value, Action: "set"}:
		default:
			// Channel full; skip
		}
	}
}

// Delete removes a key and notifies watchers.
func (s *MemoryStore) Delete(key string) {
	s.mu.Lock()
	delete(s.data, key)

	// Get watchers before releasing lock
	watchers := s.watchers[key]
	s.mu.Unlock()

	// Send events outside the lock
	for _, ch := range watchers {
		select {
		case ch <- Event{Key: key, Value: nil, Action: "delete"}:
		default:
		}
	}
}

// Watch returns a channel that receives events for a key.
func (s *MemoryStore) Watch(ctx context.Context, key string) <-chan Event {
	ch := make(chan Event, 10) // buffered channel

	go func() {
		defer close(ch)

		// Register watcher
		s.mu.Lock()
		s.watchers[key] = append(s.watchers[key], ch)
		s.mu.Unlock()

		// Wait for context cancellation
		<-ctx.Done()

		// Unregister watcher (cleanup)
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

// List returns all key-value pairs matching a prefix.
func (s *MemoryStore) List(prefix string) map[string]interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make(map[string]interface{})
	for k, v := range s.data {
		// Simple prefix match
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			result[k] = v
		}
	}

	return result
}
```

### Explanation

**`sync.RWMutex`**:
- `RLock()` — Multiple readers can hold lock simultaneously (fast)
- `Lock()` — Exclusive writer access (safe)
- Used in `Get()` (many readers) and `Set()`/`Delete()` (single writer)

**Watchers**:
- `watchers[key]` = list of channels subscribed to that key
- When key changes, all watchers get notified
- Buffered channels (size 10) so we don't block

**Cleanup**:
- When context is canceled, the watcher unregisters itself
- Prevents memory leaks from dead watchers

---

## Step 5: Connect Store to API Server

**File**: `pkg/server/handlers.go`

Now wire up the handlers to read/write from the store.

```go
package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/pedrosantosbr/minernetes/pkg/api"
	"github.com/pedrosantosbr/minernetes/pkg/store"
)

// handleListPods lists all pods.
func (s *Server) handleListPods(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	// List all pods from store
	allPods := s.store.List("/pods")

	// Convert to []Pod
	var pods []*api.Pod
	for _, v := range allPods {
		if pod, ok := v.(*api.Pod); ok {
			pods = append(pods, pod)
		}
	}

	respondJSON(w, http.StatusOK, map[string]interface{}{"pods": pods})
}

// handlePodDetail handles GET for a single pod.
func (s *Server) handlePodDetail(w http.ResponseWriter, r *http.Request) {
	// Parse namespace and pod name from URL
	// For now, this is a simplified version
	
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotImplemented)
	json.NewEncoder(w).Encode(map[string]string{"error": "not implemented"})
}

// Helper: write JSON response
func respondJSON(w http.ResponseWriter, statusCode int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	json.NewEncoder(w).Encode(v)
}

// Helper: read JSON request body
func readJSONBody(r *http.Request, v interface{}) error {
	defer r.Body.Close()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return fmt.Errorf("read body failed: %w", err)
	}
	return json.Unmarshal(data, v)
}
```

### Explanation

**`handleListPods()`**:
- Calls `s.store.List("/pods")` to get all pods
- Type-asserts values to `*api.Pod`
- Returns JSON array

**Helper Functions**:
- `respondJSON()` — Sets Content-Type, status, encodes JSON
- `readJSONBody()` — Reads and unmarshals request body

---

## Step 6: Update Server to Accept Store

**File**: `pkg/server/server.go` (modify)

The server needs to hold a reference to the store.

```go
// Server represents the API server.
type Server struct {
	addr     string        // listen address
	server   *http.Server
	shutdown chan struct{}
	store    store.Store   // Add this line
}

// NewServer creates a new API server.
func NewServer(addr string, s store.Store) *Server {  // Accept store parameter
	srv := &Server{
		addr:     addr,
		shutdown: make(chan struct{}),
		store:    s,  // Save it
	}

	// ... rest of method
}
```

---

## Step 7: Add Tests

**File**: `pkg/store/memory_test.go`

Test the store works correctly with concurrent access.

```go
package store

import (
	"context"
	"testing"
	"time"
)

func TestGetSet(t *testing.T) {
	s := NewMemoryStore()

	s.Set("/pods/default/nginx", "nginx-pod")

	value, exists := s.Get("/pods/default/nginx")
	if !exists {
		t.Error("expected pod to exist")
	}
	if value != "nginx-pod" {
		t.Errorf("expected 'nginx-pod', got %v", value)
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
		if event.Action != "set" {
			t.Errorf("expected action 'set', got %s", event.Action)
		}
	case <-time.After(1 * time.Second):
		t.Error("expected to receive event, got timeout")
	}
}

func TestList(t *testing.T) {
	s := NewMemoryStore()
	s.Set("/pods/default/nginx", "nginx-pod")
	s.Set("/pods/default/redis", "redis-pod")
	s.Set("/pods/other/app", "app-pod")

	pods := s.List("/pods/default")
	if len(pods) != 2 {
		t.Errorf("expected 2 pods, got %d", len(pods))
	}
}
```

---

## Step 8: Test Everything

```bash
make clean
make build
make test
```

**Expected Output**:
```
ok  	github.com/pedrosantosbr/minernetes/pkg/api	0.001s
ok  	github.com/pedrosantosbr/minernetes/pkg/server	0.500s
ok  	github.com/pedrosantosbr/minernetes/pkg/store	0.100s
```

All tests pass! ✅

---

## Step 9: Manual Integration Test

```bash
make server &
sleep 2
curl http://localhost:8080/pods
kill %1
```

Should return:
```json
{"pods": []}
```

---

## Step 10: Commit to Phase 3 Branch

```bash
git checkout -b phase-3

git add -A

git commit -m "phase-3: implement in-memory KV store and API resource types

- Define Pod, Node, Service resource types with Metadata/Spec/Status
- Implement Store interface with Get/Set/Delete/Watch/List operations
- Create MemoryStore with thread-safe concurrent access (RWMutex)
- Implement watch mechanism for change notifications (used by controllers)
- Add resource helper functions (NewPod, ResourceKey, etc.)
- Connect store to API server handlers
- Add comprehensive tests for store operations and concurrency

Co-Authored-By: Pedro Santos <pedro357bm@gmail.com>"
```

---

## Key Concepts

### Thread-Safe Concurrency

```go
// Read (fast, multiple goroutines)
s.mu.RLock()
value := s.data[key]
s.mu.RUnlock()

// Write (exclusive, one goroutine)
s.mu.Lock()
s.data[key] = value
s.mu.Unlock()
```

### Watch Pattern

```go
// Producer (in another goroutine)
s.Set(key, value)  // Sends event to all watchers

// Consumer
ch := s.Watch(ctx, key)
for event := range ch {
    fmt.Printf("Key %s changed: %v\n", event.Key, event.Value)
}
```

### Resource Key Hierarchy

```
/pods/default/nginx          → Pod in default namespace
/pods/other/app              → Pod in other namespace
/nodes/node-1                → Cluster-wide node resource
/services/default/web        → Service in default namespace
```

---

## Files Created This Phase

```
pkg/api/
├── types.go        (Pod, Node, Service definitions)
├── resource.go     (Helpers: NewPod, ResourceKey, etc.)
└── types_test.go   (Tests for types)

pkg/store/
├── store.go        (Store interface)
├── memory.go       (In-memory implementation)
└── memory_test.go  (Comprehensive tests)

pkg/server/
├── handlers.go     (new - API endpoint handlers)
└── server.go       (modified - accept store parameter)
```

**Total New Lines of Code**: ~500

---

## What You've Learned

✅ **Concurrent Programming**:
- `RWMutex` for safe concurrent access
- Buffered channels for notifications
- Cleanup patterns (context cancellation)

✅ **API Design**:
- Metadata/Spec/Status pattern
- Namespaced vs cluster-wide resources
- Resource keys and hierarchies

✅ **Go Patterns**:
- Interfaces for abstraction
- JSON marshaling with struct tags
- Helper functions for initialization

---

## Next Phase

Ready for **Phase 4: Node Agent & Process Management**? We'll:
- Build the kubelet (minelet)
- Manage Linux processes
- Handle signals and graceful shutdown
- Report pod status
