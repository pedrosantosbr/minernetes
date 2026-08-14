package server

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/pedrosantosbr/minernetes/pkg/api"
)

// Routes:
//   GET    /healthz                    liveness probe
//   GET    /pods                       list all pods
//   POST   /pods                       create a pod
//   GET    /pods/{namespace}/{name}    get one pod
//   DELETE /pods/{namespace}/{name}    delete one pod

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "OK")
}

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

	// The server owns system fields (UID, CreatedAt, Status) — clients
	// only supply identity and Spec, mirroring real Kubernetes.
	pod := api.NewPod(req.Metadata.Namespace, req.Metadata.Name, req.Spec.Containers)
	key := api.ResourceKey(api.ResourceTypePod, pod.Metadata.Namespace, pod.Metadata.Name)

	// Known simplification: Get-then-Set is a TOCTOU race under
	// concurrent creates of the same pod. Real etcd fixes this with
	// transactions; acceptable here (single API server, learning project).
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
