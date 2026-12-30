//go:build !race

package oasload

// raceEnabled is true under the race detector, which makes timings
// meaningless.
const raceEnabled = false
