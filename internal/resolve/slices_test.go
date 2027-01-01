package resolve

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// rateLimitDefinition is an spg-rate-limit that needs burst for hours.
const rateLimitDefinition = `--- platform/definitions/rate.yaml
` + header + `kind: PolicyDefinition
metadata: { name: spg-rate-limit, version: 1.0.0 }
spec:
  interface:
    category: traffic
    directions: [request]
    capabilities: []
    configSchema:
      properties:
        requests: { type: integer, x-merge: min }
        per: { type: string, x-type: duration, default: 1s }
        burst: { type: integer }
        by: { type: object, properties: { header: { type: string, default: x-key }, own: { type: string } }, default: {} }
        token: { x-type: credential }
        spec: { type: string, x-type: file, x-from: api.openapi }
      required: [requests]
      additionalProperties: false
      if: { properties: { per: { const: 1h } } }
      then: { required: [burst] }
  implementation: { type: wasm, image: registry.internal/policy:1.0.0, digest: sha256:0000000000000000000000000000000000000000000000000000000000000000 }
`

func contractFile(name, spec string) string {
	return "--- groups/billing/contracts/" + name + ".yaml\n" + header + "kind: Contract\nspec:\n" + spec
}

// allOf returns the APIs of the variant that are resolved.
func allOf(r *Resolver) []*API {
	var out []*API
	for _, path := range slices.Sorted(maps.Keys(r.ix.Groups)) {
		g := r.ix.Groups[path]
		for _, name := range slices.Sorted(maps.Keys(g.APIs.V)) {
			if a := g.APIs.V[name]; Resolvable(r.ix, g, a) {
				out = append(out, &API{Group: g, API: a})
			}
		}
	}
	return out
}

// contracts writes the contracts of an API: client, clientId, credential,
// plan and effective rate limit.
func contracts(a *API) []string {
	var out []string
	for _, c := range a.Contracts {
		line := c.Client.V + " " + c.ClientID + " " + c.Credential
		if c.CredentialVersion.Set() {
			line += fmt.Sprintf("@%d", c.CredentialVersion.V)
		}
		line += " " + c.Plan.V
		if c.Suspended.V {
			line += " suspended"
		}
		limit := "unknown"
		if c.Limit != nil {
			limit = plain(c.Limit.Value)
		}
		out = append(out, line+" "+limit)
	}
	return out
}

// plain writes a value as JSON.
func plain(v *Value) string {
	var of func(v *Value) any
	of = func(v *Value) any {
		switch {
		case v.isMap():
			m := map[string]any{}
			for name, p := range v.Props {
				m[name] = of(p)
			}
			return m
		case v.isList():
			l := []any{}
			for _, i := range v.Items {
				l = append(l, of(i))
			}
			return l
		}
		x, _ := v.Node.Plain()
		return x
	}
	b, err := json.Marshal(of(v))
	if err != nil {
		panic(err)
	}
	return string(b)
}

