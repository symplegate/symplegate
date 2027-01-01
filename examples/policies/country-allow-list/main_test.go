package main

import (
	"testing"

	"github.com/symplegate/symplegate/sdk/policylog"
	"github.com/symplegate/symplegate/sdk/policylog/logtest"
	"github.com/symplegate/symplegate/sdk/wasmpolicy/policytest"
)

// results are all that the policy can give. The log test wants a case for each.
var results = []policylog.Result{policylog.Passed, policylog.Rejected, policylog.Reported}

func cases() []logtest.Case {
	const config, logs = `{"countries": ["AT", "DE"], "reject": true}`, `{"countries": ["AT", "DE"], "reject": false}`
	from := func(country string) map[string]string { return map[string]string{"x-country": country} }
	rejected := policylog.Reject(403, "country_not_allowed", "", nil)
	return []logtest.Case{
		{Name: "a country of the list", Config: config, Headers: from("DE"), Want: policylog.Pass("", nil)},
		{Name: "another country", Config: config, Headers: from(logtest.Marker), Want: rejected},
		{Name: "no country", Config: config, Want: rejected},
		{Name: "another country, only logged", Config: logs, Headers: from(logtest.Marker), Want: policylog.Report("country_not_allowed", "", nil)},
	}
}

// TestLog runs the Go code of the policy.
func TestLog(t *testing.T) { policytest.Check(t, configure, results, cases()) }

// TestFile runs the file that Envoy loads. build.sh builds it first.
func TestFile(t *testing.T) { policytest.CheckWasm(t, "policy.wasm", results, cases()) }

func TestSettings(t *testing.T) {
	for config, want := range map[string]bool{`{"countries": ["DE"]}`: true, `{"countries": "DE"}`: false} {
		host := policytest.Start(configure, []byte(`{"config": `+config+`, "context": {"directions": ["request"], "logLevel": "info"}}`), policylog.Request{})
		if host.Started() != want {
			t.Errorf("%s: started %v, want %v\n%s", config, host.Started(), want, host.Lines())
		}
		host.Close()
	}
}
