# Spec 05: API Resource Types (Pod, Node, Service)

**Objective**: Define the data types for core Kubernetes resources and integrate them with the API server and store.

**Deliverable**: Complete CRUD operations for Pods, Nodes, and Services through the API.

---

## Design

### Kubernetes Object Structure

Every Kubernetes object has:
1. **Metadata**: Name, namespace, creation time, labels (common to all objects)
2. **Spec**: The desired state (what the user wants)
3. **Status**: The actual state (what's currently running)

```go
type Pod struct {
    Metadata ObjectMetadata
    Spec     PodSpec
    Status   PodStatus
}
```

### Resource Hierarchy

```
/pods/{namespace}/{name}                 → Pod
/nodes/{nodeName}                        → Node
/services/{namespace}/{name}             → Service
/replicasets/{namespace}/{name}          → ReplicaSet (Phase 7)
/deployments/{namespace}/{name}          → Deployment (Phase 7)
```

Namespaced resources live under `/resource/{namespace}/{name}`.
Cluster-wide resources live under `/resource/{name}`.

---

## Implementation Steps

### Step 1: Define Common Types

**pkg/api/types.go** — Metadata and basic types:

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
	// Phase 5: add Ports, Env, Resources, VolumeMounts
}

// ResourceRequirements specifies CPU/memory requests and limits.
type ResourceRequirements struct {
	Requests ResourceList `json:"requests,omitempty"`
	Limits   ResourceList `json:"limits,omitempty"`
}

// ResourceList is a map of resource names to quantities.
type ResourceList map[string]string // e.g., {"cpu": "100m", "memory": "128Mi"}

// PodSpec is the specification for a Pod.
type PodSpec struct {
	Containers []ContainerSpec `json:"containers"`
	// Phase 5: add NodeSelector, Affinity, RestartPolicy, TerminationGracePeriodSeconds
}

// PodStatus is the status of a Pod.
type PodStatus struct {
	Phase      string    `json:"phase"`      // Pending, Running, Succeeded, Failed, Unknown
	HostIP     string    `json:"hostIP,omitempty"`
	PodIP      string    `json:"podIP,omitempty"`
	StartTime  time.Time `json:"startTime,omitempty"`
	Conditions []Condition `json:"conditions,omitempty"`
}

// Condition describes a Pod condition.
type Condition struct {
	Type   string    `json:"type"`
	Status string    `json:"status"` // True, False, Unknown
	Reason string    `json:"reason,omitempty"`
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
	// Phase 6: add taints, unschedulable flag
}

// NodeStatus reports node status.
type NodeStatus struct {
	Addresses []NodeAddress `json:"addresses,omitempty"`
	Capacity  ResourceList  `json:"capacity,omitempty"`    // CPU, memory available
	Allocatable ResourceList `json:"allocatable,omitempty"` // CPU, memory available for pods
	Conditions []Condition  `json:"conditions,omitempty"`
}

// NodeAddress represents a single node address.
type NodeAddress struct {
	Type    string `json:"type"`    // Hostname, ExternalIP, InternalIP, etc.
	Address string `json:"address"`
}

// Service represents a Kubernetes Service.
type Service struct {
	Metadata ObjectMetadata `json:"metadata"`
	Spec     ServiceSpec    `json:"spec"`
	Status   ServiceStatus  `json:"status"`
}

// ServiceSpec specifies service configuration.
type ServiceSpec struct {
	Type      string            `json:"type"`      // ClusterIP, NodePort, LoadBalancer
	Selector  map[string]string `json:"selector"`  // label selector for pods
	Ports     []ServicePort     `json:"ports,omitempty"`
	ClusterIP string            `json:"clusterIP,omitempty"`
}

// ServicePort specifies a service port.
type ServicePort struct {
	Name       string `json:"name,omitempty"`
	Protocol   string `json:"protocol,omitempty"` // TCP, UDP
	Port       int    `json:"port"`
	TargetPort int    `json:"targetPort"` // port on the pod
}

