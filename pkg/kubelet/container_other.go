//go:build !linux

package kubelet

import (
	"os"
	"os/exec"
	"syscall"
)

// buildContainerCmd (non-Linux) starts the command as a plain process —
// namespaces and cgroups are Linux kernel features, so on macOS dev
// machines pods get process-group management only (cgroupDir is always
// "" here; the cgroup manager doesn't initialize off-Linux). Run
// `make test-linux` / `make node-minelet` to exercise real isolation.
func buildContainerCmd(cfg containerConfig, command []string) (*exec.Cmd, *os.File, *os.File, error) {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd, nil, nil, nil
}
