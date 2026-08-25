//go:build linux

package kubelet

import (
	"strings"
	"testing"
	"time"

	"github.com/pedrosantosbr/minernetes/pkg/api"
)

// startNetworkedPod mirrors startPod's sandbox flow for a single raw
// container: allocate an IP, clone into a fresh netns, attach the veth,
// unblock pod-init. Cleanup releases everything.
func startNetworkedPod(t *testing.T, m *networkManager, uid, podName string, command ...string) (*runningContainer, *podNetConf) {
	t.Helper()

	conf, err := m.preparePod(uid)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	t.Cleanup(func() { m.releasePod(conf) })

	rc, err := startContainer(containerConfig{podName: podName, net: conf}, api.ContainerSpec{
		Name:    "main",
		Command: command,
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { rc.stop(time.Second); rc.signalNetworkReady() })

	if err := m.attachPod(rc.cmd.Process.Pid, conf); err != nil {
		t.Fatalf("attach: %v", err)
	}
	rc.signalNetworkReady()
	return rc, conf
}

func newTestNetworkManager(t *testing.T) *networkManager {
	t.Helper()
	m, err := newNetworkManager("10.42.1.0/24")
	if err != nil {
		t.Skipf("pod networking unavailable: %v", err)
	}
	return m
}

func TestPodHasOwnInterface(t *testing.T) {
	m := newTestNetworkManager(t)

	out := runInPodNet(t, m, "net-if-pod", `ip -o addr show eth0`)
	if !strings.Contains(out, "10.42.1.") {
		t.Errorf("expected a 10.42.1.x address on eth0, got: %s", out)
	}
}

func TestPodSeesOnlyLoAndEth0(t *testing.T) {
	m := newTestNetworkManager(t)

	// A "fresh" netns is not empty: with tunnel modules loaded, the
	// kernel auto-creates fallback devices (tunl0, sit0, ip6tnl0, ...)
	// in EVERY new namespace — 11 links total on this kernel! They are
	// all DOWN though, so the honest assertion is "exactly 2 links UP"
	// (lo + eth0) and "the node's bridge is not visible".
	out := runInPodNet(t, m, "net-links-pod",
		`up=$(ip -o link show up | wc -l); ip link show mn0 >/dev/null 2>&1 && b=visible || b=hidden; echo "$up $b"`)
	if out != "2 hidden" {
		t.Errorf(`expected "2 hidden" (lo+eth0 up, bridge invisible), got %q`, out)
	}
}

func TestPodToPodPing(t *testing.T) {
	m := newTestNetworkManager(t)

	// Pod A: parks on the network. NOTE: veth names derive from the
	// first 8 chars of the UID — these two must differ there (a real
	// UID is random hex, so prefix collisions are a test-only hazard).
	_, confA := startNetworkedPod(t, m, "ping-a-uid", "pod-a", "sleep", "30")

	// Pod B: pings A by IP — the flat-network rule on one node.
	rcB, _ := startNetworkedPod(t, m, "ping-b-uid", "pod-b",
		"ping", "-c", "1", "-W", "2", confA.ip.String())
	waitExited(t, rcB, 10*time.Second)

	if !rcB.succeeded() {
		t.Errorf("pod-b could not ping pod-a at %s: %v", confA.ip, rcB.err)
	}
}

func TestPodIPFreedOnRelease(t *testing.T) {
	m := newTestNetworkManager(t)

	conf, err := m.preparePod("net-free-pod")
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	ip := conf.ip
	m.releasePod(conf)

	again, err := m.preparePod("net-free-pod-2")
	if err != nil {
		t.Fatalf("prepare after release: %v", err)
	}
	t.Cleanup(func() { m.releasePod(again) })
	if again.ip != ip {
		t.Errorf("expected released IP %s to be reused, got %s", ip, again.ip)
	}
}

// TestPodIPReportedEndToEnd: the IP flows all the way into status.podIP
// through the API server, and pod-to-pod connectivity works when pods
// are managed by the kubelet proper.
func TestPodIPReportedEndToEnd(t *testing.T) {
	c, k := newTestCluster(t)
	if k.network == nil {
		t.Skip("pod networking unavailable on this node")
	}

	mustCreatePod(t, c, "webless", "sleep", "30")
	pod := reconcileUntilPhase(t, c, k, "webless", api.PodRunning)

	if !strings.HasPrefix(pod.Status.PodIP, "10.42.1.") {
		t.Fatalf("expected a 10.42.1.x podIP in status, got %q", pod.Status.PodIP)
	}

	mustCreatePod(t, c, "pinger", "ping", "-c", "1", "-W", "2", pod.Status.PodIP)
	reconcileUntilPhase(t, c, k, "pinger", api.PodSucceeded)
}

// runInPodNet runs a script in a networked pod and returns its output
// (written to a shared file, same trick as the namespace tests).
func runInPodNet(t *testing.T, m *networkManager, uid, script string) string {
	t.Helper()
	out := writeableTempFile(t)

	rc, _ := startNetworkedPod(t, m, uid, uid, "sh", "-c", script+` > "`+out+`" 2>&1`)
	waitExited(t, rc, 10*time.Second)
	if !rc.succeeded() {
		t.Fatalf("pod script failed: %v (output: %s)", rc.err, readFile(t, out))
	}
	return readFile(t, out)
}
