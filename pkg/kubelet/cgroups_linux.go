//go:build linux

package kubelet

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const cgroupFSRoot = "/sys/fs/cgroup"

// cgroupManager owns the kubelet's cgroup v2 subtree
// (/sys/fs/cgroup/minernetes) and creates one cgroup per pod under it.
// Namespaces control what a pod can SEE; cgroups control what it can USE.
type cgroupManager struct {
	dir string // e.g. /sys/fs/cgroup/minernetes
}

// newCgroupManager verifies cgroup v2, delegates the cpu/memory
// controllers to our subtree, and returns a manager. Errors are not
// fatal to the kubelet — it runs without limit enforcement instead.
func newCgroupManager() (*cgroupManager, error) {
	data, err := os.ReadFile(filepath.Join(cgroupFSRoot, "cgroup.controllers"))
	if err != nil {
		return nil, fmt.Errorf("no cgroup v2 unified hierarchy at %s: %w", cgroupFSRoot, err)
	}
	for _, ctrl := range []string{"cpu", "memory"} {
		if !containsWord(string(data), ctrl) {
			return nil, fmt.Errorf("cgroup controller %q not available (have: %s)", ctrl, strings.TrimSpace(string(data)))
		}
	}

	if err := enableRootControllers(); err != nil {
		return nil, err
	}

	dir := filepath.Join(cgroupFSRoot, "minernetes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create kubelet cgroup: %w", err)
	}
	// Delegate cpu/memory to the per-pod children we'll create.
	if err := os.WriteFile(filepath.Join(dir, "cgroup.subtree_control"), []byte("+cpu +memory"), 0); err != nil {
		return nil, fmt.Errorf("enable controllers under %s: %w", dir, err)
	}
	return &cgroupManager{dir: dir}, nil
}

// enableRootControllers makes sure the root cgroup delegates cpu+memory
// to its children. This trips over cgroup v2's "no internal processes"
// rule: a cgroup that has member processes may not delegate domain
// controllers. Inside our Docker node ALL processes start out in the
// root cgroup, so the standard dance is: create /init, move every
// process there, then write +cpu +memory to the root's subtree_control.
func enableRootControllers() error {
	stcPath := filepath.Join(cgroupFSRoot, "cgroup.subtree_control")
	current, err := os.ReadFile(stcPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", stcPath, err)
	}
	if containsWord(string(current), "cpu") && containsWord(string(current), "memory") {
		return nil // already delegated (e.g. systemd hosts)
	}

	// Evacuate the root cgroup's processes into /init.
	initDir := filepath.Join(cgroupFSRoot, "init")
	if err := os.MkdirAll(initDir, 0o755); err != nil {
		return fmt.Errorf("create init cgroup: %w", err)
	}
	procs, err := os.ReadFile(filepath.Join(cgroupFSRoot, "cgroup.procs"))
	if err != nil {
		return fmt.Errorf("read root cgroup.procs: %w", err)
	}
	for _, pid := range strings.Fields(string(procs)) {
		// One pid per write. Failures are tolerable (a process may have
		// exited); the subtree_control write below is the real check.
		_ = os.WriteFile(filepath.Join(initDir, "cgroup.procs"), []byte(pid), 0)
	}

	if err := os.WriteFile(stcPath, []byte("+cpu +memory"), 0); err != nil {
		return fmt.Errorf("enable root controllers (is the node privileged?): %w", err)
	}
	return nil
}

// createPodCgroup makes the pod's cgroup and applies its limits.
// A zero limit means "no limit set" and leaves the kernel default.
func (m *cgroupManager) createPodCgroup(uid string, limits podLimits) (string, error) {
	dir := filepath.Join(m.dir, uid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create pod cgroup: %w", err)
	}
	if limits.memoryBytes > 0 {
		if err := os.WriteFile(filepath.Join(dir, "memory.max"),
			[]byte(fmt.Sprintf("%d", limits.memoryBytes)), 0); err != nil {
			return "", fmt.Errorf("set memory.max: %w", err)
		}
		// Deny swap, exactly like Kubernetes does per pod: with swap
		// available, hitting memory.max makes the kernel swap pages out
		// instead of OOM-killing — the limit turns soft and the pod
		// just gets slow. (Observed for real on Docker Desktop: peak
		// pegged at memory.max, oom_kill 0, memhog completing happily.)
		// ENOENT means no swap controller, i.e. nothing to deny.
		if err := os.WriteFile(filepath.Join(dir, "memory.swap.max"), []byte("0"), 0); err != nil && !os.IsNotExist(err) {
			return "", fmt.Errorf("set memory.swap.max: %w", err)
		}
	}
	if limits.cpuMillis > 0 {
		// cpu.max is "<quota> <period>" in microseconds: with a 100ms
		// period, 1000 millicores == 100000µs quota == one full core.
		quota := limits.cpuMillis * 100
		if err := os.WriteFile(filepath.Join(dir, "cpu.max"),
			[]byte(fmt.Sprintf("%d 100000", quota)), 0); err != nil {
			return "", fmt.Errorf("set cpu.max: %w", err)
		}
	}
	return dir, nil
}

// removePodCgroup deletes a pod's cgroup. Retries briefly: rmdir fails
// with EBUSY until the kernel has reaped every member process.
func (m *cgroupManager) removePodCgroup(uid string) error {
	dir := filepath.Join(m.dir, uid)
	var err error
	for i := 0; i < 20; i++ {
		err = syscall.Rmdir(dir)
		if err == nil || os.IsNotExist(err) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("remove pod cgroup %s: %w", dir, err)
}

// oomKilled reports whether the kernel's OOM killer fired inside the
// pod's cgroup — the memory.events oom_kill counter. Must be read
// BEFORE the cgroup is removed; the evidence goes with it.
func oomKilled(cgroupDir string) bool {
	if cgroupDir == "" {
		return false
	}
	data, err := os.ReadFile(filepath.Join(cgroupDir, "memory.events"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "oom_kill" && fields[1] != "0" {
			return true
		}
	}
	return false
}

// containsWord reports whether s contains w as a whitespace-separated word.
func containsWord(s, w string) bool {
	for _, f := range strings.Fields(s) {
		if f == w {
			return true
		}
	}
	return false
}
