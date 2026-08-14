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

// ResourceKey returns the store key for a namespaced resource,
// e.g. ResourceKey(ResourceTypePod, "default", "nginx") -> "/pods/default/nginx".
func ResourceKey(resourceType ResourceType, namespace, name string) string {
	return fmt.Sprintf("/%s/%s/%s", plural(resourceType), namespace, name)
}

// ClusterResourceKey returns the store key for a cluster-wide resource,
// e.g. ClusterResourceKey(ResourceTypeNode, "node-1") -> "/nodes/node-1".
func ClusterResourceKey(resourceType ResourceType, name string) string {
	return fmt.Sprintf("/%s/%s", plural(resourceType), name)
}

func plural(rt ResourceType) string {
	return strings.ToLower(string(rt)) + "s"
}

// NewPod creates a Pod with system fields (UID, timestamps, phase) filled in.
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
			Phase: PodPending,
		},
	}
}

// NewNode creates a Node with system fields filled in.
func NewNode(name string) *Node {
	return &Node{
		Metadata: ObjectMetadata{
			Name:      name,
			UID:       GenerateUID(),
			CreatedAt: time.Now(),
			Labels:    make(map[string]string),
		},
		Status: NodeStatus{
			Capacity:    make(ResourceList),
			Allocatable: make(ResourceList),
			Conditions: []Condition{
				{Type: "Ready", Status: "Unknown"},
			},
		},
	}
}

// NewService creates a ClusterIP Service with system fields filled in.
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
		},
	}
}
