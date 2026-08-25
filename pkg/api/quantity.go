package api

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseMemory parses a memory quantity into bytes. Accepted forms:
// plain bytes ("1048576") or binary suffixes Ki/Mi/Gi ("64Ki",
// "128Mi", "1Gi") — the same binary units Kubernetes uses.
func ParseMemory(s string) (int64, error) {
	mult := int64(1)
	num := s
	switch {
	case strings.HasSuffix(s, "Ki"):
		mult, num = 1<<10, strings.TrimSuffix(s, "Ki")
	case strings.HasSuffix(s, "Mi"):
		mult, num = 1<<20, strings.TrimSuffix(s, "Mi")
	case strings.HasSuffix(s, "Gi"):
		mult, num = 1<<30, strings.TrimSuffix(s, "Gi")
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid memory quantity %q (want e.g. \"128Mi\", \"1Gi\", or bytes)", s)
	}
	return n * mult, nil
}

// ParseCPU parses a CPU quantity into millicores: "500m" is 500
// millicores (half a core), "2" is 2000 (two whole cores).
func ParseCPU(s string) (int64, error) {
	num, mult := s, int64(1000)
	if strings.HasSuffix(s, "m") {
		num, mult = strings.TrimSuffix(s, "m"), 1
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid cpu quantity %q (want e.g. \"500m\" or \"2\")", s)
	}
	return n * mult, nil
}
