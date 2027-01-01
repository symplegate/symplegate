package main

import (
	"strings"
	"testing"

	"github.com/symplegate/symplegate/sdk/extproc/proctest"
	"github.com/symplegate/symplegate/sdk/policylog"
	"github.com/symplegate/symplegate/sdk/policylog/logtest"
)

// TestLog names all results that the policy can give, and has a case for each.
func TestLog(t *testing.T) {
	const config = `{"maxDepth": 2}`
	results := []policylog.Result{policylog.Passed, policylog.Rejected, policylog.Failed}
	proctest.Check(t, proctest.Service{Configure: configure}, results, []logtest.Case{
		{Name: "flat", Config: config, Body: `{"note": "` + logtest.Marker + `"}`, Want: policylog.Pass("", nil)},
		{Name: "no body", Config: config, Want: policylog.Pass("", nil)},
		{Name: "too deep", Config: config, Body: `{"a": [["` + logtest.Marker + `"]]}`, Want: policylog.Reject(400, "json_too_deep", "", nil)},
		{Name: "compressed", Config: config, Headers: map[string]string{"content-encoding": "gzip"}, Body: logtest.Marker, Want: policylog.Reject(415, "media_type_unsupported", "", nil)},
		{Name: "a setting of another type", Config: `{"maxDepth": "2"}`, Body: logtest.Marker, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
	})
}

func TestDepth(t *testing.T) {
	for body, want := range map[string]int{
		`1`:                       0,
		`{}`:                      1,
		`[{"a": []}, [1]]`:        3,
		`{"a": "[[[[", "b": {}}`:  2,
		`{"a": "\"[[[", "b": 1}`:  1,
		`{"a": "\\", "b": [[1]]}`: 3,
		`]]]][[[`:                 3,
		strings.Repeat("[", 9999): 9999,
	} {
		if got := depth([]byte(body)); got != want {
			t.Errorf("%.30s: depth %d, want %d", body, got, want)
		}
	}
}
