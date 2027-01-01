package merge

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/source"
)

func spec(t *testing.T, file, text string) *source.Node {
	t.Helper()
	docs, problems := source.Parse(file, []byte(text))
	if len(problems) > 0 || len(docs) != 1 {
		t.Fatalf("%s: %v", file, problems)
	}
	return docs[0].Root.Get("spec")
}

func problems(ps []Problem) []string {
	var out []string
	for _, p := range ps {
		out = append(out, fmt.Sprintf("%s:%d:%d %s", p.Node.File, p.Node.Line, p.Node.Column, p.Message))
	}
	return out
}

const base = `spec:
  owner: o@example.com
  clients:
    a: {}
    b:
      credential: { path: x }
  apis:
    inv:
      host: inv.example.com
      upstream: https://inv.internal
      environments: [test, prod]
      lifecycle: { deprecated: 2027-01-01 }
      plans:
        basic: { rateLimit: { requests: 10, per: 1s } }
      policies:
        - ref: rate-limit@1
          id: limit
          config: { requests: 5, audiences: [a, b], deep: { x: 1 } }
      routes:
        - path: /a
          drop: [limit]
        - path: /b
  policies:
    audit: { ref: rate-limit@1, config: { requests: 5, audiences: [a, b], deep: { x: 1 } } }
`

func TestMergeKeepsTheFileOfEveryValue(t *testing.T) {
	b := spec(t, "g.yaml", base)
	o := spec(t, "o.yaml", `spec:
  apis:
    inv:
      upstream: https://inv.prod.internal
      plans:
        basic: { rateLimit: { requests: 20 } }
`)
	m, ps := Merge(b, o, Options{})
	if len(ps) > 0 {
		t.Fatalf("problems: %v", problems(ps))
	}
	inv := m.Get("apis").Get("inv")
	for _, c := range []struct {
		node      *source.Node
		file      string
		line, col int
		wantValue string
	}{
		{inv.Get("upstream"), "o.yaml", 4, 17, "https://inv.prod.internal"},
		{inv.Get("host"), "g.yaml", 9, 13, "inv.example.com"},
		{inv.Get("plans").Get("basic").Get("rateLimit").Get("requests"), "o.yaml", 6, 41, "20"},
		{inv.Get("plans").Get("basic").Get("rateLimit").Get("per"), "g.yaml", 14, 50, "1s"},
	} {
		if c.node == nil || c.node.File != c.file || c.node.Line != c.line || c.node.Column != c.col || c.node.Value != c.wantValue {
			t.Errorf("got %+v, want %s %s:%d:%d", c.node, c.wantValue, c.file, c.line, c.col)
		}
	}
	if b.Get("apis").Get("inv").Get("upstream").File != "g.yaml" {
		t.Error("Merge changed the base")
	}
}