// ServiceStatus reports service status.
type ServiceStatus struct {
	// Phase 8: add LoadBalancer ingress IPs
}
```

### Step 2: Add Resource Storage Helpers

**pkg/api/resource.go** — Helper functions for working with resources:

```go
package api

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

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
			Addresses: []NodeAddress{},
			Capacity:  make(ResourceList),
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

### Step 3: Add API Handlers

**pkg/server/handlers.go** — HTTP handlers for CRUD operations:

```go
package server

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/pedrosantosbr/minernetes/pkg/api"
)

// Routes (registered with method+wildcard patterns in server.go):
//   GET    /pods                       list all pods
//   POST   /pods                       create a pod
//   GET    /pods/{namespace}/{name}    get one pod
//   DELETE /pods/{namespace}/{name}    delete one pod

func (s *Server) handleListPods(w http.ResponseWriter, r *http.Request) {
	items := s.store.List("/pods")

	// make with len 0 so an empty result encodes as [] instead of null.
	pods := make([]*api.Pod, 0, len(items))
	for _, v := range items {
		if p, ok := v.(*api.Pod); ok {
			pods = append(pods, p)
		}
	}
	respondJSON(w, http.StatusOK, map[string]any{"pods": pods})
}

func (s *Server) handleCreatePod(w http.ResponseWriter, r *http.Request) {
	var req api.Pod
	if err := readJSONBody(r, &req); err != nil {
		respondJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if req.Metadata.Name == "" {
		respondJSON(w, http.StatusBadRequest, map[string]string{"error": "metadata.name is required"})
		return
	}
	if req.Metadata.Namespace == "" {
		req.Metadata.Namespace = "default"
	}
	if len(req.Spec.Containers) == 0 {
		respondJSON(w, http.StatusBadRequest, map[string]string{"error": "spec.containers must not be empty"})
		return
	}

	pod := api.NewPod(req.Metadata.Namespace, req.Metadata.Name, req.Spec.Containers)
	key := api.ResourceKey(api.ResourceTypePod, pod.Metadata.Namespace, pod.Metadata.Name)

	// Known simplification: Get-then-Set is a TOCTOU race under
	// concurrent creates. Real etcd fixes this with transactions;
	// we accept it and call it out (single API server, learning project).
	if _, exists := s.store.Get(key); exists {
		respondJSON(w, http.StatusConflict, map[string]string{"error": "pod already exists"})
		return
	}
	s.store.Set(key, pod)
	respondJSON(w, http.StatusCreated, pod)
}

func (s *Server) handleGetPod(w http.ResponseWriter, r *http.Request) {
	key := api.ResourceKey(api.ResourceTypePod, r.PathValue("namespace"), r.PathValue("name"))
	v, exists := s.store.Get(key)
	if !exists {
		respondJSON(w, http.StatusNotFound, map[string]string{"error": "pod not found"})
		return
	}
	respondJSON(w, http.StatusOK, v)
}

func (s *Server) handleDeletePod(w http.ResponseWriter, r *http.Request) {
	key := api.ResourceKey(api.ResourceTypePod, r.PathValue("namespace"), r.PathValue("name"))
	if _, exists := s.store.Get(key); !exists {
		respondJSON(w, http.StatusNotFound, map[string]string{"error": "pod not found"})
		return
	}
	s.store.Delete(key)
	respondJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// respondJSON writes v as a JSON response with the given status.
func respondJSON(w http.ResponseWriter, statusCode int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	json.NewEncoder(w).Encode(v)
}

// readJSONBody decodes the request body into v.
func readJSONBody(r *http.Request, v any) error {
	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return fmt.Errorf("decode body: %w", err)
	}
	return nil
}
```

