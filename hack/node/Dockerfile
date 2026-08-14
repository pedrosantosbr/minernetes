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

# procps (ps) and curl are for demos and debugging inside the node.
RUN apt-get update && \
    apt-get install -y --no-install-recommends procps curl && \
    rm -rf /var/lib/apt/lists/*

WORKDIR /src
CMD ["bash"]
