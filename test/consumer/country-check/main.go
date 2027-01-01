// Command country-check is a Wasm policy for the consumer check (spec 019). It
// passes only callers whose header x-country is on its list.
package main

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/symplegate/symplegate/sdk/policylog"
	"github.com/symplegate/symplegate/sdk/wasmpolicy"
)

func main() {}

func init() { wasmpolicy.Register(configure) }

func configure(d *policylog.Document) (wasmpolicy.Policy, error) {
	var config struct {
		Countries []string `json:"countries"`
	}
	if json.Unmarshal(d.Config, &config) != nil {
		return wasmpolicy.Policy{}, errors.New("countries is no list of strings")
	}
	return wasmpolicy.Policy{Request: func(m *wasmpolicy.Message) policylog.Verdict {
		sent := m.Headers("x-country")
		if len(sent) != 1 || !slices.Contains(config.Countries, sent[0]) {
			return policylog.Reject(403, "country_not_allowed", "the country is not on the list", nil)
		}
		return policylog.Pass("", nil)
	}}, nil
}
