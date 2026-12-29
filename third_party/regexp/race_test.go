// Changed for gatewright: new.

//go:build race

package regexp

// raceEnabled is true under the race detector, which drops items that are
// put into a sync.Pool at random.
const raceEnabled = true
