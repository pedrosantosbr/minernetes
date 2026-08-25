//go:build linux

package kubelet

import (
	"fmt"
	"net/netip"
	"os/exec"
	"strconv"
	"strings"
)

// networkManager owns the node's pod network: a Linux bridge (an L2
// switch in the kernel) that every pod's veth plugs into, plus the
// IPAM that hands out addresses. Same-node pod-to-pod traffic crosses
// the bridge and nothing else — no routing, no iptables.
//
// All operations shell out to `ip` (iproute2). Production CNIs speak
// netlink directly, but the commands are the exact operations you'd
// type to build or debug this by hand — transparency over polish.
type networkManager struct {
	bridge string
	ipam   *ipAllocator
}

// podNetConf is everything one pod's sandbox needs to configure eth0
// from inside its netns (passed to pod-init via argv).
type podNetConf struct {
	ifname  string // veth peer name as it arrives in the netns
	ipCIDR  string // e.g. "10.42.1.2/24"
	gateway string // e.g. "10.42.1.1"
	ip      netip.Addr
}

// newNetworkManager creates (idempotently) the bridge with the
// gateway IP and returns a manager for the given pod CIDR.
func newNetworkManager(podCIDR string) (*networkManager, error) {
	ipam, err := newIPAllocator(podCIDR)
	if err != nil {
		return nil, err
	}
	m := &networkManager{bridge: "mn0", ipam: ipam}

	// `ip link add` fails on EEXIST; `replace`/`set up` are idempotent.
	if err := runIP("link", "add", m.bridge, "type", "bridge"); err != nil &&
		!strings.Contains(err.Error(), "File exists") {
		return nil, err
	}
	if err := runIP("addr", "replace", ipam.cidrOf(ipam.gateway), "dev", m.bridge); err != nil {
		return nil, err
	}
	if err := runIP("link", "set", m.bridge, "up"); err != nil {
		return nil, err
	}
	return m, nil
}

// preparePod allocates an IP and names the pod's veth ends.
// Interface names are capped at 15 chars, so they derive from the pod
// UID prefix: host end "mn<uid8>", peer "p<uid8>".
func (m *networkManager) preparePod(uid string) (*podNetConf, error) {
	ip, err := m.ipam.allocate()
	if err != nil {
		return nil, err
	}
	short := uid
	if len(short) > 8 {
		short = short[:8]
	}
	return &podNetConf{
		ifname:  "p" + short,
		ipCIDR:  m.ipam.cidrOf(ip),
		gateway: m.ipam.gateway.String(),
		ip:      ip,
	}, nil
}

// attachPod wires the sandbox process (already cloned into its fresh
// netns) to the bridge: create the veth pair, enslave + raise the host
// end, and push the peer end into the pod's netns by PID. pod-init is
// blocked on the ready-pipe until this completes.
func (m *networkManager) attachPod(pid int, conf *podNetConf) error {
	host := m.hostVeth(conf)
	if err := runIP("link", "add", host, "type", "veth", "peer", "name", conf.ifname); err != nil {
		return err
	}
	if err := runIP("link", "set", host, "master", m.bridge); err != nil {
		return err
	}
	if err := runIP("link", "set", host, "up"); err != nil {
		return err
	}
	// The device disappears from the node's view here: it now exists
	// only inside the pod's namespace, where pod-init renames it eth0.
	if err := runIP("link", "set", conf.ifname, "netns", strconv.Itoa(pid)); err != nil {
		return err
	}
	return nil
}

// releasePod tears down a pod's networking. The veth pair usually dies
// with the pod's netns (destroying one end destroys both), so the
// delete is best-effort; freeing the IP is the part that matters.
func (m *networkManager) releasePod(conf *podNetConf) {
	if conf == nil {
		return
	}
	_ = runIP("link", "del", m.hostVeth(conf))
	m.ipam.free(conf.ip)
}

func (m *networkManager) hostVeth(conf *podNetConf) string {
	return "mn" + strings.TrimPrefix(conf.ifname, "p")
}

// runIP executes an `ip` command, surfacing stderr in the error.
func runIP(args ...string) error {
	out, err := exec.Command("ip", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("ip %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
