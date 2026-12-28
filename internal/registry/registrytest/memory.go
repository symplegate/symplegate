package registrytest

import (
	"runtime"
	"runtime/debug"
	"time"
)

// Peak returns how many bytes of memory f needs at once, about, if the garbage
// collector works as hard as it does close to a limit.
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
