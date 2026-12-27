package policytest

import (
	"errors"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/policylog"
	"github.com/andreaseri/gatewright/internal/policylog/logtest"
	"github.com/andreaseri/gatewright/wasm/policy"
)

// The sender refuses what a gateway would never hand to a policy, instead of
// testing something else.
func TestSenderRefuses(t *testing.T) {
	broken := func(*policylog.Document) (policy.Policy, error) { return policy.Policy{}, errors.New("no document") }
	passes := func(*policylog.Document) (policy.Policy, error) {
		return policy.Policy{Request: func(*policy.Message) policylog.Verdict { return policylog.Pass("", nil) }}, nil
	}
	document := []byte(`{"config":{},"context":{"definition":"tested@1.0.0","directions":["request"],"logLevel":"info"}}`)
	for _, c := range []struct {
		configure policy.Configure
		c         logtest.Case
		want      string
	}{
		{passes, logtest.Case{Direction: "request"}, ""},
		{passes, logtest.Case{Direction: "request", Body: "x"}, "a Wasm policy does not read bodies"},
		{broken, logtest.Case{Direction: "request"}, "the policy does not start: "},
	} {
		_, _, err := sender(c.configure)(document, c.c, policylog.Request{})
		if (err == nil) != (c.want == "") || err != nil && !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%+v: got %v, want %q", c.c, err, c.want)
		}
	}
}