func TestMergeProblems(t *testing.T) {
	for _, tc := range []struct {
		name     string
		override string
		want     []string
	}{
		{"same values", "  apis:\n    inv:\n      environments: [test, prod]\n      lifecycle: { deprecated: 2027-01-01 }\n      routes:\n        - path: /c\n          drop: [limit]\n        - path: /d\n", nil},
		{"new client", "  clients:\n    c: {}\n", []string{"o.yaml:3:5 clients.c: does not exist in the Group; an override cannot add it"}},
		{"new field of a client", "  clients:\n    a: { clientId: x }\n", []string{"o.yaml:3:10 clients.a.clientId: does not exist in the Group; an override cannot add it"}},
		{"new field", "  apis:\n    inv:\n      docs: https://docs\n", []string{"o.yaml:4:7 apis.inv.docs: does not exist in the Group; an override cannot add it"}},
		{"credential", "  clients:\n    a:\n      credential: { path: y, version: 2 }\n    b:\n      credential: { version: 3 }\n", nil},
		{"length", "  apis:\n    inv:\n      routes:\n        - path: /a\n          drop: [limit]\n", []string{"o.yaml:5:9 apis.inv.routes: has 1 item and the Group 2 items; an override keeps the length of a list"}},
		{"items of a list", "  apis:\n    inv:\n      policies:\n        - ref: jwt@1\n          config: { audiences: [a] }\n", nil},
		{"length in config", "  policies:\n    audit: { config: { audiences: [a] } }\n", []string{"o.yaml:3:35 policies.audit.config.audiences: has 1 item and the Group 2 items; an override keeps the length of a list"}},
		{"kind in config", "  policies:\n    audit: { config: { requests: [5], audiences: x, deep: 1 } }\n", []string{
			"o.yaml:3:34 policies.audit.config.requests: must be a single value, as in the Group",
			"o.yaml:3:50 policies.audit.config.audiences: must be a list, as in the Group",
			"o.yaml:3:59 policies.audit.config.deep: must be a map, as in the Group",
		}},
		{"kind in rateLimit", "  apis:\n    inv:\n      plans:\n        basic: { rateLimit: { requests: { max: 5 } } }\n", []string{"o.yaml:5:41 apis.inv.plans.basic.rateLimit.requests: must be a single value, as in the Group"}},
		{"environments", "  apis:\n    inv:\n      environments: [prod]\n", []string{"o.yaml:4:21 apis.inv.environments: an override cannot change it"}},
		{"lifecycle", "  apis:\n    inv:\n      lifecycle: { deprecated: 2027-02-01, sunset: 2028-01-01 }\n", []string{
			"o.yaml:4:32 apis.inv.lifecycle.deprecated: an override cannot change it",
			"o.yaml:4:44 apis.inv.lifecycle.sunset: does not exist in the Group; an override cannot add it",
		}},
		{"drop changed", "  apis:\n    inv:\n      routes:\n        - path: /a\n          drop: []\n        - path: /b\n", []string{"o.yaml:6:17 apis.inv.routes[0].drop: an override cannot change it"}},
		{"drop missing", "  apis:\n    inv:\n      routes:\n        - path: /a\n        - path: /b\n", []string{"o.yaml:5:11 apis.inv.routes[0]: drop is missing; an override cannot change it"}},
		{"drop missing, flow style", "  apis:\n    inv:\n      routes:\n        - { path: /a }\n        - path: /b\n", []string{"o.yaml:5:13 apis.inv.routes[0]: drop is missing; an override cannot change it"}},
		{"drop added", "  apis:\n    inv:\n      routes:\n        - path: /a\n          drop: [limit]\n        - path: /b\n          drop: [limit]\n", []string{"o.yaml:8:11 apis.inv.routes[1].drop: does not exist in the Group; an override cannot add it"}},
		{"empty drop added", "  apis:\n    inv:\n      routes:\n        - path: /a\n          drop: [limit]\n        - { path: /b, drop: [] }\n", []string{"o.yaml:7:23 apis.inv.routes[1].drop: does not exist in the Group; an override cannot add it"}},
		{"environments in another order", "  apis:\n    inv:\n      environments: [prod, test]\n", []string{"o.yaml:4:21 apis.inv.environments: an override cannot change it"}},
		{"upstreamTls added", "  apis:\n    inv:\n      upstreamTls: { clientCertificate: { credential: c, version: 2 } }\n", []string{"o.yaml:4:7 apis.inv.upstreamTls: does not exist in the Group; an override cannot add it"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ps := Merge(spec(t, "g.yaml", base), spec(t, "o.yaml", "spec:\n"+tc.override), Options{})
			if got := problems(ps); !slices.Equal(got, tc.want) {
				t.Errorf("got\n\t%s\nwant\n\t%s", strings.Join(got, "\n\t"), strings.Join(tc.want, "\n\t"))
			}
		})
	}
}

