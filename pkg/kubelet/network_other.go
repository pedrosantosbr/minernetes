//go:build !linux

package kubelet

import (
	"errors"
	"net/netip"
)

// Pod networking needs Linux (netns, veth, bridges). Off-Linux the
// kubelet runs with host networking and no pod IPs.
type networkManager struct{}

type podNetConf struct {
	ifname  string
	ipCIDR  string
	gateway string
	ip      netip.Addr
}

func newNetworkManager(podCIDR string) (*networkManager, error) {
	return nil, errors.New("pod networking requires linux")
}

func (m *networkManager) preparePod(uid string) (*podNetConf, error) { return nil, nil }
func (m *networkManager) attachPod(pid int, conf *podNetConf) error  { return nil }
func (m *networkManager) releasePod(conf *podNetConf)                {}
