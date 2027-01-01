// Command country-allow-list is a Wasm policy. It passes only callers from the
// countries of its settings. The header x-country names the country: a proxy in
// front of the gateway sets it, and removes what the caller sent.
package main

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/symplegate/symplegate/sdk/policylog"
	"github.com/symplegate/symplegate/sdk/wasmpolicy"
)

// main stays empty: Envoy calls the module and never runs it as a program.
func main() {}

func init() { wasmpolicy.Register(configure) }

// configure reads the settings of one API or route. An error refuses them, and
// Envoy keeps the ones it has.
func configure(d *policylog.Document) (wasmpolicy.Policy, error) {
	settings := struct {
		Countries []string `json:"countries"`
		Reject    bool     `json:"reject"`
	}{Reject: true}
	if json.Unmarshal(d.Config, &settings) != nil {
		return wasmpolicy.Policy{}, errors.New("a setting has another type than in the definition")
	}
	check := func(m *wasmpolicy.Message) policylog.Verdict {
		sent := m.Headers("x-country")
		if len(sent) == 1 && slices.Contains(settings.Countries, sent[0]) {
			return policylog.Pass("", nil)
		}
		// The reason goes into the log, so it does not name the country.
		reason := "the country is not on the list"
		if len(sent) != 1 {
			reason = "the request does not name one country"
		}
		if !settings.Reject {
			return policylog.Report("country_not_allowed", reason, nil)
		}
		return policylog.Reject(403, "country_not_allowed", reason, nil)
	}
	return wasmpolicy.Policy{Request: check}, nil
}
