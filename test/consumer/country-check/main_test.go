package main

import (
	"testing"

	"github.com/andreaseri/gatewright/sdk/policylog"
	"github.com/andreaseri/gatewright/sdk/policylog/logtest"
	"github.com/andreaseri/gatewright/sdk/wasmpolicy/policytest"
)

func TestLog(t *testing.T) {
	const config = `{"countries": ["DE", "AT"]}`
	from := func(country string) map[string]string { return map[string]string{"x-country": country} }
	rejected := policylog.Reject(403, "country_not_allowed", "", nil)
	policytest.Check(t, configure, []policylog.Result{policylog.Passed, policylog.Rejected}, []logtest.Case{
		{Name: "a country of the list", Config: config, Headers: from("DE"), Want: policylog.Pass("", nil)},
		{Name: "another country", Config: config, Headers: from(logtest.Marker), Want: rejected},
		{Name: "no country", Config: config, Want: rejected},
	})
}

func TestStart(t *testing.T) {
	for config, want := range map[string]bool{`{"countries": ["DE"]}`: true, `{"countries": "DE"}`: false} {
		host := policytest.Start(configure, []byte(`{"config": `+config+`, "context": {"directions": ["request"], "logLevel": "info"}}`), policylog.Request{})
		if host.Started() != want {
			t.Errorf("%s: started %v, want %v\n%s", config, host.Started(), want, host.Lines())
		}
		host.Close()
	}
}
