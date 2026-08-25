# Phase 6 (part 1): Pod Networking Tutorial

**What We're Building**: Network identity for pods. Each pod gets its own network namespace, a veth pair into a bridge on the node, an IP from the node's pod CIDR, and a default route — so pods reach each other by IP, and `status.podIP` reports it, exactly like real Kubernetes. Cross-node comes in part 2.

**Time**: ~90 minutes

**What You'll Learn**:
- veth pairs and Linux bridges — the actual data path under most CNIs
- `CLONE_NEWNET` and configuring interfaces from inside a namespace
- A bootstrap-ordering problem solved with an fd-passing sync pipe
- IPAM: who hands out pod IPs and reclaims them
- Two things a real kernel taught us that no documentation would have

---

## Part A: The Data Path

```
NODE (the Docker container's netns)
┌──────────────────────────────────────────────────┐
│  mn0 (bridge)  10.42.1.1/24  ← gateway            │
│   ├── mn<uid8> (veth host end, enslaved, UP)      │
│   ╎        │                                      │
│   └── mn<uid8> (second pod's host end)            │
│   ╎        │                                      │
└───╎────────╎──────────────────────────────────────┘
    ╎        ╎         veth = virtual cable: packets in one
┌───┴────┐ ┌─┴──────┐  end come out the other
│sleeper │ │ pinger │
│ eth0   │ │ eth0   │
│10.42.1.2│ │10.42.1.3│  ping crosses the bridge: pure L2,
└────────┘ └────────┘  no routing, no iptables, no NAT
```

Three kernel primitives, and that's the entire same-node story:

- A **network namespace** gives the pod its own interfaces, routes, and ports. (`CLONE_NEWNET`, joining the Phase 5 flags.)
- A **veth pair** is a virtual patch cable. One end goes into the pod's netns (renamed `eth0`); the other stays on the node.
- A **bridge** (`mn0`) is an in-kernel L2 switch the host ends plug into. Same-bridge traffic is switched, never routed.

We drive it all with `ip` commands — the same iproute2 commands you'd use to debug a real cluster — rather than netlink libraries. Every operation the code performs is one you can type by hand. (`hack/node/Dockerfile` now installs `iproute2` and `iputils-ping`.)

## Part B: IPAM — Who Hands Out the IPs

`pkg/kubelet/ipam.go` (platform-independent, tested everywhere) allocates from the node's pod CIDR, default `10.42.1.0/24`:

- `.0` network and `.255` broadcast: reserved. `.1`: the bridge/gateway. Pods start at `.2`.
- Lowest-free-wins allocation; `free()` on pod cleanup returns the address (there's a test proving a deleted pod's IP gets reused).
- In-memory only — a kubelet restart forgets allocations. Real CNIs persist IPAM state to disk; noted limitation.
- The node **advertises its CIDR** in `NodeSpec.PodCIDR` at registration. Part 2's cross-node routing will read exactly this field — the same contract real Kubernetes uses (`node.spec.podCIDR`).

## Part C: The Bootstrap Problem (the interesting part)

Pod networking is set up from **two sides in a strict order**, and the pod's command must not run until it's done:

```
minelet                                    pod-init (in the new netns, blocked)
  clone(NEWNET|NEWPID|...)  ─────────────▶  reads fd 3… (blocks)
  ip link add mn<uid8> type veth peer p<uid8>
  ip link set mn<uid8> master mn0; up
  ip link set p<uid8> netns <child-pid>     ← veth end pushed into the pod
  close(pipe write end)  ─────────────────▶ EOF! now, from INSIDE:
                                              ip link set lo up
                                              ip link set p<uid8> name eth0
                                              ip addr add 10.42.1.2/24 dev eth0
                                              ip link set eth0 up
                                              ip route add default via 10.42.1.1
                                              exec(user command)
```

Why this shape:

- The minelet can only push the veth in **after** clone — `ip link set … netns <pid>` targets the child's namespace by PID.
- The pod-side configuration runs **inside pod-init** — it's already in the netns, so no `nsenter` gymnastics; the veth simply *appears* and pod-init dresses it up as `eth0`.
- The synchronization is a **pipe passed as fd 3** (`cmd.ExtraFiles`). pod-init blocks reading it; the minelet closes the write end when the veth is in place; EOF releases the pod. Deterministic — no polling, no sleeps. And it fails safe: if the minelet dies, the kernel closes the pipe → EOF → the pod proceeds instead of hanging forever.
- `lo` starts DOWN in every fresh netns — forget `ip link set lo up` and localhost silently breaks inside the pod.

`startContainer` grew a `containerConfig` struct; `CLONE_NEWNET` and the pipe only appear when a `podNetConf` is present, so the no-manager paths (macOS, unprivileged) behave exactly as Phase 5.

