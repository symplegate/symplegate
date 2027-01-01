// This file is new for symplegate; see third_party/README.md.

package regexp

// Meter takes the steps of a match: Charge counts them and reports whether
// the match may go on. It is an alias, so that a package can name the same
// interface without importing this one.
type Meter = interface{ Charge(steps int) bool }

// batch is the number of steps that a match charges at once.
const batch = 1024

// steps counts the steps of one match. It charges them to its meter in
// batches of batch steps, and the rest when the match ends, so that the
// same pattern and string charge the same steps each time. Without a meter
// it only counts.
type steps struct {
	meter   Meter
	n       int  // the steps since the last charge
	stopped bool // the meter refused a charge
}

// step counts one step and reports whether the match may go on.
func (c *steps) step() bool {
	if c.n++; c.n >= batch {
		c.charge()
	}
	return !c.stopped
}

// scanBytes is the number of bytes that a search for the literal prefix of
// a pattern, or a comparison with it, reads for one step. Such a search
// skips the bytes before the prefix without a step of a machine, and took
// up to 1.3 ns a byte, a step 2.2 to 8 ns (tested, 2026-12-29, Apple M4).
const scanBytes = 4

// scan counts a search for the literal prefix, or a comparison with it,
// that read bytes: one step for each scanBytes begun. It reports whether
// the match may go on, and charges in batches as step does.
func (c *steps) scan(bytes int) bool {
	for n := (bytes + scanBytes - 1) / scanBytes; n > 0 && !c.stopped; {
		k := min(n, batch-c.n)
		c.n += k
		n -= k
		if c.n >= batch {
			c.charge()
		}
	}
	return !c.stopped
}

// searched gives the bytes that a search for the literal prefix of re read
// in i from pos: up to the prefix and the prefix where it found one at
// advance, else the rest of the string.
func searched(re *Regexp, i input, pos, advance int) int {
	if advance < 0 {
		return len(i.(*inputString).str) - pos
	}
	return advance + len(re.prefix)
}

// charge charges the steps counted since the last charge.
func (c *steps) charge() {
	n := c.n
	c.n = 0
	if c.meter != nil && !c.stopped && !c.meter.Charge(n) {
		c.stopped = true
	}
}
