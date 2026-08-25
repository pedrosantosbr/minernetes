// minelet is the minernetes node agent (our kubelet): it registers the
// node with the API server, runs pods as OS processes, and reports
// their status.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/pedrosantosbr/minernetes/pkg/client"
	"github.com/pedrosantosbr/minernetes/pkg/kubelet"
)

func main() {
	// If this process was re-executed as a pod's init helper (inside
	// fresh namespaces), hand over to it — never returns in that case.
	kubelet.MaybePodInit()

	hostname, _ := os.Hostname()
	var (
		name    = flag.String("name", hostname, "node name to register as")
		server  = flag.String("server", "http://localhost:8080", "API server URL")
		sync    = flag.Duration("sync", 2*time.Second, "reconcile interval")
		grace   = flag.Duration("grace", 5*time.Second, "default termination grace period")
		podCIDR = flag.String("pod-cidr", "10.42.1.0/24", "CIDR to assign pod IPs from")
	)
	flag.Parse()

	// ctx is canceled on Ctrl+C / SIGTERM; the kubelet then stops all
	// local pods gracefully before Run returns.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	k := kubelet.New(*name, client.New(*server), *sync, *grace, *podCIDR)
	if err := k.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "minelet: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("minelet stopped")
}
