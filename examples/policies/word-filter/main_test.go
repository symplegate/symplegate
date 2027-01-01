package main

import (
	"testing"

	"github.com/symplegate/symplegate/sdk/extproc/proctest"
	"github.com/symplegate/symplegate/sdk/policylog"
	"github.com/symplegate/symplegate/sdk/policylog/logtest"
)

// TestLog names all results that the policy can give, and has a case for each.
func TestLog(t *testing.T) {
	const config = `{"words": ["secret", "internal"]}`
	results := []policylog.Result{policylog.Passed, policylog.Rejected, policylog.Failed}
	proctest.Check(t, proctest.Service{Configure: configure}, results, []logtest.Case{
		{Name: "no word", Config: config, Body: "a letter " + logtest.Marker, Want: policylog.Pass("", nil)},
		{Name: "no body", Config: config, Want: policylog.Pass("", nil)},
		{Name: "a word", Config: config, Body: "an internal letter " + logtest.Marker, Want: policylog.Reject(400, "word_not_allowed", "", nil)},
		{Name: "compressed", Config: config, Headers: map[string]string{"content-encoding": "gzip"}, Body: logtest.Marker, Want: policylog.Reject(415, "media_type_unsupported", "", nil)},
		{Name: "a setting of another type", Config: `{"words": "secret"}`, Body: logtest.Marker, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
	})
}
