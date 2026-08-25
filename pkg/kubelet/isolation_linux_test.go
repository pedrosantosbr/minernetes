//go:build linux

package kubelet

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pedrosantosbr/minernetes/pkg/api"
)

// runInPod runs a shell script as a pod container, waits for it to
// finish, and returns the contents of the file the script wrote to.
// Files work across the namespace boundary: a new mount namespace
// copies the mount table, but it's the same filesystem underneath.
func runInPod(t *testing.T, podName, script string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out")

	rc, err := startContainer(containerConfig{podName: podName}, api.ContainerSpec{
		Name:    "main",
		Command: []string{"sh", "-c", script + ` > "` + out + `"`},
	})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	waitExited(t, rc, 5*time.Second)
	if !rc.succeeded() {
		t.Fatalf("pod script failed: %v", rc.err)
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	return strings.TrimSpace(string(data))
}

func TestPodHasOwnHostname(t *testing.T) {
	nodeHostname, _ := os.Hostname()

	got := runInPod(t, "my-web-pod", "hostname")
	if got != "my-web-pod" {
		t.Errorf("expected pod hostname %q, got %q", "my-web-pod", got)
	}

	// UTS isolation cuts both ways: the node's hostname is untouched.
	after, _ := os.Hostname()
	if after != nodeHostname {
		t.Errorf("node hostname changed: %q -> %q", nodeHostname, after)
	}
}

func TestPodIsPidOne(t *testing.T) {
	// $$ is the shell's own PID — inside a fresh PID namespace the
	// exec'd container command is PID 1.
	if got := runInPod(t, "pid-pod", "echo $$"); got != "1" {
		t.Errorf("expected container to be PID 1, got %s", got)
	}
}

func TestPodProcIsRemounted(t *testing.T) {
	// /proc/1/comm inside the pod names the pod's own init (the shell),
	// not the node's PID 1 — proving both the PID namespace AND that
	// pod-init remounted /proc (with the inherited /proc it would still
	// show the node's init).
	if got := runInPod(t, "proc-pod", "cat /proc/1/comm"); got != "sh" {
		t.Errorf("expected /proc/1/comm to be sh, got %q", got)
	}
}

func TestPodSeesOnlyItsOwnProcesses(t *testing.T) {
	got := runInPod(t, "lonely-pod", `ls /proc | grep -c "^[0-9][0-9]*$"`)
	n, err := strconv.Atoi(got)
	if err != nil {
		t.Fatalf("unexpected output %q", got)
	}
	// The pipeline itself is sh + ls + grep; anything under 10 proves
	// we're not looking at the node's full process tree.
	if n == 0 || n >= 10 {
		t.Errorf("expected a handful of pod-local processes, got %d", n)
	}
}

func TestIsolatedPidOneIgnoresSIGTERM(t *testing.T) {
	// The PID 1 quirk, pinned as a test: a handler-less process that is
	// PID 1 of its namespace does NOT receive SIGTERM from the parent
	// namespace — only SIGKILL gets through. So stop() must ride out
	// the full grace period before the pod dies.
	rc, err := startContainer(containerConfig{podName: "stubborn-by-design"}, api.ContainerSpec{
		Name:    "main",
		Command: []string{"sleep", "30"}, // no TERM handler, is PID 1
	})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}

	grace := 500 * time.Millisecond
	start := time.Now()
	rc.stop(grace)
	elapsed := time.Since(start)

	if elapsed < grace {
		t.Errorf("stop took %s — SIGTERM was delivered to a handler-less PID 1, expected it to be ignored until SIGKILL after %s", elapsed, grace)
	}
	if !rc.exited() {
		t.Error("process should have been SIGKILLed")
	}
}
