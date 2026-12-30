package oasload

import (
	"fmt"
	"time"
)

// span is the time that a run took, on the wall clock and in the CPU
// time of the test process. CPU time does not count the time the process
// waits for a CPU, but it counts the collector on every CPU.
type span struct{ wall, cpu time.Duration }

// timed runs f and gives the span it took. Where either read of the CPU
// time gives 0, the span has a CPU time of 0, and the wall clock decides.
func timed(f func()) span {
	cpu, start := cpuTime(), time.Now()
	f()
	wall, end := time.Since(start), cpuTime()
	if cpu == 0 || end == 0 {
		return span{wall, 0}
	}
	return span{wall, end - cpu}
}

// lower gives what a bar on time counts: the lower of the wall clock and
// CPU time. A CPU time of 0, unread or below its resolution, leaves the
// wall clock.
func (s span) lower() time.Duration {
	if s.cpu <= 0 {
		return s.wall
	}
	return min(s.wall, s.cpu)
}

// String gives the span for the log.
func (s span) String() string {
	return fmt.Sprintf("%v (CPU %v)", s.wall.Round(time.Millisecond), s.cpu.Round(time.Millisecond))
}
