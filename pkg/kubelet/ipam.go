package kubelet

import (
	"fmt"
	"net/netip"
)

// ipAllocator hands out pod IPs from the node's pod CIDR. It is a
// deliberately tiny IPAM: in-memory, first-free scan, no persistence —
// a kubelet restart forgets allocations (noted limitation; real CNIs
// persist their IPAM state to disk).
//
// Reserved and never allocated: the network address, the first host
// (the bridge gateway), and the broadcast address.
type ipAllocator struct {
	prefix  netip.Prefix
	gateway netip.Addr
	used    map[netip.Addr]bool
}

// newIPAllocator parses a CIDR like "10.42.1.0/24".
func newIPAllocator(cidr string) (*ipAllocator, error) {
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil {
		return nil, fmt.Errorf("invalid pod CIDR %q: %w", cidr, err)
	}
	if !prefix.Addr().Is4() {
		return nil, fmt.Errorf("pod CIDR %q: only IPv4 is supported", cidr)
	}
	if prefix.Bits() > 30 {
		return nil, fmt.Errorf("pod CIDR %q too small: need room for gateway and pods", cidr)
	}
	prefix = prefix.Masked()
	return &ipAllocator{
		prefix:  prefix,
		gateway: prefix.Addr().Next(), // first host is the bridge/gateway
		used:    make(map[netip.Addr]bool),
	}, nil
}

// broadcast returns the last address of the prefix (IPv4 broadcast).
func (a *ipAllocator) broadcast() netip.Addr {
	bits := a.prefix.Addr().As4()
	host := 32 - a.prefix.Bits()
	// Set all host bits to 1.
	n := uint32(bits[0])<<24 | uint32(bits[1])<<16 | uint32(bits[2])<<8 | uint32(bits[3])
	n |= (1 << host) - 1
	return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
}

// allocate returns the lowest free pod IP.
func (a *ipAllocator) allocate() (netip.Addr, error) {
	bcast := a.broadcast()
	for ip := a.gateway.Next(); a.prefix.Contains(ip) && ip != bcast; ip = ip.Next() {
		if !a.used[ip] {
			a.used[ip] = true
			return ip, nil
		}
	}
	return netip.Addr{}, fmt.Errorf("pod CIDR %s exhausted", a.prefix)
}

// free returns an IP to the pool.
func (a *ipAllocator) free(ip netip.Addr) {
	delete(a.used, ip)
}

// cidrOf renders an allocated IP with the prefix length, as `ip addr
// add` wants it (e.g. "10.42.1.2/24").
func (a *ipAllocator) cidrOf(ip netip.Addr) string {
	return fmt.Sprintf("%s/%d", ip, a.prefix.Bits())
}
