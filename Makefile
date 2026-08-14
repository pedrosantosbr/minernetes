.PHONY: help build run test test-race test-short test-store test-server test-api test-kubelet test-linux coverage lint fmt server minelet node-image node-shell node-minelet clean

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
	@echo "  make node-shell  - Shell in a privileged Linux 'node' container"
	@echo "  make node-minelet- Run the minelet inside the Linux node"
	@echo "  make test-linux  - Run the full test suite on Linux (Docker)"
	@echo "  make lint        - Run golangci-lint (if installed)"
	@echo "  make fmt         - Format code with gofmt (and goimports if installed)"
	@echo "  make clean       - Remove build artifacts"

BIN := ./bin/minectl
MINELET := ./bin/minelet
GO := go

build:
	mkdir -p bin
	$(GO) build -o $(BIN) ./cmd/minectl
	$(GO) build -o $(MINELET) ./cmd/minelet

run: build
	$(BIN)

server: build
	$(BIN) server

minelet: build
	$(MINELET)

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

test-kubelet:
	$(GO) test -v ./pkg/kubelet

# ---- Linux "node" environment (Docker provides the kernel; see hack/node) ----

NODE_IMAGE := minernetes-node
NODE_RUN := docker run --rm --privileged \
	-v $(CURDIR):/src -v minernetes-gocache:/root/.cache \
	--add-host=host.docker.internal:host-gateway \
	$(NODE_IMAGE)

node-image:
	docker build -t $(NODE_IMAGE) hack/node

node-shell: node-image
	docker run --rm -it --privileged \
		-v $(CURDIR):/src -v minernetes-gocache:/root/.cache \
		--add-host=host.docker.internal:host-gateway \
		$(NODE_IMAGE) bash

node-minelet: node-image
	docker run --rm -it --privileged \
		-v $(CURDIR):/src -v minernetes-gocache:/root/.cache \
		--add-host=host.docker.internal:host-gateway \
		$(NODE_IMAGE) go run ./cmd/minelet -name docker-node-1 -server http://host.docker.internal:8080

test-linux: node-image
	$(NODE_RUN) go test ./...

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
