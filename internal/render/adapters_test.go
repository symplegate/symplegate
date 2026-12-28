package render

import (
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	rules "github.com/envoyproxy/go-control-plane/envoy/config/common/mutation_rules/v3"
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	headermutation "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/header_mutation/v3"
	jwt "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/jwt_authn/v3"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// Whatever the schema of an adapter accepts can be built, and the messages
// follow the rules of Envoy's API.
// testCodeConfig marks the problems of the config checks below.
var testCodeConfig = finding.Define("TEST_CONFIG", finding.Error, "A test code.")

func TestAcceptedConfigsBuild(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	durations := []string{"", "", "1s", "0s", "007m", "99999h", "100000s", "100ms", "1d", "5m"}
	hosts := []string{"", "a.example.com", "a:8443", "A.example.com", "a..b", "10.0.0.1:80", "a:65536", "a:65535"}
	paths := []string{"", "/", "/v2", "/v2/", "/a.b/c~d", "/../a", "/a%20b", "v2"}
	lists := []string{"", "", "[]", "[GET]", "['*']", "[x-a, x-b]", "['a b']"}
	changes := []string{
		"", "{ remove: [x-a] }", "{ set: { x-a: '100% %REQ(a)%' } }", "{ append: { x-a: b, x-b: c }, set: { x-a: d } }", "{ set: { host: a } }", "{ set: { x-a: '' } }",
		"{ set: { 'x a': b } }", "{ remove: [] }", "{ append: { \"!#$%&'*+.^_`|~\": '~' } }",
	}
	options := map[string]map[string][]string{
		"envoy.filters.http.buffer": {"maxRequestBytes": {"0", "1", "1.0", "1e3", "4294967295", "4294967296", "-1", "x"}},
		"envoy.filters.http.local_ratelimit": {
			"requests": {"", "0", "1", "4294967295", "4294967296", "2.5"},
			"per":      durations,
			"burst":    {"", "", "1", "0", "4294967295"},
		},
		"envoy.filters.http.rbac": {
			"allow":          {"", "[]", "[0.0.0.0/0]", "[10.0.0.0/8, 10.0.0.0/8, '::/0']", "[10.0.0.1/8]", "['::ffff:10.0.0.0/104']", "[10.0.0.0]"},
			"deny":           {"", "['2001:db8::1/128']", "[255.255.255.255/32]", "[x]"},
			"requireHeaders": {"", "[X-A, x-a]", "[':path']", "[a b]", "[\"!#$%&'*+.^_`|~\"]", "[]"},
		},
		"envoy.filters.http.jwt_authn": {
			"issuer":    {"a", "https://login.example.com", "''"},
			"audiences": {"[a]", "[a, 'https://b/%']", "[]"},
			"jwksUri":   {"'https://a.example.com/k'", "'http://10.0.0.1'", "'https://[2001:db8::1]:8443/k?a=%20'", "'https://a:65535?x'", "'ftp://a'", "'https://a:0/k'", "'https://a_b/k'", "'https://[::1/k'"},
			"forward":   {"", "true", "false", "1"},
		},
		"envoy.filters.http.cors": {
			"allowOrigins":     {"['*']", "['https://a.example.com', 'https://*.example.com:8443']", "['null']", "[a]", "[]"},
			"allowMethods":     lists,
			"allowHeaders":     lists,
			"exposeHeaders":    lists,
			"maxAge":           durations,
			"allowCredentials": {"", "", "true", "false"},
		},
		"envoy.filters.http.header_mutation": {"request": changes, "response": changes},
		"gwr.route": {
			"timeout":     durations,
			"idleTimeout": durations,
			"retries":     {"", "", "{ max: 1 }", "{ max: 5, on: [reset, 5xx], perTryTimeout: 1ms }", "{ max: 0 }", "{ on: [reset] }"},
			"rewrite":     {"", "", "{}", "{ path: /v2 }", "{ host: 'a:1', path: / }", "{ path: /a/../b }"},
			"redirect":    {"", "", "{ host: a.example.com }", "{ path: /v2, status: 308, scheme: http }", "{ path: /, status: 301 }", "{ status: 302 }"},
		},
		"gwr.access_log": {
			"includeHeaders": {"", "true", "false", "1"},
			"headers":        {"", "[]", "[x-b, x-a]", "[x-a, x-a]", "[authorization]", "[X-A]", "[user_agent]"},
		},
		"gwr.soap_fault": {"any": {"", "true"}},
	}
	for _, field := range []string{"host", "path"} {
		// More of these on their own.
		for _, v := range map[string][]string{"host": hosts, "path": paths}[field] {
			options["gwr.route"]["rewrite"] = append(options["gwr.route"]["rewrite"], "{ "+field+": '"+v+"' }")
			options["gwr.route"]["redirect"] = append(options["gwr.route"]["redirect"], "{ "+field+": '"+v+"' }")
		}
	}
	for filter, fields := range options {
		accepted := 0
		for range 6000 {
			var parts []string
			for name, values := range fields {
				if v := values[r.IntN(len(values))]; v != "" {
					parts = append(parts, name+": "+v)
				}
			}
			text := "{ " + strings.Join(parts, ", ") + " }"
			docs, _ := source.Parse("config", []byte(text))
			root := docs[0].Root
			problems, err := schema.AdapterOf(model.TypeEnvoy, filter).Config.CheckConfig(root, root, "config", nil, schema.ConfigCheck{Config: testCodeConfig, Credential: schema.CodeCredentialLiteral, Required: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(problems) > 0 {
				continue
			}
			accepted++
			policy := "x " + strings.TrimPrefix(filter, "envoy.filters.http.") + " " + text
			a := api(func(a *resolve.API) {
				a.Chains = []*resolve.Chain{policies(t, "/a.b/c", policy), policies(t, "", policy)}
			})
			b := testBuilder()
			rc, slots, _ := b.groupRoutes([]*resolve.API{a})
			b.add(routesFile("g"), rc)
			if b.err != nil || slots != minSlots {
				t.Errorf("%s: %s: %v", filter, text, b.err)
			}
		}
		if accepted < 100 {
			t.Errorf("%s: only %d accepted", filter, accepted)
		}
	}
}

// Envoy sends a value of a header exactly as it is configured.
func FuzzLiteral(f *testing.F) {
	for _, s := range []string{"a", "%", "%%", "100% %REQ(authorization)%", "%%%", "a%b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, value string) {
		// A reader of the format: "%%" is a percent sign, any other one starts
		// a variable.
		var got strings.Builder
		format := literal(value)
		for i := 0; i < len(format); i++ {
			if format[i] == '%' {
				if i++; i == len(format) || format[i] != '%' {
					t.Fatalf("%q holds a variable", format)
				}
			}
			got.WriteByte(format[i])
		}
		if got.String() != value {
			t.Errorf("%q becomes %q", value, got.String())
		}
	})
}

func TestHeaders(t *testing.T) {
	text := "{ request: { append: { x-b: b, x-a: a }, set: { x-d: d, x-c: 50% }, remove: [x-z, x-y] }, response: { remove: [server] } }"
	list := func(ms []*rules.HeaderMutation) string {
		var out []string
		for _, m := range ms {
			switch a := m.GetAppend(); {
			case a == nil:
				out = append(out, "-"+m.GetRemove())
			case a.AppendAction == core.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD:
				out = append(out, a.Header.Key+"="+a.Header.Value)
			default:
				out = append(out, a.Header.Key+"+"+a.Header.Value)
			}
		}
		return strings.Join(out, " ")
	}
	const request, response = "-x-z -x-y x-c=50%% x-d=d x-a+a x-b+b", "-server"
	for _, c := range []struct {
		directions        []string
		request, response string
	}{
		{[]string{model.Request, model.Response}, request, response},
		{[]string{model.Request}, request, ""},
		{[]string{model.Response}, "", response},
	} {
		m := buildHeaders(input{directions: c.directions, config: config(t, text)}).(*headermutation.HeaderMutation).Mutations
		if list(m.RequestMutations) != c.request || list(m.ResponseMutations) != c.response {
			t.Errorf("%v: %s, %s", c.directions, list(m.RequestMutations), list(m.ResponseMutations))
		}
	}
}

func TestOriginMatcher(t *testing.T) {
	for origin, want := range map[string]string{
		"https://a.example.com":           "https://a.example.com",
		"*":                               "*",
		"https://*.example.org":           `~https://[a-z0-9_-]+\.example\.org`,
		"http://*.localhost:3000":         `~http://[a-z0-9_-]+\.localhost:3000`,
		"chrome-extension+a.b://*.a_b.c0": `~chrome-extension\+a\.b://[a-z0-9_-]+\.a_b\.c0`,
	} {
		m := originMatcher(origin)
		got := m.GetExact()
		if r := m.GetSafeRegex(); r != nil {
			got = "~" + r.Regex
		}
		if got != want {
			t.Errorf("%s: %s, want %s", origin, got, want)
		}
	}
}

// A rewrite replaces exactly the segments of the route, whatever stands
// behind them.
func TestRewrite(t *testing.T) {
	for _, c := range []struct{ from, to, base, path, want string }{
		{"/", "", "/api/v1", "/invoices/7", "/api/v1/invoices/7"},
		{"/legacy", "", "/api/v1", "/legacy/7", "/api/v1/legacy/7"},
		{"/a.b/c", "/v2", "/api/v1", "/a.b/c", "/api/v1/v2"},
		{"/a.b/c", "/v2", "/api/v1", "/a.b;x=1/c;y/7;z", "/api/v1/v2/7;z"},
		{"/a.b/c", "/v2", "", "/a.b/c/a.b/c", "/v2/a.b/c"},
		{"/legacy", "/", "/api/v1", "/legacy", "/api/v1/"},
		{"/legacy", "/", "/api/v1", "/legacy/7", "/api/v1/7"},
		{"/legacy", "/", "", "/legacy;x=1/7", "/7"},
		{"/", "/v2", "/api/v1", "/7", "/api/v1/v2/7"},
		{"/", "/v2", "", "/", "/v2/"},
		{"/", "/", "/api/v1", "/7/8", "/api/v1/7/8"},
	} {
		m := rewrite(c.from, c.to, c.base)
		if got := regexp.MustCompile(m.Pattern.Regex).ReplaceAllLiteralString(c.path, m.Substitution); got != c.want {
			t.Errorf("%s of the route %s to %s behind %s: %s, want %s", c.path, c.from, c.to, c.base, got, c.want)
		}
	}
}

// Only gwr.route sets options of a route, whatever other policies call their
// fields.
func TestRouteOptions(t *testing.T) {
	c := policies(t, "/a", "a gwr.route { timeout: 1s, redirect: { host: b.example.com } }", "b gwr.route { idleTimeout: 2s }", "c buffer { timeout: 3s, idleTimeout: 4s }")
	o := options(c)
	if o.Timeout != "1s" || o.IdleTimeout != "2s" {
		t.Errorf("the options are %+v", o)
	}
	if r := o.redirect("/a"); r.PathRewriteSpecifier != nil || r.HostRedirect != "b.example.com" {
		t.Errorf("a redirect to another host changes the path: %v", r)
	}
}

func TestLogged(t *testing.T) {
	for policy, want := range map[string]string{
		"a gwr.access_log {}":                                             "",
		"a gwr.access_log { headers: [x-a] }":                             "",
		"a gwr.access_log { includeHeaders: false, headers: [x-a] }":      "",
		"a gwr.access_log { includeHeaders: true }":                       "",
		"a gwr.access_log { includeHeaders: true, headers: [x-b, a, _] }": "_,a,x-b",
		"a buffer { maxRequestBytes: 1 }":                                 "none",
	} {
		got, ok := logged(policies(t, "", policy))
		if !ok {
			got = "none"
		}
		if got != want {
			t.Errorf("%s: %q, want %q", policy, got, want)
		}
	}
}

// Whether a line is written changes only the routes, and a new list of
// headers only the listener of its group.
func TestLogChangesListeners(t *testing.T) {
	render := func(policy string) map[string]string {
		var policiesOf []string
		if policy != "" {
			policiesOf = append(policiesOf, "log gwr.access_log "+policy)
		}
		logging := api(func(a *resolve.API) { a.Chains = []*resolve.Chain{policies(t, "", policiesOf...)} })
		other := api(func(a *resolve.API) { a.Group, a.API.Host = &model.Group{Path: "h"}, value("b.example.com") })
		s, err := Slice(Model{Gateway: &model.Gateway{Listener: value(&model.Listener{})}, Environment: &model.Environment{}, APIs: []*resolve.API{logging, other}})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, l := range s.Files[listenersFile] {
			out[l.GetName()] = string((&builder{}).pack("f", "l", l).Value)
		}
		return out
	}
	none, line, list := render(""), render("{ headers: [x-a] }"), render("{ includeHeaders: true, headers: [x-a] }")
	for name := range none {
		if none[name] != line[name] || (none[name] == list[name]) != (name != "g") {
			t.Errorf("the listener %s changes", name)
		}
	}
	// The line without headers also stands for a list that the listener does
	// not have yet.
	const key = "xds.route_metadata.filter_metadata['gatewright']['log']"
	for want, got := range map[string]string{"!(" + key + " in [])": line["g"], "!(" + key + " in ['x-a'])": list["g"], key + " == 'x-a'": list["g"]} {
		if !strings.Contains(got, want) {
			t.Errorf("no entry with the condition %s", want)
		}
	}
}

// The first rule that fits decides whether Envoy looks for a token: only for
// a header that holds nothing else.
func TestTokenRules(t *testing.T) {
	m := buildJWT(input{config: config(t, "{ issuer: a, audiences: [b], jwksUri: 'https://a.example.com/k', forward: true }"), remote: func(upstream) {}}).(*jwt.JwtAuthentication)
	for value, want := range map[string]string{
		"Bearer a.b-c_D9.e":             "jwt",
		"Bearer  a.b.c":                 "jwt",
		"bearer a.b.c":                  "none",
		"Basic x,Bearer a.b.c":          "none",
		"Basic x Bearer a.b.c":          "none",
		"XBearer a.b.c":                 "none",
		"Bearer a.b.c,Bearer a.b.c":     "none",
		"bearer forged.b.c Bearer a.bc": "none",
		"Bearer a.b.c ":                 "none",
		"Bearer ":                       "none",
		"":                              "none",
	} {
		k := slices.IndexFunc(m.Rules, func(r *jwt.RequirementRule) bool {
			for _, h := range r.Match.Headers {
				if h.Name != "authorization" || !regexp.MustCompile("^(?:"+h.GetStringMatch().GetSafeRegex().Regex+")$").MatchString(value) {
					return false
				}
			}
			return true
		})
		if k < 0 || m.Rules[k].GetRequires().GetProviderName() != want {
			t.Errorf("%q uses the rule %d, want the provider %s", value, k, want)
		}
	}
	if h := m.Providers["none"].FromHeaders; len(h) != 1 || h[0].Name != ":none" {
		t.Errorf("the provider none reads %v", h)
	}
}
