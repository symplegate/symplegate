//go:build !race

package oas

// raceEnabled is true under the race detector, which makes timings
// meaningless.
const raceEnabled = false
