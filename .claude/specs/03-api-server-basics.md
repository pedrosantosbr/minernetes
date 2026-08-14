# Spec 03: API Server Basics

**Objective**: Build a stateless HTTP API server that can listen for requests, route them, and return responses. This is the foundation—the "front door" to minectl.

**Deliverable**: A running `minectl server` command that accepts HTTP requests and routes them to handlers.

---

## Design

### Architecture

The API server is a stateless HTTP server. It will:

1. Listen on `localhost:8080` (or configurable port)
2. Accept HTTP requests (`GET`, `POST`, `PUT`, `DELETE`)
3. Route requests to handler functions
4. Return JSON responses

**Later** (Spec 4), we'll add a KV store behind it. For now, handlers are stubs.

```
Client Request (HTTP)
    │
    ▼
API Server (listens on :8080)
    │
    ├─ Request Router (path-based routing)
    │
    ▼
Handler Functions (implement business logic)
    │
    ├─ GET /pods       → list pods
    ├─ POST /pods      → create pod
    ├─ GET /pods/{id}  → get pod
    └─ ...
    │
    ▼
Response (JSON)
```

### Request/Response Design

**Request**: HTTP with JSON body
```json
{
  "name": "nginx",
  "namespace": "default",
  "image": "nginx:latest"
}
```

**Response**: JSON with metadata
```json
{
  "name": "nginx",
  "namespace": "default",
  "status": "pending",
  "createdAt": "2025-08-14T10:00:00Z"
}
```

**Error Response**:
```json
{
  "error": "pod not found",
  "code": 404
}
```

### Routing Pattern

Use Go's `net/http` package (stdlib, no external dependencies).

