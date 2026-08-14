# Spec 02: Project Setup & Module Structure

**Objective**: Scaffold the minectl project with proper Go module structure, build automation, and development tooling.

**Deliverable**: A working project structure you can build and test.

---

## Design Decisions

### Module Name
Use `github.com/pedrosantosbr/minernetes` — it matches the real GitHub repository, so import paths work when the code is pushed.

### Directory Layout
```
minernetes/
├── cmd/
│   └── minectl/          # CLI tool
│       └── main.go
├── pkg/
│   ├── api/              # API types (Pod, Node, Service, etc.)
│   ├── server/           # API server
│   ├── store/            # KV store abstraction
│   └── util/             # Shared utilities
├── hack/                 # Scripts and helpers
├── Makefile              # Build automation
├── go.mod               # Module definition
├── .gitignore           # Git ignore rules
└── README.md            # (already exists)
```

**Rationale**:
- `cmd/minectl`: Single binary, single entry point. Easy to add more CLIs later (e.g., `cmd/minelet` for the node agent).
- `pkg/*`: Importable library code. Others could import `github.com/pedrosantosbr/minernetes/pkg/api` to use your types.
- `hack/`: Scripts for development (benchmarking, testing helpers, code generation).
- Makefile: Developers run `make build`, `make test`, `make run` without memorizing commands.

---

## Implementation Steps

### Step 1: Initialize Go Module

```bash
cd /Users/pedro/src/golang/kubernetes
go mod init github.com/pedrosantosbr/minernetes
```

This creates `go.mod`:
```
module github.com/pedrosantosbr/minernetes

go 1.21
```

### Step 2: Create Directory Structure

```bash
mkdir -p cmd/minectl
mkdir -p pkg/api pkg/server pkg/store pkg/util
mkdir -p hack
```

### Step 3: Placeholder Files

Create minimal files so directories aren't empty (Git requires at least one file per directory to track them).

**cmd/minectl/main.go** (empty executable, we'll fill it in Spec 3):
```go
package main

import "fmt"

func main() {
	fmt.Println("minectl v0.0.1")
}
```

**pkg/api/types.go** (types for Pod, Node, Service):
```go
package api

// Placeholder. We'll add Pod, Node, Service definitions in Spec 5.
```

**pkg/server/server.go** (API server stub):
```go
package server

// Placeholder. We'll build the API server in Spec 3.
```

**pkg/store/store.go** (KV store abstraction):
```go
package store

// Placeholder. We'll build the KV store in Spec 4.
```

### Step 4: Create Makefile

**Makefile** (in project root):
```makefile
.PHONY: help build run test clean lint fmt

help:
	@echo "minectl - minimal Kubernetes in Go"
	@echo ""
	@echo "Targets:"
	@echo "  make build       - Build the minectl binary"
	@echo "  make run         - Run the minectl CLI"
	@echo "  make server      - Run the API server (development)"
	@echo "  make test        - Run all tests"
	@echo "  make test-short  - Run tests (short mode)"
	@echo "  make coverage    - Run tests with coverage report"
	@echo "  make lint        - Run golangci-lint (if installed)"
	@echo "  make fmt         - Format code with gofmt and goimports"
	@echo "  make clean       - Remove build artifacts"

BIN := ./bin/minectl
GO := go
GOFLAGS := -v

build:
	$(GO) build $(GOFLAGS) -o $(BIN) ./cmd/minectl

run: build
	$(BIN)

server: build
	$(BIN) server

test:
	$(GO) test -v ./...

test-short:
	$(GO) test -short -v ./...

coverage:
	$(GO) test -cover ./...

lint:
	golangci-lint run ./...

fmt:
	gofmt -s -w .
	goimports -w .

clean:
	rm -f $(BIN)
	$(GO) clean
```

**Explanation**:
- `.PHONY`: Tells Make these aren't real files, always re-run.
- `BIN`: Binary output path.
- Targets are simple wrappers around `go build`, `go test`, etc. Users don't need to memorize Go commands.
- `make server` will run the API server once we build it (Phase 3).

### Step 5: Create .gitignore

**.gitignore**:
```
# Binaries
/bin/
*.exe
*.out

# Go
*.test
*.o
*.a
*.so
.DS_Store

# IDE
.vscode/
.idea/
*.swp
*.swo
*~

# Temporary
.tmp/
/scratch/
```

### Step 6: Verify It Builds

```bash
make clean
make build
ls -la ./bin/minectl
./bin/minectl
```

Expected output:
```
minectl v0.0.1
```

---

## Testing the Setup

Create a simple test to verify the project structure works:

**pkg/api/types_test.go**:
```go
package api

import "testing"

func TestImports(t *testing.T) {
	// Simple sanity check that the package loads
	t.Log("api package loaded successfully")
}
```

**pkg/store/store_test.go**:
```go
package store

import "testing"

func TestImports(t *testing.T) {
	t.Log("store package loaded successfully")
}
```

Run tests:
```bash
make test
```

Expected: Both tests pass.

---

## go.mod Dependencies (none yet)

For now, `go.mod` has no external dependencies—just the stdlib. As we progress, we'll add:
- `github.com/go-yaml/yaml` for YAML parsing (Spec 19)
- Maybe a JSON library if needed (stdlib encoding/json usually suffices)

We'll avoid heavy frameworks—the point is to learn how Kubernetes works, not how to use someone else's framework.

---

## Development Workflow

Once setup is complete:

1. Make changes in `pkg/` packages.
2. Test with `make test`.
3. Build binary with `make build`.
4. Run with `./bin/minectl` or `make run`.
5. Commit often with meaningful messages.

Example commit sequence (Phase 2):
```
git add -A
git commit -m "phase 2: add in-memory KV store with thread safety"
```

---

## Checklist

- [ ] `go mod init` succeeded
- [ ] Directory structure created (`cmd/`, `pkg/`, `hack/`)
- [ ] Placeholder files exist (no empty directories)
- [ ] Makefile created and `make build` succeeds
- [ ] `make test` passes (placeholder tests pass)
- [ ] `.gitignore` created
- [ ] Binary runs and prints "minectl v0.0.1"

---

## Next

Move to **03-api-server-basics.md** to build the HTTP API server that will accept requests and route them to handlers.

---

## Gotchas

1. **go.mod location**: Must be in the project root, not in a subdirectory.
2. **Import paths**: Always use the full module path: `import "github.com/pedrosantosbr/minernetes/pkg/api"`, not relative imports.
3. **Executable permissions**: After `make build`, the binary might not be executable on some systems. Makefile handles this, but be aware.
4. **Makefile tabs**: Makefile **requires tabs**, not spaces, for indentation (a common mistake). If `make` errors with "missing separator," check indentation.
