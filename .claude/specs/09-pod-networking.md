# Spec 09: Pod Networking, Single Node (Phase 6, part 1)

**Objective**: Give each pod its own network identity: a network namespace (`CLONE_NEWNET`), a veth pair into a bridge on the node, an IP from the node's pod CIDR, and pod-to-pod reachability on the same node. Report the IP in `status.podIP`. This is the first half of Kubernetes' flat-network rule; cross-node comes in part 2.

---

## The Data Path

```
NODE (the Docker container's netns)
┌──────────────────────────────────────────────────┐
│  mn0 (bridge)  10.42.1.1/24  ← gateway            │
│   ├── mn3f9c2e1a (veth host end, in bridge)       │
│   ╎        │                                      │
│   └── mn7b40d5c2 (veth host end, in bridge)       │
│   ╎        │                                      │
└───╎────────╎──────────────────────────────────────┘
    ╎        ╎        (veth = virtual cable; one end each side)
┌───┴────┐ ┌─┴──────┐
│ pod A  │ │ pod B  │
│ eth0   │ │ eth0   │
│10.42.1.2│ │10.42.1.3│   A ⇄ B: out eth0, across the bridge, in eth0
└────────┘ └────────┘
```

A **veth pair** is a virtual ethernet cable: packets in one end come out the other. One end lives in the pod's netns (renamed `eth0`), the other is enslaved to the bridge `mn0` on the node. The bridge is an L2 switch: same-node pod traffic never leaves it.

## Design Decisions

- **`ip` commands, not netlink.** Production CNIs speak netlink; we shell out to `ip` (iproute2) so every operation is a command you can read, replay, and use to debug real clusters. Dependency-free and transparent.
- **IPAM**: a tiny in-memory allocator (`ipam.go`, platform-independent, unit-tested everywhere) hands out addresses from the pod CIDR (`10.42.1.0/24` by default; first host = the bridge gateway, network/broadcast excluded). Frees on pod cleanup. Kubelet restarts forget allocations — acceptable at this stage, noted.
- **Node registers its CIDR**: `NodeSpec.PodCIDR`, reported at registration (part 2's cross-node routing reads it).
- **Sandbox = container[0]** (interim): the pod's first container creates and owns the netns. Multi-container pods log a warning — containers beyond the first don't join the pod netns yet. The real fix is the pause-container architecture (a sandbox process holding the namespaces, every container joining via `setns`), planned as its own step.
- **Egress to the internet**: out of scope (needs NAT masquerade). Pods reach pods and the node; that's what this phase teaches.

## The Bootstrap Problem (and the pipe)

Interface setup happens from two sides, in a strict order:

```
minelet                                   pod-init (in new netns, blocked)
  clone(NEWNET|...) ─────────────────────▶ reads fd 3... (blocks)
  ip link add mnXXXX type veth peer pXXXX
  ip link set mnXXXX master mn0 ; up
  ip link set pXXXX netns <child-pid>      ← device pushed into the pod
  close(pipe write end) ──────────────────▶ EOF! now:
                                            ip link set lo up
                                            ip link set pXXXX name eth0
                                            ip addr add 10.42.1.2/24 dev eth0
                                            ip link set eth0 up
                                            ip route add default via 10.42.1.1
                                            exec(user command)
```

- The minelet can only move the veth end into the netns **after** clone (it targets `/proc/<pid>` via `ip link set ... netns <pid>`).
- The user's command must not run until networking is configured — so `pod-init` **blocks reading an inherited pipe** (`cmd.ExtraFiles` → fd 3) until the minelet closes the write end. Deterministic, no polling; and if the minelet crashes, the kernel closes the pipe → EOF → the pod proceeds rather than hanging forever.
- The pod side of the configuration runs **inside** pod-init — it's already in the netns, so no `nsenter` needed.

`startContainer` grows a `containerConfig` struct (podName, cgroupDir, `net *podNetConf`); `CLONE_NEWNET` is added only when a netConf is present, so the no-manager path (mac, unprivileged) behaves exactly as Phase 5.

## Failure & cleanup

- veth attach fails after clone → kill the child, report Failed.
- Pod cleanup: `ip link del <host-end>` (best-effort — destroying the netns already destroys the pair) and free the IP back to IPAM.
- `reportPhase(Running)` now carries `status.podIP`.

## Testing

- IPAM unit tests (all platforms): allocation order, exhaustion, free/reuse, gateway/network/broadcast exclusion.
- Linux node (skip when the network manager can't initialize):
  - pod sees exactly `lo` + `eth0`, with the allocated address
  - pod A pings pod B by IP (`ping -c1`), the flat-network rule on one node
  - `status.podIP` set end-to-end through the API server
  - IP freed and reused after pod deletion
- Full suite still green on macOS and Linux `-race`.

## Gotchas

1. Interface names cap at 15 chars — veth names derive from the pod UID prefix.
2. `lo` starts DOWN in a fresh netns; forget it and localhost breaks inside the pod.
3. The veth host end must be enslaved (`master mn0`) *and* up; a down host end silently blackholes.
4. `ip link set <dev> netns <pid>` moves a device into a process's netns — the device vanishes from the node's view (it's in the pod now, renamed).
5. Same-bridge traffic needs no `ip_forward` and no iptables — pure L2. Routing enters in part 2.