func TestMergeLeavesOutWhatBreaksARule(t *testing.T) {
	o := spec(t, "o.yaml", `spec:
  clients:
    c: {}
  apis:
    inv:
      environments: [prod]
      upstream: https://inv.prod.internal
      routes:
        - path: /x
          drop: []
        - path: /y
`)
	m, ps := Merge(spec(t, "g.yaml", base), o, Options{})
	if len(ps) != 3 {
		t.Fatalf("problems: %v", problems(ps))
	}
	if m.Get("clients").Get("c") != nil {
		t.Error("the new client was merged")
	}
	inv := m.Get("apis").Get("inv")
	if e := inv.Get("environments"); e.File != "g.yaml" {
		t.Errorf("environments come from %s", e.File)
	}
	if u := inv.Get("upstream"); u.File != "o.yaml" {
		t.Errorf("upstream comes from %s, the rest of the override is not merged", u.File)
	}
	r0 := inv.Get("routes").Content[0]
	if p := r0.Get("path"); p.File != "o.yaml" || p.Value != "/x" {
		t.Errorf("route 0 path %+v", p)
	}
	if d := r0.Get("drop"); d == nil || d.File != "g.yaml" || len(d.Content) != 1 {
		t.Errorf("route 0 keeps the drop of the group, got %+v", d)
	}
	if d := o.Get("apis").Get("inv").Get("routes").Content[0].Get("drop"); d.File != "o.yaml" || len(d.Content) != 0 {
		t.Error("Merge changed the override")
	}
}

// The drop of a route is left out without its neighbours, wherever it stands
// among them, also if the route of the group has none.
func TestMergeLeavesOutOnlyTheDrop(t *testing.T) {
	m, ps := Merge(spec(t, "g.yaml", base), spec(t, "o.yaml", `spec:
  apis:
    inv:
      routes:
        - { path: /x, methods: [GET], drop: [], policies: [] }
        - { path: /y, drop: [limit] }
`), Options{})
	if len(ps) != 2 {
		t.Fatalf("problems: %v", problems(ps))
	}
	var got []string
	for _, r := range m.Get("apis").Get("inv").Get("routes").Content {
		var keys []string
		for i := 0; i < len(r.Content); i += 2 {
			keys = append(keys, r.Content[i].Value)
		}
		got = append(got, strings.Join(keys, " "))
	}
	if want := "path methods policies drop, path"; strings.Join(got, ", ") != want {
		t.Errorf("the routes have %s, want %s", strings.Join(got, ", "), want)
	}
}

// under returns a function that reports the locations at or below the
// given ones, written with ".".
func under(prefixes ...string) func([]string) bool {
	return func(l []string) bool {
		s := strings.Join(l, ".")
		for _, p := range prefixes {
			if s == p || strings.HasPrefix(s, p+".") {
				return true
			}
		}
		return false
	}
}

