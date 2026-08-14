package api

import (
	"encoding/json"
	"testing"
)

func TestNewPod(t *testing.T) {
	containers := []ContainerSpec{{Name: "app", Image: "nginx:latest"}}
	pod := NewPod("default", "nginx", containers)

	if pod.Metadata.Name != "nginx" {
		t.Errorf("expected name 'nginx', got %q", pod.Metadata.Name)
	}
	if pod.Metadata.Namespace != "default" {
		t.Errorf("expected namespace 'default', got %q", pod.Metadata.Namespace)
	}
	if pod.Status.Phase != PodPending {
		t.Errorf("expected phase %q, got %q", PodPending, pod.Status.Phase)
	}
	if pod.Metadata.UID == "" {
		t.Error("expected UID to be set")
	}
	if pod.Metadata.CreatedAt.IsZero() {
		t.Error("expected CreatedAt to be set")
	}
}

func TestGenerateUIDUnique(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 1000; i++ {
		uid := GenerateUID()
		if len(uid) != 32 { // 16 bytes hex-encoded
			t.Fatalf("expected 32-char UID, got %d chars: %q", len(uid), uid)
		}
		if seen[uid] {
			t.Fatalf("duplicate UID generated: %q", uid)
		}
		seen[uid] = true
	}
}

func TestResourceKey(t *testing.T) {
	key := ResourceKey(ResourceTypePod, "default", "nginx")
	if key != "/pods/default/nginx" {
		t.Errorf("expected /pods/default/nginx, got %q", key)
	}
}

func TestClusterResourceKey(t *testing.T) {
	key := ClusterResourceKey(ResourceTypeNode, "node-1")
	if key != "/nodes/node-1" {
		t.Errorf("expected /nodes/node-1, got %q", key)
	}
}

func TestPodJSONRoundTrip(t *testing.T) {
	pod := NewPod("default", "nginx", []ContainerSpec{{Name: "app", Image: "nginx:latest"}})

	data, err := json.Marshal(pod)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}

	var decoded Pod
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	if decoded.Metadata.Name != pod.Metadata.Name ||
		decoded.Metadata.UID != pod.Metadata.UID ||
		decoded.Status.Phase != pod.Status.Phase {
		t.Errorf("round trip mismatch: got %+v, want %+v", decoded, *pod)
	}
	if len(decoded.Spec.Containers) != 1 || decoded.Spec.Containers[0].Image != "nginx:latest" {
		t.Errorf("containers did not survive round trip: %+v", decoded.Spec.Containers)
	}
}
