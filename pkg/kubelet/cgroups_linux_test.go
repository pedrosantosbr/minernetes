//go:build linux

package kubelet

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedrosantosbr/minernetes/pkg/api"
)

// newTestCgroupManager returns a manager, or skips the test where
// cgroups aren't usable (unprivileged container, cgroup v1 host).
func newTestCgroupManager(t *testing.T) *cgroupManager {
	t.Helper()
	m, err := newCgroupManager()
	if err != nil {
		t.Skipf("cgroups unavailable: %v", err)
	}
	return m
}

// buildMemhog compiles hack/memhog once per test run and returns its path.
func buildMemhog(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "memhog")
	out, err := exec.Command("go", "build", "-o", bin, "../../hack/memhog").CombinedOutput()
	if err != nil {
		t.Fatalf("build memhog: %v\n%s", err, out)
	}
	return bin
}

func TestPodCgroupFiles(t *testing.T) {
	m := newTestCgroupManager(t)

	dir, err := m.createPodCgroup("test-uid-files", podLimits{
		memoryBytes: 64 << 20, // 64Mi
		cpuMillis:   500,      // half a core
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Cleanup(func() { _ = m.removePodCgroup("test-uid-files") })

	mem, _ := os.ReadFile(filepath.Join(dir, "memory.max"))
	if got := strings.TrimSpace(string(mem)); got != "67108864" {
		t.Errorf("memory.max = %q, want 67108864", got)
	}
	cpu, _ := os.ReadFile(filepath.Join(dir, "cpu.max"))
	if got := strings.TrimSpace(string(cpu)); got != "50000 100000" {
		t.Errorf("cpu.max = %q, want \"50000 100000\"", got)
	}

	if err := m.removePodCgroup("test-uid-files"); err != nil {
		t.Errorf("remove: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("cgroup dir still exists after removal")
	}
}

func TestOOMKill(t *testing.T) {
	m := newTestCgroupManager(t)
	memhog := buildMemhog(t)

	dir, err := m.createPodCgroup("test-uid-oom", podLimits{memoryBytes: 32 << 20})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Cleanup(func() { _ = m.removePodCgroup("test-uid-oom") })

	// Ask for 64Mi inside a 32Mi cgroup: the kernel OOM killer must
	// SIGKILL the process mid-allocation.
	rc, err := startContainer(containerConfig{podName: "oom-pod", cgroupDir: dir}, api.ContainerSpec{
		Name:    "main",
		Command: []string{memhog, "64"},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	// Never leak the hog: if the OOM kill doesn't happen, memhog sleeps
	// for a minute and would haunt every later test in this binary.
	t.Cleanup(func() { rc.stop(time.Second) })
	waitExited(t, rc, 10*time.Second)

	if rc.succeeded() {
		t.Fatal("expected the OOM killer to kill memhog, but it succeeded")
	}
	if !oomKilled(dir) {
		t.Error("memory.events oom_kill counter is zero; expected an OOM kill")
	}
}

func TestCPUThrottling(t *testing.T) {
	m := newTestCgroupManager(t)

	dir, err := m.createPodCgroup("test-uid-cpu", podLimits{cpuMillis: 100}) // 10% of a core
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Cleanup(func() { _ = m.removePodCgroup("test-uid-cpu") })

	// Busy-loop for ~1.5s of wall time under a 10% CPU cap. Asserting
	// on cpu.stat's nr_throttled (did the kernel ever pause us?) is
	// robust where wall-clock assertions would be flaky.
	rc, err := startContainer(containerConfig{podName: "cpu-pod", cgroupDir: dir}, api.ContainerSpec{
		Name:    "main",
		Command: []string{"timeout", "1.5", "sh", "-c", "while :; do :; done"},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	waitExited(t, rc, 30*time.Second)

	stat, err := os.ReadFile(filepath.Join(dir, "cpu.stat"))
	if err != nil {
		t.Fatalf("read cpu.stat: %v", err)
	}
	throttled := false
	for _, line := range strings.Split(string(stat), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "nr_throttled" && fields[1] != "0" {
			throttled = true
		}
	}
	if !throttled {
		t.Errorf("expected the busy loop to be throttled; cpu.stat:\n%s", stat)
	}
}

// TestPodOOMKilledEndToEnd drives the full path: limits declared in the
// PodSpec via the API server -> kubelet parses them -> cgroup enforces
// them -> kernel OOM-kills -> status reports OOMKilled.
func TestPodOOMKilledEndToEnd(t *testing.T) {
	c, k := newTestCluster(t)
	if k.cgroups == nil {
		t.Skip("cgroups unavailable on this node")
	}
	memhog := buildMemhog(t)

	_, err := c.CreatePod(&api.Pod{
		Metadata: api.ObjectMetadata{Name: "bloater", Namespace: "default"},
		Spec: api.PodSpec{
			Containers: []api.ContainerSpec{{
				Name:    "main",
				Image:   "memhog",
				Command: []string{memhog, "64"},
				Resources: api.ResourceRequirements{
					Limits: api.ResourceList{"memory": "32Mi"},
				},
			}},
		},
	})
	if err != nil {
		t.Fatalf("create pod: %v", err)
	}

	pod := reconcileUntilPhase(t, c, k, "bloater", api.PodFailed)

	if len(pod.Status.Conditions) == 0 || !strings.Contains(pod.Status.Conditions[0].Reason, "OOMKilled") {
		t.Errorf("expected an OOMKilled reason, got %+v", pod.Status.Conditions)
	}
	// The pod's cgroup must be cleaned up after the terminal phase.
	if _, err := os.Stat(filepath.Join(k.cgroups.dir, pod.Metadata.UID)); !os.IsNotExist(err) {
		t.Errorf("pod cgroup was not removed after failure")
	}
}

// TestBadLimitsRejected: unparseable limits fail the pod with a clear
// reason instead of running it unlimited.
func TestBadLimitsRejected(t *testing.T) {
	c, k := newTestCluster(t)
	if k.cgroups == nil {
		t.Skip("cgroups unavailable on this node")
	}

	_, err := c.CreatePod(&api.Pod{
		Metadata: api.ObjectMetadata{Name: "typo", Namespace: "default"},
		Spec: api.PodSpec{
			Containers: []api.ContainerSpec{{
				Name:    "main",
				Image:   "x",
				Command: []string{"sleep", "1"},
				Resources: api.ResourceRequirements{
					Limits: api.ResourceList{"memory": "12Q"},
				},
			}},
		},
	})
	if err != nil {
		t.Fatalf("create pod: %v", err)
	}

	pod := reconcileUntilPhase(t, c, k, "typo", api.PodFailed)
	if len(pod.Status.Conditions) == 0 || !strings.Contains(pod.Status.Conditions[0].Reason, "invalid memory quantity") {
		t.Errorf("expected an invalid-quantity reason, got %+v", pod.Status.Conditions)
	}
}
