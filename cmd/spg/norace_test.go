//go:build !race

package main

// raceEnabled is true under the race detector, which makes timings
// meaningless.
const raceEnabled = false