// What each slice of prod changes (spec 002, Time slices).
func TestSlices(t *testing.T) {
	var (
		base  = bindingFile("base", "  require: [{ ref: a@1 }]\n")
		plans = "      plans: { gold: { rateLimit: { requests: 5 } } }\n"
		until = func(date string, more ...string) string {
			return exempt("skip a", append(more, "expires: "+date)...)
		}
		contract = func(expires, more string) string {
			return "  client: billing:app\n  api: billing:x\n  plan: gold\n" + expires + more
		}
		life = func(l string) string { return "      lifecycle: { deprecated: 2027-01-01, " + l + " }\n" }
	)
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"nothing ends", base + theAPI("", ""), []string{"2027-06-01 a"}},
		{"an exemption", base + exemptionFile("e", until("2027-06-30")) + theAPI("", ""), []string{"2027-06-01 -", "2027-07-01 a"}},
		{"on its last day", base + exemptionFile("e", until("2027-06-01")) + theAPI("", ""), []string{"2027-06-01 -", "2027-06-02 a"}},
		{"an expired one", base + exemptionFile("e", until("2027-05-31")) + theAPI("", ""), []string{"2027-06-01 a"}},
		{"one without effect", base + exemptionFile("e", until("2027-06-30", "binding: nope")) + theAPI("", ""), []string{"2027-06-01 a"}},
		{"in another environment", base + exemptionFile("e", until("2027-06-30", "environments: [test]")) + theAPI("", ""), []string{"2027-06-01 a"}},
		{"one that matches nothing", exemptionFile("e", until("2027-06-30")) + theAPI("", ""), []string{"2027-06-01 -", "2027-07-01 -"}},
		{"one from a rule", base + exemptionFile("e", "  rule: style:x\n  scope: { api: 'billing:x' }\n  expires: 2027-06-30\n") + theAPI("", ""), []string{"2027-06-01 a"}},
		{"one from a rule and a policy", base + exemptionFile("e", until("2027-06-30", "rule: style:x")) + theAPI("", ""), []string{"2027-06-01 a"}},
		{"one without expires", base + exemptionFile("e", exempt("skip a", "no expires")) + theAPI("", ""), []string{"2027-06-01 -"}},
		{"after the year 9999", base + exemptionFile("e", until("9999-12-31")) + contractFile("c", contract("  expires: 9999-12-31\n", "")) + theAPI("", plans+life("sunset: 9999-12-31, afterSunset: gone")),
			[]string{"2027-06-01 - app"}},
		{"the last day of the year 9998", base + exemptionFile("e", until("9998-12-31")) + theAPI("", ""), []string{"2027-06-01 -", "9999-01-01 a"}},
		{"several on one day, others on another", base + bindingFile("more", "  require: [{ ref: b@1 }]\n") + exemptionFile("e", until("2027-06-30")) + exemptionFile("f", exempt("skip b", "expires: 2027-06-30")) + contractFile("c", contract("  expires: 2027-06-10\n", "")) + theAPI("", plans),
			[]string{"2027-06-01 - app", "2027-06-11 -", "2027-07-01 a b"}},
		{"a contract", contractFile("c", contract("  expires: 2027-06-30\n", "")) + theAPI("", plans), []string{"2027-06-01 - app", "2027-07-01 -"}},
		{"a contract without expires", contractFile("c", contract("", "")) + theAPI("", plans), []string{"2027-06-01 - app"}},
		{"an expired contract", contractFile("c", contract("  expires: 2027-05-31\n", "")) + theAPI("", plans), []string{"2027-06-01 -"}},
		{"a suspended contract", contractFile("c", contract("  expires: 2027-06-30\n", "  suspended: true\n  reason: r\n")) + theAPI("", plans), []string{"2027-06-01 - app", "2027-07-01 -"}},
		{"a contract for another environment", contractFile("c", contract("  expires: 2027-06-30\n", "  environments: [test]\n")) + theAPI("", plans), []string{"2027-06-01 -"}},
		{"a contract for no environment", contractFile("c", contract("  expires: 2027-06-30\n", "  environments: []\n")) + theAPI("", plans), []string{"2027-06-01 -"}},
		{"what ends for an API of another environment", exemptionFile("e", until("2027-06-30")) + contractFile("c", contract("  expires: 2027-06-20\n", "  environments: [test]\n")) + theAPI("", plans+"      environments: [test]\n"+life("sunset: 2027-06-10, afterSunset: gone")),
			[]string{"2027-06-01"}},
		{"a sunset", base + contractFile("c", contract("", "")) + theAPI("", plans+life("sunset: 2027-06-30, afterSunset: gone")), []string{"2027-06-01 a app", "2027-07-01 a gone"}},
		{"on the day of the sunset", base + theAPI("", life("sunset: 2027-06-01, afterSunset: gone")), []string{"2027-06-01 a", "2027-06-02 a gone"}},
		{"after the sunset", base + contractFile("c", contract("", "")) + theAPI("", plans+life("sunset: 2027-05-31, afterSunset: gone")), []string{"2027-06-01 a gone"}},
		{"a sunset without afterSunset", base + theAPI("", life("sunset: 2027-06-30")), []string{"2027-06-01 a"}},
		{"a sunset after which it is kept", base + theAPI("", life("sunset: 2027-06-30, afterSunset: keep")), []string{"2027-06-01 a"}},
		{"afterSunset without sunset", base + theAPI("", life("afterSunset: gone")), []string{"2027-06-01 a"}},
		{"what ends after the sunset", base + exemptionFile("e", until("2027-07-31")) + contractFile("c", contract("  expires: 2027-08-31\n", "")) + theAPI("", plans+life("sunset: 2027-06-30, afterSunset: gone")),
			[]string{"2027-06-01 - app", "2027-07-01 - gone", "2027-08-01 a gone", "2027-09-01 a gone"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, _ := resolverWith(t, "prod", exemptionDefinitions+rateLimitDefinition+tt.text)
			var got []string
			ss := r.Slices(date, allOf(r)...)
			for i, s := range ss {
				line := s.From.Format(time.DateOnly)
				for _, a := range s.APIs {
					if len(a.Chains[0].Instances) == 0 {
						line += " -"
					}
					for _, x := range a.Chains[0].Instances {
						line += " " + x.ID
					}
					for _, c := range a.Contracts {
						line += " " + strings.TrimPrefix(c.Client.V, "billing:")
					}
					if a.Gone {
						line += " gone"
					}
				}
				got = append(got, line)
				if last := i == len(ss)-1; last != s.Until.IsZero() || !last && !s.Until.Equal(ss[i+1].From) {
					t.Errorf("slice %d ends at %s", i, s.Until)
				}
			}
			same(t, "slices", got, tt.want)
		})
	}
}

