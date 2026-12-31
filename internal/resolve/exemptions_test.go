package resolve

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The definitions of the tests: a and b log a client in, a tells which, need
// needs to know it, and logs runs in both directions and may write bodies.
const exemptionDefinitions = `--- platform/definitions/a.yaml
` + header + `kind: PolicyDefinition
metadata: { name: a, version: 1.0.0 }
spec:
  interface: { category: authentication, directions: [request], defaultPhase: { request: auth }, capabilities: [], provides: [who, client-identity, plan-limits], configSchema: { properties: { n: { type: integer, x-merge: min } } } }
  implementation: { type: wasm, image: registry.internal/policy:1.0.0, digest: sha256:0000000000000000000000000000000000000000000000000000000000000000 }
--- platform/definitions/b.yaml
` + header + `kind: PolicyDefinition
metadata: { name: b, version: 1.0.0 }
spec:
  interface: { category: authentication, directions: [request], defaultPhase: { request: auth }, capabilities: [], configSchema: {} }
  implementation: { type: wasm, image: registry.internal/policy:1.0.0, digest: sha256:0000000000000000000000000000000000000000000000000000000000000000 }
--- platform/definitions/need.yaml
` + header + `kind: PolicyDefinition
metadata: { name: need, version: 1.0.0 }
spec:
  interface: { category: traffic, directions: [request], defaultPhase: { request: post-auth }, capabilities: [], requires: [who], configSchema: {} }
  implementation: { type: wasm, image: registry.internal/policy:1.0.0, digest: sha256:0000000000000000000000000000000000000000000000000000000000000000 }
--- platform/definitions/logs.yaml
` + header + `kind: PolicyDefinition
metadata: { name: logs, version: 1.0.0 }
spec:
  interface:
    category: logging
    directions: [request, response]
    capabilities: [{ name: logs-body, when: config.body }, { name: modifies-headers, directions: [response] }, { name: modifies-body, when: config.body, directions: [response] }]
    configSchema: { type: object, properties: { body: { type: boolean, default: false, x-merge: override }, always: { type: boolean, default: true } } }
  implementation: { type: wasm, image: registry.internal/policy:1.0.0, digest: sha256:0000000000000000000000000000000000000000000000000000000000000000 }
`

// exemptionFile is an Exemption of the platform; spec holds what is not the
// reason.
func exemptionFile(name, spec string) string {
	return "--- platform/exemptions/" + name + ".yaml\n" + header + "kind: Exemption\nmetadata: { name: " + name + " }\nspec:\n  reason: test\n" + spec
}

// exempt is the spec of an exemption for billing:x: "<mode> <ref>", with
// more fields, one per argument.
func exempt(what string, more ...string) string {
	mode, ref, _ := strings.Cut(what, " ")
	out := "  mode: " + mode + "\n  ref: " + ref + "\n"
	scope := "  scope: { api: 'billing:x' }\n"
	expires := "  expires: 2027-06-30\n"
	for _, m := range more {
		switch {
		case strings.HasPrefix(m, "scope"):
			scope = ""
		case strings.HasPrefix(m, "expires"):
			expires = ""
		case m == "no expires":
			expires = ""
			continue
		}
		out += "  " + m + "\n"
	}
	return out + scope + expires
}

// theAPI is the group billing with the API x: groupSpec comes before apis,
// and api holds fields of x.
func theAPI(groupSpec, api string) string {
	return groupFile("billing", groupSpec+"  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n"+api)
}

// placeOf writes the code of a problem and its first place.
func placeOf(p *Problem) string {
	pl := p.Places[0]
	path, _, _ := strings.Cut(pl.Text, ": ")
	return string(p.Code) + " " + strings.TrimSuffix(filepath.Base(pl.Node.File), ".yaml") + " " + path
}

// summary writes the chains of an API, the default route last: the ids of
// the instances with their sources in the order of the cascade, and ">" with
// the order of the request if that is another one. Problems follow with "!".
func summary(a *API) []string {
	var out []string
	for _, p := range a.Problems {
		out = append(out, "! "+placeOf(p))
	}
	for _, c := range a.Chains {
		line := c.Name() + ":"
		var ids, request []string
		for _, i := range c.Instances {
			var sources []string
			for _, e := range i.Entries {
				sources = append(sources, e.short())
			}
			line += " " + i.ID + "(" + strings.Join(sources, "+") + ")"
			if slices.Contains(c.Request, i) {
				ids = append(ids, i.ID)
			}
		}
		for _, i := range c.Request {
			request = append(request, i.ID)
		}
		if !slices.Equal(ids, request) {
			line += " > " + strings.Join(request, " ")
		}
		out = append(out, line)
		for _, p := range c.Problems {
			out = append(out, "  ! "+placeOf(p))
		}
	}
	return out
}

func resolveX(t *testing.T, env, text string, now time.Time) *API {
	t.Helper()
	r := resolver(t, env, text)
	g := r.ix.Groups["billing"]
	return r.API(g, g.APIs.V["x"], now)
}

