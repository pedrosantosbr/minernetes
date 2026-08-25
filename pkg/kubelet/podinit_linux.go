//go:build linux

package kubelet

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// podInitConfig is pod-init's argv, parsed.
type podInitConfig struct {
	hostname string
	ifname   string // veth peer name that will arrive in our netns ("" = no pod network)
	ipCIDR   string // e.g. "10.42.1.2/24"
	gateway  string // e.g. "10.42.1.1"
	command  []string
}

// podInit runs as PID 1 inside a pod's freshly created namespaces (see
// container_linux.go for how it gets here). It performs the setup that
// can only happen from inside the namespaces — hostname, /proc, and
// (with pod networking) eth0 — then execs the real container command,
// which replaces this process and stays PID 1.
func podInit(args []string) {
	cfg, err := parsePodInitArgs(args)
	if err == nil {
		err = setupAndExec(cfg)
	}
	// Only reached on failure: exec replaces the process on success.
	fmt.Fprintf(os.Stderr, "pod-init: %v\n", err)
	os.Exit(1)
}

func parsePodInitArgs(args []string) (podInitConfig, error) {
	var cfg podInitConfig
	i := 0
	for i < len(args) {
		if args[i] == "--" {
			cfg.command = args[i+1:]
			break
		}
		if i+1 >= len(args) {
			return cfg, fmt.Errorf("flag %q is missing a value", args[i])
		}
		switch args[i] {
		case "--hostname":
			cfg.hostname = args[i+1]
		case "--ifname":
			cfg.ifname = args[i+1]
		case "--ip":
			cfg.ipCIDR = args[i+1]
		case "--gw":
			cfg.gateway = args[i+1]
		default:
			return cfg, fmt.Errorf("unknown flag %q", args[i])
		}
		i += 2
	}
	if cfg.hostname == "" || len(cfg.command) == 0 {
		return cfg, fmt.Errorf("bad args %q: want --hostname <name> [net flags] -- <command> [args...]", args)
	}
	return cfg, nil
}

func setupAndExec(cfg podInitConfig) error {
	// 1. UTS namespace: the pod gets its own hostname (= pod name),
	// without touching the node's.
	if err := syscall.Sethostname([]byte(cfg.hostname)); err != nil {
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

	// 4. Pod networking (when configured): wait for the minelet to push
	// our veth end into this namespace, then bring up the interfaces.
	if cfg.ifname != "" {
		if err := setupNetwork(cfg); err != nil {
			return err
		}
	}

	// 5. Become the container: exec replaces pod-init with the user's
	// command, inheriting PID 1 and the prepared namespaces.
	path, err := exec.LookPath(cfg.command[0])
	if err != nil {
		return fmt.Errorf("resolve %q: %w", cfg.command[0], err)
	}
	return syscall.Exec(path, cfg.command, os.Environ())
}

// setupNetwork configures the pod's side of its networking, from
// inside the netns (which is why no nsenter is needed).
func setupNetwork(cfg podInitConfig) error {
	// Block until the veth has actually arrived: the minelet closes the
	// write end of the pipe on fd 3 (ExtraFiles[0]) once `ip link set
	// <peer> netns <pid>` has run, and the read below returns on EOF.
	// If the minelet dies first, the kernel closes the pipe — EOF too,
	// so we can never hang forever.
	ready := os.NewFile(3, "net-ready")
	if ready == nil {
		return fmt.Errorf("net-ready pipe (fd 3) missing")
	}
	_, _ = io.Copy(io.Discard, ready)
	ready.Close()

	// lo starts DOWN in a fresh netns; localhost breaks without this.
	steps := [][]string{
		{"link", "set", "lo", "up"},
		{"link", "set", cfg.ifname, "name", "eth0"},
		{"addr", "add", cfg.ipCIDR, "dev", "eth0"},
		{"link", "set", "eth0", "up"},
		{"route", "add", "default", "via", cfg.gateway},
	}
	for _, s := range steps {
		if out, err := exec.Command("ip", s...).CombinedOutput(); err != nil {
			return fmt.Errorf("ip %s: %v: %s", strings.Join(s, " "), err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}
