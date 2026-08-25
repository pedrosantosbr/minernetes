// Package kubelet implements the minernetes node agent ("minelet"):
// it watches the API server for pods, runs their containers as OS
// processes, and reports status back. It never touches the store —
// hub-and-spoke means all communication goes through the API server.
package kubelet

import (
	"context"
	"fmt"
	"log"
	"os"
	goruntime "runtime"
	"strconv"
	"sync"
	"time"

	"github.com/pedrosantosbr/minernetes/pkg/api"
	"github.com/pedrosantosbr/minernetes/pkg/client"
)

// Kubelet reconciles pods from the API server against local processes.
//
// Concurrency note: reconcile/stopAll run only on the Run goroutine, so
// the pods map needs no mutex. If status reporting ever becomes async,
// that invariant breaks — add locking then, not speculatively now.
type Kubelet struct {
	nodeName     string
	client       *client.Client
	syncInterval time.Duration
	defaultGrace time.Duration
	cgroups      *cgroupManager // nil -> resource limits not enforced

	pods map[string]*runningPod // key: pod UID
}

// podLimits is a pod's summed container limits, parsed and ready for
// the cgroup files. Zero means "not set".
type podLimits struct {
	memoryBytes int64
	cpuMillis   int64
}

// podLimitsFor sums the containers' resource limits.
func podLimitsFor(pod *api.Pod) (podLimits, error) {
	var l podLimits
	for _, c := range pod.Spec.Containers {
		if s, ok := c.Resources.Limits["memory"]; ok {
			n, err := api.ParseMemory(s)
			if err != nil {
				return podLimits{}, fmt.Errorf("container %q: %w", c.Name, err)
			}
			l.memoryBytes += n
		}
		if s, ok := c.Resources.Limits["cpu"]; ok {
			n, err := api.ParseCPU(s)
			if err != nil {
				return podLimits{}, fmt.Errorf("container %q: %w", c.Name, err)
			}
			l.cpuMillis += n
		}
	}
	return l, nil
}

// runningPod tracks the local processes backing one pod. Keyed by UID
// (not name) so deleting and recreating a same-named pod is correctly
// seen as two different pods.
type runningPod struct {
	uid        string
	namespace  string
	name       string
	grace      time.Duration
	cgroupDir  string // "" when limits aren't enforced
	containers []*runningContainer
}

// New creates a kubelet for the given node name.
func New(nodeName string, c *client.Client, syncInterval, defaultGrace time.Duration) *Kubelet {
	cg, err := newCgroupManager()
	if err != nil {
		log.Printf("resource limits NOT enforced: %v", err)
	}
	return &Kubelet{
		nodeName:     nodeName,
		client:       c,
		syncInterval: syncInterval,
		defaultGrace: defaultGrace,
		cgroups:      cg,
		pods:         make(map[string]*runningPod),
	}
}

// Run registers the node, then reconciles on every tick until ctx is
// canceled, at which point all local pods are stopped gracefully.
func (k *Kubelet) Run(ctx context.Context) error {
	// Registration retries: at boot the API server may not be reachable
	// yet (it might literally still be starting) — a node agent that
	// gives up on the first refused connection isn't a node agent.
	if err := k.registerNodeWithRetry(ctx); err != nil {
		return fmt.Errorf("register node: %w", err)
	}
	log.Printf("minelet %q registered, syncing every %s", k.nodeName, k.syncInterval)

	ticker := time.NewTicker(k.syncInterval)
	defer ticker.Stop()

	for {
		if err := k.reconcile(); err != nil {
			// Transient API errors must not kill the kubelet; the next
			// tick retries — that's the point of level-triggering.
			log.Printf("reconcile: %v", err)
		}
		select {
		case <-ctx.Done():
			log.Printf("shutting down: stopping %d pod(s)", len(k.pods))
			k.stopAll()
			return nil
		case <-ticker.C:
		}
	}
}

