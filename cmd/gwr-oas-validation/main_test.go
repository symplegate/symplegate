package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"go.yaml.in/yaml/v4"

	"github.com/andreaseri/gatewright/catalog"
	"github.com/andreaseri/gatewright/internal/extproc"
	"github.com/andreaseri/gatewright/internal/extproc/proctest"
	"github.com/andreaseri/gatewright/internal/oas"
	"github.com/andreaseri/gatewright/internal/policylog"
	"github.com/andreaseri/gatewright/internal/policylog/logtest"
)

func TestMain(m *testing.M) {
	setup()
	os.Exit(m.Run())
}

const document = `openapi: 3.1.0
info: { title: invoices, version: 1.4.2 }
servers: [ { url: https://invoices.example.com/v1 } ]
paths:
  /invoices:
    post:
      parameters:
        - { name: q, in: query, schema: { type: string } }
        - { name: session, in: cookie, schema: { type: string } }
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              additionalProperties: false
              required: [customer]
              properties:
                customer: { type: string, maxLength: 10000000 }
                amount: { type: number, minimum: 0 }
      responses: { "201": { description: created } }
  /uploads:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: { type: object, properties: { note: { type: string, maxLength: 3 }, file: { type: string, format: binary } } }
      responses: { "201": { description: created } }
  /items/new:
    post:
      parameters: [ { name: q, in: query, schema: { type: string } } ]
      responses: { "201": { description: created } }
  /items/{id}:
    post:
      parameters:
        - { name: id, in: path, required: true, schema: { type: string } }
        - { name: q, in: query, schema: { type: string } }
      responses: { "201": { description: created } }
`

