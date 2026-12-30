package main

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"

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
	allowAliases := `{"spec":"` + spec + `","aliasNames":"allow"}`
	allowPathCase := `{"spec":"` + spec + `","pathCase":"allow"}`
	allowMethodOverride := `{"spec":"` + spec + `","methodOverride":"allow"}`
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
		{Name: "an alias, allowed", Config: allowAliases, Headers: with(":path", "/v1/invoices?Q="+m), Body: valid, Want: policylog.Pass("", nil)},
		{Name: "a path in another case", Config: reject, Headers: map[string]string{":path": "/v1/items/NEW?q=" + m, "cookie": "session=" + m}, Want: policylog.Reject(404, "operation_not_found", "", nil)},
		{Name: "a path in another case, allowed", Config: allowPathCase, Headers: map[string]string{":path": "/v1/items/NEW?q=" + m, "cookie": "session=" + m}, Want: policylog.Pass("", nil)},
		{Name: "a refused option", Config: `{"spec":"` + spec + `","pathCase":"` + m + `"}`, Headers: found, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "a method override", Config: reject, Headers: with("x-http-method-override", m), Body: valid, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "a method override, allowed", Config: allowMethodOverride, Headers: with("x-http-method-override", m), Body: valid, Want: policylog.Pass("", nil)},
		{Name: "a refused method override option", Config: `{"spec":"` + spec + `","methodOverride":"` + m + `"}`, Headers: found, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "a refused undeclared fields option", Config: `{"spec":"` + spec + `","undeclaredFields":"` + m + `"}`, Headers: found, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "an unknown option", Config: `{"spec":"` + spec + `","mode":"reject","` + m + `":"` + m + `"}`, Headers: found, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
	})
}

// The configuration is read strictly, and a refusal quotes nothing of it.
func TestConfigure(t *testing.T) {
	m := logtest.Marker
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
		{`{"spec":"s","aliasNames":"reject","pathCase":"reject"}`, false, "s", "", oas.Options{}},
		{`{"spec":"s","aliasNames":"allow"}`, false, "s", "", oas.Options{AllowAliases: true}},
		{`{"spec":"s","pathCase":"allow"}`, false, "s", "", oas.Options{AllowPathCase: true}},
		{`{"spec":"s","aliasNames":"allow","pathCase":"allow"}`, false, "s", "", oas.Options{AllowAliases: true, AllowPathCase: true}},
		{`{"spec":"s","methodOverride":"reject"}`, false, "s", "", oas.Options{}},
		{`{"spec":"s","methodOverride":"allow"}`, false, "s", "", oas.Options{AllowMethodOverride: true}},
		{`{"spec":"s","aliasNames":"allow","pathCase":"allow","methodOverride":"allow"}`, false, "s", "", oas.Options{AllowAliases: true, AllowPathCase: true, AllowMethodOverride: true}},
		{`{"spec":"s","undeclaredFields":"allow"}`, false, "s", "", oas.Options{}},
		{`{"spec":"s","undeclaredFields":"reject"}`, false, "s", "", oas.Options{RejectUndeclaredFields: true}},
		{`{"spec":"s","aliasNames":"allow","methodOverride":"allow","undeclaredFields":"reject"}`, false, "s", "", oas.Options{AllowAliases: true, AllowMethodOverride: true, RejectUndeclaredFields: true}},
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
	for _, config := range []string{
		`{"spec":"s","mode":"reject","` + m + `":1}`,
		`{"Spec":"s"}`,
		`{"spec":"s","Mode":"report"}`,
		`{"spec":"s","spec":"` + m + `"}`,
		`{"spec":""}`,
		`{}`,
		`null`,
		`[]`,
		`{"spec":1}`,
		`{"spec":"s","mode":"` + m + `"}`,
		`{"spec":"s","mode":"REPORT"}`,
		`{"spec":"s","basePath":"` + m + `"}`,
		`{"spec":"s","basePath":"/a?` + m + `"}`,
		`{"spec":"s","basePath":"/a?"}`,
		`{"spec":"s","basePath":"/a#` + m + `"}`,
		`{"spec":"s","basePath":"/%zz"}`,
		`{"spec":"s","basePath":"//host/api"}`,
		`{"spec":"s","basePath":"//"}`,
		`{"spec":"` + m,
		`{"spec":"s","aliasNames":"` + m + `"}`,
		`{"spec":"s","aliasNames":"Allow"}`,
		`{"spec":"s","aliasNames":true}`,
		`{"spec":"s","AliasNames":"allow"}`,
		`{"spec":"s","pathCase":"` + m + `"}`,
		`{"spec":"s","pathCase":"ALLOW"}`,
		`{"spec":"s","pathcase":"allow"}`,
		`{"spec":"s","methodOverride":"` + m + `"}`,
		`{"spec":"s","methodOverride":"Allow"}`,
		`{"spec":"s","methodOverride":false}`,
		`{"spec":"s","methodoverride":"allow"}`,
		`{"spec":"s","undeclaredFields":"` + m + `"}`,
		`{"spec":"s","undeclaredFields":"Reject"}`,
		`{"spec":"s","undeclaredFields":true}`,
		`{"spec":"s","undeclaredfields":"reject"}`,
	} {
		if _, err := configure(&policylog.Document{Config: json.RawMessage(config)}); err == nil {
			t.Errorf("%s is accepted", config)
		} else if strings.Contains(err.Error(), "MARKER") {
			t.Errorf("%s: %v", config, err)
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
// each part and 3 for each byte but those of its files. It answers only the
// violations of the scan; every other one Check reports, with the
// operation for the line.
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
		{"no body", request("POST", "/v1/invoices", ""), 0, "", "POST /invoices", "request_invalid body  required"},
		{"a value", request("POST", "/v1/invoices", `{"customer":"a","amount":-1}`, json...), 6*128 + 3*28, "", "POST /invoices", "request_invalid body /amount minimum"},
		{"a scan violation", request("POST", "/v1/invoices", `{"a":1,"a":1}`, json...), 0, "duplicateName", "POST /invoices", ""},
		{"a depth violation", request("POST", "/v1/invoices", strings.Repeat("[", 101), json...), 0, "depth", "POST /invoices", ""},
		{"another path", request("POST", "/invoices", `{}`, json...), 0, "", "", "operation_not_found   "},
		{"a parameter", request("POST", "/v1/invoices?q=%zz", `{}`, json...), 0, "", "POST /invoices", "request_invalid query  syntax"},
		{"a media type", request("POST", "/v1/invoices", `{}`, "content-type", "text/plain"), 0, "", "POST /invoices", "media_type_unsupported   "},
		{"a file", request("POST", "/v1/uploads", upload("abc"), multipart...), 2*512 + 3*int64(len(upload("abc"))-1<<20), "", "POST /uploads", ""},
		{"a field against its schema", request("POST", "/v1/uploads", upload("abcd"), multipart...), 2*512 + 3*int64(len(upload("abcd"))-1<<20), "", "POST /uploads", "request_invalid body /note maxLength"},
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
