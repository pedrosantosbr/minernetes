package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/pedrosantosbr/minernetes/pkg/api"
)

func TestUpdatePodStatus(t *testing.T) {
	ts := newTestServer(t)

	// Create a pod first.
	podJSON := `{"metadata":{"name":"nginx"},"spec":{"containers":[{"name":"app","image":"nginx"}]}}`
	resp, err := http.Post(ts.URL+"/pods", "application/json", bytes.NewBufferString(podJSON))
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	resp.Body.Close()

	// Report Running via the status subresource.
	statusJSON := `{"phase":"Running","podIP":"10.0.0.5"}`
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/pods/default/nginx/status", bytes.NewBufferString(statusJSON))
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("status update failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var updated api.Pod
	if err := json.NewDecoder(resp.Body).Decode(&updated); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if updated.Status.Phase != api.PodRunning {
		t.Errorf("expected phase Running, got %q", updated.Status.Phase)
	}
	// Spec must be untouched: status updates can never change spec.
	if len(updated.Spec.Containers) != 1 || updated.Spec.Containers[0].Name != "app" {
		t.Errorf("spec was modified by a status update: %+v", updated.Spec)
	}
}

func TestUpdatePodStatusNotFound(t *testing.T) {
	ts := newTestServer(t)

	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/pods/default/ghost/status", bytes.NewBufferString(`{"phase":"Running"}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("expected 404, got %d", resp.StatusCode)
	}
}

func TestNodeRegistrationUpsert(t *testing.T) {
	ts := newTestServer(t)

	nodeJSON := `{"metadata":{"name":"node-1"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}`

	// First registration: 201 Created.
	resp, err := http.Post(ts.URL+"/nodes", "application/json", bytes.NewBufferString(nodeJSON))
	if err != nil {
		t.Fatalf("register failed: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}
	var first api.Node
	json.NewDecoder(resp.Body).Decode(&first)
	resp.Body.Close()
	if first.Metadata.UID == "" {
		t.Error("expected UID to be assigned")
	}

	// Re-registration: 200 OK, same UID (identity survives restarts).
	resp, err = http.Post(ts.URL+"/nodes", "application/json", bytes.NewBufferString(nodeJSON))
	if err != nil {
		t.Fatalf("re-register failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on upsert, got %d", resp.StatusCode)
	}
	var second api.Node
	json.NewDecoder(resp.Body).Decode(&second)
	resp.Body.Close()
	if second.Metadata.UID != first.Metadata.UID {
		t.Errorf("UID changed on re-registration: %s -> %s", first.Metadata.UID, second.Metadata.UID)
	}

	// List and get.
	resp, _ = http.Get(ts.URL + "/nodes")
	var list struct {
		Nodes []api.Node `json:"nodes"`
	}
	json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if len(list.Nodes) != 1 {
		t.Errorf("expected 1 node, got %d", len(list.Nodes))
	}

	resp, _ = http.Get(ts.URL + "/nodes/node-1")
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 for get node, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp, _ = http.Get(ts.URL + "/nodes/missing")
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("expected 404 for missing node, got %d", resp.StatusCode)
	}
	resp.Body.Close()
}
