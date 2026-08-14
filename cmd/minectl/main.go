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
	"github.com/pedrosantosbr/minernetes/pkg/store"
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

func runServer(port int) {
	srv := server.NewServer(fmt.Sprintf(":%d", port), store.NewMemoryStore())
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
