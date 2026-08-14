package kubelet

import (
	"os"
	"path/filepath"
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
	rc, err := startContainer(api.ContainerSpec{Name: "ok", Command: []string{"sh", "-c", "exit 0"}})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	waitExited(t, rc, 3*time.Second)

	if !rc.succeeded() {
		t.Errorf("expected success, got err=%v", rc.err)
	}
}

func TestStartContainerFailureExitCode(t *testing.T) {
	rc, err := startContainer(api.ContainerSpec{Name: "bad", Command: []string{"sh", "-c", "exit 3"}})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	waitExited(t, rc, 3*time.Second)

	if rc.succeeded() {
		t.Error("expected failure for exit 3")
	}
}

func TestStartContainerNoCommand(t *testing.T) {
	if _, err := startContainer(api.ContainerSpec{Name: "imgonly", Image: "nginx:latest"}); err == nil {
		t.Error("expected error for container without command")
	}
}

func TestStartContainerBadBinary(t *testing.T) {
	if _, err := startContainer(api.ContainerSpec{Name: "nope", Command: []string{"/nonexistent-binary-xyz"}}); err == nil {
		t.Error("expected error for nonexistent binary")
	}
}

func TestStopHonorsSIGTERM(t *testing.T) {
	rc, err := startContainer(api.ContainerSpec{Name: "sleeper", Command: []string{"sleep", "30"}})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}

	start := time.Now()
	rc.stop(5 * time.Second)
	elapsed := time.Since(start)

	// sleep dies on SIGTERM immediately; nowhere near the grace period.
	if elapsed > 2*time.Second {
		t.Errorf("stop took %s; SIGTERM should have been honored quickly", elapsed)
	}
	if !rc.exited() {
		t.Error("process should have exited")
	}
}

func TestStopEscalatesToSIGKILL(t *testing.T) {
	// A shell that ignores SIGTERM and respawns sleeps forever: only
	// SIGKILL (to the process group) brings it down. The script touches
	// a ready-file AFTER installing the trap — stopping any earlier
	// would race the trap installation and let SIGTERM win.
	ready := filepath.Join(t.TempDir(), "ready")
	rc, err := startContainer(api.ContainerSpec{
		Name:    "stubborn",
		Command: []string{"sh", "-c", `trap "" TERM; touch "` + ready + `"; while :; do sleep 1; done`},
	})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}

	waitReady := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(waitReady) {
			t.Fatal("trap was never installed")
		}
		time.Sleep(10 * time.Millisecond)
	}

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
