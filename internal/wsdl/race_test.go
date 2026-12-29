//go:build race

package wsdl

// raceEnabled is true under the race detector. Tests that compile large
// schemas skip then: the detector makes them ten times slower.
const raceEnabled = true
