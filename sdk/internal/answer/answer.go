// Package answer names the answer to a request that a policy could not check
// (spec 003, Error format). policylog and the frames use it. No author needs
// the names: policylog.Fail returns the answer.
package answer

const (
	UnavailableStatus = 503
	UnavailableCode   = "policy_unavailable"
	OverloadedCode    = "policy_overloaded" // no memory became free in time
)
