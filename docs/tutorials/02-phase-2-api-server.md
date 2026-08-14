# Phase 2: Building the HTTP API Server Tutorial

**What We're Building**: A stateless HTTP API server that listens for requests, routes them by method + path, and returns responses — plus a real subcommand CLI (`minectl server`, `minectl version`).

**Time**: ~45 minutes

**What You'll Learn**:
- Building an HTTP server with Go's stdlib (`net/http`)
- Go 1.22+ `ServeMux` routing: method patterns and path wildcards
- Graceful shutdown (signal handling + context timeout)
- Subcommand CLIs with `os.Args` and `flag.FlagSet`
- Testing HTTP servers the idiomatic way with `net/http/httptest`

---

## Overview: What is an API Server?

```
                     ┌─────────────────────────────┐
                     │    HTTP API Server          │
                     │    (Listening on :8080)     │
                     └────────────┬────────────────┘
                                  │
                    ┌─────────────┼──────────────────┐
                    ▼             ▼                  ▼
              GET /healthz   GET /pods   GET /pods/{namespace}/{name}
              (liveness)     (list)      (get one — 404 for now)
```

The API server is minernetes' front door. In real Kubernetes, *everything* — kubectl, the scheduler, the kubelet, controllers — talks to the cluster through the API server, and only the API server touches etcd. We're building the same shape: in Phase 3 a KV store goes behind these handlers; in later phases the kubelet and controllers become HTTP clients of this server.

---

## Step 1: The Server Struct and Lifecycle

**File**: `pkg/server/server.go`

The `Server` type owns the listen address and the underlying `http.Server`. Its job is *lifecycle only* — routes and handlers live in a separate file so each file has one responsibility.

```go
package server

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"
)

// Server is the minernetes API server: a stateless HTTP front door.
// Every component (CLI, kubelet, scheduler, controllers) talks to the
// cluster exclusively through it.
type Server struct {
	addr   string
	server *http.Server
}

// NewServer creates an API server listening on addr (e.g. ":8080").
func NewServer(addr string) *Server {
	s := &Server{addr: addr}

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
```

**Why no `WriteTimeout`?** A `WriteTimeout` kills any response that takes longer than the limit. That's fine for CRUD, but Phase 7's controllers will use *watch* endpoints — long-lived streaming responses that stay open for minutes. Setting a timeout now would be a landmine later, so we document the decision instead.

### Routing (Go 1.22+ ServeMux)

```go
// registerRoutes sets up all HTTP endpoints. Go 1.22+ ServeMux patterns:
// the method is part of the pattern, {name} segments are read with
// r.PathValue("name"), and wrong-method requests get 405 automatically.
func (s *Server) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /pods", s.handleListPods)
	mux.HandleFunc("GET /pods/{namespace}/{name}", s.handleGetPod)
}
```

Since Go 1.22, the stdlib router understands `"GET /pods/{namespace}/{name}"`:
- **Method matching**: `POST /healthz` automatically gets `405 Method Not Allowed` — no boilerplate `if r.Method != ...` checks in every handler.
- **Path wildcards**: `{namespace}` and `{name}` are captured and read with `r.PathValue("namespace")`.

Before 1.22, this required a third-party router (gorilla/mux, chi) or manual path parsing. We need neither.

### Start, Shutdown, and a hook for tests

```go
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
```

- `Start()` runs `ListenAndServe()` in a **goroutine** so the caller can keep going (main needs to wait for Ctrl+C).
- `http.ErrServerClosed` is the *normal* error returned after `Shutdown()` — we ignore it; anything else is a real failure.
- `Handler()` exists purely for testability — see Step 4.

---

## Step 2: The Handlers

**File**: `pkg/server/handlers.go`

Handlers follow Go's signature: `func(w http.ResponseWriter, r *http.Request)`. `r` is the incoming request; `w` is where you write status, headers, and body.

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

**Order matters**: headers must be set *before* `WriteHeader()`, and `WriteHeader()` before the body. Once the status line is sent, headers are frozen.

These are honest stubs — there's no storage yet, so listing returns empty and getting returns 404. Phase 3 replaces the bodies, not the shape.

---

## Step 3: The CLI with Real Subcommands

**File**: `cmd/minectl/main.go`

We want `minectl server`, `minectl version`, `minectl help` — like kubectl and git.

