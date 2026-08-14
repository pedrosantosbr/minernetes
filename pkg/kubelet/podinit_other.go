//go:build !linux

package kubelet

import (
	"fmt"
	"os"
)

// podInit is never invoked on non-Linux platforms (container_other.go
// starts commands directly, without the re-exec), but the dispatch in
// MaybePodInit must still compile.
func podInit(args []string) {
	fmt.Fprintln(os.Stderr, "pod-init: namespaces are only supported on linux")
	os.Exit(1)
}
