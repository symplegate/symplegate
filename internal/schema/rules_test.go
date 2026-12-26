package schema

import (
	"testing"
)

func rulesOf(t *testing.T, text string) *Rules {
	t.Helper()
	cs, invalid := compileConfig(t, text)
	if cs == nil {
		t.Fatalf("%s: %v", text, invalid)
	}
	n := configNode(t, text)
	return cs.MergeRules(n, n, "s")
}

func TestRules(t *testing.T) {
	r := rulesOf(t, `{$defs: {n: {x-merge: min, default: 5}}, properties: {a: {type: integer, $ref: "#/$defs/n"}, b: {x-type: file, x-from: api.openapi}, c: {type: array, items: {x-type: cidr}, prefixItems: [{}]}, m: {allOf: [{properties: {d: {x-merge: override}}}, {patternProperties: {"^x": {}}, additionalProperties: {type: string}}, {additionalProperties: {x-merge: override}}]}}}`)
	a := r.Property("a")
	if loc, ok := a.Default(); a.Merge() != "min" || !ok || locKey(loc) != locKey([]string{"$defs", "n", "default"}) {
		t.Errorf("a: %q, default %q %t", a.Merge(), loc, ok)
	}
	b := r.Property("b")
	if _, ok := b.Default(); b.Merge() != "" || b.Type() != "file" || b.From() != "api.openapi" || ok {
		t.Errorf("b: %q %q %q %t", b.Merge(), b.Type(), b.From(), ok)
	}
	if c := r.Property("c"); c.Item(0).Type() != "" || c.Item(1).Type() != "cidr" {
		t.Errorf("c: %q %q", c.Item(0).Type(), c.Item(1).Type())
	}
	for name, want := range map[string]string{"d": "override", "other": "override", "x1": ""} {
		if got := r.Property("m").Property(name).Merge(); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if got := r.Names(); len(got) != 4 {
		t.Errorf("names: %q", got)
	}
	if rulesOf(t, `{properties: {a: {type: string, x-merge: min}}}`) != nil {
		t.Error("a configSchema with DEF_MERGE has rules")
	}
	for _, s := range []string{`true`, `false`, `{}`} {
		if r := rulesOf(t, s); r == nil || r.Property("a").Merge() != "" || len(r.Names()) > 0 {
			t.Errorf("%s: want every property locked", s)
		}
	}
}

func TestCompare(t *testing.T) {
	r := rulesOf(t, `{properties: {d: {type: string, x-type: duration, enum: [1m, 1s, 60s], x-merge: min}, e: {enum: [report, reject, report], x-merge: max}, n: {enum: [3, 1, 2], x-merge: min}, b: {enum: [true, false], x-merge: min}, i: {type: integer, x-merge: min}}}`)
	for _, c := range []struct {
		name, a, b string
		want       int
		ok         bool
	}{
		{"d", "1s", "1m", -1, true}, {"d", "60s", "1m", 0, true}, {"d", "1h", "1m", 1, true}, {"d", "x", "1m", 0, false}, {"d", "1m", "1", 0, false},
		{"e", "report", "reject", -1, true}, {"e", "reject", "report", 1, true}, {"e", "report", "report", 0, true}, {"e", "report", "other", 0, false}, {"e", "report", "true", 0, false},
		{"n", "1", "3", -1, true}, {"n", "1", "1.0", 0, true}, {"n", "1", "'3'", 0, false},
		{"b", "false", "true", -1, true}, {"b", "true", "false", 1, true}, {"b", "true", "true", 0, true}, {"b", "true", "x", 0, false},
		{"i", "9007199254740993", "9007199254740992", 1, true}, {"i", "0.1", "0.10000000000000000001", -1, true}, {"i", "1e3", "1_000", 0, true}, {"i", "0x10", "16", 0, true}, {"i", "null", "1", 0, false}, {"i", "[1]", "[1]", 0, false},
	} {
		got, ok := r.Property(c.name).Compare(configNode(t, c.a), configNode(t, c.b))
		if ok != c.ok || ok && got != c.want {
			t.Errorf("%s: %s and %s: %d %t, want %d %t", c.name, c.a, c.b, got, ok, c.want, c.ok)
		}
	}
}