**Option A**: Manual routing with `http.HandleFunc` (simple, what we'll do)
**Option B**: A router library like `gorilla/mux` (overkill for now)

We'll go with Option A for learning value.

---

## Implementation Steps

### Step 1: Create API Server Package Structure

**pkg/server/server.go** — Main server struct and lifecycle:

```go
package server

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// Server represents the API server.
type Server struct {
	addr     string        // listen address (e.g., ":8080")
	server   *http.Server
	shutdown chan struct{} // signal for graceful shutdown
}

// NewServer creates a new API server.
func NewServer(addr string) *Server {
	s := &Server{
		addr:     addr,
		shutdown: make(chan struct{}),
	}

	// Register routes (handlers)
	mux := http.NewServeMux()
	s.registerRoutes(mux)

	// Create the HTTP server.
	// No WriteTimeout: later phases add watch endpoints that stream
	// responses for longer than any fixed timeout.
	s.server = &http.Server{
		Addr:        addr,
		Handler:     mux,
		ReadTimeout: 15 * time.Second,
	}

	return s
}

// registerRoutes sets up all HTTP endpoints.
// Go 1.22+ ServeMux patterns: the method is part of the pattern, and
// {name} segments are readable via r.PathValue("name"). A request with
// the wrong method automatically gets 405 Method Not Allowed.
func (s *Server) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /pods", s.handleListPods)
	mux.HandleFunc("GET /pods/{namespace}/{name}", s.handleGetPod)
}

// Handler exposes the HTTP handler so tests can drive the server
// through net/http/httptest without binding a real port.
func (s *Server) Handler() http.Handler {
	return s.server.Handler
}

// Start starts the API server in a new goroutine.
func (s *Server) Start() error {
	fmt.Printf("Starting API server on %s\n", s.addr)
	go func() {
		if err := s.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Printf("Server error: %v\n", err)
		}
	}()
	return nil
}

// Shutdown gracefully shuts down the server.
func (s *Server) Shutdown(ctx context.Context) error {
	fmt.Println("Shutting down API server...")
	return s.server.Shutdown(ctx)
}

```

Handlers live in their own file so `server.go` stays lifecycle-only.

**pkg/server/handlers.go**:

```go
package server

import (
	"fmt"
	"net/http"
)

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "OK")
}

func (s *Server) handleListPods(w http.ResponseWriter, r *http.Request) {
	// Phase 3 wires this to the store; for now an empty list.
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, `{"pods":[]}`)
}

func (s *Server) handleGetPod(w http.ResponseWriter, r *http.Request) {
	namespace := r.PathValue("namespace")
	name := r.PathValue("name")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	fmt.Fprintf(w, `{"error":"pod %s/%s not found"}`, namespace, name)
}
```

**Key points**:
- `NewServer()` creates the server and registers routes (separation of concerns).
- `registerRoutes()` is the single place to see all endpoints.
- Handlers follow Go convention: `func(w http.ResponseWriter, r *http.Request)`.
- `Start()` runs the server in a goroutine (non-blocking).
- `Shutdown()` gracefully stops the server (waits for in-flight requests).

### Step 2: Create CLI Entry Point

**cmd/minectl/main.go** — Parse CLI flags and run the server:

```go
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/pedrosantosbr/minernetes/pkg/server"
)

const version = "v0.0.1"

func main() {
	// Subcommand routing via os.Args[1], like kubectl/git.
	// (A `-cmd` flag would be a trap: flag defaults mean `minectl version`
	// would silently fall through to the default and start the server.)
	if len(os.Args) < 2 {
		usage()
		return
	}

	switch os.Args[1] {
	case "server":
		fs := flag.NewFlagSet("server", flag.ExitOnError)
		port := fs.Int("port", 8080, "API server port")
		fs.Parse(os.Args[2:])
		runServer(*port)
	case "version":
		fmt.Println("minectl", version)
	case "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", os.Args[1])
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`minectl - a minimal Kubernetes clone

Usage:
  minectl server [-port 8080]   Run the API server
  minectl version               Print the version
  minectl help                  Show this help`)
}

func runServer(port int) {
	addr := fmt.Sprintf(":%d", port)

	// Create and start the server
	srv := server.NewServer(addr)
	if err := srv.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to start server: %v\n", err)
		os.Exit(1)
	}

	// Wait for interrupt signal (Ctrl+C)
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	<-sigChan

	// Graceful shutdown with timeout
	fmt.Println("\nReceived shutdown signal")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "shutdown error: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("Server stopped")
}
```

**Key points**:
- Subcommand routing: `minectl server`, `minectl version`.
- Graceful shutdown: catch Ctrl+C, give in-flight requests time to finish.
- Context with timeout for shutdown safety.

### Step 3: Add Tests

**pkg/server/server_test.go**:

Use `net/http/httptest`: it binds a random free port, gives you the URL, and `t.Cleanup` shuts it down. Never hardcode a port in tests — parallel test runs and CI machines will fight over it.

```go
package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// newTestServer spins up the API server on an ephemeral port and
// tears it down when the test finishes.
func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := NewServer(":0") // addr unused; httptest owns the listener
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

func TestListPods(t *testing.T) {
	ts := newTestServer(t)

	resp, err := http.Get(ts.URL + "/pods")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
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
```

### Step 4: Update Makefile

Add a target to run the server:

```makefile
server:
	$(GO) run ./cmd/minectl server
```

This allows `make server` to build and run the server directly (useful during development).

### Step 5: Build and Test Manually

```bash
# Build
make build

# Run the server
./bin/minectl server
# Output: "Starting API server on :8080"

# In another terminal, test it
curl http://localhost:8080/healthz     # Expected: "OK"
curl http://localhost:8080/pods        # Expected: {"pods": []}

# Shutdown with Ctrl+C in the server terminal
```

---

## Design Patterns Used

### 1. Receiver Methods for State

```go
func (s *Server) Start() error { /* ... */ }
```

The `*Server` receiver holds state (the `http.Server`, channels, etc.). Methods operate on this state. This is idiomatic Go.

### 2. Graceful Shutdown

```go
signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
<-sigChan
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
srv.Shutdown(ctx)
```

Catches SIGTERM/SIGINT, gives handlers time to finish, then hard-closes. This prevents data loss during shutdown.

### 3. Non-blocking Goroutines

```go
go func() { /* ... */ }()
```

`Start()` launches the server in a goroutine so `main()` can wait for signals. The alternative (`server.ListenAndServe()` blocking) would prevent graceful shutdown.

### 4. Separation of Concerns

- `Server` struct: lifecycle (Start, Shutdown)
- `registerRoutes()`: route definitions
- Individual handlers: business logic
- `main()`: orchestration (CLI parsing, signal handling)

---

## Testing

Run tests:
```bash
make test
```

Expected:
```
ok  	github.com/pedrosantosbr/minernetes/pkg/server	0.123s
ok  	github.com/pedrosantosbr/minernetes/pkg/api	0.001s
ok  	github.com/pedrosantosbr/minernetes/pkg/store	0.001s
```

---

## Checklist

- [ ] `pkg/server/server.go` created with `Server` struct and handlers
- [ ] `cmd/minectl/main.go` updated with subcommand routing and graceful shutdown
- [ ] `make build` succeeds
- [ ] `make server` starts the server without error
- [ ] `curl http://localhost:8080/healthz` returns "OK"
- [ ] `curl http://localhost:8080/pods` returns `{"pods": []}`
- [ ] Tests pass (`make test`)
- [ ] Ctrl+C shuts down gracefully (no crashes)

---

## Next

Move to **04-kv-store.md** to add persistent state storage behind the API server. Handlers will stop returning hardcoded responses and start querying the store.

---

## Gotchas

1. **Port binding**: If `:8080` is already in use, you'll get "bind: address already in use". Use `lsof -i :8080` to find what's using it, or change the port with `-port 8081`.

2. **Goroutine cleanup**: If you start the server but forget to call `Shutdown()`, the goroutine lingers and might interfere with tests. Always defer shutdown or use cleanup functions.

3. **Write after WriteHeader**: Once you call `w.WriteHeader()`, you can't change headers. Always set headers before writing the status code.

4. **JSON content type**: Always set `w.Header().Set("Content-Type", "application/json")` before returning JSON. Clients need this to parse correctly.

5. **Route matching**: `http.ServeMux` does prefix matching, not exact matching. Route order matters. `/pods/` will match `/pods/abc`, but `/pods` won't match `/pods/`. We'll refine this in later specs if needed.
