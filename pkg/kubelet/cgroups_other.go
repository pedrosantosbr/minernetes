//go:build !linux

package kubelet

import "errors"

// cgroups are a Linux kernel feature; on other platforms the kubelet
// runs without limit enforcement (New logs a warning).
type cgroupManager struct{}

func newCgroupManager() (*cgroupManager, error) {
	return nil, errors.New("cgroups require linux")
}

func (m *cgroupManager) createPodCgroup(uid string, limits podLimits) (string, error) {
	return "", nil
}

func (m *cgroupManager) removePodCgroup(uid string) error {
	return nil
}

func oomKilled(cgroupDir string) bool {
	return false
}