// A part that a SCHEMA finding leaves out of either document is not merged
// and not checked: the group keeps its own.
func TestMergeSkipsUnknownParts(t *testing.T) {
	for _, tc := range []struct {
		name               string
		override           string
		overUnknown        []string
		baseUnknown        []string
		keptFromTheGroup   []string // locations whose merged node comes from g.yaml
		mergedFromOverride []string
	}{
		{
			name:             "a part of each",
			override:         "  clients:\n    a:\n      foo: 1\n  apis:\n    inv:\n      docs: https://docs\n      upstream: https://inv.prod.internal\n",
			overUnknown:      []string{"spec.clients.a"},
			baseUnknown:      []string{"spec.apis.inv"},
			keptFromTheGroup: []string{"apis.inv.upstream"},
		},
		{
			name:        "a key the group lacks",
			override:    "  clients:\n    c: { foo: 1 }\n",
			overUnknown: []string{"spec.clients.c"},
		},
		{
			name:             "the spec of the override",
			override:         "  - x\n",
			overUnknown:      []string{"spec"},
			keptFromTheGroup: []string{"owner"},
		},
		{
			name:               "a route of the override",
			override:           "  apis:\n    inv:\n      routes:\n        - { path: /x, methods: [get], drop: [] }\n        - path: /y\n",
			overUnknown:        []string{"spec.apis.inv.routes.0"},
			mergedFromOverride: []string{"apis.inv.routes.0.path", "apis.inv.routes.1.path"},
		},
		{
			name:               "a route of the group",
			override:           "  apis:\n    inv:\n      routes:\n        - path: /x\n        - path: /y\n",
			baseUnknown:        []string{"spec.apis.inv.routes.0"},
			mergedFromOverride: []string{"apis.inv.routes.0.path", "apis.inv.routes.1.path"},
		},
		{
			name:               "a policy entry of the override",
			override:           "  apis:\n    inv:\n      policies:\n        - { ref: jwt@1, confg: {} }\n",
			overUnknown:        []string{"spec.apis.inv.policies.0"},
			mergedFromOverride: []string{"apis.inv.policies", "apis.inv.policies.0.ref"},
		},
		{
			name:               "a policy entry of the group",
			override:           "  apis:\n    inv:\n      policies:\n        - { ref: jwt@1 }\n",
			baseUnknown:        []string{"spec.apis.inv.policies.0"},
			mergedFromOverride: []string{"apis.inv.policies", "apis.inv.policies.0", "apis.inv.policies.0.ref"},
		},
		{
			// the route replaces the group's route as a whole
			name:               "a policy entry inside a route of the override",
			override:           "  apis:\n    inv:\n      routes:\n        - { path: /x, drop: [limit], policies: [{ ref: jwt@1, confg: {} }] }\n        - path: /y\n",
			overUnknown:        []string{"spec.apis.inv.routes.0.policies.0"},
			mergedFromOverride: []string{"apis.inv.routes.0.path", "apis.inv.routes.0.policies.0.ref"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, ps := Merge(spec(t, "g.yaml", base), spec(t, "o.yaml", "spec:\n"+tc.override), Options{
				OverrideUnknown: under(tc.overUnknown...),
				BaseUnknown:     under(tc.baseUnknown...),
			})
			if len(ps) > 0 {
				t.Errorf("problems inside unknown parts: %v", problems(ps))
			}
			for file, locations := range map[string][]string{"g.yaml": tc.keptFromTheGroup, "o.yaml": tc.mergedFromOverride} {
				for _, l := range locations {
					if _, n, ok := m.At(strings.Split(l, ".")); !ok || n.File != file {
						t.Errorf("%s: got %+v, want it from %s", l, n, file)
					}
				}
			}
		})
	}
}

// An override may set the values of one environment's secret store that
// the group does not set.
func TestMergeMayAdd(t *testing.T) {
	b := spec(t, "g.yaml", `spec:
  clients:
    a: {}
    b: { credential: { version: 1 } }
    c: { credential: { path: x } }
  apis:
    inv:
      upstream: https://inv.internal
      upstreamTls: { clientCertificate: { credential: tls/inv } }
`)
	o := spec(t, "o.yaml", `spec:
  clients:
    a: { credential: { path: y, version: 2 } }
    b: { credential: { path: y } }
    c: { credential: { version: 3 } }
  apis:
    inv:
      upstreamTls: { clientCertificate: { version: 2 } }
`)
	m, ps := Merge(b, o, Options{})
	if len(ps) > 0 {
		t.Fatalf("problems: %v", problems(ps))
	}
	for l, want := range map[string]string{
		"clients.a.credential.path":                         "o.yaml y",
		"clients.a.credential.version":                      "o.yaml 2",
		"clients.b.credential.path":                         "o.yaml y",
		"clients.b.credential.version":                      "g.yaml 1",
		"clients.c.credential.path":                         "g.yaml x",
		"clients.c.credential.version":                      "o.yaml 3",
		"apis.inv.upstreamTls.clientCertificate.credential": "g.yaml tls/inv",
		"apis.inv.upstreamTls.clientCertificate.version":    "o.yaml 2",
	} {
		if _, n, ok := m.At(strings.Split(l, ".")); !ok || n.File+" "+n.Value != want {
			t.Errorf("%s: got %+v, want %s", l, n, want)
		}
	}
}