// registerNodeWithRetry keeps trying to register until it succeeds,
// ctx is canceled, or a minute passes.
func (k *Kubelet) registerNodeWithRetry(ctx context.Context) error {
	deadline := time.Now().Add(time.Minute)
	for {
		err := k.registerNode()
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		log.Printf("registration failed (retrying): %v", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// registerNode announces this node to the API server (upsert).
func (k *Kubelet) registerNode() error {
	hostname, _ := os.Hostname()
	node := &api.Node{
		Metadata: api.ObjectMetadata{Name: k.nodeName},
		Status: api.NodeStatus{
			Addresses: []api.NodeAddress{{Type: "Hostname", Address: hostname}},
			Capacity:  api.ResourceList{"cpu": strconv.Itoa(goruntime.NumCPU())},
			Conditions: []api.Condition{
				{Type: "Ready", Status: "True"},
			},
		},
	}
	_, err := k.client.RegisterNode(node)
	return err
}

// reconcile is one level-triggered pass: list ALL pods, compare with
// local processes, and fix every difference. Missing a change is fine —
// the next tick sees the same (still-different) state and repairs it.
func (k *Kubelet) reconcile() error {
	pods, err := k.client.ListPods()
	if err != nil {
		return err
	}

	apiByUID := make(map[string]*api.Pod, len(pods))
	for _, p := range pods {
		apiByUID[p.Metadata.UID] = p
	}

	// 1. Stop local pods whose API object is gone (pod deleted).
	for uid, rp := range k.pods {
		if _, ok := apiByUID[uid]; !ok {
			log.Printf("pod %s/%s deleted; stopping (grace %s)", rp.namespace, rp.name, rp.grace)
			rp.stop()
			k.cleanup(rp)
			delete(k.pods, uid)
		}
	}

	for _, pod := range pods {
		rp := k.pods[pod.Metadata.UID]
		switch {
		case rp == nil && pod.Status.Phase == api.PodPending:
			k.startPod(pod)

		case rp == nil && pod.Status.Phase == api.PodRunning:
			// The API says Running but we have no process — this
			// kubelet restarted and lost it. Repair the record.
			log.Printf("pod %s/%s marked Running but has no local process; marking Failed",
				pod.Metadata.Namespace, pod.Metadata.Name)
			k.reportPhase(pod, api.PodFailed, "container process not found on node")

		case rp != nil:
			if phase := rp.phase(); phase != pod.Status.Phase {
				// Report before cleanup: failureReason reads the
				// cgroup's memory.events, which vanishes on removal.
				k.reportPhase(pod, phase, rp.failureReason())
				if phase == api.PodSucceeded || phase == api.PodFailed {
					k.cleanup(rp)
					delete(k.pods, pod.Metadata.UID)
				}
			}
		}
	}
	return nil
}

// startPod launches every container; all-or-nothing. On success the pod
// is Running; if any container fails to start, the already-started ones
// are stopped and the pod is Failed.
func (k *Kubelet) startPod(pod *api.Pod) {
	log.Printf("starting pod %s/%s (%d container(s))",
		pod.Metadata.Namespace, pod.Metadata.Name, len(pod.Spec.Containers))

	rp := &runningPod{
		uid:       pod.Metadata.UID,
		namespace: pod.Metadata.Namespace,
		name:      pod.Metadata.Name,
		grace:     k.graceFor(pod),
	}

	limits, err := podLimitsFor(pod)
	if err != nil {
		k.reportPhase(pod, api.PodFailed, err.Error())
		return
	}
	hasLimits := limits.memoryBytes > 0 || limits.cpuMillis > 0
	switch {
	case k.cgroups != nil:
		dir, err := k.cgroups.createPodCgroup(pod.Metadata.UID, limits)
		if err != nil {
			if hasLimits {
				// The user asked for limits we can't enforce: fail
				// loudly rather than run an unconstrained pod.
				k.reportPhase(pod, api.PodFailed, fmt.Sprintf("create cgroup: %v", err))
				return
			}
			log.Printf("pod %s/%s: no cgroup (%v); running without one", rp.namespace, rp.name, err)
		}
		rp.cgroupDir = dir
	case hasLimits:
		log.Printf("pod %s/%s declares resource limits but this node cannot enforce them", rp.namespace, rp.name)
	}

	for _, cs := range pod.Spec.Containers {
		rc, err := startContainer(pod.Metadata.Name, rp.cgroupDir, cs)
		if err != nil {
			log.Printf("pod %s/%s failed to start: %v", rp.namespace, rp.name, err)
			rp.stop() // roll back containers that did start
			k.cleanup(rp)
			k.reportPhase(pod, api.PodFailed, err.Error())
			return
		}
		rp.containers = append(rp.containers, rc)
	}

	k.pods[pod.Metadata.UID] = rp
	k.reportPhase(pod, api.PodRunning, "")
}

// reportPhase pushes a phase transition to the API server.
func (k *Kubelet) reportPhase(pod *api.Pod, phase, reason string) {
	status := pod.Status
	status.Phase = phase

	switch phase {
	case api.PodRunning:
		now := time.Now()
		status.StartTime = &now
		status.Conditions = []api.Condition{{Type: "Ready", Status: "True"}}
	case api.PodFailed:
		status.Conditions = []api.Condition{{Type: "Ready", Status: "False", Reason: reason}}
	case api.PodSucceeded:
		status.Conditions = []api.Condition{{Type: "Ready", Status: "False", Reason: "Completed"}}
	}

	if err := k.client.UpdatePodStatus(pod.Metadata.Namespace, pod.Metadata.Name, status); err != nil {
		// Logged, not returned: the next reconcile pass will see the
		// stale phase and report again.
		log.Printf("update status of %s/%s: %v", pod.Metadata.Namespace, pod.Metadata.Name, err)
	} else {
		log.Printf("pod %s/%s -> %s", pod.Metadata.Namespace, pod.Metadata.Name, phase)
	}
}

// stopAll stops every local pod in parallel (used on shutdown).
func (k *Kubelet) stopAll() {
	var wg sync.WaitGroup
	for uid, rp := range k.pods {
		wg.Add(1)
		go func(rp *runningPod) {
			defer wg.Done()
			rp.stop()
			k.cleanup(rp)
		}(rp)
		delete(k.pods, uid)
	}
	wg.Wait()
}

// cleanup releases a pod's node-side resources (its cgroup, for now).
func (k *Kubelet) cleanup(rp *runningPod) {
	if k.cgroups == nil || rp.cgroupDir == "" {
		return
	}
	if err := k.cgroups.removePodCgroup(rp.uid); err != nil {
		log.Printf("pod %s/%s: %v", rp.namespace, rp.name, err)
	}
}

// graceFor returns the pod's termination grace period, or the default.
func (k *Kubelet) graceFor(pod *api.Pod) time.Duration {
	if s := pod.Spec.TerminationGracePeriodSeconds; s != nil && *s >= 0 {
		return time.Duration(*s) * time.Second
	}
	return k.defaultGrace
}

// failureReason summarizes why a pod's containers failed, for the
// status Conditions (empty if nothing failed yet).
func (rp *runningPod) failureReason() string {
	for _, c := range rp.containers {
		if c.exited() && !c.succeeded() {
			// The kernel OOM killer leaves only "signal: killed" on the
			// process; the cgroup's memory.events names the real cause.
			if oomKilled(rp.cgroupDir) {
				return fmt.Sprintf("OOMKilled: container %q exceeded the pod memory limit", c.name)
			}
			return fmt.Sprintf("container %q: %v", c.name, c.err)
		}
	}
	return ""
}

// phase derives the pod phase from its containers' process states:
// any still running -> Running; all exited 0 -> Succeeded; else Failed.
func (rp *runningPod) phase() string {
	anyFailed := false
	for _, c := range rp.containers {
		if !c.exited() {
			return api.PodRunning
		}
		if !c.succeeded() {
			anyFailed = true
		}
	}
	if anyFailed {
		return api.PodFailed
	}
	return api.PodSucceeded
}

// stop terminates all containers in parallel with the pod's grace period.
func (rp *runningPod) stop() {
	var wg sync.WaitGroup
	for _, c := range rp.containers {
		wg.Add(1)
		go func(c *runningContainer) {
			defer wg.Done()
			c.stop(rp.grace)
		}(c)
	}
	wg.Wait()
}
