package kubelet

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/pedrosantosbr/minernetes/pkg/api"
)

// containerConfig is everything startContainer needs besides the
// container spec itself: pod identity plus the node-side resources
// (cgroup, network) the process is wired into.
type containerConfig struct {
	podName   string
	cgroupDir string      // "" -> no cgroup placement
	net       *podNetConf // nil -> no pod network namespace
}

// runningContainer is one live (or exited) container process.
type runningContainer struct {
	name     string
	cmd      *exec.Cmd
	done     chan struct{} // closed when the process exits
	err      error         // cmd.Wait result; only read after done closes
	netReady *os.File      // write end of the pod-init sync pipe (nil if no net)
}

// signalNetworkReady unblocks pod-init: closing the pipe's write end
// delivers EOF to the child, telling it the veth has arrived and it
// may configure eth0 and exec the user command.
func (rc *runningContainer) signalNetworkReady() {
	if rc.netReady != nil {
		rc.netReady.Close()
		rc.netReady = nil
	}
}

// startContainer launches the container's command as an OS process.
//
// A container is still a process — no images, no filesystem isolation
// yet — but on Linux it now runs in its own UTS/PID/mount namespaces
// with hostname = podName (see container_linux.go; non-Linux dev
// machines fall back to a plain process, container_other.go).
func startContainer(cfg containerConfig, spec api.ContainerSpec) (*runningContainer, error) {
	if len(spec.Command) == 0 {
		return nil, fmt.Errorf("container %q has no command: image-only containers need a real container runtime (later phase)", spec.Name)
	}

	// Platform-specific: namespace wrapping + cgroup placement on
	// Linux, plain process elsewhere. Both give the process its own
	// process group (Setpgid), so stop() can signal the whole tree.
	// cgroupFile (if any) must stay open across Start — the kernel
	// reads the fd at clone time — and closed right after. netReady is
	// handed to the runningContainer; the caller closes it once pod
	// networking is attached (or on failure).
	cmd, cgroupFile, netReady, err := buildContainerCmd(cfg, spec.Command)
	if err != nil {
		return nil, err
	}

	err = cmd.Start()
	if cgroupFile != nil {
		cgroupFile.Close()
	}
	if err != nil {
		if netReady != nil {
			netReady.Close()
		}
		return nil, fmt.Errorf("start container %q: %w", spec.Name, err)
	}

	rc := &runningContainer{
		name:     spec.Name,
		cmd:      cmd,
		done:     make(chan struct{}),
		netReady: netReady,
	}
	// Reap the process as soon as it exits (no zombies). Writing rc.err
	// before close(done) gives readers a happens-before edge: anyone who
	// has seen done closed may safely read err.
	go func() {
		rc.err = cmd.Wait()
		close(rc.done)
	}()
	return rc, nil
}

// exited reports whether the process has exited, without blocking.
func (rc *runningContainer) exited() bool {
	select {
	case <-rc.done:
		return true
	default:
		return false
	}
}

// succeeded reports whether the process exited with status 0.
// Only meaningful once exited() is true.
func (rc *runningContainer) succeeded() bool {
	return rc.exited() && rc.err == nil
}

// stop terminates the process with the same contract Kubernetes gives
// pods: SIGTERM, wait up to grace, then SIGKILL. Signals go to the
// process group (negative pid) so children are included.
func (rc *runningContainer) stop(grace time.Duration) {
	if rc.exited() {
		return
	}

	pgid := rc.cmd.Process.Pid // == pgid because of Setpgid
	_ = syscall.Kill(-pgid, syscall.SIGTERM)

	select {
	case <-rc.done:
	case <-time.After(grace):
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		<-rc.done
	}
}
