package kubelet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedrosantosbr/minernetes/pkg/api"
)

func waitExited(t *testing.T, rc *runningContainer, timeout time.Duration) {
	t.Helper()
	select {
	case <-rc.done:
	case <-time.After(timeout):
		t.Fatal("process did not exit in time")
	}
}

func TestStartContainerSuccess(t *testing.T) {
	rc, err := startContainer(containerConfig{podName: "test-pod"}, api.ContainerSpec{Name: "ok", Command: []string{"sh", "-c", "exit 0"}})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	waitExited(t, rc, 3*time.Second)

	if !rc.succeeded() {
		t.Errorf("expected success, got err=%v", rc.err)
	}
}

func TestStartContainerFailureExitCode(t *testing.T) {
	rc, err := startContainer(containerConfig{podName: "test-pod"}, api.ContainerSpec{Name: "bad", Command: []string{"sh", "-c", "exit 3"}})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	waitExited(t, rc, 3*time.Second)

	if rc.succeeded() {
		t.Error("expected failure for exit 3")
	}
}

func TestStartContainerNoCommand(t *testing.T) {
	if _, err := startContainer(containerConfig{podName: "test-pod"}, api.ContainerSpec{Name: "imgonly", Image: "nginx:latest"}); err == nil {
		t.Error("expected error for container without command")
	}
}

func TestStartContainerBadBinary(t *testing.T) {
	rc, err := startContainer(containerConfig{podName: "test-pod"}, api.ContainerSpec{Name: "nope", Command: []string{"/nonexistent-binary-xyz"}})
	if err != nil {
		return // non-Linux: plain exec fails at Start — fine
	}
	// Linux: the re-exec wrapper starts fine (the minelet binary
	// exists!) and the failure surfaces when pod-init can't resolve the
	// command and exits nonzero — the same way real container runtimes
	// report a missing entrypoint at run time, not at create time.
	waitExited(t, rc, 3*time.Second)
	if rc.succeeded() {
		t.Error("expected failure for nonexistent binary")
	}
}

func TestStopHonorsSIGTERM(t *testing.T) {
	// The command must install a TERM handler: on Linux the container
	// is PID 1 of its PID namespace, and PID 1 never receives signals
	// it has no handler for — a bare `sleep 30` would ignore SIGTERM
	// entirely (the famous "why containers need tini" quirk).
	ready := filepath.Join(t.TempDir(), "ready")
	rc, err := startContainer(containerConfig{podName: "test-pod"}, api.ContainerSpec{
		Name:    "sleeper",
		Command: []string{"sh", "-c", `trap "exit 0" TERM; touch "` + ready + `"; while :; do sleep 1; done`},
	})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	waitForFile(t, ready)

	start := time.Now()
	rc.stop(10 * time.Second)
	elapsed := time.Since(start)

	// The trap exits promptly on SIGTERM; nowhere near the grace period.
	if elapsed > 3*time.Second {
		t.Errorf("stop took %s; SIGTERM should have been honored quickly", elapsed)
	}
	if !rc.exited() {
		t.Error("process should have exited")
	}
}

// writeableTempFile returns a path (not yet created) in a per-test
// temp dir that a pod can write output to — files cross the namespace
// boundary because a new mount ns still shares the filesystem.
func writeableTempFile(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "out")
}

// readFile reads a pod's output file, trimmed.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return strings.TrimSpace(string(data))
}

// waitForFile polls until the process under test signals readiness by
// creating the file — synchronizing with its setup (e.g. an installed
// signal trap) instead of racing it.
func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("file %s never appeared", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStopEscalatesToSIGKILL(t *testing.T) {
	// A shell that ignores SIGTERM and respawns sleeps forever: only
	// SIGKILL (to the process group) brings it down. The script touches
	// a ready-file AFTER installing the trap — stopping any earlier
	// would race the trap installation and let SIGTERM win.
	ready := filepath.Join(t.TempDir(), "ready")
	rc, err := startContainer(containerConfig{podName: "test-pod"}, api.ContainerSpec{
		Name:    "stubborn",
		Command: []string{"sh", "-c", `trap "" TERM; touch "` + ready + `"; while :; do sleep 1; done`},
	})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}

	waitForFile(t, ready)

	grace := 500 * time.Millisecond
	start := time.Now()
	rc.stop(grace)
	elapsed := time.Since(start)

	if elapsed < grace {
		t.Errorf("stop returned in %s, before the %s grace period", elapsed, grace)
	}
	if !rc.exited() {
		t.Error("process should have been SIGKILLed")
	}
	if rc.succeeded() {
		t.Error("a killed process must not report success")
	}
}