// What exemptions remove and insert (spec 002, Exemptions, Ids).
func TestExempt(t *testing.T) {
	const routes = "      routes: [{ path: /r, methods: [POST, GET] }]\n"
	var (
		one   = bindingFile("base", "  require: [{ ref: a@1, config: { n: 5 } }, { ref: b@1 }]\n")
		two   = one + bindingFile("more", "  environments: [prod]\n  require: [{ ref: a@1, config: { n: 4 } }]\n")
		own   = "  policyBindings:\n    own: { reason: test, selector: {}, require: [{ ref: a@1 }] }\n"
		inAPI = "      policies: [{ ref: a@1, config: { n: 3 } }]\n"
	)
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"skip", one + exemptionFile("e", exempt("skip a")) + theAPI("", routes),
			[]string{"POST,GET /r: b(base)", "default: b(base)"}},
		{"skip on a route", one + exemptionFile("e", exempt("skip a", "scope: { api: 'billing:x', routes: [{ path: /r, methods: [GET, POST] }] }")) + theAPI("", routes),
			[]string{"POST,GET /r: b(base)", "default: a(base) b(base)"}},
		{"skip on two routes", one + exemptionFile("e", exempt("skip a", "scope: { api: 'billing:x', routes: [{ path: /r, methods: [GET, POST, GET] }, { path: /s }] }")) + theAPI("", "      routes: [{ path: /r, methods: [POST, GET] }, { path: /s }, { path: /t }]\n"),
			[]string{"POST,GET /r: b(base)", "/s: b(base)", "/t: a(base) b(base)", "default: a(base) b(base)"}},
		{"an empty list of routes", one + exemptionFile("e", exempt("skip a", "scope: { api: 'billing:x', routes: [] }")) + theAPI("", routes),
			[]string{"POST,GET /r: b(base)", "default: b(base)"}},
		{"for an API of the same name in another group", one + exemptionFile("e", exempt("skip a", "scope: { api: 'sales:x' }")) + groupFile("sales", "  apis: { x: { host: y.example.com, upstream: https://y.internal } }\n") + theAPI("", ""),
			[]string{"default: a(base) b(base)"}},
		{"replace what only the second binding adds", two + exemptionFile("e", exempt("replace a", "binding: more", "replacement: { ref: b@1, id: own }")) + theAPI("", ""),
			[]string{"default: a(base) own(exemption e) b(base)"}},
		{"entries of other levels stay", two + exemptionFile("e", exempt("skip a")) + theAPI(own, inAPI),
			[]string{"default: b(base) a(billing:own+api)"}},
		{"only one binding", two + exemptionFile("e", exempt("skip a", "binding: base")) + theAPI("", ""),
			[]string{"default: b(base) a(more)"}},
		{"in another environment", one + exemptionFile("e", exempt("skip a", "environments: [test]")) + theAPI("", ""),
			[]string{"default: a(base) b(base)"}},
		{"in no environment", one + exemptionFile("e", exempt("skip a", "environments: []")) + theAPI("", ""),
			[]string{"default: a(base) b(base)"}},
		{"on its last day", one + exemptionFile("e", exempt("skip a", "expires: 2027-06-01")) + theAPI("", ""),
			[]string{"default: b(base)"}},
		{"after its last day", one + exemptionFile("e", exempt("skip a", "expires: 2027-05-31")) + theAPI("", ""),
			[]string{"default: a(base) b(base)"}},
		{"of a group", one + theAPI(own+"  exemptions:\n    e:\n      reason: test\n"+indent(exempt("skip a", "scope: { api: x }"), 4), ""),
			[]string{"default: a(base) b(base)"}},
		{"replace", one + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1, id: own }")) + theAPI("", ""),
			[]string{"default: own(exemption e) b(base)"}},
		{"replace the second", one + bindingFile("more", "  require: [{ ref: logs@1 }]\n") + exemptionFile("e", exempt("replace b", "replacement: { ref: b@1, id: own }")) + theAPI("", ""),
			[]string{"default: a(base) own(exemption e) logs(more)"}},
		{"by a policy of a later phase", one + exemptionFile("e", exempt("replace a", "replacement: { ref: need@1 }")) + theAPI("", ""),
			[]string{"default: need(exemption e) b(base)", "  ! RESOLVE_DEPENDENCY e replacement.ref"}},
		{"a replacement comes after what remains", two + exemptionFile("e", exempt("replace a", "binding: base", "replacement: { ref: b@1 }")) + theAPI("", ""),
			[]string{"default: b#2(exemption e) b(base) a(more)"}},
		{"what remains of the instance has its own place", one + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1, id: own }")) + theAPI("", inAPI),
			[]string{"default: own(exemption e) b(base) a(api)"}},
		{"by the same definition", one + exemptionFile("e", exempt("replace a", "replacement: { ref: a@1, config: { n: 9 } }")) + theAPI("", ""),
			[]string{"default: a(exemption e) b(base)"}},
		{"by the same definition, next to an entry that stays", one + exemptionFile("e", exempt("replace a", "replacement: { ref: a@1, config: { n: 9 } }")) + theAPI("", inAPI),
			[]string{"default: a#2(exemption e) b(base) a(api)"}},
		{"the id is taken on another route", one + exemptionFile("e", exempt("replace a", "replacement: { ref: a@1, id: own }")) + theAPI("", "      routes: [{ path: /r, policies: [{ ref: b@1, id: own }] }]\n      policies: [{ ref: b@1, id: other }]\n"),
			[]string{"/r: own#2(exemption e) b(base) other(api) own(route)", "default: own#2(exemption e) b(base) other(api)"}},
		{"the id is taken by an entry that a route drops", one + exemptionFile("e", exempt("replace a", "replacement: { ref: a@1, id: own }")) + theAPI("", "      routes: [{ path: /r, drop: [own] }]\n      policies: [{ ref: b@1, id: own }]\n"),
			[]string{"/r: own#2(exemption e) b(base)", "default: own#2(exemption e) b(base) own(api)"}},
		{"the id of an entry it covers only elsewhere", one + exemptionFile("e", exempt("replace a", "scope: { api: 'billing:x', routes: [{ path: /r }] }", "replacement: { ref: a@1 }")) + theAPI("", "      routes: [{ path: /r }]\n"),
			[]string{"/r: a(exemption e) b(base)", "default: a(base) b(base)"}},
		{"skip and replace", one + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1, id: own }")) + exemptionFile("f", exempt("skip a")) + theAPI("", ""),
			[]string{"default: own(exemption e) b(base)"}},
		{"two replacements", one + exemptionFile("f", exempt("replace a", "replacement: { ref: b@1 }")) + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", ""),
			[]string{"default: b#2(exemption e) b#3(exemption f) b(base)"}},
		{"an expired replacement keeps its id", one + exemptionFile("e", exempt("replace a", "expires: 2027-05-31", "replacement: { ref: b@1 }")) + exemptionFile("f", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", ""),
			[]string{"default: b#3(exemption f) b(base)"}},
		{"one that inserts nothing here takes no id", one + exemptionFile("e", exempt("replace a", "environments: [test]", "replacement: { ref: b@1 }")) +
			exemptionFile("f", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", ""),
			[]string{"default: b#2(exemption f) b(base)"}},
		{"two instances replaced", bindingFile("base", "  require: [{ ref: a@1 }, { ref: a@1, id: second }]\n") + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", ""),
			[]string{"default: b(exemption e) b#2(exemption e)"}},
		{"the id of an ambiguous instance is taken", one + bindingFile("p", "  require: [{ ref: b@1, id: x }]\n") + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1, id: x }")) +
			theAPI("  policies: { x: { ref: a@1 } }\n", "      policies: [{ policy: x }]\n"),
			[]string{"default: x#3(exemption e) b(base) x(p) x#2(api)", "  ! RESOLVE_AMBIGUOUS group apis.x.policies[0].policy"}},
		{"an instance that only an exemption makes ambiguous avoids the id of a replacement", one + exemptionFile("e", exempt("replace b", "replacement: { ref: a@1 }")) + exemptionFile("f", exempt("skip a")) +
			theAPI("", "      routes: [{ path: /r, policies: [{ ref: a@1 }] }]\n      policies: [{ ref: a@1 }, { ref: a@1 }]\n"),
			[]string{"/r: a#3(exemption e) a(api) a#2(api) a#4(route)", "  ! RESOLVE_AMBIGUOUS group apis.x.routes[0].policies[0].ref", "default: a#3(exemption e) a(api) a#2(api)"}},
		{"an exempt policy and drop", one + exemptionFile("e", exempt("replace a", "scope: { api: 'billing:x', routes: [{ path: /r }] }", "replacement: { ref: b@1, id: own }")) + theAPI("", inAPI+"      routes: [{ path: /r, drop: [a] }, { path: /s, drop: [a] }]\n"),
			[]string{"/r: own(exemption e) b(base)", "/s: a(base+api) b(base)", "  ! RESOLVE_DROP_REQUIRED group apis.x.routes[1].drop[0]", "default: a(base+api) b(base)"}},
		{"drop after the exemption", one + exemptionFile("e", exempt("skip a", "expires: 2027-05-31")) + theAPI("", inAPI+"      routes: [{ path: /r, drop: [a] }]\n"),
			[]string{"/r: a(base+api) b(base)", "default: a(base+api) b(base)"}},
		{"drop while only one of two entries is exempt", two + exemptionFile("e", exempt("skip a", "binding: more")) + theAPI("", "      routes: [{ path: /r, drop: [a] }]\n"),
			[]string{"/r: a(base) b(base)", "  ! RESOLVE_DROP_REQUIRED group apis.x.routes[0].drop[0]", "default: a(base) b(base)"}},
		{"drop with two exemptions", two + exemptionFile("e", exempt("skip a", "binding: more")) + exemptionFile("f", exempt("skip a", "binding: base")) + theAPI("", inAPI+"      routes: [{ path: /r, drop: [a] }]\n"),
			[]string{"/r: b(base)", "default: b(base) a(api)"}},
		{"entries that an expired allow leaves out", bindingFile("no", "  forbid: { capabilities: [logs-body] }\n") + exemptionFile("e", exempt("allow logs", "expires: 2027-05-31")) +
			theAPI("", "      policies: [{ ref: logs@1, config: { body: true } }, { ref: logs@1, config: { body: true } }]\n      routes: [{ path: /r, policies: [{ ref: logs@1 }] }]\n"),
			[]string{"/r: logs(route)", "  ! RESOLVE_ALLOW_EXPIRED group apis.x.policies[0].ref", "  ! RESOLVE_ALLOW_EXPIRED group apis.x.policies[1].ref",
				"default:", "  ! RESOLVE_ALLOW_EXPIRED group apis.x.policies[0].ref", "  ! RESOLVE_ALLOW_EXPIRED group apis.x.policies[1].ref"}},
		{"drop of a replacement", one + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1, id: own }")) + theAPI("", "      routes: [{ path: /r, drop: [own] }]\n"),
			[]string{"/r: own(exemption e) b(base)", "  ! RESOLVE_DROP_UNKNOWN group apis.x.routes[0].drop[0]", "default: own(exemption e) b(base)"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			same(t, "chains", summary(resolveX(t, "prod", exemptionDefinitions+tt.text, date)), tt.want)
		})
	}
}

// An entry with an error counts for the ids of its list and for which
// instance another one belongs to, unless an exemption removes it. A
// replacement avoids an id that solving the error gives another entry.
func TestExemptNextToAnError(t *testing.T) {
	const twice = "  require: [{ ref: a@9 }, { ref: a@9 }]\n"
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"the id of the entry after it", bindingFile("one", "  require: [{ ref: a@1 }]\n") + bindingFile("two", "  require: [{ ref: b@1 }]\n") +
			exemptionFile("x", exempt("replace b", "replacement: { ref: a@1 }")) + exemptionFile("y", exempt("skip a")) +
			theAPI("", "      policies: [{ ref: a@9 }, { ref: a@1 }]\n"),
			[]string{"default: a#3(exemption x) a#2(api)"}},
		{"its own id", bindingFile("two", "  require: [{ ref: b@1 }]\n") + exemptionFile("x", exempt("replace b", "replacement: { ref: a@1 }")) + theAPI("", "      policies: [{ ref: a@9 }]\n"),
			[]string{"default: a#2(exemption x)"}},
		{"its own id on a route", bindingFile("two", "  require: [{ ref: b@1 }]\n") + exemptionFile("x", exempt("replace b", "replacement: { ref: a@1 }")) + theAPI("", "      routes: [{ path: /r, policies: [{ ref: a@9 }] }]\n"),
			[]string{"/r: a#2(exemption x)", "default: a#2(exemption x)"}},
		{"twice in a binding", bindingFile("one", twice) + theAPI("", "      policies: [{ ref: a@1 }]\n"),
			[]string{"default: a#3(api)", "  ! RESOLVE_AMBIGUOUS group apis.x.policies[0].ref"}},
		{"twice in a binding, removed", bindingFile("one", twice) + exemptionFile("y", exempt("skip a")) + theAPI("", "      policies: [{ ref: a@1 }]\n"),
			[]string{"default: a(api)"}},
		{"twice in a binding, removed on a route", bindingFile("one", twice) + exemptionFile("y", exempt("skip a", "scope: { api: 'billing:x', routes: [{ path: /r }] }")) + theAPI("", "      policies: [{ ref: a@1 }]\n      routes: [{ path: /r }]\n"),
			[]string{"/r: a(api)", "default: a#3(api)", "  ! RESOLVE_AMBIGUOUS group apis.x.policies[0].ref"}},
		{"twice in a binding, no longer removed", bindingFile("one", twice) + exemptionFile("y", exempt("skip a", "expires: 2027-05-31")) + theAPI("", "      policies: [{ ref: a@1 }]\n"),
			[]string{"default: a#3(api)", "  ! RESOLVE_AMBIGUOUS group apis.x.policies[0].ref"}},
		{"replaced together with an entry with an error", bindingFile("one", "  require: [{ ref: a@9 }, { ref: a@1 }]\n") + exemptionFile("x", exempt("replace a", "replacement: { ref: a@1 }")) + theAPI("", ""),
			[]string{"default: a(exemption x)"}},
		{"it makes two instances, both replaced", bindingFile("one", "  require: [{ ref: a@1 }]\n") + bindingFile("two", "  require: [{ ref: a@9 }, { ref: a@1 }]\n") + exemptionFile("x", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", ""),
			[]string{"default: b(exemption x) b#2(exemption x)"}},
		{"an id that it gives another entry", bindingFile("one", twice) + bindingFile("two", "  require: [{ ref: b@1 }]\n") + exemptionFile("x", exempt("replace b", "replacement: { ref: a@1 }")) + theAPI("", "      policies: [{ ref: a@1 }]\n"),
			[]string{"default: a#4(exemption x) a#3(api)", "  ! RESOLVE_AMBIGUOUS group apis.x.policies[0].ref"}},
		{"the first entry of an instance that is replaced", bindingFile("one", "  require: [{ ref: a@9 }]\n") + bindingFile("two", "  require: [{ ref: b@1 }, { ref: a@1 }]\n") + exemptionFile("x", exempt("replace a", "replacement: { ref: a@1 }")) +
			theAPI("", "      policies: [{ ref: a@9 }, { ref: a@1 }]\n      routes: [{ path: /r, drop: [a] }]\n"),
			[]string{"/r: b(two) a#3(exemption x) a#2(api)", "default: b(two) a#3(exemption x) a#2(api)"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, _ := resolverWith(t, "prod", exemptionDefinitions+tt.text)
			g := r.ix.Groups["billing"]
			same(t, "chains", summary(r.API(g, g.APIs.V["x"], date)), tt.want)
		})
	}
}

