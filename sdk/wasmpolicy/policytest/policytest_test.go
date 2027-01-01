package policytest

import (
	"errors"
	"strings"
	"testing"

	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm"

	"github.com/andreaseri/gatewright/sdk/policylog"
	"github.com/andreaseri/gatewright/sdk/policylog/logtest"
	"github.com/andreaseri/gatewright/sdk/wasmpolicy"
)

// The sender refuses what a gateway would never hand to a policy, instead of
// testing something else.
func TestSenderRefuses(t *testing.T) {
	broken := func(*policylog.Document) (wasmpolicy.Policy, error) {
		return wasmpolicy.Policy{}, errors.New("no document")
	}
	starts := func(*policylog.Document) (wasmpolicy.Policy, error) { return wasmpolicy.Policy{Request: passes}, nil }
	document := []byte(`{"config":{},"context":{"definition":"tested@1.0.0","directions":["request"],"logLevel":"info"}}`)
	for _, c := range []struct {
		configure wasmpolicy.Configure
		c         logtest.Case
		want      string
	}{
		{starts, logtest.Case{Direction: "request"}, ""},
		{starts, logtest.Case{Direction: "request", Body: "x"}, "a Wasm policy does not read bodies"},
		{broken, logtest.Case{Direction: "request"}, "the policy does not start: "},
	} {
		_, _, err := sender(native(c.configure))(document, c.c, policylog.Request{})
		if (err == nil) != (c.want == "") || err != nil && !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%+v: got %v, want %q", c.c, err, c.want)
		}
	}
}

// A policy that logs a header of the client is found, whichever it is.
func TestSenderMarksHeaders(t *testing.T) {
	document := []byte(`{"config":{},"context":{"definition":"tested@1.0.0","directions":["request","response"],"logLevel":"info"}}`)
	r := policylog.Request{RequestID: "r-1", CorrelationID: logtest.Marker, Traceparent: "00-" + logtest.Marker}
	for _, name := range []string{":path", ":authority", "x-correlation-id", "traceparent", "cookie", "x-other"} {
		log, _, err := sender(native(func(*policylog.Document) (wasmpolicy.Policy, error) {
			return wasmpolicy.Policy{Request: func(m *wasmpolicy.Message) policylog.Verdict { return policylog.Pass(m.Header(name), nil) }, Response: passes}, nil
		}))(document, logtest.Case{Direction: "request"}, r)
		if err != nil || !strings.Contains(string(log), "MARKER") {
			t.Errorf("%s: %v, no marker in %s", name, err, log)
		}
	}
}

// Behind Envoy, a policy no longer finds the headers of the request when the
// response passes.
func TestSenderTakesRequestAway(t *testing.T) {
	document := []byte(`{"config":{},"context":{"definition":"tested@1.0.0","directions":["response"],"logLevel":"info"}}`)
	found := "not called"
	_, _, err := sender(native(func(*policylog.Document) (wasmpolicy.Policy, error) {
		return wasmpolicy.Policy{Response: func(*wasmpolicy.Message) policylog.Verdict {
			found, _ = proxywasm.GetHttpRequestHeader("x-mode")
			return policylog.Pass("", nil)
		}}, nil
	}))(document, logtest.Case{Direction: "response", Headers: map[string]string{"x-mode": "x"}}, policylog.Request{})
	if err != nil || found != "" {
		t.Errorf("%v, the policy found %q", err, found)
	}
}

// The client of the request reaches the policy and the line, as behind the policy
// that identifies it.
func TestStartSetsTheClient(t *testing.T) {
	document := []byte(`{"config":{},"context":{"definition":"tested@1.0.0","directions":["request"],"logLevel":"info"}}`)
	h := Start(func(*policylog.Document) (wasmpolicy.Policy, error) { return wasmpolicy.Policy{Request: passes}, nil }, document, policylog.Request{ClientID: "client-a", Plan: "gold"})
	defer h.Close()
	h.CallOnRequestHeaders(h.InitializeHttpContext(), [][2]string{{":path", "/"}}, true)
	if got := h.Lines(); !h.Started() || !strings.Contains(got, `"clientId":"client-a","plan":"gold"`) {
		t.Errorf("started %v, lines %s", h.Started(), got)
	}
}

func passes(*wasmpolicy.Message) policylog.Verdict { return policylog.Pass("", nil) }
