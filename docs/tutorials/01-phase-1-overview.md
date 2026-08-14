# Phase 1: Project Foundations & Setup Tutorial

**What We're Building**: The foundation of the minernetes project (CLI: minectl) — project structure, Go module, build automation, and directory organization.

**Time**: ~30 minutes

**What You'll Learn**:
- How to structure a Go project
- Package organization best practices
- Build automation with Makefiles
- Git workflow with branches

---

## Step 1: Initialize Git Repository

**What**: Set up version control so we can track changes and create branches for each phase.

**Why**: Git branches allow us to organize work by phase. We'll have `main`, `phase-1`, `phase-2`, `phase-3`, etc.

### Command
```bash
cd /Users/pedro/src/golang/kubernetes
git init -b main
git config user.email "pedro357bm@gmail.com"
git config user.name "Pedro Santos"
```

### What Happens
- `.git/` folder created (Git's internal database)
- You're now on the `main` branch
- Ready to commit changes

### Branch strategy
We work on `main` and snapshot each completed phase with a branch: after finishing phase N, `git branch phase-N` marks that commit forever. Checking out `phase-2` later shows you exactly what the code looked like at the end of phase 2 — like chapters in a book.

**Verify**: Run `git status` to confirm the repository is initialized.

---

## Step 2: Initialize Go Module

**What**: Create a `go.mod` file that defines the project as a Go module.

**Why**: Go modules manage dependencies and define the import path for your code. Without this, `go build` won't work.

### Command
```bash
go mod init github.com/pedrosantosbr/minernetes
```

### What Happens
A `go.mod` file is created:
```
module github.com/pedrosantosbr/minernetes

go 1.22
```

This tells Go:
- Your project is called `github.com/pedrosantosbr/minernetes`
- It requires Go version 1.22+ (we need 1.22 for the modern `http.ServeMux` routing used in Phase 2)
- Any other Go projects can import your code as `import "github.com/pedrosantosbr/minernetes/pkg/api"`

**Verify**: Run `cat go.mod` to see the file.

---

## Step 3: Create Directory Structure

**What**: Organize the project into logical folders following Go conventions.

**Why**: Go has standard directory layouts:
- `cmd/` — Executable (entry points for CLIs, servers)
- `pkg/` — Reusable library code
- `hack/` — Scripts, tools, helpers
- `docs/` — Documentation

This makes the project easy to navigate and follow Go idioms.

### Commands
```bash
mkdir -p cmd/minectl                    # CLI binary
mkdir -p pkg/{api,server,store,util}    # Library packages
mkdir -p hack                           # Scripts/helpers
mkdir -p docs/{tutorials,architecture}  # Documentation
```

### Directory Explanation

| Folder | Purpose |
|--------|---------|
| `cmd/minectl/` | Main executable. Users run `minectl` commands from here. |
| `pkg/api/` | API types (Pod, Node, Service definitions). |
| `pkg/server/` | HTTP API server implementation. |
| `pkg/store/` | Key-value store (state storage). |
| `pkg/util/` | Shared utilities and helpers. |
| `hack/` | Development scripts and tools. |
| `docs/tutorials/` | Step-by-step learning guides (like this!). |
| `docs/architecture/` | Architecture diagrams and design docs. |

**Verify**: Run `tree` or `find . -type d` to see the structure.

---

## Step 4: Create Placeholder Files

**What**: Add minimal code to each package so directories aren't empty.

**Why**: Git doesn't track empty directories. We need at least one file per directory.

### File: `cmd/minectl/main.go`
```go
package main

import "fmt"

func main() {
	fmt.Println("minectl v0.0.1")
}
```

**Purpose**: Entry point for the CLI. When you run `minectl`, this executes.

### File: `pkg/api/types.go`
```go
package api

// Placeholder. We'll add Pod, Node, Service definitions in Spec 5.
```

**Purpose**: Will define all API resource types (Pod, Node, Service).

### File: `pkg/server/server.go`
```go
package server

// Placeholder. We'll build the API server in Spec 3.
```

**Purpose**: HTTP API server implementation.

### File: `pkg/store/store.go`
```go
package store

// Placeholder. We'll build the KV store in Spec 4.
```

**Purpose**: Key-value store for storing state.

### File: `pkg/util/util.go`
```go
package util

// Placeholder. Shared utilities will go here.
```

**Purpose**: Common helper functions used across packages.

**Verify**: Run `ls -la pkg/api/` to confirm files exist.

---

## Step 5: Create the Makefile

**What**: A build automation file that runs common commands (build, test, format code).

**Why**: Instead of memorizing `go build -o ./bin/minectl ./cmd/minectl`, you just run `make build`. It's faster and more readable.

### File: `Makefile`
```makefile
.PHONY: help build run test test-race test-short test-store test-server test-api coverage lint fmt server clean

help:
	@echo "minernetes - minimal Kubernetes in Go (CLI: minectl)"
	@echo ""
	@echo "Targets:"
	@echo "  make build       - Build the minectl binary"
	@echo "  make run         - Run the minectl CLI"
	@echo "  make server      - Run the API server (development)"
	@echo "  make test        - Run all tests"
	@echo "  make test-race   - Run all tests with the race detector"
	@echo "  make test-short  - Run tests (short mode)"
	@echo "  make test-store  - Run store package tests"
	@echo "  make test-server - Run server package tests"
	@echo "  make test-api    - Run api package tests"
	@echo "  make coverage    - Run tests with coverage report"
	@echo "  make lint        - Run golangci-lint (if installed)"
	@echo "  make fmt         - Format code with gofmt (and goimports if installed)"
	@echo "  make clean       - Remove build artifacts"

BIN := ./bin/minectl
GO := go

build:
	mkdir -p bin
	$(GO) build -o $(BIN) ./cmd/minectl

run: build
	$(BIN)

server: build
	$(BIN) server

test:
	$(GO) test -v ./...

test-race:
	$(GO) test -race ./...

test-short:
	$(GO) test -short -v ./...

test-store:
	$(GO) test -v ./pkg/store

test-server:
	$(GO) test -v ./pkg/server

test-api:
	$(GO) test -v ./pkg/api

coverage:
	$(GO) test -cover ./...

lint:
	golangci-lint run ./...

fmt:
	gofmt -s -w .
	@command -v goimports >/dev/null && goimports -w . || true

clean:
	rm -rf bin
	$(GO) clean
```

**Key Concepts**:
- `.PHONY`: Tells Make these aren't real files—always run them.
- `$(GO)`: Variable for the `go` command (makes it easy to switch or override).
- Targets like `build`, `test`, `fmt` are recipes.
- `test-race` matters as soon as we write concurrent code (Phase 3): the Go race detector is the only reliable way to prove mutex usage correct.

**Verify**: Run `make help` to see all available targets.

---

## Step 6: Create .gitignore

**What**: Tell Git which files NOT to track (binaries, temp files, IDE configs).

**Why**: You don't want to commit compiled binaries or personal IDE settings to Git.

### File: `.gitignore`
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

**Verify**: Run `git status` and confirm `.vscode/` and `/bin/` don't appear.

---

## Step 7: Verify the Build Works

**What**: Make sure everything we've set up actually compiles and runs.

### Commands
```bash
make build        # Build the binary
./bin/minectl     # Run it
make test         # Run tests
make clean        # Clean up
```

### Expected Output

**After `make build`**:
```
mkdir -p bin
go build -o ./bin/minectl ./cmd/minectl
```

**After `./bin/minectl`**:
```
minectl v0.0.1
```

**After `make test`**:
```
?   	github.com/pedrosantosbr/minernetes/cmd/minectl	[no test files]
ok  	github.com/pedrosantosbr/minernetes/pkg/api	0.001s
ok  	github.com/pedrosantosbr/minernetes/pkg/server	0.001s
ok  	github.com/pedrosantosbr/minernetes/pkg/store	0.001s
?   	github.com/pedrosantosbr/minernetes/pkg/util	[no test files]
```

---

## Step 8: Commit and Mark the Phase 1 Snapshot

**What**: Commit on `main`, then create the `phase-1` branch as a permanent marker of this state.

### Commands
```bash
# Stage all changes (on main)
git add -A

# Commit with a message
git commit -m "phase-1: initialize project structure and build automation

- Initialize Go module (github.com/pedrosantosbr/minernetes)
- Create standard directory layout (cmd/, pkg/, docs/, hack/)
- Create Makefile for build automation (build, test, fmt, clean)
- Add .gitignore for common Go artifacts
- Placeholder files for all packages
- Verify build and tests pass"

# Mark the snapshot — phase-1 now points at this commit forever
git branch phase-1
```

### Verify
```bash
git log --oneline -5
git branch -v
```

You should see:
- Current branch: `* main`
- `phase-1` pointing at the same commit
- Commit message shows phase-1 changes

---

## Key Takeaways

✅ **What You've Done**:
1. Initialized a Go module (`github.com/pedrosantosbr/minernetes`)
2. Created standard Go project structure
3. Set up build automation with Makefile
4. Created Git repository, committed on `main`, and marked the `phase-1` snapshot branch

✅ **What You've Learned**:
- Go projects follow `cmd/`, `pkg/`, `hack/` layout
- `go.mod` defines the module and Go version
- Makefiles simplify common development tasks
- `.gitignore` keeps repositories clean
- Git branches organize work by phase

✅ **What's Next**:
- Phase 2: HTTP API Server (we'll implement the actual server logic)

---

## Troubleshooting

**Problem**: `make: command not found`
- **Solution**: Install Make. On macOS: `brew install make`. On Linux: `apt install make`.

**Problem**: `go: command not found`
- **Solution**: Install Go from https://golang.org/dl/

**Problem**: Makefile errors about tabs
- **Solution**: Makefiles require tabs (not spaces) for indentation. Check your editor.

**Problem**: `git: command not found`
- **Solution**: Install Git from https://git-scm.com/

---

## Files Created This Phase

```
.
├── .git/                      (Git repository)
├── .gitignore
├── Makefile
├── go.mod
├── cmd/minectl/main.go
├── pkg/api/types.go
├── pkg/server/server.go
├── pkg/store/store.go
├── pkg/util/util.go
└── docs/tutorials/            (Documentation)
    └── 01-phase-1-overview.md (This file)
```

**Total Files**: ~10
**Total Lines of Code**: ~50 (mostly Makefile and comments)
**Ready to Continue**: ✅ Yes

---

## Next Phase

Ready for **Phase 2: API Server Basics**? In Phase 2, we'll:
- Build an HTTP server that listens on `:8080`
- Create route handlers for `/pods`, `/nodes`, `/healthz`
- Implement graceful shutdown (Ctrl+C)
- Add proper error handling