func indent(text string, n int) string {
	var out string
	for line := range strings.Lines(text) {
		out += strings.Repeat(" ", n) + line
	}
	return out
}

// Which errors leave an exemption without effect (spec 002, Exemptions with
// an error), and which findings it still gets.
func TestExemptionEffect(t *testing.T) {
	base := bindingFile("base", "  require: [{ ref: a@1 }]\n")
	for _, tt := range []struct {
		name, exemption string
		effect          bool
		problems        []string
	}{
		{"none", exempt("skip a"), true, nil},
		{"no expires", exempt("skip a", "no expires"), true, nil},
		{"expires too late", exempt("skip a", "expires: 2029-01-01"), true, nil},
		{"an unknown environment", exempt("skip a", "environments: [prod, stage]"), true, nil},
		{"an unknown definition", exempt("skip c"), false, nil},
		{"a ref with a version", exempt("skip a@1"), false, nil},
		{"an unknown binding", exempt("skip a", "binding: other"), false, nil},
		{"a binding of a group", exempt("skip a", "binding: 'billing:own'"), false, nil},
		{"an API without a group", exempt("skip a", "scope: { api: x }"), false, nil},
		{"a wildcard in the API", exempt("skip a", "scope: { api: 'billing:*' }"), false, nil},
		{"a wildcard in a route", exempt("skip a", "scope: { api: 'billing:x', routes: [{ path: /r }, { path: /* }] }"), false, nil},
		{"a route that does not exist", exempt("skip a", "scope: { api: 'billing:x', routes: [{ path: /r }, { path: /s }] }"), true, []string{"EXEMPTION_ROUTE_NOT_FOUND e scope.routes[1].path"}},
		{"a route that does not exist, without effect", exempt("skip c", "scope: { api: 'billing:x', routes: [{ path: /s }] }"), false, []string{"EXEMPTION_ROUTE_NOT_FOUND e scope.routes[0].path"}},
		{"replace without a replacement", exempt("replace a"), false, nil},
		{"skip with a replacement", exempt("skip a", "replacement: { ref: b@1 }"), false, nil},
		{"an error in the config of the replacement", exempt("replace a", "replacement: { ref: a@1, config: { n: x } }"), true, nil},
		{"an unknown field in the replacement", exempt("replace a", "replacement: { ref: b@1, nope: 1 }"), false, nil},
		{"a replacement without a target", exempt("replace a", "replacement: { ref: c@1 }"), false, nil},
		{"a replacement with a name only", exempt("replace a", "replacement: { ref: b }"), false, nil},
		{"a replacement with ref and policy", exempt("replace a", "replacement: { ref: b@1, policy: named }"), false, nil},
		{"a replacement by a named policy", exempt("replace a", "replacement: { policy: named }"), true, nil},
		{"a replacement by a named policy of a group", exempt("replace a", "replacement: { policy: 'billing:named' }"), false, nil},
		{"a replacement with a phase", exempt("replace a", "replacement: { ref: b@1, phase: auth }"), false, nil},
		{"a replacement in a direction the definition lacks", exempt("replace a", "replacement: { ref: b@1, directions: [response] }"), false, nil},
		{"a replacement in a direction the named policy lacks", exempt("replace a", "replacement: { policy: reply, directions: [request] }"), false, nil},
		{"a replacement that does not run where the policy it replaces does", exempt("replace a", "replacement: { ref: logs@1, directions: [response] }"), true, []string{"EXEMPTION_DIRECTION e replacement.directions"}},
		{"an empty list of directions counts as not set", exempt("replace a", "replacement: { policy: reply, directions: [] }"), true, []string{"EXEMPTION_DIRECTION e replacement.policy"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			policies := "--- platform/policies/named.yaml\n" + header + "kind: Policy\nmetadata: { name: named }\nspec: { ref: b@1 }\n" +
				"--- platform/policies/reply.yaml\n" + header + "kind: Policy\nmetadata: { name: reply }\nspec: { ref: logs@1, directions: [response] }\n"
			r, _ := resolverWith(t, "prod", exemptionDefinitions+base+policies+exemptionFile("e", tt.exemption)+theAPI("  policyBindings: { own: { reason: test, selector: {}, require: [{ ref: b@1 }] } }\n", "      routes: [{ path: /r }]\n"))
			xs := r.Exemptions()
			if len(xs) != 1 || xs[0].Effect != tt.effect {
				t.Fatalf("got %d exemptions, effect %t, want 1, %t", len(xs), len(xs) == 1 && xs[0].Effect, tt.effect)
			}
			g := r.ix.Groups["billing"]
			a := r.API(g, g.APIs.V["x"], date)
			var problems []string
			for _, p := range a.Problems {
				problems = append(problems, placeOf(p))
			}
			same(t, "problems", problems, tt.problems)
			if got := len(a.Uses) == 1; got != tt.effect {
				t.Errorf("the API has %d uses, want one: %t", len(a.Uses), tt.effect)
			}
		})
	}
}

// problemsOf writes the problems of every chain of an API, each once, with
// all places: the code, per place the file and the path in it, and last what
// it says at the key of the API.
func problemsOf(a *API) []string {
	var out []string
	add := func(p *Problem) {
		line, atAPI := string(p.Code), ""
		for _, pl := range p.Places {
			path, _, _ := strings.Cut(pl.Text, ": ")
			if pl.Node == a.API.Key {
				atAPI = " | group " + pl.Text
				continue
			}
			line += " | " + strings.TrimSuffix(filepath.Base(pl.Node.File), ".yaml") + " " + path
		}
		line += atAPI
		if p.About != nil && !p.Placed {
			line += " | " + p.About(a.Group).Text
		}
		if !slices.Contains(out, line) {
			out = append(out, line)
		}
	}
	for _, p := range a.Problems {
		add(p)
	}
	for _, c := range a.Chains {
		for _, p := range c.Problems {
			add(p)
		}
	}
	return out
}

