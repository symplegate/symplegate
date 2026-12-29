package regexp

import (
	"bufio"
	"os"
	goregexp "regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"
)

// meter records the charges of a match and refuses the charge after the
// first refuseAfter ones, or none if refuseAfter is negative.
type meter struct {
	charges     []int
	refuseAfter int
}

func (m *meter) Charge(n int) bool {
	m.charges = append(m.charges, n)
	return m.refuseAfter < 0 || len(m.charges) <= m.refuseAfter
}

func (m *meter) total() int {
	n := 0
	for _, c := range m.charges {
		n += c
	}
	return n
}

// same reports a pattern and a string on which the copy and Go's regexp
// disagree, for MatchString and for MatchStringCounted with no bound.
func same(t *testing.T, re *Regexp, want *goregexp.Regexp, s string) {
	t.Helper()
	w := want.MatchString(s)
	if got := re.MatchString(s); got != w {
		t.Errorf("%#q.MatchString(%#q) = %v, Go's regexp %v", re, s, got, w)
	}
	if got, ok := re.MatchStringCounted(s, &meter{refuseAfter: -1}); got != w || !ok {
		t.Errorf("%#q.MatchStringCounted(%#q) = %v, %v, Go's regexp %v", re, s, got, ok, w)
	}
}

// compileBoth compiles a pattern with the copy and with Go's regexp, which
// must agree on whether it compiles and on the error.
func compileBoth(t *testing.T, p string) (*Regexp, *goregexp.Regexp) {
	t.Helper()
	want, wantErr := goregexp.Compile(p)
	re, err := Compile(p)
	if (err == nil) != (wantErr == nil) || err != nil && err.Error() != wantErr.Error() {
		t.Fatalf("Compile(%#q): %v, Go's regexp %v", p, err, wantErr)
	}
	return re, want
}

