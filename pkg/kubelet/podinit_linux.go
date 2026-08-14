//go:build linux

package kubelet

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// podInit runs as PID 1 inside a pod's freshly created UTS/PID/mount
// namespaces (see container_linux.go for how it gets here). It performs
// the setup that can only happen from inside the namespaces, then execs
// the real container command — which replaces this process and stays
// PID 1. Expected args: --hostname <name> -- <command> [args...]
func podInit(args []string) {
	hostname, command, err := parsePodInitArgs(args)
	if err == nil {
		err = setupAndExec(hostname, command)
	}
	// Only reached on failure: exec replaces the process on success.
	fmt.Fprintf(os.Stderr, "pod-init: %v\n", err)
	os.Exit(1)
}

func parsePodInitArgs(args []string) (hostname string, command []string, err error) {
	if len(args) >= 3 && args[0] == "--hostname" && args[2] == "--" {
		return args[1], args[3:], nil
	}
	return "", nil, fmt.Errorf("bad args %q: want --hostname <name> -- <command> [args...]", args)
}

func setupAndExec(hostname string, command []string) error {
	// 1. UTS namespace: the pod gets its own hostname (= pod name),
	// without touching the node's.
	if err := syscall.Sethostname([]byte(hostname)); err != nil {
		return fmt.Errorf("sethostname: %w", err)
	}

	// 2. Make our mount view private before touching anything: on hosts
	// with shared mount propagation, the /proc remount below would
	// otherwise propagate back into the node's mount namespace.
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("make / private: %w", err)
	}

	// 3. Fresh /proc for the new PID namespace. Without this, tools
	// like ps read the inherited /proc and still see the node's whole
	// process tree even though the PID namespace is real.
	if err := syscall.Mount("proc", "/proc", "proc",
		uintptr(syscall.MS_NOSUID|syscall.MS_NODEV|syscall.MS_NOEXEC), ""); err != nil {
		return fmt.Errorf("mount /proc: %w", err)
	}

	// 4. Become the container: exec replaces pod-init with the user's
	// command, inheriting PID 1 and the prepared namespaces.
	path, err := exec.LookPath(command[0])
	if err != nil {
		return fmt.Errorf("resolve %q: %w", command[0], err)
	}
	return syscall.Exec(path, command, os.Environ())
}
