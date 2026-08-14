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
func buildContainerCmd(podName string, command []string) (*exec.Cmd, error) {
	// os.Executable, not os.Args[0]: correct even for test binaries
	// and `go run` temp binaries.
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locate own binary for re-exec: %w", err)
	}

	args := append([]string{podInitCommand, "--hostname", podName, "--"}, command...)
	cmd := exec.Command(self, args...)
	// Interim logging story: pod output shows up in the minelet's
	// terminal. Real per-pod log files are future work.
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid:    true,
		Cloneflags: syscall.CLONE_NEWUTS | syscall.CLONE_NEWPID | syscall.CLONE_NEWNS,
	}
	return cmd, nil
}
