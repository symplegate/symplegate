package logtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/symplegate/symplegate/sdk/internal/answer"
	"github.com/symplegate/symplegate/sdk/internal/logline"
	"github.com/symplegate/symplegate/sdk/policylog"
)

// sender is a policy that does what a case wants, with a change of its log
// and of its answer.
func sender(changed func(string) string, answered func(Answer) Answer) Send {
	return func(document []byte, c Case, r policylog.Request) ([]byte, Answer, error) {
		if c.Body != "" {
			return nil, Answer{}, errors.New("no body")
		}
		d := policylog.Document{}
		if err := json.Unmarshal(document, &d); err != nil {
			return nil, Answer{}, err
		}
		var out bytes.Buffer
		l := logline.Log{Context: d.Context, Type: "wasm", Runtime: "sha256:00", Now: time.Now, Write: func(_ policylog.Level, line []byte) {
			out.Write(line)
			out.WriteString("\n")
		}}
		l.Event(policylog.Debug, "config_loaded", "", nil)
		r.Direction = c.Direction
		l.Step(r, "a step", nil)
		v := c.Want.Checked()
		if v.Message == "" {
			v.Message = "a reason"
		}
		effect := ""
		if v.Result == policylog.Failed {
			effect = map[string]string{"deny": policylog.EffectDenied, "allow": policylog.EffectPassed}[d.Context.OnFailure]
		}
		l.Verdict(r, v, effect, time.Millisecond)
		answer := Answer{v.Status, v.Code}
		if v.Status == 0 || effect == policylog.EffectPassed {
			answer = Answer{}
		}
		return []byte(changed(out.String())), answered(answer), nil
	}
}

func same(s string) string   { return s }
func theirs(a Answer) Answer { return a }
func Test(t *testing.T)      { Check(t, results, cases, sender(same, theirs)) }

var results = []policylog.Result{policylog.Passed, policylog.Rejected, policylog.Reported, policylog.Unchecked, policylog.Failed}

var cases = []Case{
	{Name: "pass", Want: policylog.Pass("", nil)},
	{Name: "reject", Direction: "response", Want: policylog.Reject(403, "no_contract", "", nil)},
	{Name: "report", Want: policylog.Verdict{Result: policylog.Reported, Status: 400, Code: "request_invalid"}},
	{Name: "unchecked", Want: policylog.Verdict{Result: policylog.Unchecked}},
	{Name: "deny", Want: policylog.Fail(""), Effect: policylog.EffectDenied},
	{Name: "allow", Want: policylog.Fail(""), Effect: policylog.EffectPassed, OnFailure: "allow"},
	{Name: "overloaded", Want: policylog.Verdict{Result: policylog.Failed, Code: answer.OverloadedCode}, Effect: policylog.EffectDenied},
}

