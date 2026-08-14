package kubelet

import (
	"os"
	"testing"
)

// TestMain gives the TEST binary the same pod-init dispatch the real
// minelet has: on Linux, startContainer re-executes the current binary
// (os.Executable()) as "pod-init" — during tests that's this test
// binary, and without this hook the re-exec would recursively run the
// whole test suite instead of the container command.
func TestMain(m *testing.M) {
	MaybePodInit()
	os.Exit(m.Run())
}
