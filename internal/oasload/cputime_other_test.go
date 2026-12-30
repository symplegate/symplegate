//go:build !unix

package oasload

import "time"

// cpuTime gives 0 where the test cannot read the CPU time of its process:
// the wall clock then decides alone.
func cpuTime() time.Duration { return 0 }