// The copy gives the results of Go's regexp for every pattern and string of
// RE2's search tests (testdata/re2-search.txt, from Go 1.27.5), matched as
// they are and against the whole string.
func TestMatchStringRE2Search(t *testing.T) {
	f, err := os.Open("testdata/re2-search.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var strs []string
	inStrings := false
	cases := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "strings":
			strs, inStrings = nil, true
		case line == "regexps":
			inStrings = false
		case strings.HasPrefix(line, `"`):
			q, err := strconv.Unquote(line)
			if err != nil {
				t.Fatalf("unquote %s: %v", line, err)
			}
			if inStrings {
				strs = append(strs, q)
				continue
			}
			if _, err := goregexp.Compile(q); err != nil {
				continue // \C, which Go does not support
			}
			for _, p := range []string{q, `\A(?:` + q + `)\z`} {
				re, want := compileBoth(t, p)
				for _, s := range strs {
					same(t, re, want, s)
					cases++
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if cases < 3_000 {
		t.Fatalf("%d cases, want the whole file", cases)
	}
}

// realPatterns are the patterns of real documents and of the attacks that
// spec 010 names (Memory, Work per request).
var realPatterns = []string{
	`^[a-z]+$`,
	`^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$`,
	`^\d{1,10}$`,
	`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`,
	`^[A-Z]{2}[0-9]{2}[A-Z0-9]{1,30}$`,
	`.{1,255}`,
	`^.{0,1000}$`,
	`^.{1,350}$`,
	`[A-Za-z0-9._-]{1,255}$`,
	`[a-z]{1,171}$`,
	`[\p{L} .'-]{1,171}$`,
	`a{0,1000}$`,
	`\p{L}+$`,
	`@example\.com$`,
	`INV-[0-9]{6}`,
	ipv6,
}

// ipv6 is a common pattern for an IPv6 address, of 967 instructions.
const ipv6 = `^(([0-9a-fA-F]{1,4}:){7,7}[0-9a-fA-F]{1,4}|([0-9a-fA-F]{1,4}:){1,7}:|([0-9a-fA-F]{1,4}:){1,6}:[0-9a-fA-F]{1,4}|([0-9a-fA-F]{1,4}:){1,5}(:[0-9a-fA-F]{1,4}){1,2}|([0-9a-fA-F]{1,4}:){1,4}(:[0-9a-fA-F]{1,4}){1,3}|([0-9a-fA-F]{1,4}:){1,3}(:[0-9a-fA-F]{1,4}){1,4}|([0-9a-fA-F]{1,4}:){1,2}(:[0-9a-fA-F]{1,4}){1,5}|[0-9a-fA-F]{1,4}:((:[0-9a-fA-F]{1,4}){1,6})|:((:[0-9a-fA-F]{1,4}){1,7}|:)|fe80:(:[0-9a-fA-F]{0,4}){0,4}%[0-9a-zA-Z]{1,}|::(ffff(:0{1,4}){0,1}:){0,1}((25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])\.){3,3}(25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])|([0-9a-fA-F]{1,4}:){1,4}:((25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])\.){3,3}(25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9]))$`

// The copy gives the results of Go's regexp for the real patterns, on
// strings that each machine reads: short ones for the backtracker and long
// ones for the NFA, also those just below and at the length where the
// backtracker gives way to the NFA.
func TestMatchStringRealPatterns(t *testing.T) {
	bases := []string{"a", "Z", "7", "é", ".", " ", "-", "@", "2001:0db8:85a3:0000:0000:8a2e:0370:7334", "jane.doe@example.com", "DE89370400440532013000", "3fa85f64-5717-4562-b3fc-2c963f66afa6", "INV-123456"}
	variants := func(base string, n int) []string {
		s := strings.Repeat(base, n/len(base)+1)[:n]
		return []string{s, s + "!", "!" + s, s + "\n", s + "\xff"}
	}
	var strs []string
	for _, base := range bases {
		for _, n := range []int{0, 1, 2, 10, 30, 171, 172, 255, 256, 350, 351, 520, 1000, 1001, 3000} {
			strs = append(strs, variants(base, n)...)
		}
	}
	for _, p := range realPatterns {
		re, want := compileBoth(t, p)
		for _, s := range strs {
			same(t, re, want, s)
		}
		if n := re.maxBitStateLen; n > 3000 {
			for _, base := range bases[:4] {
				for _, s := range append(variants(base, n-2), variants(base, n-1)...) {
					same(t, re, want, s)
				}
			}
		}
	}
}

// The copy gives the results of Go's regexp for any pattern and string;
// go test runs the seeds.
func FuzzMatchString(f *testing.F) {
	for _, p := range append(realPatterns, `(a|b)*c`, `\bword\B`, `(?i)straße`, `^$`, `x*`, `(?s).`, `a{2,3}?b`, `[^\x00-\x7f]`) {
		f.Add(p, "abc")
		f.Add(p, "a-b c\nd\xffé")
	}
	f.Fuzz(func(t *testing.T, p, s string) {
		want, wantErr := goregexp.Compile(p)
		re, err := Compile(p)
		if (err == nil) != (wantErr == nil) || err != nil && err.Error() != wantErr.Error() {
			t.Fatalf("Compile(%#q): %v, Go's regexp %v", p, err, wantErr)
		}
		if err != nil {
			return
		}
		same(t, re, want, s)
		// The same pattern and string charge the same steps each time.
		m1, m2 := &meter{refuseAfter: -1}, &meter{refuseAfter: -1}
		re.MatchStringCounted(s, m1)
		re.MatchStringCounted(s, m2)
		if m1.total() != m2.total() {
			t.Errorf("%#q on %#q: %d steps, then %d", p, s, m1.total(), m2.total())
		}
	})
}

// machineOf names the machine that matches s against re.
func machineOf(re *Regexp, s string) string {
	switch {
	case re.onepass != nil:
		return "onepass"
	case len(s) < re.maxBitStateLen:
		return "backtrack"
	}
	return "nfa"
}

// Each machine counts its steps: a onepass step per instruction, a
// backtrack step per visited state, an NFA step per thread and
// instruction, and a search for a literal prefix a step per 4 bytes. The
// steps depend only on the pattern and the string.
func TestMatchStringCountedSteps(t *testing.T) {
	for _, c := range []struct {
		pattern, s, machine string
		steps               int
	}{
		{`^[a-z]+$`, "abc", "onepass", 9},
		{`^[a-z]+$`, "abc1", "onepass", 8},
		{`[a-z]+x`, "abcabc", "backtrack", 25},
		{`[a-z]+x`, "abcx", "backtrack", 14},
		{`a{0,1000}$`, strings.Repeat("a", 10), "nfa", 256},
		{`a{0,1000}$`, strings.Repeat("a", 100), "nfa", 20_506},
		{`.{1,255}`, strings.Repeat("x", 255), "nfa", 11},
		{`^INV-[0-9]{6}$`, "INV-123456", "onepass", 9},
		// A search for a literal prefix, and the comparison with it,
		// count a step for each 4 bytes begun that they read.
		{`xyz`, strings.Repeat("a", 100), "backtrack", 25},
		{`xyz`, strings.Repeat("a", 100_000), "nfa", 25_000},
		{`xyz[0-9]`, "aaaaxyz1", "backtrack", 7},
		{`xyz[0-9]`, strings.Repeat("a", 100_000) + "xyz1", "nfa", 25_018},
	} {
		re, err := Compile(c.pattern)
		if err != nil {
			t.Fatal(err)
		}
		if m := machineOf(re, c.s); m != c.machine {
			t.Fatalf("%#q on %d bytes: the %s machine, want %s", c.pattern, len(c.s), m, c.machine)
		}
		for range 3 {
			m := &meter{refuseAfter: -1}
			if _, ok := re.MatchStringCounted(c.s, m); !ok || m.total() != c.steps {
				t.Errorf("%#q on %d bytes, %s: %d steps, ok %v, want %d", c.pattern, len(c.s), c.machine, m.total(), ok, c.steps)
			}
		}
	}
}

// A match charges its steps in batches of 1,024 and the rest at its end.
// Once the meter refuses a charge, the match stops in the middle of the
// string, in each machine, and the next match of the same pattern gives the
// results of Go's regexp again.
func TestMatchStringCountedBatches(t *testing.T) {
	long := strings.Repeat("a", 8<<20)
	for _, c := range []struct {
		pattern, s, machine string
		stop                string // a string on which the match stops
	}{
		{`^[a-z]+$`, long[:10_000], "onepass", long},
		{`(a|ab)(c|bcd)(d*)x`, strings.Repeat("abcd", 100), "backtrack", strings.Repeat("abcd", 100)},
		{`a{0,1000}$`, long[:3_000], "nfa", long},
		{`xyz`, long[:100_000], "nfa", long},
	} {
		re, err := Compile(c.pattern)
		if err != nil {
			t.Fatal(err)
		}
		if m := machineOf(re, c.s); m != c.machine {
			t.Fatalf("%#q on %d bytes: the %s machine, want %s", c.pattern, len(c.s), m, c.machine)
		}
		all := &meter{refuseAfter: -1}
		re.MatchStringCounted(c.s, all)
		for i, n := range all.charges {
			if last := i == len(all.charges)-1; !last && n != batch || last && (n <= 0 || n > batch) {
				t.Errorf("%s: charge %d of %d steps", c.machine, i, n)
			}
		}
		if len(all.charges) < 3 {
			t.Fatalf("%s: %d charges, want 3 at least", c.machine, len(all.charges))
		}
		start := time.Now()
		stopped := &meter{refuseAfter: 1}
		matched, ok := re.MatchStringCounted(c.stop, stopped)
		took := time.Since(start)
		if matched || ok || len(stopped.charges) != 2 || stopped.total() != 2*batch {
			t.Errorf("%s: %v, %v after the charges %v, want a stop at the second", c.machine, matched, ok, stopped.charges)
		}
		if took > 100*time.Millisecond {
			t.Errorf("%s: the stopped match took %v", c.machine, took)
		}
		want := goregexp.MustCompile(c.pattern)
		for _, s := range []string{"", "a", "abcdx", "abcbcdx", strings.Repeat("a", 1001), "b"} {
			same(t, re, want, s)
		}
	}
}

// A match takes only its own steps and no captures, however many threads
// earlier matches left in the pool of machines, which every pattern of the
// same size shares. Go's matcher walked them all at the start of each match
// and gave each room for the captures of the pattern: after a match that
// left 2 million threads, a match of 10 steps took 3 ms, and one on a
// pattern of 10 capture groups allocated 335 MB.
func TestMatchStringAfterFullPool(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector drops what the test puts into the pool")
	}
	// A collection would empty the pool.
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	defer runtime.GC()
	compile := func(p string) *Regexp {
		re, err := Compile(p)
		if err != nil {
			t.Fatal(err)
		}
		return re
	}
	optional := func(n int) string { return strings.Repeat(`(?:a?){1000}`, n) }
	fill := compile(`^(?:z|x` + optional(1000) + `)$`)
	cheap := compile(`^(?:z|x` + optional(10) + `)$`)
	groups := compile(`^(?:z|x` + strings.Repeat(`(a)`, 10) + optional(9) + `)$`)
	for _, re := range []*Regexp{fill, cheap, groups} {
		if machineOf(re, "z") != "nfa" || re.mpool != len(matchSize)-1 {
			t.Fatalf("%d instructions: the %s machine of pool %d, want the NFA of the last pool", len(re.prog.Inst), machineOf(re, "z"), re.mpool)
		}
	}
	if !fill.MatchString("xa") {
		t.Fatal("no match")
	}
	m := fill.get()
	threads := len(m.pool)
	fill.put(m)
	if threads < 1_000_000 {
		t.Fatalf("the pool holds %d threads, want a million", threads)
	}
	start := time.Now()
	for range 1000 {
		steps := &meter{refuseAfter: -1}
		if matched, ok := cheap.MatchStringCounted("z", steps); !matched || !ok || steps.total() != 10 {
			t.Fatalf("%v, %v after %d steps, want a match after 10", matched, ok, steps.total())
		}
	}
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Errorf("1,000 matches of 10 steps took %v after a match that left %d threads", took, threads)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if !groups.MatchString("z") {
		t.Fatal("no match")
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 4<<20 {
		t.Errorf("a match of 10 steps on a pattern of 10 groups allocated %d MB after a match that left %d threads", n>>20, threads)
	}
}

// MatchString counts too, but charges nothing.
func TestMatchStringWithoutMeter(t *testing.T) {
	re, err := Compile(`a{0,1000}$`)
	if err != nil {
		t.Fatal(err)
	}
	if !re.MatchString(strings.Repeat("a", 5000)) {
		t.Error("no match")
	}
	if got, ok := re.MatchStringCounted("b", nil); !got || !ok {
		t.Errorf("without a meter: %v, %v", got, ok)
	}
}
