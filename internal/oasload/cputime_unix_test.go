//go:build unix

package oasload

import (
	"syscall"
	"time"
)

// cpuTime gives the CPU time that the test process has spent so far, in
// user and in system mode, over all its threads.
func cpuTime() time.Duration {
	var u syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &u) != nil {
		return 0
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}
