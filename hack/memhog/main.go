// memhog allocates N MiB of memory and then sleeps. It exists to be
// run as a pod under a cgroup memory limit, so the kernel's OOM killer
// has something to kill (tests and the Phase 5 tutorial demo use it).
//
// Usage: memhog <MiB>
package main

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"time"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: memhog <MiB>")
		os.Exit(2)
	}
	n, err := strconv.Atoi(os.Args[1])
	if err != nil || n < 0 {
		fmt.Fprintf(os.Stderr, "memhog: bad size %q\n", os.Args[1])
		os.Exit(2)
	}

	chunks := make([][]byte, 0, n)
	for i := 0; i < n; i++ {
		b := make([]byte, 1<<20)
		// Touch every page: untouched allocations are never committed
		// by the kernel, and uncommitted memory can't trigger an OOM.
		for j := 0; j < len(b); j += 4096 {
			b[j] = 1
		}
		chunks = append(chunks, b)
	}

	fmt.Printf("memhog: allocated %d MiB, sleeping\n", n)
	time.Sleep(time.Minute)
	runtime.KeepAlive(chunks)
}
