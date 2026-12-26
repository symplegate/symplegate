//go:build !race

package schema

// raceEnabled is true under the race detector, which makes timings
// meaningless.
const raceEnabled = false
