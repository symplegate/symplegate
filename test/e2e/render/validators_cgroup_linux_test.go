package render_test

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// cgroups is the root of the cgroups that the container sees.
const cgroups = "/sys/fs/cgroup"

// cgroup is a child cgroup of the container with a hard memory limit and no
// swap, in which a validator runs alone, as in its own container of the pod
// (spec 010, acceptance criterion 11). Envoy, the backends and the test
// stay in the cgroup init.
type cgroup struct {
	t    *testing.T
	path string
	dir  *os.File // opened for UseCgroupFD
}

// newCgroup makes the cgroup of a name with a memory limit. The rule that
// no process lives in a cgroup with children moves every process of the
// container to init first. A cgroupfs that the container cannot write fails
// the test with the way out: a second container with --memory 512m
// --memory-swap 512m, as scripts/pod.sh limits the agent.
func newCgroup(t *testing.T, name string, limit int64) *cgroup {
	t.Helper()
	fail := func(err error) {
		t.Helper()
		if errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
			t.Fatalf("cgroupfs is not writable: run the fallback, a second container with --memory 512m --memory-swap 512m (%v)", err)
		}
		t.Fatal(err)
	}
	controllers, err := os.ReadFile(filepath.Join(cgroups, "cgroup.controllers"))
	if err != nil {
		fail(err)
	}
	if !strings.Contains(" "+strings.TrimSpace(string(controllers))+" ", " memory ") {
		t.Fatalf("the cgroup of the container has no memory controller: %q", controllers)
	}
	if err := os.Mkdir(filepath.Join(cgroups, "init"), 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		fail(err)
	}
	// A process that ends meanwhile cannot move; one that starts meanwhile
	// is moved by the next round.
	for round := 0; ; round++ {
		procs, err := os.ReadFile(filepath.Join(cgroups, "cgroup.procs"))
		if err != nil {
			fail(err)
		}
		pids := strings.Fields(string(procs))
		if len(pids) == 0 {
			break
		}
		if round == 10 {
			t.Fatalf("processes stay in the root of the cgroups: %v", pids)
		}
		for _, pid := range pids {
			if err := write(filepath.Join(cgroups, "init", "cgroup.procs"), pid); err != nil && !errors.Is(err, syscall.ESRCH) {
				fail(err)
			}
		}
	}
	if err := write(filepath.Join(cgroups, "cgroup.subtree_control"), "+memory"); err != nil {
		fail(err)
	}
	c := &cgroup{t: t, path: filepath.Join(cgroups, name)}
	// A test that ended before its cleanup may have left the cgroup.
	if err := os.Remove(c.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		fail(err)
	}
	if err := os.Mkdir(c.path, 0o755); err != nil {
		fail(err)
	}
	t.Cleanup(c.remove)
	if err := write(filepath.Join(c.path, "memory.max"), strconv.FormatInt(limit, 10)); err != nil {
		fail(err)
	}
	// Swap would let the service go past its limit without a kill.
	switch err := write(filepath.Join(c.path, "memory.swap.max"), "0"); {
	case errors.Is(err, os.ErrNotExist):
		if swaps, _ := os.ReadFile("/proc/swaps"); strings.Count(string(swaps), "\n") > 1 {
			t.Fatalf("swap is on, and the cgroup has no memory.swap.max:\n%s", swaps)
		}
	case err != nil:
		fail(err)
	}
	if c.dir, err = os.Open(c.path); err != nil {
		fail(err)
	}
	return c
}

// write writes a value to a file of the cgroups.
func write(path, value string) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(value)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// holds says whether a process runs in the cgroup.
func (c *cgroup) holds(pid int) bool {
	c.t.Helper()
	procs, err := os.ReadFile(filepath.Join(c.path, "cgroup.procs"))
	if err != nil {
		c.t.Fatal(err)
	}
	return slices.Contains(strings.Fields(string(procs)), strconv.Itoa(pid))
}

