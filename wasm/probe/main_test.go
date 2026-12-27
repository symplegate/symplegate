package main

import (
	"testing"

	"github.com/andreaseri/gatewright/internal/policylog"
	"github.com/andreaseri/gatewright/internal/policylog/logtest"
	"github.com/andreaseri/gatewright/wasm/policy/policytest"
)

func TestLog(t *testing.T) {
	mode := func(m string) map[string]string { return map[string]string{"x-mode": m, "x-marker": logtest.Marker} }
	var cases []logtest.Case
	for _, direction := range []string{"request", "response"} {
		for m, want := range map[string]policylog.Verdict{"": policylog.Pass("", nil), "reject": policylog.Reject(403, "no_contract", "", nil),
			"report": {Result: policylog.Reported}, "unchecked": {Result: policylog.Unchecked}, "fail": policylog.Fail(""), "panic": policylog.Fail(""), "badcode": policylog.Fail(""), "index": policylog.Fail("")} {
			c := logtest.Case{Name: direction + " " + m, Direction: direction, Headers: mode(m), Want: want}
			if want.Result == policylog.Failed {
				c.Effect = "denied"
			}
			cases = append(cases, c)
		}
	}
	policytest.Check(t, configure, []policylog.Result{policylog.Passed, policylog.Rejected, policylog.Reported, policylog.Unchecked, policylog.Failed}, cases)
}