// What a binding forbids, which entry makes an instance forbidden, and what
// an exemption with mode allow does (spec 002, Prohibitions, Exemptions).
func TestProhibitions(t *testing.T) {
	const (
		body    = "      policies: [{ ref: logs@1, config: { body: true } }]\n"
		named   = "  policies: { mine: { ref: logs@1, config: { body: true } } }\n"
		expired = "expires: 2027-05-31"
	)
	forbid := func(items string) string { return bindingFile("no", "  forbid: { "+items+" }\n") }
	require := func(config string) string {
		return bindingFile("must", "  require: [{ ref: logs@1"+config+" }]\n")
	}
	twice := definitionFile("twice", "    directions: [request, response]\n    capabilities: [{ name: modifies-body, directions: [response] }, { name: modifies-body, directions: [request] }]\n    configSchema: {}\n")
	for _, tt := range []struct {
		name, text string
		want       []string
		chain      string // of the default route
	}{
		{"by name", forbid("definitions: [logs]") + theAPI("", "      policies: [{ ref: logs@1, id: own }]\n"),
			[]string{"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.definitions[0] | policy own: binding no forbids the policy logs, which apis.x.policies[0] adds"}, "own(api)"},
		{"by major version", forbid("definitions: [logs@1, logs@2]") + theAPI("", "      policies: [{ ref: logs@1 }]\n"),
			[]string{"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.definitions[0] | policy logs: binding no forbids the policy logs@1, which apis.x.policies[0] adds"}, "logs(api)"},
		{"a capability with when, off by default", forbid("capabilities: [logs-body]") + theAPI("", "      policies: [{ ref: logs@1 }]\n"), nil, "logs(api)"},
		{"the entry that sets the property", forbid("capabilities: [logs-body]") + require("") + theAPI("", body),
			[]string{"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.capabilities[0] | policy logs: binding no forbids the capability logs-body, which apis.x.policies[0] adds"}, "logs(must+api)"},
		{"a named policy that sets it", forbid("capabilities: [logs-body]") + theAPI(named, "      policies: [{ policy: mine }]\n"),
			[]string{"RESOLVE_FORBIDDEN | group apis.x.policies[0].policy | no forbid.capabilities[0] | policy mine: binding no forbids the capability logs-body, which apis.x.policies[0] adds"}, "mine(api)"},
		{"the entry that adds the direction", forbid("capabilities: [modifies-headers]") + require(", directions: [request]") + theAPI("", "      policies: [{ ref: logs@1, directions: [response] }]\n"),
			[]string{"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.capabilities[0] | policy logs: binding no forbids the capability modifies-headers, which apis.x.policies[0] adds"}, "logs(must+api)"},
		{"without the direction", forbid("capabilities: [modifies-headers, modifies-body]") + theAPI("", "      policies: [{ ref: logs@1, directions: [request], config: { body: true } }]\n"), nil, "logs(api)"},
		{"the later of the two entries, the direction", forbid("capabilities: [modifies-body]") + require(", directions: [request], config: { body: true }") + theAPI("", "      policies: [{ ref: logs@1, directions: [response] }]\n"),
			[]string{"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.capabilities[0] | policy logs: binding no forbids the capability modifies-body, which apis.x.policies[0] adds"}, "logs(must+api)"},
		{"the later of the two entries, the property", forbid("capabilities: [modifies-body]") + require("") + theAPI("", body),
			[]string{"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.capabilities[0] | policy logs: binding no forbids the capability modifies-body, which apis.x.policies[0] adds"}, "logs(must+api)"},
		{"each item", forbid("capabilities: [logs-body, modifies-body], definitions: [logs]") + theAPI("", body), []string{
			"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.capabilities[0] | policy logs: binding no forbids the capability logs-body, which apis.x.policies[0] adds",
			"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.capabilities[1] | policy logs: binding no forbids the capability modifies-body, which apis.x.policies[0] adds",
			"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.definitions[0] | policy logs: binding no forbids the policy logs, which apis.x.policies[0] adds"}, "logs(api)"},
		{"a property without a valid config is not checked", forbid("capabilities: [logs-body]") + theAPI("", "      policies: [{ ref: logs@1, config: { body: true, always: x } }]\n"), nil, "logs(api)"},
		{"two bindings, the first forbids", bindingFile("a", "  forbid: { definitions: [logs] }\n") + require("") + theAPI("", body),
			[]string{"RESOLVE_REQUIRE_FORBID_CONFLICT | must require[0].ref | a forbid.definitions[0] | policy logs: binding a forbids the policy logs, which binding must adds"}, "logs(must+api)"},
		{"two bindings, the later forbids", forbid("definitions: [logs]") + require("") + theAPI("", ""),
			[]string{"RESOLVE_REQUIRE_FORBID_CONFLICT | no forbid.definitions[0] | must require[0].ref | policy logs: binding no forbids the policy logs, which binding must adds"}, "logs(must)"},
		{"one binding", bindingFile("a", "  require: [{ ref: logs@1 }]\n  forbid: { definitions: [logs] }\n") + theAPI("", ""),
			[]string{"RESOLVE_REQUIRE_FORBID_CONFLICT | a forbid.definitions[0] | a require[0].ref | policy logs: binding a forbids the policy logs, which binding a adds"}, "logs(a)"},
		{"a replacement", forbid("definitions: [b]") + bindingFile("must", "  require: [{ ref: a@1 }]\n") + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", ""),
			[]string{"RESOLVE_FORBIDDEN | e replacement.ref | no forbid.definitions[0] | policy b: binding no forbids the policy b, which exemption e adds"}, "b(exemption e)"},

		{"allow", forbid("capabilities: [logs-body], definitions: [logs]") + exemptionFile("e", exempt("allow logs")) + theAPI("", body), nil, "logs(api)"},
		{"allow for one binding", forbid("definitions: [logs]") + bindingFile("too", "  forbid: { definitions: [logs] }\n") + exemptionFile("e", exempt("allow logs", "binding: no")) + theAPI("", body),
			[]string{"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | too forbid.definitions[0] | policy logs: binding too forbids the policy logs, which apis.x.policies[0] adds"}, "logs(api)"},
		{"allow for another policy", forbid("definitions: [logs]") + exemptionFile("e", exempt("allow a")) + theAPI("", body),
			[]string{"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.definitions[0] | policy logs: binding no forbids the policy logs, which apis.x.policies[0] adds"}, "logs(api)"},
		{"allow on another route", forbid("definitions: [logs]") + exemptionFile("e", exempt("allow logs", "scope: { api: 'billing:x', routes: [{ path: /r }] }")) + theAPI("", body+"      routes: [{ path: /r }]\n"),
			[]string{"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.definitions[0] | policy logs: binding no forbids the policy logs, which apis.x.policies[0] adds"}, "logs(api)"},
		{"an expired allow", forbid("definitions: [logs]") + exemptionFile("e", exempt("allow logs", expired)) + theAPI("", body),
			[]string{"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref"}, ""},
		{"an expired allow next to an active one for another binding", forbid("definitions: [logs]") + bindingFile("too", "  forbid: { capabilities: [logs-body] }\n") + require("") + exemptionFile("e", exempt("allow logs", "binding: no")) + exemptionFile("f", exempt("allow logs", expired, "binding: too")) + theAPI("", body),
			[]string{"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref"}, "logs(must)"},
		{"an expired allow of what only bindings add", forbid("definitions: [logs]") + bindingFile("a", "  require: [{ ref: logs@2 }]\n") + require("") + definitionFile("logs@2.0.0", "    directions: [request]\n    capabilities: []\n    configSchema: {}\n") + exemptionFile("e", exempt("allow logs", expired)) + theAPI("", ""), []string{
			"RESOLVE_REQUIRE_FORBID_CONFLICT | no forbid.definitions[0] | a require[0].ref | policy logs: binding no forbids the policy logs, which binding a adds",
			"RESOLVE_VERSION_CONFLICT | must require[0].ref | a require[0].ref | policy logs: binding must resolves to logs@1.0.0, but binding a to logs@2.0.0"}, "logs(a)"},
		{"an expired allow of what is not forbidden", forbid("definitions: [a]") + exemptionFile("e", exempt("allow logs", expired)) + theAPI("", body), nil, "logs(api)"},
		{"an active one next to it", forbid("definitions: [logs]") + exemptionFile("e", exempt("allow logs", expired)) + exemptionFile("f", exempt("allow logs")) + theAPI("", body), nil, "logs(api)"},
		{"what bindings require stays", forbid("capabilities: [logs-body]") + require("") + exemptionFile("e", exempt("allow logs", expired)) + theAPI("", body),
			[]string{"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref"}, "logs(must)"},
		{"what bindings require stays, still forbidden", forbid("definitions: [logs], capabilities: [logs-body]") + require("") + exemptionFile("e", exempt("allow logs", expired)) + theAPI("", body), []string{
			"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref",
			"RESOLVE_REQUIRE_FORBID_CONFLICT | no forbid.definitions[0] | must require[0].ref | policy logs: binding no forbids the policy logs, which binding must adds"}, "logs(must)"},
		{"the earliest of the entries that give the capability", twice + forbid("capabilities: [modifies-body]") + bindingFile("must", "  require: [{ ref: twice@1, directions: [response] }]\n") + theAPI("", "      policies: [{ ref: twice@1, directions: [request] }]\n"),
			[]string{"RESOLVE_REQUIRE_FORBID_CONFLICT | no forbid.capabilities[0] | must require[0].ref | policy twice: binding no forbids the capability modifies-body, which binding must adds"}, "twice(must+api)"},
		{"by another major version", forbid("definitions: [logs@2]") + definitionFile("logs@2.0.0", "    directions: [request]\n    capabilities: []\n    configSchema: {}\n") + theAPI("", "      policies: [{ ref: logs@1 }]\n"), nil, "logs(api)"},
		{"one of the items does not hold", twice + forbid("capabilities: [modifies-body]") + theAPI("", "      policies: [{ ref: twice@1, directions: [response] }]\n"),
			[]string{"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.capabilities[0] | policy twice: binding no forbids the capability modifies-body, which apis.x.policies[0] adds"}, "twice(api)"},
		{"another prohibition that still holds without the entries", forbid("capabilities: [modifies-body]") + bindingFile("too", "  forbid: { definitions: [logs] }\n") + require("") + exemptionFile("e", exempt("allow logs", expired, "binding: no")) + theAPI("", body), []string{
			"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref",
			"RESOLVE_REQUIRE_FORBID_CONFLICT | too forbid.definitions[0] | must require[0].ref | policy logs: binding too forbids the policy logs, which binding must adds"}, "logs(must)"},
		{"the versions of what stays are compared again", forbid("capabilities: [logs-body]") + require("") + bindingFile("too", "  require: [{ ref: logs@2 }]\n") + definitionFile("logs@2.0.0", "    directions: [request]\n    capabilities: []\n    configSchema: {}\n") +
			exemptionFile("e", exempt("allow logs", expired, "binding: no")) + theAPI("", body), []string{
			"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref",
			"RESOLVE_VERSION_CONFLICT | too require[0].ref | must require[0].ref | policy logs: binding too resolves to logs@2.0.0, but binding must to logs@1.0.0"}, "logs(must)"},
		{"an ambiguous entry that the allow leaves out", forbid("capabilities: [logs-body]") + bindingFile("must", "  require: [{ ref: logs@1 }, { ref: logs@1 }]\n") + exemptionFile("e", exempt("allow logs", expired)) + theAPI("", body),
			[]string{"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref"}, "logs(must) logs#2(must)"},
		{"an ambiguous entry that stays", forbid("capabilities: [logs-body]") + bindingFile("must", "  require: [{ ref: logs@1 }, { ref: logs@1 }]\n") + exemptionFile("e", exempt("allow logs", expired)) + theAPI("", "      policies: [{ ref: logs@1 }]\n"),
			[]string{"RESOLVE_AMBIGUOUS | group apis.x.policies[0].ref | must require[0].ref | policy logs: apis.x.policies[0] cannot be told apart from binding must"}, "logs(must) logs#2(must) logs#3(api)"},
		{"an entry with the id of one that the allow leaves out", forbid("capabilities: [logs-body]") + exemptionFile("e", exempt("allow logs", expired)) + theAPI("", "      policies: [{ ref: logs@1, config: { body: true } }, { ref: b@1, id: logs }]\n"),
			[]string{"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref"}, "logs(api)"},
		{"another one that is forbidden has the id then", forbid("capabilities: [logs-body]") + bindingFile("too", "  forbid: { definitions: [b] }\n") + exemptionFile("e", exempt("allow logs", expired)) + theAPI("", "      policies: [{ ref: logs@1, config: { body: true } }, { ref: b@1, id: logs }]\n"), []string{
			"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref",
			"RESOLVE_FORBIDDEN | group apis.x.policies[1].ref | too forbid.definitions[0] | policy logs: binding too forbids the policy b, which apis.x.policies[1] adds"}, "logs(api)"},
		{"what is forbidden besides at the entry left out", forbid("capabilities: [logs-body]") + bindingFile("too", "  forbid: { definitions: [logs] }\n") + exemptionFile("e", exempt("allow logs", expired, "binding: no")) + theAPI("", body), []string{
			"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref",
			"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | too forbid.definitions[0] | policy logs: binding too forbids the policy logs, which apis.x.policies[0] adds"}, ""},
		{"the second entry after one that the allow leaves out", forbid("capabilities: [logs-body]") + require("") + exemptionFile("e", exempt("allow logs", expired)) + theAPI("", "      policies: [{ ref: logs@1, config: { body: true } }, { ref: logs@1 }]\n"),
			[]string{"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref"}, "logs(must+api)"},
		{"an entry that is forbidden only without the one before it", forbid("capabilities: [modifies-body]") + require(", directions: [request], config: { body: true }") + exemptionFile("e", exempt("allow logs", expired)) +
			theAPI("", "      policies: [{ ref: logs@1, directions: [response] }, { ref: logs@1, directions: [response] }]\n"), []string{
			"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref",
			"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[1].ref"}, "logs(must)"},
		{"what is forbidden besides is reported once", forbid("capabilities: [logs-body]") + bindingFile("too", "  forbid: { definitions: [a, logs] }\n") + bindingFile("must", "  require: [{ ref: a@1 }, { ref: logs@1 }]\n") + exemptionFile("e", exempt("allow logs", expired, "binding: no")) + theAPI("", body), []string{
			"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref",
			"RESOLVE_REQUIRE_FORBID_CONFLICT | too forbid.definitions[0] | must require[0].ref | policy a: binding too forbids the policy a, which binding must adds",
			"RESOLVE_REQUIRE_FORBID_CONFLICT | too forbid.definitions[1] | must require[1].ref | policy logs: binding too forbids the policy logs, which binding must adds"}, "a(must) logs(must)"},
		{"another version that the allow leaves out", forbid("capabilities: [logs-body]") + require(", config: { body: true }") + definitionFile("logs@2.0.0", "    directions: [request]\n    capabilities: []\n    configSchema: {}\n") +
			exemptionFile("e", exempt("allow logs", expired)) + theAPI("", "      policies: [{ ref: logs@2 }]\n"), []string{
			"RESOLVE_REQUIRE_FORBID_CONFLICT | no forbid.capabilities[0] | must require[0].ref | policy logs: binding no forbids the capability logs-body, which binding must adds"}, "logs(must)"},
		{"an allow for what stays is matched as well", forbid("definitions: [logs]") + bindingFile("other", "  exemptible: false\n  forbid: { capabilities: [logs-body] }\n") + require(", config: { body: true }") +
			exemptionFile("e", exempt("allow logs", expired, "binding: no")) + exemptionFile("f", exempt("allow logs", "binding: other")) + theAPI("", "      policies: [{ ref: logs@1, config: { body: false } }]\n"), []string{
			"EXEMPTION_NOT_EXEMPTIBLE | f ref | other exemptible",
			"RESOLVE_REQUIRE_FORBID_CONFLICT | no forbid.definitions[0] | must require[0].ref | policy logs: binding no forbids the policy logs, which binding must adds",
			"RESOLVE_REQUIRE_FORBID_CONFLICT | other forbid.capabilities[0] | must require[0].ref | policy logs: binding other forbids the capability logs-body, which binding must adds",
		}, "logs(must)"},
		{"a replacement is never left out", forbid("definitions: [logs]") + bindingFile("must", "  require: [{ ref: a@1 }]\n") + exemptionFile("e", exempt("replace a", "replacement: { ref: logs@1 }")) + exemptionFile("f", exempt("allow logs", expired)) + theAPI("", ""),
			[]string{"RESOLVE_FORBIDDEN | e replacement.ref | no forbid.definitions[0] | policy logs: binding no forbids the policy logs, which exemption e adds"}, "logs(exemption e)"},
		{"what the entries left out provided is missing", forbid("definitions: [a]") + exemptionFile("e", exempt("allow a", expired)) + theAPI("", "      policies: [{ ref: a@1 }, { ref: need@1 }]\n"), []string{
			"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref",
			"RESOLVE_DEPENDENCY | group apis.x.policies[1].ref | policy need, which apis.x.policies[1] adds, needs the fact who, but no policy of the request provides it"}, "need(api)"},
		{"an allow of a binding that allows none", bindingFile("no", "  exemptible: false\n  forbid: { definitions: [logs] }\n") + exemptionFile("e", exempt("allow logs")) + theAPI("", body+"      routes: [{ path: /r }]\n"), []string{
			"EXEMPTION_NOT_EXEMPTIBLE | e ref | no exemptible",
			"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.definitions[0] | policy logs: binding no forbids the policy logs, which apis.x.policies[0] adds"}, "logs(api)"},
		{"an expired allow of a binding that allows none", bindingFile("no", "  exemptible: false\n  forbid: { definitions: [logs] }\n") + exemptionFile("e", exempt("allow logs", expired)) + theAPI("", body), []string{
			"EXEMPTION_NOT_EXEMPTIBLE | e ref | no exemptible",
			"RESOLVE_FORBIDDEN | group apis.x.policies[0].ref | no forbid.definitions[0] | policy logs: binding no forbids the policy logs, which apis.x.policies[0] adds"}, "logs(api)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := resolveX(t, "prod", exemptionDefinitions+tt.text, date)
			same(t, "problems", problemsOf(a), tt.want)
			lines := summary(a)
			got := ""
			for _, l := range lines {
				if rest, ok := strings.CutPrefix(l, "default:"); ok {
					got = strings.TrimSpace(rest)
				}
			}
			if got != tt.chain {
				t.Errorf("default: got %q, want %q", got, tt.chain)
			}
		})
	}
}