**Design note — why not a `-cmd` flag?** An earlier draft used `flag.String("cmd", "server", ...)`. That's a trap: flags have *defaults*, so `minectl version` (where `version` is a positional arg the flag package ignores) would silently fall through to the default and **start the server**. Subcommand routing on `os.Args[1]` doesn't have that failure mode, and each subcommand gets its own `flag.FlagSet` for its own flags.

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
```

### Graceful shutdown

```go
func runServer(port int) {
	srv := server.NewServer(fmt.Sprintf(":%d", port))
	if err := srv.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to start server: %v\n", err)
		os.Exit(1)
	}

	// Block until Ctrl+C (SIGINT) or SIGTERM.
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	<-sigChan

	// Graceful shutdown: let in-flight requests finish, up to 10s.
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

The pattern, which you'll see in virtually every production Go service:

1. `signal.Notify` forwards SIGINT/SIGTERM into a channel instead of killing the process.
2. `<-sigChan` blocks main until a signal arrives (the server is serving in its goroutine meanwhile).
3. `Shutdown(ctx)` stops accepting new connections and waits for in-flight requests — but the 10-second context means a hung request can't block exit forever.

This is exactly the contract Kubernetes itself uses when stopping *your* pods: SIGTERM, grace period, then SIGKILL. We'll meet it again from the other side in Phase 4.

---

## Step 4: Tests with httptest

**File**: `pkg/server/server_test.go`

**Never hardcode a port in tests.** Two test runs in parallel (or a dev server you forgot about) collide on the port and tests fail mysteriously. The stdlib's answer is `net/http/httptest`: it binds an ephemeral port, hands you the URL, and closes cleanly.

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
```

- `t.Helper()` makes failure line numbers point at the *calling* test, not this helper.
- `t.Cleanup(ts.Close)` guarantees teardown even if the test fails — no leaked listeners between tests.
- This is why `Server.Handler()` exists: we hand the mux to httptest instead of binding our own port.

The four tests:

```go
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
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("expected Content-Type application/json, got %q", ct)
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

Note `t.Fatalf` vs `t.Errorf`: `Fatalf` stops the test (no point checking the body if the request itself failed); `Errorf` records the failure and keeps checking.

---

## Step 5: Build, Test, and Verify

All outputs below are real, from running these exact commands.

```bash
$ go test -v ./pkg/server
=== RUN   TestHealthz
--- PASS: TestHealthz (0.00s)
=== RUN   TestListPods
--- PASS: TestListPods (0.00s)
=== RUN   TestGetPodNotFound
--- PASS: TestGetPodNotFound (0.00s)
=== RUN   TestMethodNotAllowed
--- PASS: TestMethodNotAllowed (0.00s)
PASS
ok  	github.com/pedrosantosbr/minernetes/pkg/server	0.409s
```

CLI behavior:

```bash
$ ./bin/minectl version
minectl v0.0.1

$ ./bin/minectl bogus
unknown command: bogus
# ...usage follows, exit code 1
```

Live server (one terminal):

```bash
$ ./bin/minectl server -port 8091
Starting API server on :8091
```

Another terminal:

```bash
$ curl localhost:8091/healthz
OK
$ curl localhost:8091/pods
{"pods":[]}
$ curl localhost:8091/pods/default/nginx        # → 404
{"error":"pod default/nginx not found"}
$ curl -X POST localhost:8091/healthz           # → 405 (method pattern)
```

Ctrl+C (or SIGTERM) in the server terminal:

```
Received shutdown signal
Shutting down API server...
Server stopped
```

---

## Step 6: Commit and Mark the Phase 2 Snapshot

```bash
git add -A
git commit -m "phase-2: implement HTTP API server with graceful shutdown"
git branch phase-2
```

---

## Key Concepts Recap

| Concept | Where | Why it matters |
|---------|-------|----------------|
| Goroutine + blocking main | `Start()` / `runServer()` | Server serves in background; main waits for signals |
| Method+wildcard routing | `registerRoutes()` | Stdlib replaces third-party routers since Go 1.22 |
| Graceful shutdown | `runServer()` | In-flight requests finish; same SIGTERM contract k8s gives pods |
| `httptest` | `server_test.go` | Ephemeral ports; no collisions; automatic cleanup |
| Subcommands via `os.Args` | `main.go` | Flag defaults can't silently misroute commands |

## Files Created/Modified This Phase

```
pkg/server/server.go     (rewritten: real Server type + lifecycle)
pkg/server/handlers.go   (new: HTTP handlers)
pkg/server/server_test.go (rewritten: 4 httptest-based tests)
cmd/minectl/main.go      (rewritten: subcommand CLI + graceful shutdown)
```

## Next Phase

**Phase 3: State & Resources** — a thread-safe in-memory KV store with a watch mechanism (our etcd), Pod/Node/Service types (Metadata/Spec/Status), and these handlers wired to real storage: create, list, get, and delete pods over HTTP.
