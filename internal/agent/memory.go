package agent

import (
	"math"
	"os"
	"strconv"
	"strings"
)

// The files with the memory limit of a container, for version 2 and 1 of the
// cgroups of Linux.
var cgroups = []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"}

const (
	// besides is the memory of the container that Go does not count: 128 MiB for
	// the volume with the files for Envoy, and the rest for the kernel.
	besides   = 156 << 20
	leastHeap = 64 << 20
)

// MemoryLimit returns the limit for the memory of Go in the container of the
// agent, for debug.SetMemoryLimit. Without it, Go takes memory that the files for
// Envoy need, and the kernel ends the agent (spec 004, Memory). It is
// math.MaxInt64 if the container has no limit, and -1, which changes nothing, if
// the environment variable GOMEMLIMIT has a value.
func MemoryLimit(variable string) int64 {
	if variable != "" {
		return -1
	}
	for _, name := range cgroups {
		data, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		if limit, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); err == nil && limit > 0 {
			return max(limit-besides, leastHeap)
		}
	}
	return math.MaxInt64
}