// Every rule of the log, broken once, is noticed.
func TestProblems(t *testing.T) {
	replace := func(old, new string) func(string) string {
		return func(s string) string { return strings.Replace(s, old, new, 1) }
	}
	last := func(s string) string { // the line of the verdict
		lines := strings.SplitAfter(strings.TrimSpace(s), "\n")
		return lines[len(lines)-1] + "\n"
	}
	reject, deny, pass := cases[1], cases[4], cases[0]
	for name, c := range map[string]struct {
		c       Case
		level   policylog.Level
		changed func(string) string
		answer  Answer
		want    string
	}{
		"value in the log":       {reject, "info", replace("a reason", "MARKER"), Answer{403, "no_contract"}, "holds a value"},
		"unknown field":          {reject, "info", replace(`"api"`, `"extra":1,"api"`), Answer{403, "no_contract"}, "no line of the form"},
		"no JSON":                {reject, "info", func(s string) string { return "panic: x\n" + s }, Answer{403, "no_contract"}, "no line of the form"},
		"above the level":        {pass, "warning", func(string) string { return last(debug(pass)) }, Answer{}, "a line of the level info at the level warning"},
		"two lines":              {reject, "info", func(s string) string { return s + s }, Answer{403, "no_contract"}, "2 lines for the message, want 1"},
		"no line":                {reject, "info", func(string) string { return "" }, Answer{403, "no_contract"}, "0 lines for the message, want 1"},
		"another result":         {reject, "info", replace(`"rejected"`, `"reported"`), Answer{403, "no_contract"}, "a wrong result"},
		"another level":          {reject, "info", replace(`"warning"`, `"error"`), Answer{403, "no_contract"}, "a wrong result"},
		"another effect":         {deny, "info", replace(`"denied"`, `"passed"`), Answer{503, "policy_unavailable"}, "a wrong result"},
		"no reason":              {reject, "info", replace(`"message":"a reason",`, ""), Answer{403, "no_contract"}, "gives no reason"},
		"no duration":            {reject, "info", replace(`,"durationMs":1`, ""), Answer{403, "no_contract"}, "durationMs is missing"},
		"no trace ID":            {reject, "info", replace(`"traceId":"4bf92f3577b34da6a3ce929d0e0e4736",`, ""), Answer{403, "no_contract"}, "traceId is missing"},
		"ID of a step":           {reject, "debug", replace(`"requestId":"1e639755-0000-4000-8000-000000000000",`, ""), Answer{403, "no_contract"}, "requestId is missing"},
		"another direction":      {reject, "info", replace(`"response"`, `"request"`), Answer{403, "no_contract"}, "wrong names, IDs or time"},
		"another form of time":   {reject, "info", replace(`Z","level"`, `+00:00","level"`), Answer{403, "no_contract"}, "wrong names, IDs or time"},
		"an event of its own":    {reject, "info", func(s string) string { return s + `{"level":"error","event":"request_seen"}` }, Answer{403, "no_contract"}, "no event of the spec"},
		"an empty line of JSON":  {reject, "error", func(s string) string { return s + "{}" }, Answer{403, "no_contract"}, "a line of the level "},
		"an unknown level":       {reject, "info", func(s string) string { return s + `{"level":"trace","event":"started"}` }, Answer{403, "no_contract"}, "a line of the level trace"},
		"a step above debug":     {reject, "debug", replace(`"debug","event":"policy_step"`, `"warning","event":"policy_step"`), Answer{403, "no_contract"}, "a step at the level warning"},
		"a step at info":         {reject, "info", func(s string) string { return s + `{"level":"debug","event":"policy_step"}` }, Answer{403, "no_contract"}, "a line of the level debug at the level info"},
		"config above the level": {reject, "info", func(s string) string { return s + `{"level":"debug","event":"config_loaded"}` }, Answer{403, "no_contract"}, "a line of the level debug at the level info"},
		"config_failed at error": {reject, "error", func(s string) string { return s + `{"level":"warning","event":"config_failed"}` }, Answer{403, "no_contract"}, "a line of the level warning at the level error"},
		"no runtime":             {reject, "info", replace(`"runtime":"sha256:00"`, `"runtime":""`), Answer{403, "no_contract"}, "wrong names, IDs or time"},
		"answer to a report":     {cases[2], "info", same, Answer{0, "request_invalid"}, "the answer is {0 request_invalid}, want {0 }"},
		"another answer":         {reject, "info", same, Answer{403, "x"}, "the answer is {403 x}, want {403 no_contract}"},
		"no answer":              {deny, "info", same, Answer{}, "the answer is {0 }, want {503 policy_unavailable}"},
		"answer to what passed":  {pass, "info", same, Answer{503, "policy_unavailable"}, "the answer is"},
		"a code left out":        {Case{Want: policylog.Report("Request-Invalid", "", nil)}, "info", same, Answer{}, "leaves out the code"},
		"cannot be sent":         {Case{Body: "x"}, "info", same, Answer{}, "the case cannot be sent: no body"},
		"configuration":          {Case{Config: "{"}, "info", same, Answer{}, "the configuration is no JSON"},
	} {
		got := c.c.problems(c.level, sender(c.changed, func(Answer) Answer { return c.answer }))
		if !slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, c.want) }) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
	// A line of the service is not held to the level of the case.
	for _, event := range []string{"started", "document_loaded", "document_failed", "certificates_loaded", "certificates_failed", "handshake_failed", "stopped"} {
		line := `{"level":"info","event":"` + event + `"}` + "\n"
		for _, p := range reject.problems("error", sender(func(s string) string { return s + line }, theirs)) {
			t.Errorf("%s at the level error: %s", event, p)
		}
	}
	// Any other value of a field that the case fixes is noticed.
	for _, field := range []string{`"gateway":"main"`, `"environment":"test"`, `"group":"billing"`, `"api":"billing:invoices"`, `"type":"wasm"`, `"policy":"tested"`, `"version":"1.2.3"`, `"id":"instance"`, `"route":"billing:invoices default"`, `"traceId":"4bf92f3577b34da6a3ce929d0e0e4736"`,
		`"requestId":"1e639755-0000-4000-8000-000000000000"`, `"correlationId":"1e639755-0000-4000-8000-000000000000"`, `"code":"no_contract"`, `"status":403`} {
		name, _, _ := strings.Cut(field, ":")
		other := name + `:"other"`
		if name == `"status"` {
			other = name + ":404"
		}
		if got := reject.problems("info", sender(replace(field, other), theirs)); len(got) != 1 || !strings.Contains(got[0], other) {
			t.Errorf("%s: got %q", other, got)
		}
	}
	if got := missing(results, cases[:4]); !slices.Equal(got, []policylog.Result{policylog.Failed}) {
		t.Errorf("results without a case: %v", got)
	}
}

// debug returns all lines of a case.
func debug(c Case) string {
	c.Direction = "request"
	d, _ := json.Marshal(policylog.Document{Context: policylog.Context{LogLevel: policylog.Debug}, Config: json.RawMessage("{}")})
	log, _, _ := sender(same, theirs)(d, c, policylog.Request{})
	return string(log)
}