// The warning names the exemption that expired last, the first of those that
// expired on the same day, and one of a group with its path.
func TestAllowExpiredNamesTheLast(t *testing.T) {
	forbid := "forbid: { definitions: [logs] }"
	const api = "      policies: [{ ref: logs@1 }]\n"
	for _, tt := range []struct{ text, want string }{
		{bindingFile("no", "  "+forbid+"\n") + exemptionFile("a", exempt("allow logs", "expires: 2027-03-01")) + exemptionFile("b", exempt("allow logs", "expires: 2027-05-01")) +
			exemptionFile("c", exempt("allow logs", "expires: 2027-04-01")) + exemptionFile("d", exempt("allow logs", "expires: 2027-05-01")) + theAPI("", api),
			"binding no forbids the policy logs, and exemption b, which allowed it, expired at the end of 2027-05-01"},
		{theAPI("  policyBindings: { no: { reason: test, selector: {}, "+forbid+" } }\n  exemptions:\n    a:\n      reason: test\n"+indent(exempt("allow logs", "scope: { api: x }", "expires: 2027-05-01"), 4), api),
			"binding billing:no forbids the policy logs, and exemption billing:a, which allowed it, expired at the end of 2027-05-01"},
	} {
		a := resolveX(t, "prod", exemptionDefinitions+tt.text, date)
		want := "apis.x.policies[0].ref: " + tt.want + "; the entry is left out"
		if got := a.Chains[0].Problems; len(got) != 1 || got[0].Places[0].Text != want || len(got[0].Places) != 1 {
			t.Errorf("got %v, want one with only the place %q", problemsOf(a), want)
		}
	}
}