**Interim limitation, stated honestly**: the pod's netns belongs to container[0] (the "sandbox"); extra containers don't join it yet. The real fix is the pause-container architecture — a sandbox process owning the namespaces, every container joining via `setns` — which is its own future step.

## Part D: What the Kernel Taught Us

Both of these came from running the real thing, not from reading about it:

**1. A "fresh" network namespace contains 11 interfaces.** The test asserting "a pod sees only lo + eth0" failed: `ip -o link | wc -l` returned **11**. When tunnel modules (ipip, sit, ip6_tunnel, gre…) are loaded, the kernel auto-creates *fallback devices* in **every** new network namespace — `tunl0`, `sit0`, `ip6tnl0` and friends, all DOWN. The honest assertion became "exactly 2 links **up**, and the node's bridge is invisible."

**2. Interface names are a collision hazard.** veth names derive from the pod UID's first 8 chars (15-char kernel limit on interface names). The ping test used UIDs `net-ping-a`/`net-ping-b` — identical first 8 chars → `RTNETLINK answers: File exists`. Real UIDs are random hex so prefix collisions are essentially theoretical, but the failure mode (pod fails with a clear veth error) is now understood and the tests document it.

## Part E: Verify

All outputs below are real.

### Tests

```bash
$ make test-linux         # in the privileged node
ok  	github.com/pedrosantosbr/minernetes/pkg/kubelet	6.682s   (all packages ok)

--- PASS: TestIPAMAllocationOrder / FreeAndReuse / Exhaustion / RejectsBadCIDRs
--- PASS: TestPodHasOwnInterface (0.04s)       eth0 carries 10.42.1.x
--- PASS: TestPodSeesOnlyLoAndEth0 (0.05s)     2 links up, bridge hidden
--- PASS: TestPodToPodPing (1.10s)             A ⇄ B across the bridge
--- PASS: TestPodIPFreedOnRelease (0.01s)      deleted pod's IP reused
--- PASS: TestPodIPReportedEndToEnd (2.15s)    IP flows into status.podIP

$ go test -race ./...     # all ok, macOS suite also green
```

### Live: two pods find each other

Server on the Mac, minelet in the Docker node:

```bash
$ curl -s localhost:8080/nodes/docker-node-1 | ...
docker-node-1 -> 10.42.1.0/24                    ← node advertises its CIDR

$ curl -s localhost:8080/pods | ...
sleeper: Running    podIP=10.42.1.2              ← real pod IPs in status,
pinger:  Succeeded  podIP=10.42.1.3                like kubectl get pods -o wide
```

The pinger pod's output (via the minelet's terminal):

```
PING 10.42.1.2 (10.42.1.2) 56(84) bytes of data.
64 bytes from 10.42.1.2: icmp_seq=1 ttl=64 time=0.045 ms
64 bytes from 10.42.1.2: icmp_seq=2 ttl=64 time=0.062 ms
--- 10.42.1.2 ping statistics ---
2 packets transmitted, 2 received, 0% packet loss
pod default/pinger -> Succeeded
```

Two isolated pods, two IPs handed out by our IPAM, one bridge — and Kubernetes' flat-network rule holds on this node: every pod reaches every pod by IP, no NAT.

---

## Step: Commit (phase 6 continues)

Phase 6 = networking = single-node **and cross-node**. This commit lands part 1; the `phase-6` branch arrives with part 2 (a second node container and routes between pod CIDRs).

```bash
git add -A
git commit -m "phase-6: pod networking — netns, veth, bridge, pod IPs (single node)"
```

## Key Concepts Recap

| Concept | Where | Why it matters |
|---------|-------|----------------|
| veth + bridge | `network_linux.go` | The actual data path under most real CNIs |
| Config from inside the netns | `podinit_linux.go` | No nsenter — pod-init is already there |
| fd-passing sync pipe | `container_linux.go` / pod-init | Deterministic ordering, fails safe on EOF |
| IPAM | `ipam.go` | Allocation, reservation (.0/.1/broadcast), reuse |
| `NodeSpec.PodCIDR` | `registerNode` | The contract part 2's routing builds on |
| Fallback tunnel devices | `TestPodSeesOnlyLoAndEth0` | "Fresh" netns ≠ empty netns; assert on UP links |
| ifname collisions | `TestPodToPodPing` | 15-char limit; names derive from UID prefixes |

## Next: Phase 6, part 2 — Multi-Node

A second node container on the shared Docker network, each node with its own pod CIDR (10.42.1.0/24, 10.42.2.0/24), and static routes between them — `pod on node-1 pings pod on node-2`, the full flat-network rule, implemented exactly like host-gw CNIs route real clusters.