// After its sunset an API has only the chain of its default route, and only
// the findings that need no route chain.
func TestGone(t *testing.T) {
	text := exemptionDefinitions + bindingFile("base", "  exemptible: false\n  require: [{ ref: a@1 }]\n  forbid: { definitions: [need] }\n") +
		exemptionFile("e", exempt("skip a")) + exemptionFile("f", exempt("skip a", "scope: { api: 'billing:x', routes: [{ path: /none }] }")) +
		theAPI("", "      policies: [{ ref: need@1 }]\n      routes: [{ path: /r }]\n      lifecycle: { deprecated: 2027-01-01, sunset: 2027-06-30, afterSunset: gone }\n")
	r := resolver(t, "prod", text)
	ss := r.Slices(date, allOf(r)...)
	if len(ss) != 2 {
		t.Fatalf("%d slices, want 2", len(ss))
	}
	same(t, "before", summary(ss[0].APIs[0]), []string{
		"! EXEMPTION_NOT_EXEMPTIBLE e ref", "! EXEMPTION_ROUTE_NOT_FOUND f scope.routes[0].path",
		"/r: a(base) need(api)", "  ! RESOLVE_FORBIDDEN group apis.x.policies[0].ref",
		"default: a(base) need(api)", "  ! RESOLVE_FORBIDDEN group apis.x.policies[0].ref",
	})
	gone := ss[1].APIs[0]
	same(t, "after", summary(gone), []string{"! EXEMPTION_ROUTE_NOT_FOUND f scope.routes[0].path", "default: a(base) need(api)"})
	if len(gone.Uses) != 0 {
		t.Errorf("%d uses of exemptions, want none", len(gone.Uses))
	}
}