**Note**: `NewServer` gains a store parameter — `NewServer(addr string, st store.Store)` — so update `cmd/minectl/main.go` to pass `store.NewMemoryStore()`, and delete the Phase 2 stub versions of `handleListPods`/`handleGetPod` from `handlers.go` when replacing them (duplicate method definitions won't compile).

### Step 4: Add Tests

**pkg/api/types_test.go**:

```go
package api

import "testing"

func TestNewPod(t *testing.T) {
	containers := []ContainerSpec{
		{Name: "app", Image: "nginx:latest"},
	}
	pod := NewPod("default", "nginx", containers)

	if pod.Metadata.Name != "nginx" {
		t.Errorf("expected name 'nginx', got %q", pod.Metadata.Name)
	}
	if pod.Metadata.Namespace != "default" {
		t.Errorf("expected namespace 'default', got %q", pod.Metadata.Namespace)
	}
	if pod.Status.Phase != "Pending" {
		t.Errorf("expected phase 'Pending', got %q", pod.Status.Phase)
	}
	if pod.Metadata.UID == "" {
		t.Error("expected UID to be set")
	}
}

func TestResourceKey(t *testing.T) {
	key := ResourceKey(ResourceTypePod, "default", "nginx")
	expected := "/pods/default/nginx"
	if key != expected {
		t.Errorf("expected %q, got %q", expected, key)
	}
}

func TestClusterResourceKey(t *testing.T) {
	key := ClusterResourceKey(ResourceTypeNode, "node-1")
	expected := "/nodes/node-1"
	if key != expected {
		t.Errorf("expected %q, got %q", expected, key)
	}
}
```

### Step 5: Manual Testing

Test the types work correctly:

```go
package main

import (
	"fmt"
	"encoding/json"
	"github.com/pedrosantosbr/minernetes/pkg/api"
)

func main() {
	// Create a pod
	containers := []api.ContainerSpec{
		{Name: "app", Image: "nginx:latest"},
	}
	pod := api.NewPod("default", "nginx", containers)

	// Marshal to JSON
	data, _ := json.MarshalIndent(pod, "", "  ")
	fmt.Println("Pod JSON:")
	fmt.Println(string(data))

	// Unmarshal back
	var p api.Pod
	json.Unmarshal(data, &p)
	fmt.Printf("Unmarshaled: %s/%s\n", p.Metadata.Namespace, p.Metadata.Name)
}
```

---

## Data Format Example

A Pod in JSON:
```json
{
  "metadata": {
    "name": "nginx",
    "namespace": "default",
    "uid": "12345",
    "createdAt": "2025-08-14T10:00:00Z",
    "labels": {}
  },
  "spec": {
    "containers": [
      {
        "name": "app",
        "image": "nginx:latest"
      }
    ]
  },
  "status": {
    "phase": "Pending",
    "hostIP": "",
    "podIP": "",
    "startTime": "0001-01-01T00:00:00Z",
    "conditions": null
  }
}
```

---

## Checklist

- [ ] `pkg/api/types.go` defines Pod, Node, Service, and metadata types
- [ ] `pkg/api/resource.go` provides helper functions (ResourceKey, NewPod, etc.)
- [ ] `pkg/server/handlers.go` has handler stubs (we'll fill them in next phase)
- [ ] JSON marshaling works: pods can be converted to/from JSON
- [ ] Tests pass: `make test`
- [ ] You can manually create a Pod and print it as JSON

---

## Next

Move to **06-pod-lifecycle.md** to connect the API server, store, and handlers so you can actually create and retrieve pods.

---

## Gotchas

1. **Struct tags**: The `json:"name"` tag controls JSON serialization. Without it, only exported fields are serialized.

2. **Pointers in JSON**: If a field is a pointer (e.g., `*ObjectMetadata`), marshaling will fail if it's nil. Use non-pointer fields or omitempty tags.

3. **Time serialization**: `time.Time` marshals to RFC3339 format by default (ISO 8601). If you need a different format, implement `json.Marshaler`.

4. **Namespace conventions**: Some resources are namespaced (Pod, Service), others cluster-wide (Node, PersistentVolume). Make sure your ResourceKey functions respect this.

5. **Status vs Spec**: Only Spec should be user-editable. Status is managed by the system. In Phase 6+, we'll enforce this by ignoring Status in CRUD updates.
