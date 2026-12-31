package policylog

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLevelValid(t *testing.T) {
	if Level("trace").Valid() || Level("").Valid() || !Error.Valid() {
		t.Error("wrong levels are valid")
	}
}

func TestChecked(t *testing.T) {
	const invalid, none = "the policy rejected without a valid status and code", "the policy gave no result"
	code := strings.Repeat("a", 64)
	for _, c := range []struct{ in, want Verdict }{
		{Pass("m", 1), Pass("m", 1)},
		{Verdict{Result: Passed, Status: 403, Code: "x"}, Pass("", nil)},
		{Report("request_invalid", "m", 1), Verdict{Result: Reported, Code: "request_invalid", Message: "m", Data: 1}},
		{Verdict{Result: Reported, Status: 200}, Verdict{Result: Reported}},
		{Verdict{Result: Reported, Status: 400, Code: "request_invalid"}, Verdict{Result: Reported, Code: "request_invalid"}},
		{Verdict{Result: Reported, Code: "No Code"}, Verdict{Result: Reported}},
		{Verdict{Result: Unchecked, Code: "x"}, Verdict{Result: Unchecked}},
		{Reject(400, code, "m", 1), Reject(400, code, "m", 1)},
		{Reject(599, "a_9", "", nil), Reject(599, "a_9", "", nil)},
		{Reject(399, "a", "", nil), Fail(invalid)},
		{Reject(600, "a", "", nil), Fail(invalid)},
		{Reject(200, "a", "", nil), Fail(invalid)},
		{Reject(403, "No Contract", "secret", "secret"), Fail(invalid)},
		{Reject(403, "9a", "", nil), Fail(invalid)},
		{Reject(403, "_a", "", nil), Fail(invalid)},
		{Reject(403, "", "", nil), Fail(invalid)},
		{Reject(403, code+"a", "", nil), Fail(invalid)},
		{Fail("m"), Verdict{Result: Failed, Status: 503, Code: "policy_unavailable", Message: "m"}},
		{Verdict{Result: Failed, Message: "m"}, Fail("m")},
		{Verdict{Result: Failed, Code: "policy_overloaded", Message: "m"}, Verdict{Result: Failed, Status: 503, Code: "policy_overloaded", Message: "m"}},
		{Verdict{Result: Failed, Status: 400, Code: "x", Message: "m"}, Fail("m")},
		{Verdict{}, Fail(none)},
		{Verdict{Result: "ok"}, Fail(none)},
	} {
		if got := c.in.Checked(); got != c.want {
			t.Errorf("%+v gives %+v, want %+v", c.in, got, c.want)
		}
	}
}

// An API without contracts, and a client without a secret, are in a document;
// what the definition does not need is not.
func TestEmptyLists(t *testing.T) {
	for want, contracts := range map[string][]Contract{
		`"config":{}}`:                               nil,
		`"config":{},"contracts":[]}`:                {},
		`"plan":"","status":""}]}`:                   {{}},
		`"plan":"","status":"","secretHashes":[]}]}`: {{SecretHashes: []string{}}},
	} {
		got, err := json.Marshal(Document{Config: json.RawMessage("{}"), Contracts: contracts})
		if err != nil || !strings.HasSuffix(string(got), want) {
			t.Errorf("%v: got %s, want it to end with %s", err, got, want)
		}
	}
}

// A policy starts with a document of a newer gwr.
func TestUnknownFields(t *testing.T) {
	d := Document{}
	if err := json.Unmarshal([]byte(`{"new":1,"context":{"new":{},"logLevel":"info","maxRequestBytes":20971520},"config":{"a":[1]},"contracts":[{"clientId":"x","new":1}]}`), &d); err != nil {
		t.Fatal(err)
	}
	if d.Context.MaxRequestBytes != 20<<20 || string(d.Config) != `{"a":[1]}` || d.Contracts[0].ClientID != "x" {
		t.Errorf("got %+v", d)
	}
}