// The contracts of an API (spec 002, Contracts per API).
func TestContracts(t *testing.T) {
	const h = "  client: billing:app\n  api: billing:x\n  plan: gold\n"
	api := func(clients, api string) string {
		return groupFile("billing", clients+"  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n"+api)
	}
	const (
		app  = "  clients: { app: {} }\n"
		gold = "      plans: { gold: { rateLimit: { requests: 5 } } }\n"
	)
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"defaults", contractFile("c", h) + api(app, gold), []string{`billing:app app billing/app gold {"by":{"header":"x-key"},"per":"1s","requests":5}`}},
		{"fields of the client", contractFile("c", h) + api("  clients: { app: { clientId: id, credential: { path: shared/app, version: 3 } } }\n", gold),
			[]string{`billing:app id shared/app@3 gold {"by":{"header":"x-key"},"per":"1s","requests":5}`}},
		{"a version alone", contractFile("c", h) + api("  clients: { app: { credential: { version: 3 } } }\n", gold),
			[]string{`billing:app app billing/app@3 gold {"by":{"header":"x-key"},"per":"1s","requests":5}`}},
		{"a client that does not exist", contractFile("c", h) + api("", gold), []string{`billing:app   gold {"by":{"header":"x-key"},"per":"1s","requests":5}`}},
		{"a client left out", contractFile("c", h) + api("  clients: { app: { clientId: [x] } }\n", gold), []string{`billing:app   gold {"by":{"header":"x-key"},"per":"1s","requests":5}`}},
		{"clients left out", contractFile("c", h) + api("  clients: 5\n", gold), []string{`billing:app   gold {"by":{"header":"x-key"},"per":"1s","requests":5}`}},
		{"a plan that does not exist", contractFile("c", h) + api(app, ""), []string{"billing:app app billing/app gold unknown"}},
		{"a plan left out", contractFile("c", h) + api(app, "      plans: { gold: 5 }\n"), []string{"billing:app app billing/app gold unknown"}},
		{"overrides replace a key as a whole", contractFile("c", h+"  overrides: { requests: 9, by: { own: o }, per: 1m }\n") + api(app, "      plans: { gold: { rateLimit: { requests: 5, by: { header: y, own: p }, burst: 7 } } }\n"),
			[]string{`billing:app app billing/app gold {"burst":7,"by":{"header":"x-key","own":"o"},"per":"1m","requests":9}`}},
		{"a key that SCHEMA reports", contractFile("c", h+"  overrides: { requests: .inf, burst: 2 }\n") + api(app, gold), []string{`billing:app app billing/app gold {"burst":2,"by":{"header":"x-key"},"per":"1s","requests":5}`}},
		{"suspended", contractFile("c", h+"  suspended: true\n  reason: r\n") + api(app, gold), []string{`billing:app app billing/app gold suspended {"by":{"header":"x-key"},"per":"1s","requests":5}`}},
		{"environments left out", contractFile("c", h+"  environments: prod\n") + api(app, gold), nil},
		{"an environment left out", contractFile("c", h+"  environments: [prod, [x]]\n") + api(app, gold), nil},
		{"an unknown environment", contractFile("c", h+"  environments: [prod, prod, nowhere]\n") + api(app, gold), []string{`billing:app app billing/app gold {"by":{"header":"x-key"},"per":"1s","requests":5}`}},
		{"expires left out", contractFile("c", h+"  expires: [x]\n") + api(app, gold), nil},
		{"suspended left out", contractFile("c", h+"  suspended: maybe\n") + api(app, gold), nil},
		{"by group and name", contractFile("c", strings.Replace(h, "billing:app", "billing-x:a", 1)) + contractFile("d", strings.Replace(h, "billing:app", "billing:b", 1)) + contractFile("e", strings.Replace(h, "billing:app", "billing/sub:a", 1)) + contractFile("f", h) + api("", ""),
			[]string{"billing:app   gold unknown", "billing:b   gold unknown", "billing-x:a   gold unknown", "billing/sub:a   gold unknown"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, _ := resolverWith(t, "prod", exemptionDefinitions+rateLimitDefinition+tt.text)
			same(t, "contracts", contracts(r.Slices(date, allOf(r)...)[0].APIs[0]), tt.want)
		})
	}
	t.Run("without a definition", func(t *testing.T) {
		r, _ := resolverWith(t, "prod", contractFile("c", h+"  overrides: { burst: 9 }\n")+api(app, gold))
		same(t, "contracts", contracts(r.Slices(date, allOf(r)...)[0].APIs[0]), []string{`billing:app app billing/app gold {"burst":9,"requests":5}`})
	})
}

// What violates the effective rate limit as a whole (spec 002, Effective
// rate limit).
func TestViolations(t *testing.T) {
	const h = "  client: billing:app\n  api: billing:x\n  plan: gold\n"
	for _, tt := range []struct {
		name, plan, overrides string
		want                  []string
	}{
		{"valid", "{ requests: 5 }", "{ per: 1m }", nil},
		{"together", "{ requests: 5 }", "{ per: 1h }", []string{"rateLimit: burst is required with this per"}},
		{"one that the plan completes", "{ requests: 5, burst: 3 }", "{ per: 1h }", nil},
		{"a credential", "{ requests: 5 }", "{ per: 1h, token: secret-zx81q }", []string{"rateLimit: burst is required with this per"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, _ := resolverWith(t, "prod", exemptionDefinitions+rateLimitDefinition+contractFile("c", h+"  overrides: "+tt.overrides+"\n")+
				theAPI("", "      plans: { gold: { rateLimit: "+tt.plan+" } }\n"))
			same(t, "violations", r.Violations(r.Slices(date, allOf(r)...)[0].APIs[0].Contracts[0].Limit), tt.want)
		})
	}
}

// dump writes everything that resolution says about an API.
func dump(a *API) []string {
	out := []string{fmt.Sprintf("%s:%s gone %t", a.Group.Path, a.API.Name, a.Gone)}
	out = append(out, summary(a)...)
	for _, p := range a.Problems {
		out = append(out, writeProblem(p, a))
	}
	for _, u := range a.Uses {
		other := ""
		if u.Other != nil {
			other = u.Other.FullName()
		}
		out = append(out, fmt.Sprintf("use %s matched %t own %t other %s reported %t uncertain %t", u.FullName(), u.Matched, u.Own, other, u.Reported, u.Uncertain))
	}
	for _, c := range a.Chains {
		line := fmt.Sprintf("%s complete %t applied", c.Name(), !c.Incomplete)
		for _, x := range c.Applied {
			line += " " + x.FullName()
		}
		out = append(out, line)
		for _, i := range c.Instances {
			replaces := ""
			if i.replaces != nil {
				replaces = i.replaces.ID
			}
			out = append(out, fmt.Sprintf("  %s %s %v %v %s replaces %q", i.ID, versionOf(i.Definition), i.Directions, i.Phases, write(i.Config), replaces))
		}
		for _, i := range c.Response {
			out = append(out, "  response "+i.ID)
		}
		for _, p := range c.Problems {
			out = append(out, "  "+writeProblem(p, a))
		}
	}
	return append(out, contracts(a)...)
}

