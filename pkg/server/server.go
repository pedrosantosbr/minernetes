package server

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/pedrosantosbr/minernetes/pkg/store"
)

// Server is the minernetes API server: a stateless HTTP front door.
// Every component (CLI, kubelet, scheduler, controllers) talks to the
// cluster exclusively through it. All state lives in the store — the
// server itself can be restarted without losing anything.
type Server struct {
	addr   string
	server *http.Server
	store  store.Store
}

// NewServer creates an API server listening on addr (e.g. ":8080"),
// backed by the given store.
func NewServer(addr string, st store.Store) *Server {
	s := &Server{addr: addr, store: st}

	mux := http.NewServeMux()
	s.registerRoutes(mux)

	// No WriteTimeout: later phases add watch endpoints that stream
	// responses for longer than any fixed timeout.
	s.server = &http.Server{
		Addr:        addr,
		Handler:     mux,
		ReadTimeout: 15 * time.Second,
	}

	return s
}

// registerRoutes sets up all HTTP endpoints. Go 1.22+ ServeMux patterns:
// the method is part of the pattern, {name} segments are read with
// r.PathValue("name"), and wrong-method requests get 405 automatically.
func (s *Server) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /pods", s.handleListPods)
	mux.HandleFunc("POST /pods", s.handleCreatePod)
	mux.HandleFunc("GET /pods/{namespace}/{name}", s.handleGetPod)
	mux.HandleFunc("DELETE /pods/{namespace}/{name}", s.handleDeletePod)
	mux.HandleFunc("PUT /pods/{namespace}/{name}/status", s.handleUpdatePodStatus)
	mux.HandleFunc("POST /nodes", s.handleRegisterNode)
	mux.HandleFunc("GET /nodes", s.handleListNodes)
	mux.HandleFunc("GET /nodes/{name}", s.handleGetNode)
}

// Handler exposes the HTTP handler so tests can drive the server
// through net/http/httptest without binding a real port.
func (s *Server) Handler() http.Handler {
	return s.server.Handler
}

// Start begins serving in a background goroutine and returns immediately.
func (s *Server) Start() error {
	fmt.Printf("Starting API server on %s\n", s.addr)
	go func() {
		if err := s.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("server error: %v", err)
		}
	}()
	return nil
}

// Shutdown stops the server gracefully, waiting for in-flight requests
// until ctx expires.
func (s *Server) Shutdown(ctx context.Context) error {
	fmt.Println("Shutting down API server...")
	return s.server.Shutdown(ctx)
}
