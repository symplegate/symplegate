package registrytest

import (
	"runtime"
	"runtime/debug"
	"time"
)

// Allocated returns how many bytes of memory f allocates in all. f never needs
// more at once, no matter how late the garbage collector comes, and the number is
// the same in every run but for some KiB.
func Allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// Peak returns how many bytes of memory f needs at once, about, if the garbage
// collector works as hard as it does close to a limit. It looks once a
// millisecond and counts what the collector has not freed yet, so the number
// differs from run to run.
func Peak(f func()) uint64 {
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(1))
	used := func() uint64 {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	runtime.GC()
	before, done, peak := used(), make(chan struct{}), make(chan uint64)
	go func() {
		most := before
		for {
			select {
			case <-done:
				peak <- most
				return
			case <-time.After(time.Millisecond):
				most = max(most, used())
			}
		}
	}()
	f()
	close(done)
	return <-peak - before
}