// Every slice equals what resolving everything at its date gives, whatever
// the slices before it resolved (spec 002, Slices).
func TestSlicesEqualFullResolution(t *testing.T) {
	rounds := 60
	if testing.Short() {
		rounds = 10
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	pick := func(from ...string) string { return from[rnd.IntN(len(from))] }
	maybe := func(s string) string { return pick("", s) }
	day := func() string { return fmt.Sprintf("2027-06-%02d", 1+rnd.IntN(6)) }
	slicesSeen, changes := 0, 0
	for round := range rounds {
		text := exemptionDefinitions + rateLimitDefinition
		for i := range 1 + rnd.IntN(3) {
			text += bindingFile(fmt.Sprintf("b%d", i), maybe("  environments: [prod]\n")+maybe("  exemptible: false\n")+
				"  require: ["+pick("{ ref: a@1 }", "{ ref: a@1, config: { n: 3 } }", "{ ref: b@1 }, { ref: a@1 }", "{ ref: need@1 }", "{ category: authentication, oneOf: [a@1] }")+"]\n"+
				maybe("  forbid: { "+pick("capabilities: [logs-body]", "definitions: [need, logs]")+" }\n"))
		}
		for i := range rnd.IntN(6) {
			what := pick("skip a", "skip b", "allow logs", "allow need", "replace a")
			more := []string{"expires: " + day()}
			if what == "replace a" {
				more = append(more, "replacement: "+pick("{ ref: b@1 }", "{ ref: a@1, config: { n: 9 } }", "{ ref: logs@1, id: l }"))
			}
			api := pick("x", "y")
			more = append(more, "scope: { api: 'billing:"+api+"'"+maybe(", routes: [{ path: /r }]")+" }")
			text += exemptionFile(fmt.Sprintf("e%d", i), exempt(what, more...))
		}
		for i := range rnd.IntN(4) {
			text += contractFile(fmt.Sprintf("c%d", i), fmt.Sprintf("  client: billing:c%d\n  api: billing:%s\n  plan: gold\n", i, pick("x", "y"))+maybe("  expires: "+day()+"\n")+maybe("  environments: [prod]\n")+maybe("  overrides: { per: 1h }\n"))
		}
		apis := "  apis:\n"
		for _, name := range []string{"x", "y"} {
			apis += "    " + name + ":\n      host: " + name + ".example.com\n      upstream: https://x.internal\n      routes: [{ path: /r" + maybe(", drop: [a]") + maybe(", policies: [{ ref: logs@1, config: { body: true } }]") + " }]\n" +
				"      plans: { gold: { rateLimit: { requests: 5 } } }\n" + maybe("      policies: ["+pick("{ ref: a@1, config: { n: 5 } }", "{ ref: need@1 }", "{ ref: logs@1, config: { body: true } }")+"]\n") +
				maybe("      lifecycle: { deprecated: 2027-01-01, sunset: "+day()+", afterSunset: gone }\n")
		}
		r, _ := resolverWith(t, "prod", text+groupFile("billing", apis))
		full := func(at time.Time) []*API {
			fresh := New(r.ix, noRules{}, NewCache(), nil)
			return fresh.Slices(at, allOf(fresh)...)[0].APIs
		}
		var before []*API
		for _, s := range r.Slices(date, allOf(r)...) {
			slicesSeen++
			want := full(s.From)
			for i, a := range s.APIs {
				if before != nil && before[i] != a {
					changes++
				}
				got, all := dump(a), dump(want[i])
				if !slices.Equal(got, all) {
					t.Fatalf("round %d, slice from %s:\n  %s\nresolved as a whole:\n  %s\n%s", round, s.From.Format(time.DateOnly), strings.Join(got, "\n  "), strings.Join(all, "\n  "), text)
				}
			}
			before = s.APIs
		}
	}
	if slicesSeen < 2*rounds || changes < rounds {
		t.Errorf("%d slices with %d changed APIs in %d rounds", slicesSeen, changes, rounds)
	}
}
