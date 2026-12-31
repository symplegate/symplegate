package main

import (
	"testing"

	"github.com/andreaseri/gatewright/sdk/extproc/proctest"
	"github.com/andreaseri/gatewright/sdk/policylog"
	"github.com/andreaseri/gatewright/sdk/policylog/logtest"
)

func TestLog(t *testing.T) {
	proctest.Check(t, proctest.Service{Configure: configure}, []policylog.Result{policylog.Passed, policylog.Rejected, policylog.Reported, policylog.Failed}, []logtest.Case{
		{Name: "no word", Config: `{"words": ["secret"]}`, Body: "a letter " + logtest.Marker, Want: policylog.Pass("", nil)},
		{Name: "a word", Config: `{"words": ["secret"]}`, Body: "a secret " + logtest.Marker, Want: policylog.Reject(400, "word_not_allowed", "", nil)},
		{Name: "a word in report mode", Config: `{"words": ["secret"], "mode": "report"}`, Body: "a secret " + logtest.Marker, Want: policylog.Report("word_not_allowed", "", nil)},
		{Name: "a refused setting", Config: `{"words": "secret"}`, Body: logtest.Marker, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
	})
}
