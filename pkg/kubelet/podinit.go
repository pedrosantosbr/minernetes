package kubelet

import "os"

// podInitCommand is the hidden argv[1] marking a process as a pod init
// helper: the minelet re-executes its own binary with this argument to
// run setup code INSIDE a pod's fresh namespaces (see container_linux.go).
const podInitCommand = "pod-init"

// MaybePodInit checks whether this process was re-executed as a pod
// init helper and, if so, takes over and never returns (podInit either
// execs the container command or exits on error).
//
// It must be called before anything else by every binary that can start
// containers: cmd/minelet's main, and the kubelet test binary's
// TestMain — otherwise a re-exec of the test binary would recursively
// run the whole test suite instead of the container command.
func MaybePodInit() {
	if len(os.Args) > 1 && os.Args[1] == podInitCommand {
		podInit(os.Args[2:])
		os.Exit(1) // unreachable: podInit execs or exits
	}
}
