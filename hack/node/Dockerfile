# The minernetes "node" image — a Linux machine for the minelet.
#
# Docker is NOT our container runtime (we're building that ourselves);
# it only provides a Linux kernel on macOS, playing the role of a
# cluster node the way k3d uses containers as nodes. The repo is
# volume-mounted at /src, so code edited on the host runs here
# immediately — no image rebuilds during development.
#
# Must run with --privileged: the minelet creates namespaces (and, in
# part 2, cgroups) for its pods, which an unprivileged container may not.
FROM golang:1.26-bookworm

# iproute2 (the `ip` command) is REQUIRED: the minelet and pod-init
# shell out to it for bridges, veth pairs, and pod IP configuration.
# procps (ps), curl and iputils-ping are for demos and tests.
RUN apt-get update && \
    apt-get install -y --no-install-recommends iproute2 iputils-ping procps curl && \
    rm -rf /var/lib/apt/lists/*

WORKDIR /src
CMD ["bash"]
