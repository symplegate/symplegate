package policylog

import (
	"strings"

	"github.com/symplegate/symplegate/sdk/internal/answer"
)

// Level is the level of a line, or the lowest one that a policy writes.
type Level string

// The levels, the most important first.
const (
	Error   Level = "error"
	Warning Level = "warning"
	Info    Level = "info"
	Debug   Level = "debug"
)

var rank = map[Level]int{Error: 0, Warning: 1, Info: 2, Debug: 3}

// Writes reports whether a policy with this level writes lines of level l.
func (limit Level) Writes(l Level) bool { return rank[l] <= rank[limit] }

// Valid reports whether l is one of the four levels.
func (l Level) Valid() bool { _, ok := rank[l]; return ok }

// Result says what a policy did with a request.
type Result string

const (
	Passed    Result = "passed"
	Rejected  Result = "rejected"
	Reported  Result = "reported"  // a violation that the policy only reports
	Unchecked Result = "unchecked" // the policy let the request pass without its check
	Failed    Result = "failed"    // the policy could not be applied
)

// Level returns the level of the line for a result.
func (r Result) Level() Level {
	switch r {
	case Passed:
		return Info
	case Failed:
		return Error
	}
	return Warning
}

// Verdict is what a policy hands to the frame that writes its line and
// answers for it. Message and Data say which rule decided and where, never a
// value of the request.
type Verdict struct {
	Result Result
	// Status and Code are the answer to the client if the policy rejects. A
	// violation that is only reported has the code of that answer. A failure
	// has 503 and policy_unavailable, or policy_overloaded if no memory became
	// free in time.
	Status  int
	Code    string
	Message string
	Data    any
}

// The values of the field effect: what became of a request that a policy
// could not check.
const (
	EffectDenied = "denied"
	EffectPassed = "passed"
)

// Pass lets the request go on.
func Pass(message string, data any) Verdict {
	return Verdict{Result: Passed, Message: message, Data: data}
}

// Reject answers the request. status is 400 to 599, and code has the form
// [a-z][a-z0-9_]{0,63}. Anything else is a failure of the policy, and the client
// gets 503.
func Reject(status int, code, message string, data any) Verdict {
	return Verdict{Result: Rejected, Status: status, Code: code, Message: message, Data: data}
}

// Report lets a request go on that breaks a rule. code is that of the answer
// that Reject would give, "" for none. A code of another form is left out of the
// line.
func Report(code, message string, data any) Verdict {
	return Verdict{Result: Reported, Code: code, Message: message, Data: data}
}

// Fail states why the policy could not be applied.
func Fail(message string) Verdict {
	return Verdict{Result: Failed, Status: answer.UnavailableStatus, Code: answer.UnavailableCode, Message: message}
}

// Checked returns the verdict that counts: only a rejection chooses its
// answer, and what is no valid verdict is a failure.
func (v Verdict) Checked() Verdict {
	switch v.Result {
	case Passed, Unchecked:
		v.Status, v.Code = 0, ""
		return v
	case Reported:
		v.Status = 0
		if !validCode(v.Code) {
			v.Code = ""
		}
		return v
	case Failed:
		v.Status = answer.UnavailableStatus
		if v.Code != answer.OverloadedCode {
			v.Code = answer.UnavailableCode
		}
		return v
	case Rejected:
		if v.Status >= 400 && v.Status <= 599 && validCode(v.Code) {
			return v
		}
		return Fail("the policy rejected without a valid status and code")
	}
	return Fail("the policy gave no result")
}

const (
	digits  = "0123456789"
	letters = "abcdefghijklmnopqrstuvwxyz"
)

// validCode reports whether a code has the form [a-z][a-z0-9_]{0,63}. It
// becomes the body of the answer, which selects the row of the error table.
func validCode(s string) bool {
	return s != "" && len(s) <= 64 && only(s[:1], letters) && only(s, letters+digits+"_")
}

// only reports whether s has no other characters than those of set.
func only(s, set string) bool { return strings.Trim(s, set) == "" }