// An override cannot add a clientCertificate where the group has
// upstreamTls without one: only its version is a value of the secret store.
func TestMergeClientCertificate(t *testing.T) {
	b := spec(t, "g.yaml", "spec:\n  apis:\n    inv:\n      upstream: https://inv\n      upstreamTls: { ca: ca.pem }\n")
	o := spec(t, "o.yaml", "spec:\n  apis:\n    inv:\n      upstreamTls: { clientCertificate: { credential: c, version: 2 } }\n")
	m, ps := Merge(b, o, Options{})
	want := []string{"o.yaml:4:22 apis.inv.upstreamTls.clientCertificate: does not exist in the Group; an override cannot add it"}
	if got := problems(ps); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if m.Get("apis").Get("inv").Get("upstreamTls").Get("clientCertificate") != nil {
		t.Error("the clientCertificate was merged")
	}
}

// A list of the override replaces that of the group, where it keeps its
// length and kind; a merged map keeps the position of the group's map.
func TestMergeLists(t *testing.T) {
	o := spec(t, "o.yaml", `spec:
  apis:
    inv:
      policies:
        - ref: jwt@1
      routes:
        - path: /x
          drop: [limit]
        - path: /y
      plans:
        basic: { rateLimit: { requests: [20] } }
  policies:
    audit: { config: { audiences: [a] } }
`)
	m, ps := Merge(spec(t, "g.yaml", base), o, Options{})
	if len(ps) != 2 {
		t.Fatalf("problems: %v", problems(ps))
	}
	for l, want := range map[string]string{
		"apis.inv.policies":                       "o.yaml:5:9",
		"apis.inv.policies.0.ref":                 "o.yaml:5:16",
		"apis.inv.routes":                         "o.yaml:7:9",
		"apis.inv.plans.basic.rateLimit.requests": "g.yaml:14:41",
		"policies.audit.config.audiences":         "g.yaml:24:67",
		"apis.inv":                                "g.yaml:9:7",
		"apis.inv.plans.basic.rateLimit":          "g.yaml:14:29",
	} {
		if _, n, ok := m.At(strings.Split(l, ".")); !ok || fmt.Sprintf("%s:%d:%d", n.File, n.Line, n.Column) != want {
			t.Errorf("%s: got %+v, want %s", l, n, want)
		}
	}
}

func TestMergeWithoutOverride(t *testing.T) {
	b := spec(t, "g.yaml", base)
	if m, ps := Merge(b, nil, Options{}); m != b || len(ps) > 0 {
		t.Error("Merge without an override changed the group")
	}
}