// TestLog runs the log test of spec 003 against the service as it starts:
// its configuration, its loader and a document in the files directory. The
// marker stands in every place of the request that a case does not set:
// :path, :authority, the cookie and x-other (spec 010, criterion 12).
func TestLog(t *testing.T) {
	files := t.TempDir()
	for name, content := range map[string]string{
		"billing/@0123456789ab/openapi.yaml": document,
		"billing/@aaaaaaaaaaaa/openapi.yaml": "openapi: 3.1.0\ninfo: { title: broken }\npaths: { /a: 1 }\n",
	} {
		p := filepath.Join(files, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := logtest.Marker
	spec := extproc.FilesDir + "billing/@0123456789ab/openapi.yaml"
	reject := `{"spec":"` + spec + `","mode":"reject"}`
	report := `{"spec":"` + spec + `","mode":"report"}`
	broken := `{"spec":"` + extproc.FilesDir + `billing/@aaaaaaaaaaaa/openapi.yaml","mode":"reject"}`
	allowAlias := `{"spec":"` + spec + `","rules":{"alias":"allow"}}`
	allowPathCase := `{"spec":"` + spec + `","mode":"reject","rules":{"pathCase":"allow","alias":"reject"}}`
	allowMethodOverride := `{"spec":"` + spec + `","rules":{"methodOverride":"allow"}}`
	allowCharset := `{"spec":"` + spec + `","rules":{"charset":"allow"}}`
	// The headers of a request that finds its operation; the marker stays
	// in :authority and x-other.
	found := map[string]string{":path": "/v1/invoices?q=" + m, "cookie": "session=" + m, "content-type": "application/json"}
	with := func(name, value string) map[string]string {
		h := maps.Clone(found)
		h[name] = value
		return h
	}
	valid := `{"customer":"` + m + `","amount":1}`
	undeclared := `{"customer":"` + m + `","` + m + `":"` + m + `"}`
	large := `{"customer":"` + strings.Repeat(m, 1<<20/len(m)) + `"}`
	proctest.Check(t, proctest.Service{Configure: configure, Loader: loader{}, Files: files}, []policylog.Result{policylog.Passed, policylog.Rejected, policylog.Reported, policylog.Unchecked, policylog.Failed}, []logtest.Case{
		{Name: "passed", Config: reject, Headers: found, Body: valid, Want: policylog.Pass("", nil)},
		{Name: "an undeclared name", Config: reject, Headers: found, Body: undeclared, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "a value", Config: reject, Headers: found, Body: `{"customer":"` + m + `","amount":-1}`, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "a duplicate name", Config: reject, Headers: found, Body: `{"` + m + `":1,"` + m + `":2}`, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "no JSON", Config: reject, Headers: found, Body: `{"` + m, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "the path of the marker", Config: reject, Body: valid, Want: policylog.Reject(404, "operation_not_found", "", nil)},
		{Name: "the cookie of the marker", Config: reject, Headers: with("cookie", m), Body: valid, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "a media type", Config: reject, Headers: with("content-type", "application/"+m), Body: valid, Want: policylog.Reject(415, "media_type_unsupported", "", nil)},
		{Name: "a method", Config: reject, Headers: with(":method", "PUT"), Body: valid, Want: policylog.Reject(405, "method_not_allowed", "", nil)},
		{Name: "no body", Config: reject, Headers: found, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "too large", Config: reject, Headers: found, Body: large, Want: policylog.Reject(413, "request_too_large", "", nil)},
		{Name: "reported", Config: report, Headers: found, Body: undeclared, Want: policylog.Verdict{Result: policylog.Reported, Code: "request_invalid"}},
		{Name: "reported by the scan", Config: report, Headers: found, Body: `{"` + m, Want: policylog.Verdict{Result: policylog.Reported, Code: "request_invalid"}},
		{Name: "passed in report mode", Config: report, Headers: found, Body: valid, Want: policylog.Pass("", nil)},
		{Name: "unchecked", Config: report, Headers: found, Body: large, Want: policylog.Verdict{Result: policylog.Unchecked}},
		{Name: "a document that cannot be loaded", Config: broken, Headers: found, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "a document that cannot be loaded, allowed", Config: broken, Headers: found, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectPassed, OnFailure: "allow"},
		{Name: "a refused configuration", Config: `{"spec":"` + spec + `","mode":"` + m + `"}`, Headers: found, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "an alias", Config: reject, Headers: with(":path", "/v1/invoices?Q="+m), Body: valid, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "an alias, allowed", Config: allowAlias, Headers: with(":path", "/v1/invoices?Q="+m), Body: valid, Want: policylog.Pass("", nil)},
		{Name: "a path in another case", Config: reject, Headers: map[string]string{":path": "/v1/items/NEW?q=" + m, "cookie": "session=" + m}, Want: policylog.Reject(404, "operation_not_found", "", nil)},
		{Name: "a path in another case, allowed", Config: allowPathCase, Headers: map[string]string{":path": "/v1/items/NEW?q=" + m, "cookie": "session=" + m}, Want: policylog.Pass("", nil)},
		{Name: "a refused switch", Config: `{"spec":"` + spec + `","rules":{"pathCase":"` + m + `"}}`, Headers: found, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "an unknown switch", Config: `{"spec":"` + spec + `","rules":{"` + m + `":"allow"}}`, Headers: found, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "an old option", Config: `{"spec":"` + spec + `","pathCase":"allow"}`, Headers: found, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "a charset", Config: reject, Headers: with("content-type", `application/json; charset="`+m+`"`), Body: valid, Want: policylog.Reject(415, "media_type_unsupported", "", nil)},
		{Name: "a charset, allowed", Config: allowCharset, Headers: with("content-type", `application/json; charset="`+m+`"`), Body: valid, Want: policylog.Pass("", nil)},
		{Name: "a method override", Config: reject, Headers: with("x-http-method-override", m), Body: valid, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "a method override, allowed", Config: allowMethodOverride, Headers: with("x-http-method-override", m), Body: valid, Want: policylog.Pass("", nil)},
		{Name: "a refused method override switch", Config: `{"spec":"` + spec + `","rules":{"methodOverride":"` + m + `"}}`, Headers: found, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "a refused undeclared field switch", Config: `{"spec":"` + spec + `","rules":{"undeclaredField":"` + m + `"}}`, Headers: found, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "an unknown option", Config: `{"spec":"` + spec + `","mode":"reject","` + m + `":"` + m + `"}`, Headers: found, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
	})
}

// The configuration is read strictly (spec 010, rules, Strict), and a
// refusal has a fixed text, which quotes nothing of it.
func TestConfigure(t *testing.T) {
	m := logtest.Marker
	every := oas.Options{
		AllowAlias: true, AllowCharset: true, AllowCharsetMissing: true, AllowMethodOverride: true,
		AllowNameCase: true, AllowPathCase: true, AllowRepeated: true, RejectUndeclaredField: true,
	}
	for _, c := range []struct {
		config         string
		report         bool
		spec, basePath string
		options        oas.Options
	}{
		{`{"spec":"/etc/gwr/files/a/@0123456789ab/o.yaml","mode":"reject"}`, false, "/etc/gwr/files/a/@0123456789ab/o.yaml", "", oas.Options{}},
		{`{"spec":"s","mode":"report"}`, true, "s", "", oas.Options{}},
		{`{"spec":"s"}`, false, "s", "", oas.Options{}},
		{`{"spec":"s","mode":"reject","basePath":"/"}`, false, "s", "/", oas.Options{}},
		{`{"spec":"s","basePath":"/api/v1"}`, false, "s", "/api/v1", oas.Options{}},
		{`{"spec":"s","rules":{}}`, false, "s", "", oas.Options{}},
		{`{"spec":"s","rules":{"alias":"reject","charset":"reject","charsetMissing":"reject","methodOverride":"reject","nameCase":"reject","pathCase":"reject","repeated":"reject","undeclaredField":"allow"}}`, false, "s", "", oas.Options{}},
		{`{"spec":"s","rules":{"alias":"allow"}}`, false, "s", "", oas.Options{AllowAlias: true}},
		{`{"spec":"s","rules":{"charset":"allow"}}`, false, "s", "", oas.Options{AllowCharset: true}},
		{`{"spec":"s","rules":{"charsetMissing":"allow"}}`, false, "s", "", oas.Options{AllowCharsetMissing: true}},
		{`{"spec":"s","rules":{"methodOverride":"allow"}}`, false, "s", "", oas.Options{AllowMethodOverride: true}},
		{`{"spec":"s","rules":{"nameCase":"allow"}}`, false, "s", "", oas.Options{AllowNameCase: true}},
		{`{"spec":"s","rules":{"pathCase":"allow"}}`, false, "s", "", oas.Options{AllowPathCase: true}},
		{`{"spec":"s","rules":{"repeated":"allow"}}`, false, "s", "", oas.Options{AllowRepeated: true}},
		{`{"spec":"s","rules":{"undeclaredField":"reject"}}`, false, "s", "", oas.Options{RejectUndeclaredField: true}},
		{`{"spec":"s","rules":{"alias":"allow","charset":"allow","charsetMissing":"allow","methodOverride":"allow","nameCase":"allow","pathCase":"allow","repeated":"allow","undeclaredField":"reject"}}`, false, "s", "", every},
		{` { "rules" : { "repeated" : "allow" } , "spec" : "s" } `, false, "s", "", oas.Options{AllowRepeated: true}},
		{`{"spec":"s","rules":{"alias":"\u0061llow"}}`, false, "s", "", oas.Options{AllowAlias: true}},
	} {
		i, err := configure(&policylog.Document{Config: json.RawMessage(c.config)})
		if err != nil {
			t.Errorf("%s: %v", c.config, err)
			continue
		}
		in := i.(*instance)
		if in.Report() != c.report || in.DocumentPath() != c.spec || in.basePath != c.basePath || in.options != c.options {
			t.Errorf("%s: %+v", c.config, in)
		}
	}
	const (
		object   = "the configuration must be an object with spec, mode, basePath and rules only"
		noSpec   = "the configuration names no document in spec"
		mode     = "mode must be reject or report"
		basePath = "basePath must be a path that starts with exactly one /, without a query"
		rules    = "rules must be an object with alias, charset, charsetMissing, methodOverride, nameCase, pathCase, repeated and undeclaredField only"
	)
	for _, c := range []struct{ config, want string }{
		{`{"spec":"s","mode":"reject","` + m + `":1}`, object},
		{`{"Spec":"s"}`, object},
		{`{"spec":"s","Mode":"report"}`, object},
		{`{"spec":"s","spec":"` + m + `"}`, object},
		{`null`, noSpec},
		{`[]`, object},
		{`"` + m + `"`, object},
		{`{"spec":"` + m, object},
		{`{"spec":""}`, noSpec},
		{`{}`, noSpec},
		{`{"spec":1}`, noSpec},
		{`{"spec":null}`, noSpec},
		{`{"spec":["s"]}`, noSpec},
		{`{"spec":"s","mode":"` + m + `"}`, mode},
		{`{"spec":"s","mode":"REPORT"}`, mode},
		{`{"spec":"s","mode":null}`, mode},
		{`{"spec":"s","mode":true}`, mode},
		{`{"spec":"s","mode":""}`, mode},
		{`{"spec":"s","basePath":"` + m + `"}`, basePath},
		{`{"spec":"s","basePath":"/a?` + m + `"}`, basePath},
		{`{"spec":"s","basePath":"/a?"}`, basePath},
		{`{"spec":"s","basePath":"/a#` + m + `"}`, basePath},
		{`{"spec":"s","basePath":"/%zz"}`, basePath},
		{`{"spec":"s","basePath":"//host/api"}`, basePath},
		{`{"spec":"s","basePath":"//"}`, basePath},
		{`{"spec":"s","basePath":null}`, basePath},
		{`{"spec":"s","basePath":1}`, basePath},
		{`{"spec":"s","basePath":""}`, basePath},
		{`{"spec":"s","rules":null}`, rules},
		{`{"spec":"s","rules":[]}`, rules},
		{`{"spec":"s","rules":"allow"}`, rules},
		{`{"spec":"s","rules":{"` + m + `":"allow"}}`, rules},
		{`{"spec":"s","rules":{"Alias":"allow"}}`, rules},
		{`{"spec":"s","rules":{"wsdlRequests":"allow"}}`, rules},
		{`{"spec":"s","rules":{"alias":"allow","alias":"reject"}}`, object},
		{`{"spec":"s","rules":{"alias":"yes"}}`, "rules.alias must be allow or reject"},
		{`{"spec":"s","rules":{"alias":"` + m + `"}}`, "rules.alias must be allow or reject"},
		{`{"spec":"s","rules":{"alias":true}}`, "rules.alias must be allow or reject"},
		{`{"spec":"s","rules":{"alias":null}}`, "rules.alias must be allow or reject"},
		{`{"spec":"s","rules":{"alias":"Allow"}}`, "rules.alias must be allow or reject"},
		{`{"spec":"s","rules":{"alias":""}}`, "rules.alias must be allow or reject"},
		{`{"spec":"s","rules":{"charset":null}}`, "rules.charset must be allow or reject"},
		{`{"spec":"s","rules":{"charsetMissing":1}}`, "rules.charsetMissing must be allow or reject"},
		{`{"spec":"s","rules":{"methodOverride":false}}`, "rules.methodOverride must be allow or reject"},
		{`{"spec":"s","rules":{"nameCase":["allow"]}}`, "rules.nameCase must be allow or reject"},
		{`{"spec":"s","rules":{"pathCase":"ALLOW"}}`, "rules.pathCase must be allow or reject"},
		{`{"spec":"s","rules":{"repeated":{}}}`, "rules.repeated must be allow or reject"},
		{`{"spec":"s","rules":{"undeclaredField":"Reject"}}`, "rules.undeclaredField must be allow or reject"},
		// The options that rules replaced are unknown now.
		{`{"spec":"s","aliasNames":"allow"}`, object},
		{`{"spec":"s","pathCase":"allow"}`, object},
		{`{"spec":"s","methodOverride":"allow"}`, object},
		{`{"spec":"s","undeclaredFields":"reject"}`, object},
		{`{"spec":"s","wsdlRequests":"allow"}`, object},
	} {
		_, err := configure(&policylog.Document{Config: json.RawMessage(c.config)})
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: %v, want %s", c.config, err, c.want)
		}
	}
}

// The pattern of basePath in the catalog's definition takes no base path
// that configure refuses, so gwr validate reports each of them (spec 010,
// Options).
func TestBasePathPattern(t *testing.T) {
	data, err := fs.ReadFile(catalog.Definitions, "gwr-oas-validation/1.0.0.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var def struct {
		Spec struct {
			Interface struct {
				ConfigSchema struct {
					Properties struct {
						BasePath struct {
							Pattern string `yaml:"pattern"`
						} `yaml:"basePath"`
					} `yaml:"properties"`
				} `yaml:"configSchema"`
			} `yaml:"interface"`
		} `yaml:"spec"`
	}
	if err := yaml.Load(data, &def); err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(def.Spec.Interface.ConfigSchema.Properties.BasePath.Pattern)
	for _, c := range []struct {
		base  string
		taken bool
	}{
		{"/", true}, {"/v1", true}, {"/api/v1/", true}, {"/a%20b", true}, {"/%2Fx", true},
		{"/a b", true}, {"/ä", true}, {"/a:b;c", true}, {"/a//b", true},
		{"", false}, {"a", false}, {"//", false}, {"//host/api", false},
		{"/?", false}, {"/a?", false}, {"/a?x", false}, {"/#", false}, {"/a#", false}, {"/a#x", false},
		{"/%", false}, {"/a%2", false}, {"/%zz", false}, {"/a\tb", false}, {"/a\x7f", false},
	} {
		if pattern.MatchString(c.base) != c.taken {
			t.Errorf("the pattern takes %q: %v, want %v", c.base, !c.taken, c.taken)
		}
		config, _ := json.Marshal(map[string]string{"spec": "s", "basePath": c.base})
		if _, err := configure(&policylog.Document{Config: config}); c.taken && err != nil {
			t.Errorf("the pattern takes %q, which configure refuses: %v", c.base, err)
		}
	}
}

// In report mode, the line of a 404 of pathCase and of a 415 of charset
// names the rule (spec 010, rules: the rule in report mode), and so does
// the line of a 404 and a 415 of a rule without a switch, dotSegment and
// encodedParameter (acceptance criterion 27).
func TestLogRules(t *testing.T) {
	files := t.TempDir()
	p := filepath.Join(files, "billing", "@0123456789ab", "openapi.yaml")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(document), 0o644); err != nil {
		t.Fatal(err)
	}
	config := `{"spec":"` + extproc.FilesDir + `billing/@0123456789ab/openapi.yaml","mode":"report","rules":{}}`
	for _, c := range []struct {
		name string
		call proctest.Call
		want string
	}{
		{"a path in another case", proctest.Call{Config: config, Method: "POST", Path: "/v1/items/NEW"}, `{"in":"path","rule":"pathCase"}`},
		{"a charset", proctest.Call{
			Config: config, Method: "POST", Path: "/v1/invoices",
			Headers: []extproc.Header{{Name: "content-type", Value: "application/json; charset=iso-8859-1"}},
			Body:    []byte(`{"customer":"a"}`),
		}, `{"in":"header","at":"Content-Type","rule":"charset"}`},
		{"a dot segment", proctest.Call{Config: config, Method: "POST", Path: "/v1/items/%2e%2e/new"}, `{"in":"path","rule":"dotSegment"}`},
		{"an encoded parameter", proctest.Call{
			Config: config, Method: "POST", Path: "/v1/invoices",
			Headers: []extproc.Header{{Name: "content-type", Value: "application/json; charset*=utf-8''utf-8"}},
			Body:    []byte(`{"customer":"a"}`),
		}, `{"in":"header","at":"Content-Type","rule":"encodedParameter"}`},
	} {
		got, err := proctest.Do(proctest.Service{Configure: configure, Loader: loader{}, Files: files}, c.call)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got.Status != 0 {
			t.Errorf("%s: status %d in report mode", c.name, got.Status)
		}
		found := false
		for _, line := range strings.Split(string(got.Lines), "\n") {
			var l struct {
				Result string `json:"result"`
				Data   struct {
					Violations []json.RawMessage `json:"violations"`
				} `json:"data"`
			}
			if json.Unmarshal([]byte(line), &l) != nil || l.Result != string(policylog.Reported) {
				continue
			}
			found = len(l.Data.Violations) == 1 && string(l.Data.Violations[0]) == c.want
		}
		if !found {
			t.Errorf("%s: no reported line with the violation %s:\n%s", c.name, c.want, got.Lines)
		}
	}
}

// At the level debug, the check writes the base path of the server that
// the operation came from and the media type key that the body met, once
// each, and no value of the request (spec 010, Logs and metrics). The log
// test keeps the marker out of every line at every level (TestLog).
func TestSteps(t *testing.T) {
	files := t.TempDir()
	p := filepath.Join(files, "billing", "@0123456789ab", "openapi.yaml")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(document), 0o644); err != nil {
		t.Fatal(err)
	}
	m := logtest.Marker
	config := `{"spec":"` + extproc.FilesDir + `billing/@0123456789ab/openapi.yaml","mode":"reject"}`
	for _, c := range []struct {
		name string
		call proctest.Call
		want []string // the steps of the check, as message and data
	}{
		{"a JSON body", proctest.Call{
			Config: config, LogLevel: policylog.Debug, Method: "POST", Path: "/v1/invoices?q=" + m,
			Headers: []extproc.Header{{Name: "content-type", Value: "application/json; charset=utf-8"}},
			Body:    []byte(`{"customer":"` + m + `"}`),
		}, []string{
			`found the operation {"basePath":"/v1"}`,
			`matched the media type {"mediaType":"application/json"}`,
		}},
		{"a 415 of a charset still names the media type", proctest.Call{
			Config: config, LogLevel: policylog.Debug, Method: "POST", Path: "/v1/invoices",
			Headers: []extproc.Header{{Name: "content-type", Value: "application/json; charset=iso-8859-1"}},
			Body:    []byte(`{"customer":"a"}`),
		}, []string{
			`found the operation {"basePath":"/v1"}`,
			`matched the media type {"mediaType":"application/json"}`,
		}},
		{"no body", proctest.Call{
			Config: config, LogLevel: policylog.Debug, Method: "POST", Path: "/v1/items/" + m,
		}, []string{
			`found the operation {"basePath":"/v1"}`,
		}},
		{"no operation", proctest.Call{
			Config: config, LogLevel: policylog.Debug, Method: "POST", Path: "/v1/" + m,
		}, nil},
	} {
		got, err := proctest.Do(proctest.Service{Configure: configure, Loader: loader{}, Files: files}, c.call)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var steps []string
		for _, line := range strings.Split(string(got.Lines), "\n") {
			var l struct {
				Event   string          `json:"event"`
				Message string          `json:"message"`
				Data    json.RawMessage `json:"data"`
			}
			if json.Unmarshal([]byte(line), &l) != nil || l.Event != "policy_step" {
				continue
			}
			if l.Message == "found the operation" || l.Message == "matched the media type" {
				steps = append(steps, l.Message+" "+string(l.Data))
			}
		}
		if !slices.Equal(steps, c.want) {
			t.Errorf("%s: steps %q, want %q:\n%s", c.name, steps, c.want, got.Lines)
		}
		if strings.Contains(string(got.Lines), m) {
			t.Errorf("%s: the marker in a line:\n%s", c.name, got.Lines)
		}
	}
}