// At the item of forbid, a finding says who adds the policy.
func TestForbidden(t *testing.T) {
	forbid := bindingFile("no", "  forbid: { definitions: [b] }\n")
	for _, tt := range []struct{ text, want string }{
		{theAPI("", "      policies: [{ ref: b@1 }]\n"), "an API adds the policy b"},
		{bindingFile("must", "  require: [{ ref: a@1 }]\n") + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", ""), "exemption e adds the policy b"},
		{bindingFile("a", "  require: [{ ref: b@1 }]\n") + theAPI("", ""), "binding a requires the policy b"},
		{strings.Replace(forbid, "  forbid", "  require: [{ ref: b@1 }]\n  forbid", 1) + theAPI("", ""), "require[0] requires the policy b"},
	} {
		c := resolveX(t, "prod", exemptionDefinitions+forbid+tt.text, date).Chains[0]
		if want := "forbid.definitions[0]: " + tt.want + ", which this forbids"; len(c.Problems) != 1 || !slices.ContainsFunc(c.Problems[0].Places, func(pl Place) bool { return pl.Text == want }) {
			t.Errorf("got %d problems, want one with %q", len(c.Problems), want)
		}
	}
}

// A chain names each exemption that takes effect in it once.
func TestApplied(t *testing.T) {
	c := resolveX(t, "prod", exemptionDefinitions+bindingFile("must", "  require: [{ ref: a@1 }, { ref: a@1, id: again }]\n  forbid: { definitions: [logs], capabilities: [modifies-headers] }\n")+
		exemptionFile("allow", exempt("allow logs"))+exemptionFile("other", exempt("skip b"))+exemptionFile("skip", exempt("skip a"))+
		exemptionFile("late", exempt("skip a", "expires: 2027-05-31"))+exemptionFile("route", exempt("skip a", "scope: { api: 'billing:x', routes: [{ path: /r }] }"))+
		theAPI("", "      policies: [{ ref: logs@1 }, { ref: logs@1, id: own }]\n      routes: [{ path: /r }]\n"), date).Chains[1]
	var got []string
	for _, x := range c.Applied {
		got = append(got, x.Name)
	}
	same(t, "exemptions", got, []string{"allow", "skip"})
	if len(c.Problems) > 0 {
		t.Errorf("got a %s", c.Problems[0].Code)
	}
}

// Which requirements a replacement meets for the policy it replaces: those
// of the level of its exemption and of the levels below (spec 002,
// Requirements by category).
func TestReplacementMeetsRequirement(t *testing.T) {
	const (
		oneOf = "auth: { reason: test, selector: {}, require: [{ category: authentication, oneOf: [a@1] }] }"
		entry = "own: { reason: test, selector: {}, require: [{ ref: a@1 }] }"
		apis  = "  apis: { x: { host: x.example.com, upstream: https://x.internal } }\n"
		swap  = "  exemptions: { e: { reason: test, mode: replace, ref: a, replacement: { ref: b@1 }, scope: { api: 'billing/sub:x' }, expires: 2027-06-30 } }\n"
		above = "  policyBindings: { "
	)
	for _, tt := range []struct {
		name, billing, sub string
		want               []string
	}{
		{"of the group above", above + oneOf + " }\n", above + entry + " }\n" + swap, []string{"RESOLVE_REQUIREMENT_UNMET"}},
		{"of the group itself", "", above + entry + ", " + oneOf + " }\n" + swap, nil},
		{"of the group below", above + entry + " }\n" + swap, above + oneOf + " }\n", nil},
	} {
		r := resolver(t, "prod", exemptionDefinitions+groupFile("billing", tt.billing)+groupFile("billing/sub", tt.sub+apis))
		g := r.ix.Groups["billing/sub"]
		var got []string
		for _, p := range r.API(g, g.APIs.V["x"], date).Chains[0].Problems {
			got = append(got, string(p.Code))
		}
		same(t, tt.name, got, tt.want)
	}
}

// Requirements by category, facts and the warning about plans (spec 002,
// Requirements by category, Dependencies between policies).
func TestRequirements(t *testing.T) {
	oneOf := func(name, items string) string {
		return bindingFile(name, "  require: [{ category: authentication, oneOf: ["+items+"] }]\n")
	}
	const (
		plans = "      plans: { basic: {} }\n"
		route = "      routes: [{ path: /r }]\n"
		unmet = "RESOLVE_REQUIREMENT_UNMET | auth require[0].category | group apis.x: binding auth requires one of "
	)
	base := bindingFile("base", "  require: [{ ref: a@1 }]\n")
	forbidA := bindingFile("no", "  forbid: { definitions: [a] }\n") + exemptionFile("over", exempt("allow a", "expires: 2027-05-31"))
	login := definitionFile("login", "    directions: [request, response]\n    capabilities: []\n    provides: [client-identity]\n    configSchema: {}\n")
	limit := definitionFile("limit", "    directions: [request, response]\n    capabilities: []\n    provides: [plan-limits]\n    configSchema: {}\n")
	// copied is a definition with the filter of gwr-contract-rate-limit, and
	// known an API whose clients login tells.
	copied := strings.NewReplacer("type: wasm, image: registry.internal/policy:1.0.0, digest: sha256:"+strings.Repeat("0", 64), "type: envoy, filter: gwr.contract_rate_limit").
		Replace(definitionFile("copied", "    directions: [request]\n    capabilities: []\n    configSchema: {}\n"))
	known := func(policies, routes string) string {
		return login + limit + copied + theAPI("", plans+"      policies: [{ ref: login@1 }"+policies+"]\n"+routes)
	}
	// An allow for login has expired, and other replaces what base requires.
	swapped := oneOf("auth", "login@1") + strings.ReplaceAll(login, "traffic", "authentication") + strings.ReplaceAll(strings.ReplaceAll(login, "traffic", "authentication"), "login", "other") +
		strings.ReplaceAll(strings.ReplaceAll(forbidA, "[a]", "[login]"), "ref: a", "ref: login") +
		bindingFile("base", "  require: [{ ref: login@1, directions: [response] }]\n") + exemptionFile("e", exempt("replace login", "replacement: { ref: other@1, directions: [response] }"))
	who := strings.ReplaceAll(strings.ReplaceAll(login, "login", "tell"), "client-identity", "who")
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"met", oneOf("auth", "a@1, b@1") + theAPI("", "      policies: [{ ref: b@1 }]\n"+route), nil},
		{"met under an id", oneOf("auth", "b@1.0.0") + theAPI("", "      policies: [{ ref: b@1, id: own }]\n"), nil},
		{"unmet everywhere", oneOf("auth", "a@1, b@1, a@1.0.0") + theAPI("", route), []string{unmet + "a@1, b@1, a@1.0.0 for the category authentication"}},
		{"met by an older version than the item resolves to", oneOf("auth", "a@1") +
			strings.Replace(definitionFile("a@1.1.0", "    directions: [request]\n    capabilities: []\n    configSchema: {}\n"), "category: traffic", "category: authentication", 1) +
			theAPI("", "      policies: [{ ref: a@1.0.0 }]\n"), nil},
		{"unmet by another version than the exact one", oneOf("auth", "a@1.0.0") +
			strings.Replace(definitionFile("a@1.1.0", "    directions: [request]\n    capabilities: []\n    configSchema: {}\n"), "category: traffic", "category: authentication", 1) +
			theAPI("", "      policies: [{ ref: a@1 }]\n"), []string{unmet + "a@1.0.0 for the category authentication"}},
		{"unmet by a version of another category", oneOf("auth", "a@1") +
			strings.Replace(definitionFile("a@1.1.0", "    directions: [request]\n    capabilities: []\n    configSchema: {}\n"), "category: traffic", "category: authentication", 1) +
			definitionFile("a@1.0.1", "    directions: [request]\n    capabilities: []\n    configSchema: {}\n") +
			theAPI("", "      policies: [{ ref: a@1.0.1 }]\n"), []string{unmet + "a@1 for the category authentication"}},
		{"an item listed twice", oneOf("auth", "a@1, a@1") + theAPI("", ""), []string{unmet + "a@1 for the category authentication"}},
		{"unmet on one route", oneOf("auth", "b@1") + theAPI("", "      policies: [{ ref: b@1 }]\n      routes: [{ path: /r, drop: [b] }, { path: /s }]\n"),
			[]string{"RESOLVE_REQUIREMENT_UNMET | group apis.x.routes[0] | auth require[0].category | binding auth requires one of b@1 for the category authentication"}},
		{"on the response only", bindingFile("auth", "  require: [{ category: authentication, oneOf: [login@1] }, { category: logging, oneOf: [logs@1] }]\n") +
			strings.Replace(definitionFile("login", "    directions: [request, response]\n    capabilities: []\n    configSchema: {}\n"), "category: traffic", "category: authentication", 1) +
			theAPI("", "      policies: [{ ref: login@1, directions: [response] }, { ref: logs@1, directions: [response] }]\n"),
			[]string{unmet + "login@1 for the category authentication"}},
		{"authorization on the response only", bindingFile("auth", "  require: [{ category: authorization, oneOf: [login@1] }]\n") + strings.ReplaceAll(login, "traffic", "authorization") + theAPI("", "      policies: [{ ref: login@1, directions: [response] }]\n"),
			[]string{unmet + "login@1 for the category authorization"}},
		{"an item with an error leaves it out", oneOf("auth", "a@1, logs@1") + oneOf("too", "a@1, c@1") + theAPI("", ""), nil},
		{"an item of a definition whose category is not known", oneOf("auth", "login@1") + strings.ReplaceAll(login, "traffic", "nonsense") + theAPI("", ""), nil},
		{"an item of a definition with a version that is left out", oneOf("auth", "login@1") + strings.ReplaceAll(login, "traffic", "authentication") +
			strings.NewReplacer("traffic", "authentication", "1.0.0", "1.1.0", "gatewright.org/v1alpha1", "gatewright.org/v9").Replace(login) + theAPI("", ""), nil},
		{"not in an incomplete chain", oneOf("auth", "a@1") + theAPI("", "      policies: [{ ref: c@1 }]\n"), nil},
		{"after a skip", oneOf("auth", "a@1") + base + exemptionFile("e", exempt("skip a")) + theAPI("", ""), []string{unmet + "a@1 for the category authentication"}},
		{"a replacement takes over", oneOf("auth", "a@1") + base + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", ""), nil},
		{"but not what the instance did not meet", oneOf("auth", "logs@1") + bindingFile("too", "  require: [{ category: logging, oneOf: [logs@1] }]\n") + base + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", ""),
			[]string{"RESOLVE_REQUIREMENT_UNMET | too require[0].category | group apis.x: binding too requires one of logs@1 for the category logging"}},
		{"nor for a binding that allows no exemption", bindingFile("auth", "  exemptible: false\n  require: [{ category: authentication, oneOf: [a@1] }]\n") + base + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", ""),
			[]string{unmet + "a@1 for the category authentication"}},
		{"nor for another binding than the one it names", oneOf("auth", "a@1") + base + exemptionFile("e", exempt("replace a", "binding: base", "replacement: { ref: b@1 }")) + theAPI("", ""),
			[]string{unmet + "a@1 for the category authentication"}},
		{"a requirement of a lower level", base + exemptionFile("e", exempt("replace a", "binding: base", "replacement: { ref: b@1 }")) +
			theAPI("  policyBindings: { auth: { reason: test, selector: {}, require: [{ category: authentication, oneOf: [a@1] }] } }\n", ""), nil},
		{"a requirement of a higher level", oneOf("auth", "a@1") +
			theAPI("  policyBindings: { own: { reason: test, selector: {}, require: [{ ref: a@1 }] } }\n  exemptions:\n    e:\n      reason: test\n"+indent(exempt("replace a", "scope: { api: x }", "replacement: { ref: b@1 }"), 4), ""),
			[]string{unmet + "a@1 for the category authentication"}},
		{"a replacement takes over what an entry of the API met", oneOf("auth", "login@1") + strings.ReplaceAll(login, "traffic", "authentication") + strings.ReplaceAll(strings.ReplaceAll(login, "traffic", "authentication"), "login", "other") +
			bindingFile("base", "  require: [{ ref: login@1, directions: [response] }]\n") + exemptionFile("e", exempt("replace login", "replacement: { ref: other@1, directions: [response] }")) +
			theAPI("", "      policies: [{ ref: login@1 }]\n"), nil},
		{"nor what an expired allow no longer permits", swapped + theAPI("", "      policies: [{ ref: login@1 }]\n"), []string{
			"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref",
			"RESOLVE_REQUIREMENT_UNMET | auth require[0].category | group apis.x: binding auth requires one of login@1 for the category authentication",
		}},
		{"nor what one no longer permits elsewhere than on one route", swapped + exemptionFile("renewed", exempt("allow login", "scope: { api: 'billing:x', routes: [{ path: /a }] }")) +
			theAPI("", "      policies: [{ ref: login@1 }]\n      routes: [{ path: /a }]\n"), []string{
			"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref",
			"RESOLVE_REQUIREMENT_UNMET | auth require[0].category | group apis.x: binding auth requires one of login@1 for the category authentication",
		}},
		{"what a replacement is itself", oneOf("auth", "b@1") + base + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", ""), nil},

		{"a fact", base + theAPI("", "      policies: [{ ref: need@1 }]\n"), nil},
		{"a fact for the response", definitionFile("late", "    directions: [response]\n    capabilities: []\n    requires: [who]\n    configSchema: {}\n") + theAPI("", "      policies: [{ ref: late@1 }, { ref: a@1 }]\n"), nil},
		{"a fact for itself", definitionFile("self", "    directions: [request]\n    capabilities: []\n    provides: [who]\n    requires: [who]\n    configSchema: {}\n") + theAPI("", "      policies: [{ ref: self@1 }]\n"),
			[]string{"RESOLVE_DEPENDENCY | group apis.x.policies[0].ref | policy self, which apis.x.policies[0] adds, needs the fact who, but no policy of the request provides it"}},
		{"a missing fact", theAPI("", "      policies: [{ ref: need@1 }]\n"),
			[]string{"RESOLVE_DEPENDENCY | group apis.x.policies[0].ref | policy need, which apis.x.policies[0] adds, needs the fact who, but no policy of the request provides it"}},
		{"a fact that comes later, for a binding", bindingFile("late", "  require: [{ ref: need@1 }]\n  place: [{ ref: a, phase: pre-upstream }]\n") + theAPI("", "      policies: [{ ref: a@1, id: mine }]\n"), []string{"RESOLVE_DEPENDENCY | late require[0].ref | policy need, which binding late adds, needs the fact who, but only a later policy provides it"}},
		{"a fact that comes later", bindingFile("late", "  place: [{ ref: a, phase: pre-upstream }]\n") + theAPI("", "      policies: [{ ref: need@1 }, { ref: a@1 }]\n"),
			[]string{"RESOLVE_DEPENDENCY | group apis.x.policies[0].ref | policy need, which apis.x.policies[0] adds, needs the fact who, but only the later policy a provides it"}},
		{"a fact that comes later, for a replacement", base + bindingFile("late", "  place: [{ ref: tell, phase: pre-upstream }]\n") + strings.Replace(who, ", response", "", 1) + exemptionFile("e", exempt("replace a", "replacement: { ref: need@1 }")) + theAPI("", "      policies: [{ ref: tell@1 }]\n"),
			[]string{"RESOLVE_DEPENDENCY | e replacement.ref | e replacement | policy need, which exemption e adds, needs the fact who, but only a later policy provides it"}},
		{"a fact of a replacement that keeps its place after an expired allow", bindingFile("base", "  require: [{ ref: early@1, directions: [response] }]\n") +
			strings.Replace(strings.ReplaceAll(login, "login", "early"), "    capabilities", "    defaultPhase: { request: pre-auth }\n    capabilities", 1) + who +
			strings.ReplaceAll(strings.ReplaceAll(forbidA, "[a]", "[early]"), "ref: a", "ref: early") + exemptionFile("e", exempt("replace early", "replacement: { ref: tell@1 }")) +
			theAPI("", "      policies: [{ ref: early@1 }, { ref: need@1 }]\n"), []string{"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref"}},
		{"a fact that stays after a skip, but comes later", base + bindingFile("late", "  require: [{ ref: need@1 }]\n  place: [{ ref: need, phase: auth }]\n") + exemptionFile("e", exempt("skip a")) + theAPI("", "      policies: [{ ref: a@1 }]\n"),
			[]string{"RESOLVE_DEPENDENCY | late require[0].ref | policy need, which binding late adds, needs the fact who, but only a later policy provides it"}},
		{"a fact that a replacement does not provide", base + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", "      policies: [{ ref: need@1 }]\n"),
			[]string{"RESOLVE_DEPENDENCY | group apis.x.policies[0].ref | e replacement | policy need, which apis.x.policies[0] adds, needs the fact who, but no policy of the request provides it"}},
		{"a fact that a skip removes", base + exemptionFile("e", exempt("skip a")) + theAPI("", "      policies: [{ ref: need@1 }]\n"),
			[]string{"RESOLVE_DEPENDENCY | group apis.x.policies[0].ref | e ref | policy need, which apis.x.policies[0] adds, needs the fact who, but no policy of the request provides it"}},
		{"a fact that two exemptions remove", bindingFile("base", "  require: [{ ref: b@1 }, { ref: a@1 }]\n") + bindingFile("more", "  require: [{ ref: a@1, id: again }]\n") + exemptionFile("d", exempt("skip b")) + exemptionFile("e", exempt("skip a", "binding: base")) + exemptionFile("f", exempt("skip a", "binding: more")) + theAPI("", "      policies: [{ ref: need@1 }]\n"),
			[]string{"RESOLVE_DEPENDENCY | group apis.x.policies[0].ref | e ref | policy need, which apis.x.policies[0] adds, needs the fact who, but no policy of the request provides it"}},
		{"a fact that a skip removes, next to one that has expired", base + exemptionFile("d", exempt("skip a", "expires: 2027-05-31")) + exemptionFile("e", exempt("skip a")) + theAPI("", "      policies: [{ ref: need@1 }]\n"),
			[]string{"RESOLVE_DEPENDENCY | group apis.x.policies[0].ref | e ref | policy need, which apis.x.policies[0] adds, needs the fact who, but no policy of the request provides it"}},
		{"a fact that a skip removes, with the id taken by another policy", base + exemptionFile("e", exempt("skip a")) + theAPI("", "      policies: [{ ref: need@1 }, { ref: b@1, id: a }]\n"), []string{"RESOLVE_DEPENDENCY | group apis.x.policies[0].ref | e ref | policy need, which apis.x.policies[0] adds, needs the fact who, but no policy of the request provides it"}},
		{"a fact that a skip leaves on the response only", who + bindingFile("base", "  require: [{ ref: tell@1 }]\n") + exemptionFile("e", exempt("skip tell")) + theAPI("", "      policies: [{ ref: tell@1, directions: [response] }, { ref: need@1 }]\n"), []string{"RESOLVE_DEPENDENCY | group apis.x.policies[1].ref | e ref | policy need, which apis.x.policies[1] adds, needs the fact who, but no policy of the request provides it"}},
		{"a skip of another policy is not named", bindingFile("base", "  require: [{ ref: b@1 }]\n") + exemptionFile("e", exempt("skip b")) + theAPI("", "      policies: [{ ref: need@1 }]\n"),
			[]string{"RESOLVE_DEPENDENCY | group apis.x.policies[0].ref | policy need, which apis.x.policies[0] adds, needs the fact who, but no policy of the request provides it"}},
		{"no order after a phase with an error", bindingFile("p1", "  place: [{ ref: need, phase: auth }]\n") + bindingFile("p2", "  place: [{ ref: need, phase: pre-auth }]\n") + theAPI("", "      policies: [{ ref: need@1 }]\n"),
			[]string{"RESOLVE_CONFLICT | p2 place[0].phase | p1 place[0].phase | policy need: binding p1 and binding p2 set different phases"}},

		{"no order after a place with an error", bindingFile("p", "  place: [{ ref: need, phase: respond }]\n") + theAPI("", "      policies: [{ ref: need@1 }]\n"), nil},
		{"a replacement of a policy with two phases has the first", bindingFile("p1", "  require: [{ ref: a@1 }]\n  place: [{ ref: a, phase: pre-auth }, { ref: a, phase: post-auth }]\n") + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", "      policies: [{ ref: need@1 }]\n"),
			[]string{"RESOLVE_DEPENDENCY | group apis.x.policies[0].ref | e replacement | policy need, which apis.x.policies[0] adds, needs the fact who, but no policy of the request provides it"}},
		{"no order after a replacement with the phase of one with an error", bindingFile("p", "  require: [{ ref: b@1, phase: respond }]\n") + exemptionFile("e", exempt("replace b", "replacement: { ref: need@1 }")) + theAPI("", ""), nil},

		{"plans", base + theAPI("", plans), nil},
		{"plans without a policy that tells who calls", theAPI("", plans+"      policies: [{ ref: b@1 }]\n"), []string{"RESOLVE_CONTRACTS_UNENFORCED | group apis.x.plans"}},
		{"plans with a policy that tells who calls on the response only", login + theAPI("", plans+"      policies: [{ ref: login@1, directions: [response] }]\n"), []string{"RESOLVE_CONTRACTS_UNENFORCED | group apis.x.plans"}},
		{"plans, dropped on one route", theAPI("", plans+"      policies: [{ ref: a@1 }]\n      routes: [{ path: /r, drop: [a] }]\n"), []string{"RESOLVE_CONTRACTS_UNENFORCED | group apis.x.plans"}},
		{"plans after a skip", base + exemptionFile("e", exempt("skip a")) + theAPI("", plans), nil},
		{"plans after a skip, dropped as well", base + exemptionFile("e", exempt("skip a")) + theAPI("", plans+"      policies: [{ ref: a@1 }]\n      routes: [{ path: /r, drop: [a] }]\n"), nil},
		{"plans after a replacement", base + exemptionFile("e", exempt("replace a", "replacement: { ref: b@1 }")) + theAPI("", plans), nil},
		{"plans after a skip of another policy", bindingFile("base", "  require: [{ ref: b@1 }]\n") + exemptionFile("e", exempt("skip b")) + theAPI("", plans), []string{"RESOLVE_CONTRACTS_UNENFORCED | group apis.x.plans"}},
		{"plans after a skip of another policy, while an expired allow leaves out who calls", bindingFile("base", "  require: [{ ref: b@1 }]\n") + exemptionFile("e", exempt("skip b")) +
			forbidA + theAPI("", plans+"      policies: [{ ref: a@1 }]\n"), []string{"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref", "RESOLVE_CONTRACTS_UNENFORCED | group apis.x.plans"}},
		{"plans after a skip of what tells who calls on the response only", login + bindingFile("base", "  require: [{ ref: login@1, directions: [response] }]\n") + exemptionFile("e", exempt("skip login")) +
			strings.ReplaceAll(strings.ReplaceAll(forbidA, "[a]", "[login]"), "ref: a", "ref: login") + theAPI("", plans+"      policies: [{ ref: login@1 }]\n"),
			[]string{"RESOLVE_ALLOW_EXPIRED | group apis.x.policies[0].ref", "RESOLVE_CONTRACTS_UNENFORCED | group apis.x.plans"}},
		{"no plans", theAPI("", "      plans: {}\n"), nil},
		{"plans that nothing limits", known("", ""), []string{"RESOLVE_PLANS_UNENFORCED | group apis.x.plans"}},
		{"plans that a custom policy limits", known(", { ref: limit@1 }", ""), nil},
		{"plans that a custom policy limits on the response only", known(", { ref: limit@1, directions: [response] }", ""), []string{"RESOLVE_PLANS_UNENFORCED | group apis.x.plans"}},
		{"plans that a copy of the standard policy limits", known(", { ref: copied@1 }", ""), nil},
		{"plans, limited on one route only", known("", "      routes: [{ path: /r, policies: [{ ref: copied@1 }] }]\n"), []string{"RESOLVE_PLANS_UNENFORCED | group apis.x.plans"}},
		{"plans, with a route that drops the limit", known(", { ref: copied@1 }", "      routes: [{ path: /r, drop: [copied] }]\n"), nil},
		{"plans, with a route that drops the limit by its id", known(", { ref: limit@1, id: own }", "      routes: [{ path: /r, drop: [own] }]\n"), nil},
		{"plans, with a route that drops another policy", login + theAPI("", plans+"      policies: [{ ref: b@1 }]\n      routes: [{ path: /s, policies: [{ ref: login@1 }], drop: [b] }]\n"), []string{"RESOLVE_PLANS_UNENFORCED | group apis.x.plans", "RESOLVE_CONTRACTS_UNENFORCED | group apis.x.plans"}},
		{"plans, with a route that drops a limit on the response", login + limit + theAPI("", plans+"      policies: [{ ref: limit@1, directions: [response] }]\n      routes: [{ path: /s, policies: [{ ref: login@1 }], drop: [limit] }]\n"), []string{"RESOLVE_PLANS_UNENFORCED | group apis.x.plans", "RESOLVE_CONTRACTS_UNENFORCED | group apis.x.plans"}},
		{"plans, with a route that drops another policy and the limit", known(", { ref: b@1 }, { ref: copied@1 }", "      routes: [{ path: /r, drop: [b, copied] }]\n"), nil},
		{"plans, with a route that drops who calls and the limit", known(", { ref: copied@1 }", "      routes: [{ path: /r, drop: [login, copied] }]\n"), []string{"RESOLVE_CONTRACTS_UNENFORCED | group apis.x.plans"}},
		{"plans with a limit, but without who calls", copied + theAPI("", plans+"      policies: [{ ref: copied@1 }]\n"), []string{"RESOLVE_CONTRACTS_UNENFORCED | group apis.x.plans"}},
		{"plans after a skip of the limit", bindingFile("base", "  require: [{ ref: copied@1 }]\n") + exemptionFile("e", exempt("skip copied")) + known("", ""), nil},
		{"plans after a replacement of the limit", bindingFile("base", "  require: [{ ref: copied@1 }]\n") + exemptionFile("e", exempt("replace copied", "replacement: { ref: b@1 }")) + known("", ""), nil},
		{"plans after a skip of another policy than the limit", bindingFile("base", "  require: [{ ref: b@1 }]\n") + exemptionFile("e", exempt("skip b")) + known("", ""), []string{"RESOLVE_PLANS_UNENFORCED | group apis.x.plans"}},
		{"plans with a policy whose implementation has an error", strings.Replace(known(", { ref: copied@1 }", ""), "filter: gwr.contract_rate_limit", "filter: 5", 1), nil},
		{"plans without a limit in an incomplete chain", known(", { ref: c@1 }", ""), nil},
		{"no plans and no limit", login + theAPI("", "      plans: {}\n      policies: [{ ref: login@1 }]\n"), nil},
		{"plans in an incomplete chain", theAPI("", plans+"      policies: [{ ref: c@1 }]\n"), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, _ := resolverWith(t, "prod", exemptionDefinitions+tt.text)
			g := r.ix.Groups["billing"]
			same(t, "problems", problemsOf(r.API(g, g.APIs.V["x"], date)), tt.want)
		})
	}
}
