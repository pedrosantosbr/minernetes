//go:build !linux

package kubelet

import (
	"os"
	"os/exec"
	"syscall"
)

// buildContainerCmd (non-Linux) starts the command as a plain process —
// namespaces are a Linux kernel feature, so on macOS dev machines pods
// get process-group management only. Run `make test-linux` /
// `make node-minelet` to exercise real isolation in the Docker node.
func buildContainerCmd(podName string, command []string) (*exec.Cmd, error) {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd, nil
}