// into lets a command start in the cgroup.
func (c *cgroup) into(cmd *exec.Cmd) {
	cmd.SysProcAttr.UseCgroupFD, cmd.SysProcAttr.CgroupFD = true, int(c.dir.Fd())
}

// remove removes the cgroup once its processes have ended.
func (c *cgroup) remove() {
	if c.dir != nil {
		c.dir.Close()
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		err := os.Remove(c.path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return
		}
		if time.Now().After(deadline) {
			c.t.Errorf("the cgroup %s stays: %v", c.path, err)
			return
		}
	}
}

// values reads a file of keys and numbers, such as memory.stat and
// memory.events.
func (c *cgroup) values(file string) map[string]int64 {
	c.t.Helper()
	data, err := os.ReadFile(filepath.Join(c.path, file))
	if err != nil {
		c.t.Fatal(err)
	}
	out := map[string]int64{}
	for line := range strings.Lines(string(data)) {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			if n, err := strconv.ParseInt(value, 10, 64); err == nil {
				out[key] = n
			}
		}
	}
	return out
}

// value reads a file of one number, such as memory.peak.
func (c *cgroup) value(file string) int64 {
	c.t.Helper()
	data, err := os.ReadFile(filepath.Join(c.path, file))
	if err != nil {
		c.t.Fatal(err)
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		c.t.Fatalf("%s: %v", file, err)
	}
	return n
}

// unreclaimable is what of memory.stat the kernel cannot take back from
// the cgroup: anonymous memory, its own memory and shared memory, but not
// the cache of files, as scripts/pod.sh counts it for the agent.
var unreclaimable = []string{"anon", "kernel", "shmem"}

// sampler reads memory.stat of a cgroup until it is stopped, and keeps the
// sample with the most memory that the kernel cannot take back, also for
// each phase of a test.
type sampler struct {
	c       *cgroup
	stop    chan struct{}
	once    sync.Once
	done    sync.WaitGroup
	mu      sync.Mutex
	most    map[string]int64
	max     int64
	phase   string
	byPhase map[string]int64
	n       int
	err     error
}

// at names the phase of the samples from now on.
func (s *sampler) at(phase string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.phase = phase
}

// phases returns the largest sum of each phase.
func (s *sampler) phases() map[string]int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.byPhase)
}

// sample starts a sampler that reads every 50 ms, until end or the end of
// the test.
func (c *cgroup) sample() *sampler {
	s := &sampler{c: c, stop: make(chan struct{}), phase: "start", byPhase: map[string]int64{}}
	c.t.Cleanup(s.halt)
	s.done.Go(func() {
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for {
			s.read()
			select {
			case <-s.stop:
				s.read()
				return
			case <-tick.C:
			}
		}
	})
	return s
}

// halt stops the sampler.
func (s *sampler) halt() {
	s.once.Do(func() { close(s.stop) })
	s.done.Wait()
}

func (s *sampler) read() {
	data, err := os.ReadFile(filepath.Join(s.c.path, "memory.stat"))
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.err = err
		return
	}
	got, sum := map[string]int64{}, int64(0)
	for line := range strings.Lines(string(data)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		n, _ := strconv.ParseInt(value, 10, 64)
		got[key] = n
	}
	for _, key := range unreclaimable {
		if _, ok := got[key]; !ok {
			s.err = errors.New("memory.stat has no " + key)
			return
		}
		sum += got[key]
	}
	s.n++
	if sum > s.max {
		s.max, s.most = sum, got
	}
	s.byPhase[s.phase] = max(s.byPhase[s.phase], sum)
}

// end stops the sampler and returns the largest sum, its sample and the
// number of samples.
func (s *sampler) end() (int64, map[string]int64, int) {
	s.c.t.Helper()
	s.halt()
	if s.err != nil {
		s.c.t.Fatal(s.err)
	}
	return s.max, s.most, s.n
}
