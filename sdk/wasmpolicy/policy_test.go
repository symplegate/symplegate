package wasmpolicy_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/sdk/internal/logline"
	"github.com/symplegate/symplegate/sdk/policylog"
	"github.com/symplegate/symplegate/sdk/wasmpolicy"
	"github.com/symplegate/symplegate/sdk/wasmpolicy/policytest"
)

// document returns a document for an instance with some directions.
func document(t *testing.T, level policylog.Level, directions ...string) []byte {
	t.Helper()
	out, err := json.Marshal(policylog.Document{Config: json.RawMessage(`{"a":"MARKER"}`), Context: policylog.Context{
		Gateway: "main", Environment: "test", Group: "g", API: "g:a", Definition: "tested@1.2.3", ID: "tested", Directions: directions, LogLevel: level}})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func handler(h wasmpolicy.Handler) wasmpolicy.Configure {
	return func(*policylog.Document) (wasmpolicy.Policy, error) {
		return wasmpolicy.Policy{Request: h, Response: h, Identifies: true}, nil
	}
}

func pass(*wasmpolicy.Message) policylog.Verdict { return policylog.Pass("", nil) }

func lines(t *testing.T, h *policytest.Host) []logline.Line {
	t.Helper()
	var out []logline.Line
	for _, text := range strings.Split(h.Lines(), "\n") {
		if text == "" {
			continue
		}
		line := logline.Line{}
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			t.Errorf("%v in %s", err, text)
		}
		out = append(out, line)
	}
	return out
}

// An instance that cannot do its work does not start, and says why without a
// value of its document.
func TestStart(t *testing.T) {
	both := document(t, "error", "request", "response")
	for name, c := range map[string]struct {
		configure wasmpolicy.Configure
		document  []byte
		want      string
	}{
		"no document":       {handler(pass), nil, "the document is none of spg"},
		"no JSON":           {handler(pass), []byte(`{"config":MARKER}`), "the document is none of spg"},
		"another document":  {handler(pass), []byte(`{"a":"MARKER"}`), "the document is none of spg"},
		"unknown level":     {handler(pass), document(t, "trace", "request"), "the document is none of spg"},
		"no direction":      {handler(pass), document(t, "error"), "the document is none of spg"},
		"unknown direction": {handler(pass), document(t, "error", "request", "MARKER"), "the module does not know a direction of the document"},
		"refused": {func(*policylog.Document) (wasmpolicy.Policy, error) {
			return wasmpolicy.Policy{}, errors.New("no document of the API")
		}, both, "no document of the API"},
		"crash":             {func(d *policylog.Document) (wasmpolicy.Policy, error) { panic(string(d.Config)) }, both, "internal error: string"},
		"no response":       {func(*policylog.Document) (wasmpolicy.Policy, error) { return wasmpolicy.Policy{Request: pass}, nil }, both, "the module does not act on the response"},
		"no request":        {func(*policylog.Document) (wasmpolicy.Policy, error) { return wasmpolicy.Policy{Response: pass}, nil }, both, "the module does not act on the request"},
		"no handler at all": {func(*policylog.Document) (wasmpolicy.Policy, error) { return wasmpolicy.Policy{}, nil }, document(t, "error", "response"), "the module does not act on the response"},
	} {
		h := policytest.Start(c.configure, c.document, policylog.Request{})
		got := lines(t, h)
		if h.Started() || len(got) != 1 || got[0].Event != "config_failed" || got[0].Level != "error" || got[0].Message != c.want {
			t.Errorf("%s: started %v, lines %+v, want %s", name, h.Started(), got, c.want)
		}
		if strings.Contains(h.Lines(), "MARKER") {
			t.Errorf("%s: a value of the document is in the log: %s", name, h.Lines())
		}
		h.Close()
	}
}

// A policy starts with the document of a newer spg.
func TestUnknownFields(t *testing.T) {
	h := policytest.Start(handler(pass), []byte(`{"new":1,"config":{},"context":{"new":{},"definition":"tested@1.2.3","directions":["request"],"logLevel":"info"}}`), policylog.Request{})
	defer h.Close()
	if !h.Started() {
		t.Errorf("it does not start: %s", h.Lines())
	}
}

// The lines have the IDs of the client, and Envoy gets a line of the level
// debug at its own level info.
func TestIDs(t *testing.T) {
	h := policytest.Start(handler(pass), document(t, "debug", "request", "response"), policylog.Request{RequestID: "r-1", CorrelationID: "order-4711"})
	defer h.Close()
	id := h.InitializeHttpContext()
	h.CallOnRequestHeaders(id, nil, true)
	h.CallOnResponseHeaders(id, nil, true)
	got := lines(t, h)
	if len(got) != 3 || len(h.GetInfoLogs()) != 3 || got[0].Type != "wasm" {
		t.Fatalf("%d lines at info, all lines %+v", len(h.GetInfoLogs()), got)
	}
	for _, l := range got[1:] {
		if l.CorrelationID != "order-4711" || l.RequestID != "r-1" {
			t.Errorf("wrong IDs: %+v", l)
		}
	}
}

// A handler that the directions do not need is no reason to refuse, and the
// line of the start is there only at the level debug.
func TestStarted(t *testing.T) {
	for level, want := range map[policylog.Level]int{"error": 0, "warning": 0, "info": 0, "debug": 1} {
		h := policytest.Start(handler(pass), document(t, level, "request"), policylog.Request{})
		got := lines(t, h)
		if !h.Started() || len(got) != want || want > 0 && (got[0].Event != "config_loaded" || got[0].Level != "debug" || got[0].Policy != "tested" || got[0].Runtime != "sha256:0000") {
			t.Errorf("level %s: started %v, lines %+v", level, h.Started(), got)
		}
		h.Close()
	}
}

