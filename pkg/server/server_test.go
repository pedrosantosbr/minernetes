package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pedrosantosbr/minernetes/pkg/api"
	"github.com/pedrosantosbr/minernetes/pkg/store"
)

// newTestServer spins up the API server (with a fresh store) on an
// ephemeral port and tears it down when the test finishes.
func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := NewServer(":0", store.NewMemoryStore()) // addr unused; httptest owns the listener
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestHealthz(t *testing.T) {
	ts := newTestServer(t)

	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("health check failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "OK" {
		t.Errorf("expected 'OK', got %q", string(body))
	}
}

func TestListPodsEmpty(t *testing.T) {
	ts := newTestServer(t)

	resp, err := http.Get(ts.URL + "/pods")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
	}

	var out struct {
		Pods []api.Pod `json:"pods"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if len(out.Pods) != 0 {
		t.Errorf("expected 0 pods, got %d", len(out.Pods))
	}
}

func TestGetPodNotFound(t *testing.T) {
	ts := newTestServer(t)

	resp, err := http.Get(ts.URL + "/pods/default/nginx")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("expected status 404, got %d", resp.StatusCode)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	ts := newTestServer(t)

	// "GET /healthz" pattern → POST gets 405 from ServeMux automatically.
	resp, err := http.Post(ts.URL+"/healthz", "text/plain", nil)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("expected status 405, got %d", resp.StatusCode)
	}
}

func TestCreatePodValidation(t *testing.T) {
	ts := newTestServer(t)

	cases := []struct {
		name string
		body string
		want int
	}{
		{"invalid json", `{not json`, http.StatusBadRequest},
		{"missing name", `{"metadata":{},"spec":{"containers":[{"name":"c","image":"i"}]}}`, http.StatusBadRequest},
		{"missing containers", `{"metadata":{"name":"nginx"},"spec":{}}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := http.Post(ts.URL+"/pods", "application/json", bytes.NewBufferString(tc.body))
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Errorf("expected status %d, got %d", tc.want, resp.StatusCode)
			}
		})
	}
}

// TestPodLifecycle exercises the full CRUD flow:
// create → get → list → duplicate-create conflict → delete → gone.
func TestPodLifecycle(t *testing.T) {
	ts := newTestServer(t)

	podJSON := `{"metadata":{"name":"nginx","namespace":"default"},"spec":{"containers":[{"name":"app","image":"nginx:latest"}]}}`

	// Create
	resp, err := http.Post(ts.URL+"/pods", "application/json", bytes.NewBufferString(podJSON))
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected status 201, got %d", resp.StatusCode)
	}
	var created api.Pod
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatalf("decode created pod: %v", err)
	}
	resp.Body.Close()
	if created.Metadata.UID == "" {
		t.Error("expected server to assign a UID")
	}
	if created.Status.Phase != api.PodPending {
		t.Errorf("expected phase %q, got %q", api.PodPending, created.Status.Phase)
	}

	// Get
	resp, err = http.Get(ts.URL + "/pods/default/nginx")
	if err != nil {
		t.Fatalf("get failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// List
	resp, err = http.Get(ts.URL + "/pods")
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	var out struct {
		Pods []api.Pod `json:"pods"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	resp.Body.Close()
	if len(out.Pods) != 1 || out.Pods[0].Metadata.Name != "nginx" {
		t.Errorf("expected 1 pod named nginx, got %+v", out.Pods)
	}

	// Duplicate create → 409
	resp, err = http.Post(ts.URL+"/pods", "application/json", bytes.NewBufferString(podJSON))
	if err != nil {
		t.Fatalf("duplicate create failed: %v", err)
	}
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("expected status 409, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Delete
	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/pods/default/nginx", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Gone
	resp, err = http.Get(ts.URL + "/pods/default/nginx")
	if err != nil {
		t.Fatalf("get after delete failed: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("expected status 404 after delete, got %d", resp.StatusCode)
	}
	resp.Body.Close()
}
