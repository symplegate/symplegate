package wsdl

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"sync"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	// The speed of the machine, before any test runs. A test process of
	// TestCostCovers measures no time.
	if os.Getenv(memoryRowEnv) == "" {
		workloadTime()
	}
	os.Exit(m.Run())
}

// speedM4 is what the reference workload took on an Apple M4 (Mac16,1, four
// performance and six efficiency cores, Go 1.27.5), the lowest of 32 test
// processes of this package and internal/oas: they took 97 to 102 ms
// (tested, 2026-12-30).
const speedM4 = 97 * time.Millisecond

// bar is a fixed bar on time: what a run may take on the Apple M4 of
// speedM4. On this machine it counts speed times as long. A guard against a
// hang, a deadline, the time limit and the 2 s that acceptance criterion 16
// states for a CI runner count as they are.
type bar time.Duration

// here gives the bar on this machine.
func (b bar) here() time.Duration { return time.Duration(float64(b) * speed()) }

// String gives the bar for a message: "bar 1s × 4.30".
func (b bar) String() string { return fmt.Sprintf("bar %v × %.2f", time.Duration(b), speed()) }

// allows reports whether d is within b on this machine. Above it, the
// reference workload runs again first (again).
func (b bar) allows(d time.Duration) bool {
	if d <= b.here() {
		return true
	}
	again()
	return d <= b.here()
}

// over reports whether s took longer than b allows on this machine.
func (s span) over(b bar) bool { return !b.allows(s.lower()) }

// speed gives how many times as long as on the Apple M4 the reference
// workload takes on this machine, and at least 1. Its slowest measurement
// counts: the first or a later one (again).
func speed() float64 {
	slowestMu.Lock()
	d := max(workloadTime(), slowest)
	slowestMu.Unlock()
	return max(1, float64(d)/float64(speedM4))
}

// workloadTime is the first measurement of the reference workload.
// TestMain takes it before any test runs, so that no test runs beside it.
var workloadTime = sync.OnceValue(measureWorkload)

// slowest is the slowest measurement of the reference workload after the
// first (again).
var (
	slowestMu sync.Mutex
	slowest   time.Duration
)

// again measures the reference workload once more, where a run is above
// its bar, and a slower result counts from then on. A load that comes
// after TestMain slows the run but not the first measurement. In a VM, CPU
// time does not exclude it: the Docker VM on an Apple M4 counted no steal
// time, and under a host load of 32, TestManyOperations took 1.33 s (CPU
// 1.60 s) there, against a bar of 1s × 1.16 (tested, 2026-12-30). Without
// such a load, the workload takes as long as before, and the bar stays as
// it is.
func again() {
	d := measureWorkload()
	slowestMu.Lock()
	slowest = max(slowest, d)
	slowestMu.Unlock()
}

// measureWorkload gives the best of three runs of the reference workload,
// each the lower of the wall clock and CPU time.
func measureWorkload() time.Duration {
	js, xs := workloadDocuments()
	best := time.Duration(1<<63 - 1)
	for range 3 {
		best = min(best, timed(func() { workload(js, xs) }).lower())
	}
	return best
}

// workload parses as the validators parse documents and requests: it
// decodes JSON into any and reads every token of XML with namespaces, and
// it allocates as much. It uses only the standard library, so that a slower
// validator cannot raise the factor of its own bars. On the efficiency
// cores of the M4 alone, it took 2.3 times as long, and the runs of seven
// time tests 1.6 to 3.0 times. As an amd64 binary under Rosetta, it took
// 1.4 times as long, and the runs 1.0 to 1.8 times. Under Rosetta on the
// efficiency cores with two CPUs, it took 3.1 times as long, and the runs
// 1.7 to 4.1 times (tested, 2026-12-30). The factor follows parsing and
// allocation, and plain computation slows far less: under -race the
// workload took 16 times as long and a loop of integer arithmetic as long
// as without it, and under QEMU 18 to 31 times and 1.2 times (tested,
// 2026-12-30). There, a bar catches a slower computation only beyond about
// the factor.
func workload(js, xs []byte) {
	var v any
	if err := json.Unmarshal(js, &v); err != nil {
		panic(err)
	}
	d := xml.NewDecoder(bytes.NewReader(xs))
	for {
		_, err := d.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			panic(err)
		}
	}
}

// workloadDocuments gives the documents of the reference workload: 30,000
// objects of JSON with numbers, strings, booleans, null, an array and an
// object, 3.5 MB, and 25,000 elements of XML in two namespaces with
// attributes and text, 3.9 MB.
func workloadDocuments() (js, xs []byte) {
	js = append(js, '[')
	for i := range 30_000 {
		if i > 0 {
			js = append(js, ',')
		}
		js = fmt.Appendf(js, `{"id":%d,"name":"item %d","price":%d.%02d,"tags":["a","b%d"],"active":%t,"parent":null,"size":{"w":%d,"h":%d}}`,
			i, i, i%100, i%97, i%7, i%2 == 0, i%50, i%30)
	}
	js = append(js, ']')
	xs = append(xs, `<t:items xmlns:t="urn:t" xmlns:x="urn:x">`...)
	for i := range 25_000 {
		xs = fmt.Appendf(xs, `<t:item id="%d" x:kind="k%d"><t:name>item %d</t:name><t:price currency="EUR">%d.%02d</t:price><x:tags><x:tag>a</x:tag><x:tag>b</x:tag></x:tags></t:item>`,
			i, i%7, i, i%100, i%97)
	}
	xs = append(xs, `</t:items>`...)
	return js, xs
}

// TestSpeed logs the speed of this machine, by which each fixed bar on time
// counts: run with -v to see it.
func TestSpeed(t *testing.T) {
	js, xs := workloadDocuments()
	slowestMu.Lock()
	later := slowest
	slowestMu.Unlock()
	t.Logf("the reference workload, %.1f MB of JSON and %.1f MB of XML, took %v before the tests, and %v on an Apple M4",
		float64(len(js))/1e6, float64(len(xs))/1e6, workloadTime(), speedM4)
	if later > 0 {
		t.Logf("after a run above its bar, it took %v", later)
	}
	t.Logf("a bar on time counts %.2f times as long", speed())
}