func TestValues(t *testing.T) {
	const gateway = `spec:
  listener: { port: 8080, trustedProxies: 1 }
  policyContainers: [a, b]
  kubernetes:
    serviceAccount: s
    credentialsVolume: { secret: { secretName: x } }
  resources: { services: { oas: { cpu: 1, memory: 1Gi } } }
`
	for _, tt := range []struct {
		name         string
		override     string
		base, over   []string // locations that are not known
		want         string
		wantReplaced string
	}{
		{name: "a value", override: "  listener: { port: 9000 }\n",
			want:         "listener{port=9000 trustedProxies=1} policyContainers[a b] kubernetes{serviceAccount=s credentialsVolume{secret{secretName=x}}} resources{services{oas{cpu=1 memory=1Gi}}}",
			wantReplaced: "spec.listener.port"},
		{name: "new keys", override: "  drainTime: 30s\n  resources: { services: { wsdl: { cpu: 2 } }, envoy: { cpu: 3 } }\n",
			want: "listener{port=8080 trustedProxies=1} policyContainers[a b] kubernetes{serviceAccount=s credentialsVolume{secret{secretName=x}}} resources{services{oas{cpu=1 memory=1Gi} wsdl{cpu=2}} envoy{cpu=3}} drainTime=30s"},
		{name: "a list of another length", override: "  policyContainers: [c]\n",
			want:         "listener{port=8080 trustedProxies=1} policyContainers[c] kubernetes{serviceAccount=s credentialsVolume{secret{secretName=x}}} resources{services{oas{cpu=1 memory=1Gi}}}",
			wantReplaced: "spec.policyContainers"},
		{name: "the volume as a whole", override: "  kubernetes: { credentialsVolume: { csi: { driver: d } } }\n",
			want:         "listener{port=8080 trustedProxies=1} policyContainers[a b] kubernetes{serviceAccount=s credentialsVolume{csi{driver=d}}} resources{services{oas{cpu=1 memory=1Gi}}}",
			wantReplaced: "spec.kubernetes.credentialsVolume"},
		{name: "another kind of value", override: "  listener: 5\n  policyContainers: { a: 1 }\n",
			want:         "listener=5 policyContainers{a=1} kubernetes{serviceAccount=s credentialsVolume{secret{secretName=x}}} resources{services{oas{cpu=1 memory=1Gi}}}",
			wantReplaced: "spec.listener spec.policyContainers"},
		{name: "unknown parts", override: "  listener: { port: 9000, trustedProxies: 2, maxConnections: 5 }\n  policyContainers: [c]\n  drainTime: 30s\n",
			base: []string{"spec.listener.port", "spec.listener.maxConnections"}, over: []string{"spec.policyContainers", "spec.drainTime"},
			want:         "listener{port=8080 trustedProxies=2} policyContainers[a b] kubernetes{serviceAccount=s credentialsVolume{secret{secretName=x}}} resources{services{oas{cpu=1 memory=1Gi}}}",
			wantReplaced: "spec.listener.trustedProxies"},
		{name: "an unknown spec", override: "  listener: { port: 9000 }\n", over: []string{"spec"},
			want: "listener{port=8080 trustedProxies=1} policyContainers[a b] kubernetes{serviceAccount=s credentialsVolume{secret{secretName=x}}} resources{services{oas{cpu=1 memory=1Gi}}}"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := spec(t, "g.yaml", gateway)
			before := outline(b)
			in := func(names []string) func([]string) bool {
				return func(l []string) bool { return slices.Contains(names, strings.Join(l, ".")) }
			}
			m, replaced := Values(b, spec(t, "o.yaml", "spec:\n"+tt.override), Options{BaseUnknown: in(tt.base), OverrideUnknown: in(tt.over)})
			if got := outline(m); got != "{"+tt.want+"}" {
				t.Errorf("merged\n\t%s\nwant\n\t{%s}", got, tt.want)
			}
			var places []string
			for _, l := range replaced {
				places = append(places, strings.Join(l, "."))
			}
			if got := strings.Join(places, " "); got != tt.wantReplaced {
				t.Errorf("replaced %q, want %q", got, tt.wantReplaced)
			}
			if outline(b) != before {
				t.Error("Values changed the base")
			}
		})
	}
	t.Run("files", func(t *testing.T) {
		m, _ := Values(spec(t, "g.yaml", gateway), spec(t, "o.yaml", "spec:\n  listener: { port: 9000 }\n"), Options{BaseUnknown: never, OverrideUnknown: never})
		if l := m.Get("listener"); l.File != "g.yaml" || l.Get("port").File != "o.yaml" || l.Get("trustedProxies").File != "g.yaml" {
			t.Errorf("listener of %s, port of %s, trustedProxies of %s", l.File, l.Get("port").File, l.Get("trustedProxies").File)
		}
	})
	t.Run("no spec", func(t *testing.T) {
		b := spec(t, "g.yaml", gateway)
		if m, r := Values(b, nil, Options{}); m != b || r != nil {
			t.Error("a missing override changes the base")
		}
		if m, r := Values(nil, b, Options{}); m != nil || r != nil {
			t.Error("a missing base is replaced")
		}
	})
}

// outline writes a tree in one line.
func outline(n *source.Node) string {
	var items []string
	switch n.Kind {
	case source.Mapping:
		for i := 0; i+1 < len(n.Content); i += 2 {
			v := outline(n.Content[i+1])
			if n.Content[i+1].Kind == source.Scalar {
				v = "=" + v
			}
			items = append(items, n.Content[i].Value+v)
		}
		return "{" + strings.Join(items, " ") + "}"
	case source.Sequence:
		for _, c := range n.Content {
			items = append(items, outline(c))
		}
		return "[" + strings.Join(items, " ") + "]"
	}
	return n.Value
}
