package kubelet

import (
	"net/netip"
	"testing"
)

func TestIPAMAllocationOrder(t *testing.T) {
	a, err := newIPAllocator("10.42.1.0/24")
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if a.gateway != netip.MustParseAddr("10.42.1.1") {
		t.Errorf("gateway = %s, want 10.42.1.1", a.gateway)
	}

	// First pod IPs: .2, .3 — network (.0) and gateway (.1) reserved.
	first, _ := a.allocate()
	second, _ := a.allocate()
	if first != netip.MustParseAddr("10.42.1.2") || second != netip.MustParseAddr("10.42.1.3") {
		t.Errorf("got %s, %s; want 10.42.1.2, 10.42.1.3", first, second)
	}
	if got := a.cidrOf(first); got != "10.42.1.2/24" {
		t.Errorf("cidrOf = %q, want 10.42.1.2/24", got)
	}
}

func TestIPAMFreeAndReuse(t *testing.T) {
	a, _ := newIPAllocator("10.42.1.0/24")
	ip1, _ := a.allocate()
	a.allocate()
	a.free(ip1)

	// Lowest free wins: the freed .2 is handed out again.
	ip3, _ := a.allocate()
	if ip3 != ip1 {
		t.Errorf("expected freed IP %s to be reused, got %s", ip1, ip3)
	}
}

func TestIPAMExhaustion(t *testing.T) {
	// /30: 4 addresses — network, gateway, ONE pod IP, broadcast.
	a, err := newIPAllocator("10.42.1.0/30")
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	ip, err := a.allocate()
	if err != nil {
		t.Fatalf("first allocate: %v", err)
	}
	if ip != netip.MustParseAddr("10.42.1.2") {
		t.Errorf("got %s, want 10.42.1.2", ip)
	}
	if _, err := a.allocate(); err == nil {
		t.Error("expected exhaustion error, got an IP (broadcast leaked?)")
	}
}

func TestIPAMRejectsBadCIDRs(t *testing.T) {
	for _, cidr := range []string{"not-a-cidr", "10.42.1.0/31", "fd00::/64"} {
		if _, err := newIPAllocator(cidr); err == nil {
			t.Errorf("expected error for %q", cidr)
		}
	}
}
