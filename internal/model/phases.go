package model

import "slices"

// The two directions of a policy (spec 001, PolicyDefinition).
const (
	Request  = "request"
	Response = "response"
)

// phases are the phases of each direction, in the order they run.
var phases = map[string][]string{
	Request:  {"pre-auth", "auth", "post-auth", "custom", "pre-upstream"},
	Response: {"post-upstream", "custom", "pre-client"},
}

// Phases returns the phases of a direction in the order they run, nil for
// an unknown direction.
func Phases(direction string) []string { return slices.Clone(phases[direction]) }

// PhaseExists reports whether a phase exists for a direction.
func PhaseExists(direction, phase string) bool { return slices.Contains(phases[direction], phase) }
