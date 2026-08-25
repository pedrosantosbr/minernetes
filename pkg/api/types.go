// Package api defines the minernetes resource types. Every resource
// follows the Kubernetes convention: Metadata (identity), Spec (desired
// state, written by the user) and Status (actual state, written by the
// system). Controllers exist to make Status converge to Spec.
package api

import "time"

// ObjectMetadata is common metadata for all resources.
type ObjectMetadata struct {
	Name      string            `json:"name"`
	Namespace string            `json:"namespace,omitempty"` // empty for cluster-wide resources
	UID       string            `json:"uid"`
	CreatedAt time.Time         `json:"createdAt"`
	Labels    map[string]string `json:"labels,omitempty"`
}

// ResourceType represents a resource kind.
type ResourceType string

const (
	ResourceTypePod        ResourceType = "Pod"
	ResourceTypeNode       ResourceType = "Node"
	ResourceTypeService    ResourceType = "Service"
	ResourceTypeReplicaSet ResourceType = "ReplicaSet"
	ResourceTypeDeployment ResourceType = "Deployment"
)

// Pod phases.
const (
	PodPending   = "Pending"
	PodRunning   = "Running"
	PodSucceeded = "Succeeded"
	PodFailed    = "Failed"
)

// ContainerSpec defines a container.
//
// Until we build a real container runtime (Phases 5-6), a container is
// a plain OS process: Command is what actually runs, and Image is
// declarative-only.
type ContainerSpec struct {
	Name      string               `json:"name"`
	Image     string               `json:"image"`
	Command   []string             `json:"command,omitempty"`
	Resources ResourceRequirements `json:"resources,omitempty"`
}

// ResourceRequirements declares what a container may consume.
type ResourceRequirements struct {
	// Limits are enforced by cgroups on the node, e.g.
	// {"memory": "64Mi", "cpu": "500m"}. Requests (used for
	// scheduling decisions) arrive with the Phase 7 scheduler.
	Limits ResourceList `json:"limits,omitempty"`
}

// ResourceList maps resource names to quantities,
// e.g. {"cpu": "100m", "memory": "128Mi"}.
type ResourceList map[string]string

// PodSpec is the desired state of a Pod.
type PodSpec struct {
	Containers []ContainerSpec `json:"containers"`
	NodeName   string          `json:"nodeName,omitempty"` // set by the scheduler (Phase 7)

	// TerminationGracePeriodSeconds is how long the kubelet waits
	// between SIGTERM and SIGKILL when stopping the pod (default 5).
	TerminationGracePeriodSeconds *int64 `json:"terminationGracePeriodSeconds,omitempty"`
}

// PodStatus is the observed state of a Pod.
type PodStatus struct {
	Phase      string      `json:"phase"`
	HostIP     string      `json:"hostIP,omitempty"`
	PodIP      string      `json:"podIP,omitempty"`
	StartTime  *time.Time  `json:"startTime,omitempty"`
	Conditions []Condition `json:"conditions,omitempty"`
}

// Condition describes an aspect of a resource's state.
type Condition struct {
	Type   string `json:"type"`
	Status string `json:"status"` // True, False, Unknown
	Reason string `json:"reason,omitempty"`
}

// Pod is a group of containers scheduled together on one node.
type Pod struct {
	Metadata ObjectMetadata `json:"metadata"`
	Spec     PodSpec        `json:"spec"`
	Status   PodStatus      `json:"status"`
}

// NodeSpec is the desired state of a Node.
type NodeSpec struct {
	Unschedulable bool `json:"unschedulable,omitempty"`

	// PodCIDR is the address range this node assigns pod IPs from,
	// e.g. "10.42.1.0/24". Cross-node routing (Phase 6 part 2) reads it.
	PodCIDR string `json:"podCIDR,omitempty"`
}

// NodeAddress is one address of a node.
type NodeAddress struct {
	Type    string `json:"type"` // Hostname, InternalIP, ExternalIP
	Address string `json:"address"`
}

// NodeStatus is the observed state of a Node.
type NodeStatus struct {
	Addresses   []NodeAddress `json:"addresses,omitempty"`
	Capacity    ResourceList  `json:"capacity,omitempty"`
	Allocatable ResourceList  `json:"allocatable,omitempty"`
	Conditions  []Condition   `json:"conditions,omitempty"`
}

// Node is a worker machine (cluster-wide resource, no namespace).
type Node struct {
	Metadata ObjectMetadata `json:"metadata"`
	Spec     NodeSpec       `json:"spec"`
	Status   NodeStatus     `json:"status"`
}

// ServicePort maps a service port to a container port.
type ServicePort struct {
	Name       string `json:"name,omitempty"`
	Protocol   string `json:"protocol,omitempty"` // TCP, UDP
	Port       int    `json:"port"`
	TargetPort int    `json:"targetPort"`
}

// ServiceSpec is the desired state of a Service.
type ServiceSpec struct {
	Type      string            `json:"type"` // ClusterIP, NodePort, LoadBalancer
	Selector  map[string]string `json:"selector,omitempty"`
	Ports     []ServicePort     `json:"ports,omitempty"`
	ClusterIP string            `json:"clusterIP,omitempty"`
}

// ServiceStatus is the observed state of a Service.
type ServiceStatus struct{}

// Service is a stable virtual IP over a changing set of Pods.
type Service struct {
	Metadata ObjectMetadata `json:"metadata"`
	Spec     ServiceSpec    `json:"spec"`
	Status   ServiceStatus  `json:"status"`
}