// Envoy calls a module in both directions, whatever the instance is for, and
// passes the answer of a policy through its callback for the response.
func TestDirections(t *testing.T) {
	reject := func(*wasmpolicy.Message) policylog.Verdict {
		return policylog.Reject(403, "no_contract", "a reason", nil)
	}
	for _, c := range []struct {
		directions []string
		h          wasmpolicy.Handler
		want       string
	}{
		{[]string{"request"}, pass, "request"},
		{[]string{"response"}, pass, "response"},
		{[]string{"request", "response"}, pass, "request response"},
		{[]string{"request", "response"}, reject, "request"},
		{[]string{"response"}, reject, "response"},
	} {
		h := policytest.Start(handler(c.h), document(t, "info", c.directions...), policylog.Request{})
		id := h.InitializeHttpContext()
		h.CallOnRequestHeaders(id, nil, true)
		h.CallOnResponseHeaders(id, nil, true)
		var got []string
		for _, l := range lines(t, h) {
			got = append(got, l.Direction)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%v: lines for %v, want %s", c.directions, got, c.want)
		}
		h.Close()
	}
}

// The client of a request is stated once. What another policy set in front is
// not taken, and the module makes both properties read-only.
func TestIdentify(t *testing.T) {
	identify := func(m *wasmpolicy.Message) policylog.Verdict {
		m.Identify("orders-app", "gold")
		return policylog.Pass("", nil)
	}
	for name, c := range map[string]struct {
		configure wasmpolicy.Configure
		set       string // by a policy in front
		plan      string
		want      string // the message of the failure, empty for none
	}{
		"first":          {handler(identify), "", "gold", ""},
		"client is set":  {handler(identify), "client_id", "", "another policy has already set client_id"},
		"plan is set":    {handler(identify), "plan", "x", "another policy has already set plan"},
		"not declared":   {func(*policylog.Document) (wasmpolicy.Policy, error) { return wasmpolicy.Policy{Request: identify}, nil }, "", "", "the module does not declare that it identifies clients"},
		"no client":      {handler(func(m *wasmpolicy.Message) policylog.Verdict { m.Identify("", "gold"); return policylog.Pass("", nil) }), "", "", "client_id cannot be set"},
		"without a plan": {handler(func(m *wasmpolicy.Message) policylog.Verdict { m.Identify("a", ""); return policylog.Pass("", nil) }), "", "", "plan cannot be set"},
		"twice":          {handler(func(m *wasmpolicy.Message) policylog.Verdict { m.Identify("a", "b"); return identify(m) }), "", "b", "another policy has already set client_id"},
	} {
		h := policytest.Start(c.configure, document(t, "info", "request"), policylog.Request{})
		if c.set != "" {
			if err := h.SetProperty([]string{c.set}, []byte("x")); err != nil {
				t.Fatal(err)
			}
		}
		id := h.InitializeHttpContext()
		h.CallOnRequestHeaders(id, nil, true)
		line := lines(t, h)[0]
		sent := h.GetSentLocalResponse(id)
		if c.want == "" {
			if line.Result != "passed" || line.ClientID != "orders-app" || line.Plan != "gold" || sent != nil {
				t.Errorf("%s: %+v, answer %+v", name, line, sent)
			}
		} else if line.Result != "failed" || line.Message != c.want || line.Effect != "denied" || sent == nil || sent.StatusCode != 503 || string(sent.Data) != "policy_unavailable" {
			t.Errorf("%s: %+v, answer %+v, want %s", name, line, sent, c.want)
		}
		if plan, _ := h.GetProperty([]string{"plan"}); string(plan) != c.plan {
			t.Errorf("%s: the plan is %q", name, plan)
		}
		want := [][]byte{append([]byte{10, 9}, "client_id\x10\x01"...), append([]byte{10, 4}, "plan\x10\x01"...)}
		if name == "not declared" {
			want = nil
		}
		if !slices.EqualFunc(h.Declared, want, slices.Equal) {
			t.Errorf("%s: declared %q", name, h.Declared)
		}
		h.Close()
	}
}

// Headers are those of the message in its direction.
func TestHeaders(t *testing.T) {
	var got []string
	h := policytest.Start(handler(func(m *wasmpolicy.Message) policylog.Verdict {
		got = append(got, m.Header("x-a"), m.Header("x-none"))
		m.RemoveHeader("x-a")
		got = append(got, m.Header("x-a"), m.Header("x-b"), strings.Join(m.Headers("X-B"), ","))
		if m.Headers("x-none") != nil {
			t.Error("a header that is not there has values")
		}
		return policylog.Pass("", nil)
	}), document(t, "info", "request", "response"), policylog.Request{})
	defer h.Close()
	id := h.InitializeHttpContext()
	h.CallOnRequestHeaders(id, [][2]string{{"x-a", "1"}, {"x-b", "1"}, {"x-b", "3"}}, true)
	h.CallOnResponseHeaders(id, [][2]string{{"x-a", "2"}, {"x-b", "2"}, {"x-b", "3"}}, true)
	if !slices.Equal(got, []string{"1", "", "", "1", "1,3", "2", "", "", "2", "2,3"}) || len(h.GetCurrentRequestHeaders(id)) != 2 || len(h.GetCurrentResponseHeaders(id)) != 2 {
		t.Errorf("got %q, left %v and %v", got, h.GetCurrentRequestHeaders(id), h.GetCurrentResponseHeaders(id))
	}
}
