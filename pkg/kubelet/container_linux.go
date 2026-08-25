//go:build linux

package kubelet

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// buildContainerCmd (Linux) wraps the container command in a re-exec of
// our own binary as "pod-init", started inside fresh namespaces:
//
//	CLONE_NEWUTS  — own hostname (set to the pod name)
//	CLONE_NEWPID  — own process tree; the container command is PID 1
//	CLONE_NEWNS   — own mount table, so pod-init can remount /proc
//
// The kernel creates the namespaces at clone time; pod-init then does
// the setup that must happen from inside them (hostname, /proc) and
// execs the real command. This re-exec dance is the same bootstrap
// pattern runc/libcontainer uses.
// If cfg.cgroupDir is non-empty, the process is created directly inside
// that cgroup via clone3(CLONE_INTO_CGROUP) — atomically, so there is
// no started-then-moved window in which a memory bomb could allocate
// before the limit applies. The returned cgroup *os.File must stay open
// until Start and be closed by the caller.
//
// If cfg.net is non-nil, the process additionally gets a fresh network
// namespace (CLONE_NEWNET) and pod-init receives the interface config
// via argv plus a sync pipe on fd 3: it blocks until the minelet has
// pushed the veth into the namespace and closed the write end (returned
// here as netReady).
func buildContainerCmd(cfg containerConfig, command []string) (*exec.Cmd, *os.File, *os.File, error) {
	// os.Executable, not os.Args[0]: correct even for test binaries
	// and `go run` temp binaries.
	self, err := os.Executable()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("locate own binary for re-exec: %w", err)
	}

	args := []string{podInitCommand, "--hostname", cfg.podName}
	if cfg.net != nil {
		args = append(args, "--ifname", cfg.net.ifname, "--ip", cfg.net.ipCIDR, "--gw", cfg.net.gateway)
	}
	args = append(args, "--")
	args = append(args, command...)

	cmd := exec.Command(self, args...)
	// Interim logging story: pod output shows up in the minelet's
	// terminal. Real per-pod log files are future work.
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid:    true,
		Cloneflags: syscall.CLONE_NEWUTS | syscall.CLONE_NEWPID | syscall.CLONE_NEWNS,
	}

	var cgroupFile *os.File
	if cfg.cgroupDir != "" {
		cgroupFile, err = os.Open(cfg.cgroupDir)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("open pod cgroup: %w", err)
		}
		cmd.SysProcAttr.UseCgroupFD = true
		cmd.SysProcAttr.CgroupFD = int(cgroupFile.Fd())
	}

	var netReady *os.File
	if cfg.net != nil {
		cmd.SysProcAttr.Cloneflags |= syscall.CLONE_NEWNET
		r, w, err := os.Pipe()
		if err != nil {
			if cgroupFile != nil {
				cgroupFile.Close()
			}
			return nil, nil, nil, fmt.Errorf("net-ready pipe: %w", err)
		}
		cmd.ExtraFiles = []*os.File{r} // child fd 3
		netReady = w
	}
	return cmd, cgroupFile, netReady, nil
}
