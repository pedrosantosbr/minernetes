package kubelet

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pedrosantosbr/minernetes/pkg/api"
	"github.com/pedrosantosbr/minernetes/pkg/client"
	"github.com/pedrosantosbr/minernetes/pkg/server"
	"github.com/pedrosantosbr/minernetes/pkg/store"
)

// newTestCluster wires a real store + real API server (httptest) +
// real client + kubelet. Only the network listener is test-specific;
// everything else is the production code path.
func newTestCluster(t *testing.T) (*client.Client, *Kubelet) {
	t.Helper()
	srv := server.NewServer(":0", store.NewMemoryStore())
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	c := client.New(ts.URL)
	k := New("test-node", c, time.Second, 2*time.Second, "10.42.1.0/24")
	t.Cleanup(k.stopAll) // never leak processes out of a test
	return c, k
}

func mustCreatePod(t *testing.T, c *client.Client, name string, command ...string) *api.Pod {
	t.Helper()
	pod, err := c.CreatePod(&api.Pod{
		Metadata: api.ObjectMetadata{Name: name, Namespace: "default"},
		Spec: api.PodSpec{
			Containers: []api.ContainerSpec{{Name: "main", Image: "test", Command: command}},
		},
	})
	if err != nil {
		t.Fatalf("create pod: %v", err)
	}
	return pod
}

// reconcileUntilPhase drives reconcile until the pod reaches the phase
// or the deadline expires.
func reconcileUntilPhase(t *testing.T, c *client.Client, k *Kubelet, name, phase string) *api.Pod {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := k.reconcile(); err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		pod, err := c.GetPod("default", name)
		if err != nil {
			t.Fatalf("get pod: %v", err)
		}
		if pod.Status.Phase == phase {
			return pod
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("pod %s never reached phase %s", name, phase)
	return nil
}

func TestRegisterNode(t *testing.T) {
	c, k := newTestCluster(t)

	if err := k.registerNode(); err != nil {
		t.Fatalf("register: %v", err)
	}

	node, err := c.GetNode("test-node")
	if err != nil {
		t.Fatalf("get node: %v", err)
	}
	if node.Metadata.UID == "" {
		t.Error("expected node UID to be set")
	}

	// Re-registration (kubelet restart) must keep the node's identity.
	uid := node.Metadata.UID
	if err := k.registerNode(); err != nil {
		t.Fatalf("re-register: %v", err)
	}
	node, _ = c.GetNode("test-node")
	if node.Metadata.UID != uid {
		t.Errorf("UID changed across re-registration: %s -> %s", uid, node.Metadata.UID)
	}
}

func TestPodBecomesRunning(t *testing.T) {
	c, k := newTestCluster(t)
	mustCreatePod(t, c, "sleeper", "sleep", "30")

	pod := reconcileUntilPhase(t, c, k, "sleeper", api.PodRunning)
	if pod.Status.StartTime == nil {
		t.Error("expected StartTime to be set")
	}
}

func TestPodSucceeds(t *testing.T) {
	c, k := newTestCluster(t)
	mustCreatePod(t, c, "oneshot", "sh", "-c", "exit 0")

	reconcileUntilPhase(t, c, k, "oneshot", api.PodSucceeded)

	if len(k.pods) != 0 {
		t.Errorf("expected kubelet to forget finished pod, still tracking %d", len(k.pods))
	}
}

func TestPodFails(t *testing.T) {
	c, k := newTestCluster(t)
	mustCreatePod(t, c, "crasher", "sh", "-c", "exit 3")

	reconcileUntilPhase(t, c, k, "crasher", api.PodFailed)
}

func TestPodStartFailureReported(t *testing.T) {
	c, k := newTestCluster(t)
	mustCreatePod(t, c, "broken", "/nonexistent-binary-xyz")

	pod := reconcileUntilPhase(t, c, k, "broken", api.PodFailed)

	if len(pod.Status.Conditions) == 0 || pod.Status.Conditions[0].Reason == "" {
		t.Error("expected a condition with a failure reason")
	}
}

func TestDeletedPodIsStopped(t *testing.T) {
	c, k := newTestCluster(t)
	created := mustCreatePod(t, c, "doomed", "sleep", "30")
	reconcileUntilPhase(t, c, k, "doomed", api.PodRunning)

	rp := k.pods[created.Metadata.UID]
	if rp == nil {
		t.Fatal("expected pod to be tracked locally")
	}

	if err := c.DeletePod("default", "doomed"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := k.reconcile(); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	if len(k.pods) != 0 {
		t.Error("expected kubelet to forget deleted pod")
	}
	if !rp.containers[0].exited() {
		t.Error("expected the process to be stopped")
	}
}

func TestLostRunningPodMarkedFailed(t *testing.T) {
	c, k := newTestCluster(t)
	mustCreatePod(t, c, "ghost", "sleep", "30")

	// Simulate a pod some previous kubelet ran: Running in the API,
	// but no local process.
	pod, _ := c.GetPod("default", "ghost")
	status := pod.Status
	status.Phase = api.PodRunning
	if err := c.UpdatePodStatus("default", "ghost", status); err != nil {
		t.Fatalf("set running: %v", err)
	}

	if err := k.reconcile(); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	pod, _ = c.GetPod("default", "ghost")
	if pod.Status.Phase != api.PodFailed {
		t.Errorf("expected lost pod to be Failed, got %s", pod.Status.Phase)
	}
}