// setup leaves kin-openapi with the formats of the spec and without decoders
// for YAML and CSV bodies.
func TestSetup(t *testing.T) {
	if got := slices.Sorted(maps.Keys(openapi3.SchemaStringFormats)); !slices.Equal(got, []string{"byte", "date", "date-time"}) {
		t.Errorf("string formats %v", got)
	}
	if got := slices.Sorted(maps.Keys(openapi3.SchemaIntegerFormats)); !slices.Equal(got, []string{"int32", "int64"}) {
		t.Errorf("integer formats %v", got)
	}
	if len(openapi3.SchemaNumberFormats) != 0 {
		t.Error("number formats")
	}
	if openapi3.SchemaStringFormats["byte"].Validate("aGVsbG8") == nil {
		t.Error("the library's own byte format")
	}
	for _, mediaType := range []string{"application/x-yaml", "application/yaml", "text/csv"} {
		if openapi3filter.RegisteredBodyDecoder(mediaType) != nil {
			t.Errorf("a decoder for %s", mediaType)
		}
	}
	if openapi3filter.RegisteredBodyDecoder("application/json") == nil {
		t.Error("no decoder for JSON")
	}
}

func loaded(t *testing.T) *oas.Document {
	t.Helper()
	d, err := loader{}.Load(fstest.MapFS{"openapi.yaml": {Data: []byte(document)}}, "openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return d.(*oas.Document)
}

// Cost reserves what oas.Checker.Cost gives: 128 bytes for each value of a
// JSON body plus 3 for each of its bytes, and for a multipart body 512 for
// each part and 3 for each byte but those of its files. It answers the
// violations of the body, which it has read; every other one Check
// reports, with the operation for the line.
func TestCostAndCheck(t *testing.T) {
	d := loaded(t)
	i := &instance{spec: "s"}
	request := func(method, path, body string, headers ...string) *extproc.Request {
		r := &extproc.Request{Method: method, Path: path, Document: d, Headers: []extproc.Header{{Name: ":authority", Value: "x"}}}
		for k := 0; k+1 < len(headers); k += 2 {
			r.Headers = append(r.Headers, extproc.Header{Name: headers[k], Value: headers[k+1]})
		}
		if body != "" {
			r.Body = []byte(body)
		}
		return r
	}
	json := []string{"content-type", "application/json"}
	multipart := []string{"content-type", "multipart/form-data; boundary=b"}
	upload := func(note string) string {
		return "--b\r\nContent-Disposition: form-data; name=note\r\n\r\n" + note +
			"\r\n--b\r\nContent-Disposition: form-data; name=file; filename=f\r\n\r\n" + strings.Repeat("x", 1<<20) + "\r\n--b--\r\n"
	}
	for _, c := range []struct {
		name      string
		r         *extproc.Request
		cost      int64
		costRule  string // of a violation of Cost
		operation string
		verdict   string // of Check: code, in, at and rule
	}{
		{"a valid body", request("POST", "/v1/invoices", `{"customer":"a","amount":1}`, json...), 6*128 + 3*27, "", "POST /invoices", ""},
		// Many values and a long string at once need both.
		{"a long string", request("POST", "/v1/invoices", `{"customer":"`+strings.Repeat("a", 1<<20)+`","amount":1}`, json...), 6*128 + 3*(26+1<<20), "", "POST /invoices", ""},
		{"no body", request("POST", "/v1/invoices", ""), 0, "required", "POST /invoices", ""},
		{"a value", request("POST", "/v1/invoices", `{"customer":"a","amount":-1}`, json...), 6*128 + 3*28, "", "POST /invoices", "request_invalid body /amount minimum"},
		{"a scan violation", request("POST", "/v1/invoices", `{"a":1,"a":1}`, json...), 0, "duplicateName", "POST /invoices", ""},
		{"a depth violation", request("POST", "/v1/invoices", strings.Repeat("[", 101), json...), 0, "depth", "POST /invoices", ""},
		{"another path", request("POST", "/invoices", `{}`, json...), 0, "", "", "operation_not_found   "},
		{"a parameter", request("POST", "/v1/invoices?q=%zz", `{}`, json...), 0, "", "POST /invoices", "request_invalid query  syntax"},
		{"a media type", request("POST", "/v1/invoices", `{}`, "content-type", "text/plain"), 0, "", "POST /invoices", "media_type_unsupported   "},
		{"a file", request("POST", "/v1/uploads", upload("abc"), multipart...), 2*512 + 3*int64(len(upload("abc"))-1<<20), "", "POST /uploads", ""},
		{"a field against its schema", request("POST", "/v1/uploads", upload("abcd"), multipart...), 2*512 + 3*int64(len(upload("abcd"))-1<<20), "", "POST /uploads", "request_invalid body /note maxLength"},
		// The reading of a multipart body answers too, at the place of the
		// body or of a part.
		{"a part header", request("POST", "/v1/uploads", "--b\r\nContent-Disposition: form-data; name=\"=?x\"\r\n\r\na\r\n--b--\r\n", multipart...), 0, "encodedWord", "POST /uploads", ""},
		{"the splitter", request("POST", "/v1/uploads", "--b\r\nContent-Disposition: form-data; name=note\r\n\r\na\r\n--b", multipart...), 0, "syntax", "POST /uploads", ""},
	} {
		cost, v := i.Cost(c.r)
		if cost != c.cost || (v == nil) != (c.costRule == "") || v != nil && v.Rule != c.costRule {
			t.Errorf("%s: Cost %d, %+v", c.name, cost, v)
		}
		// The line of a request names the operation that Cost found.
		if c.r.Operation() != c.operation {
			t.Errorf("%s: Cost names the operation %q, want %q", c.name, c.r.Operation(), c.operation)
		}
		if v != nil {
			continue
		}
		o, err := i.Check(context.Background(), c.r)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		got := ""
		if len(o.Violations) > 0 {
			v := o.Violations[0]
			got = strings.Join([]string{v.Code, v.In, v.At, v.Rule}, " ")
			if o.Total != 1 || len(o.Violations) != 1 || v.Status == 0 {
				t.Errorf("%s: %+v", c.name, o)
			}
		}
		if o.Operation != c.operation || got != c.verdict {
			t.Errorf("%s: Check %q %q, want %q %q", c.name, o.Operation, got, c.operation, c.verdict)
		}
	}
	// The check of a body stops once its context ends at the time limit, so
	// that it gives back its memory: here before maxLength reads 64 KiB.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := i.Check(ended, request("POST", "/v1/invoices", `{"customer":"`+strings.Repeat("a", 64<<10)+`","amount":1}`, json...)); err == nil {
		t.Error("Check with an ended context passes")
	}
	// Without a document the check fails.
	r := request("POST", "/v1/invoices", `{}`, json...)
	r.Document = nil
	if cost, v := i.Cost(r); cost != 0 || v != nil {
		t.Errorf("Cost without a document: %d, %v", cost, v)
	}
	if _, err := i.Check(context.Background(), r); err == nil {
		t.Error("Check without a document passes")
	}
	r.Document = (*oas.Document)(nil)
	if _, err := i.Check(context.Background(), r); err == nil {
		t.Error("Check with a nil *oas.Document passes")
	}
	// A basePath that the document cannot use fails the check too.
	bad := &instance{spec: "s", basePath: "/a?b"}
	if _, err := bad.Check(context.Background(), request("POST", "/a/invoices", `{}`, json...)); err == nil {
		t.Error("Check with a broken basePath passes")
	}
	// With basePath, the paths of servers no longer count.
	base := &instance{spec: "s", basePath: "/"}
	if o, err := base.Check(context.Background(), request("POST", "/invoices", `{"customer":"a"}`, json...)); err != nil || len(o.Violations) != 0 || o.Operation != "POST /invoices" {
		t.Errorf("basePath /: %+v, %v", o, err)
	}
}

// The loader reads OpenAPI documents only, and its errors name their place.
func TestLoader(t *testing.T) {
	dir := fstest.MapFS{
		"openapi.yaml": {Data: []byte(document)},
		"other.yaml":   {Data: []byte("name: x\n")},
		"broken.yaml":  {Data: []byte("openapi: 3.1.0\ninfo: { title: t, version: '1' }\npaths: { /a: { get: { responses: 1 } } }\n")},
	}
	if !(loader{}).Is(dir, "openapi.yaml") || (loader{}).Is(dir, "other.yaml") {
		t.Error("Is")
	}
	d, err := loader{}.Load(dir, "openapi.yaml")
	if err != nil || d.Version() != "1.4.2" || d.Bytes() <= 0 {
		t.Errorf("Load: %v, %v", d, err)
	}
	d, err = loader{}.Load(dir, "broken.yaml")
	if d != nil || err == nil {
		t.Fatalf("a broken document: %v, %v", d, err)
	}
	if p, ok := err.(interface{ Position() (string, int) }); !ok {
		t.Errorf("%T has no Position", err)
	} else if file, line := p.Position(); file != "broken.yaml" || line == 0 {
		t.Errorf("Position %s:%d", file, line)
	}
}
