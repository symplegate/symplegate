package oas

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestMain(m *testing.M) {
	// As the service does at its start; spg never checks a request.
	SetFormats()
	// The speed of the machine, before any test runs. A test process of a
	// memory row measures no time.
	if os.Getenv(memoryRowEnv) == "" {
		workloadTime()
	}
	os.Exit(m.Run())
}

// checkers loads the document of the check tests in both versions.
func checkers(t testing.TB, basePath string) map[string]*Checker {
	t.Helper()
	out := map[string]*Checker{}
	for _, version := range []string{"3.0", "3.1"} {
		d := mustLoad(t, os.DirFS("testdata/check"), "invoices-"+version+".yaml")
		c, err := d.Checker(basePath)
		if err != nil {
			t.Fatal(err)
		}
		out[version] = c
	}
	return out
}

// get is a request without a body; headers are pairs of name and value.
func get(target string, headers ...string) Request {
	return send("GET", target, "", "", headers...)
}

// post is a request with a JSON body.
func post(target, body string, headers ...string) Request {
	return send("POST", target, "application/json", body, headers...)
}

func send(method, target, contentType, body string, headers ...string) Request {
	r := Request{Method: method, Path: target}
	if contentType != "" {
		r.Headers = append(r.Headers, Header{"content-type", contentType})
	}
	for i := 0; i+1 < len(headers); i += 2 {
		r.Headers = append(r.Headers, Header{headers[i], headers[i+1]})
	}
	if body != "" {
		r.Body = []byte(body)
	}
	return r
}

// statuses are the statuses of the codes.
var statuses = map[string]int{CodeNotFound: 404, CodeMethod: 405, CodeMediaType: 415, CodeInvalid: 400, CodeTooComplex: 400}

// The 415 of a charset and of a body without one, and the 404 of a path
// in another case, which name their rule (spec 010, rules).
const (
	charset415        = CodeMediaType + " header Content-Type: charset"
	charsetMissing415 = CodeMediaType + " header Content-Type: charsetMissing"
	pathCase404       = CodeNotFound + " path: pathCase"
)

// describe writes a violation as the code and the detail of spec 010,
// Errors, e.g. "request_invalid query limit: maximum".
func describe(t testing.TB, v *Violation) string {
	t.Helper()
	if v == nil {
		return "pass"
	}
	if statuses[v.Code] != v.Status {
		t.Errorf("%+v: the status of %s is %d", v, v.Code, statuses[v.Code])
	}
	if v.In == "" && v.At == "" && v.Rule == "" {
		return v.Code
	}
	return v.Code + " " + strings.TrimSpace(v.In+" "+v.At) + ": " + v.Rule
}

// outcome runs a request through Cost and Check, and returns the operation
// and the verdict. The service calls Check only after Cost accepted a
// request; the test calls it after every other violation too, which Check
// must find again: only the scan of the body is Cost's alone.
func outcome(t testing.TB, c *Checker, r Request) (string, string) {
	t.Helper()
	return outcomeIn(t, context.Background(), c, r)
}

// outcomeIn is outcome with the context that Check gets.
func outcomeIn(t testing.TB, ctx context.Context, c *Checker, r Request) (string, string) {
	t.Helper()
	costOp, reserve, v := c.Cost(&r)
	if v != nil && reserve != (Reserve{}) {
		t.Errorf("%s %s: Cost gave %+v and a violation", r.Method, r.Path, reserve)
	}
	if v != nil && v.In == InBody && v.At == "" && scanRule(v.Rule) {
		return costOp, describe(t, v)
	}
	op, cv, err := c.Check(ctx, &r)
	if op != costOp {
		t.Errorf("%s %s: Cost names the operation %q, Check %q", r.Method, r.Path, costOp, op)
	}
	if err != nil {
		return op, "error: " + err.Error()
	}
	if describe(t, cv) != describe(t, v) && v != nil {
		t.Errorf("%s %s: Cost gave %s, Check %s", r.Method, r.Path, describe(t, v), describe(t, cv))
	}
	return op, describe(t, cv)
}

func scanRule(rule string) bool {
	switch rule {
	case RuleSyntax, RuleDuplicateName, RuleUTF8, RuleByteOrderMark, RuleTrailingData, RuleNumber, RuleDepth:
		return true
	}
	return false
}

type checkCase struct {
	name string
	r    Request
	want string
	op   string // the operation, if the check finds one
}

// run checks the cases against both versions of the document.
func run(t *testing.T, cs map[string]*Checker, cases []checkCase) {
	t.Helper()
	for _, c := range cases {
		for _, version := range []string{"3.0", "3.1"} {
			op, got := outcome(t, cs[version], c.r)
			if got != c.want {
				t.Errorf("%s, %s %s (%s): %s, want %s", c.name, c.r.Method, c.r.Path, version, got, c.want)
			}
			if c.op != "" && op != c.op {
				t.Errorf("%s, %s %s (%s): the operation is %q, want %q", c.name, c.r.Method, c.r.Path, version, op, c.op)
			}
		}
	}
}

const validInvoice = `{"customer":"ACME","amount":{"value":12.5,"currency":"EUR"}}`

// invoiceWith is a valid invoice with one more member.
func invoiceWith(member string) string {
	return `{"customer":"ACME","amount":{"value":12.5,"currency":"EUR"},` + member + `}`
}

// The four cases of acceptance criterion 1, without Envoy.
func TestCheckCriterion1(t *testing.T) {
	run(t, checkers(t, ""), []checkCase{
		{"a valid invoice", post("/v1/invoices", validInvoice), "pass", "POST /invoices"},
		{"a missing required property", post("/v1/invoices", `{"customer":"ACME","amount":{"value":12.5}}`), "request_invalid body /amount/currency: required", "POST /invoices"},
		{"an undeclared path", post("/v1/orders", validInvoice), CodeNotFound, ""},
		{"an undeclared method", send("PUT", "/v1/invoices", "application/json", validInvoice), CodeMethod, ""},
		{"text/plain instead of JSON", send("POST", "/v1/invoices", "text/plain", validInvoice), CodeMediaType, "POST /invoices"},
	})
}

// Acceptance criterion 3.
func TestCheckCriterion3(t *testing.T) {
	run(t, checkers(t, ""), []checkCase{
		{"a duplicate name", post("/v1/invoices", `{"a":1,"a":2}`), "request_invalid body: duplicateName", "POST /invoices"},
		{"invalid UTF-8", post("/v1/invoices", "{\"customer\":\"\xff\"}"), "request_invalid body: utf8", "POST /invoices"},
		{"two values", post("/v1/invoices", `{}{}`), "request_invalid body: trailingData", "POST /invoices"},
		{"a byte order mark", post("/v1/invoices", "\xef\xbb\xbf"+validInvoice), "request_invalid body: byteOrderMark", "POST /invoices"},
		{"a parameter that is no array, twice", get("/v1/invoices?limit=5&limit=500"), "request_invalid query limit: repeated", "GET /invoices"},
	})
}

// Acceptance criterion 5: the document names another host; only the path of
// its server counts, and basePath replaces it.
func TestCheckCriterion5(t *testing.T) {
	run(t, checkers(t, ""), []checkCase{
		{"the base path of the server", get("/v1/invoices"), "pass", "GET /invoices"},
		{"without it", get("/invoices"), CodeNotFound, ""},
	})
	run(t, checkers(t, "/"), []checkCase{
		{"basePath /", get("/invoices"), "pass", "GET /invoices"},
		{"the base path of the server", get("/v1/invoices"), CodeNotFound, ""},
	})
	run(t, checkers(t, "/api/v2"), []checkCase{
		{"basePath /api/v2", get("/api/v2/invoices/latest"), "pass", "GET /invoices/latest"},
		{"the base path of the server", get("/v1/invoices/latest"), CodeNotFound, ""},
	})
}

// The rows of "Finding the operation" (spec 010).
func TestCheckFindOperation(t *testing.T) {
	withID := []string{"x-request", "a"}
	run(t, checkers(t, ""), []checkCase{
		// Fixed paths win over paths with parameters.
		{"a fixed path", get("/v1/invoices/latest"), "pass", "GET /invoices/latest"},
		{"a fixed path without the method", send("DELETE", "/v1/invoices/latest", "", ""), CodeMethod, ""},
		{"the path with a parameter", send("DELETE", "/v1/invoices/7", "", ""), "pass", "DELETE /invoices/{id}"},
		// A trailing slash is significant.
		{"no trailing slash", get("/v1/trail"), CodeNotFound, ""},
		{"a trailing slash", get("/v1/trail/"), "pass", "GET /trail/"},
		{"an extra trailing slash", get("/v1/invoices/"), CodeNotFound, ""},
		// HEAD without an operation of its own is checked as GET.
		{"HEAD as GET", send("HEAD", "/v1/invoices/latest", "", ""), "pass", "GET /invoices/latest"},
		{"HEAD as GET with its parameters", send("HEAD", "/v1/invoices/7", "", ""), "request_invalid header X-Request: required", "GET /invoices/{id}"},
		{"HEAD without GET", send("HEAD", "/v1/notes", "", ""), CodeMethod, ""},
		// Encoded paths: the decoded path counts.
		{"an encoded letter", get("/v1/%69nvoices/latest"), "pass", "GET /invoices/latest"},
		{"an encoded value", get("/v1/invoices/%37?verbose=true", withID...), "pass", "GET /invoices/{id}"},
		{"a value decoded before its check", get("/v1/files/a%2Eb"), "pass", "GET /files/{name}"},
		{"a value decoded before its length", get("/v1/r%C3%A4ume/%C3%A4%C3%A4%C3%A4%C3%A4%C3%A4"), "pass", "GET /räume/{id}"},
		{"an encoded slash that leads to another operation", get("/v1/invoices%2Flatest"), "operation_not_found path: encodedSlash", ""},
		{"an encoded slash that leads to no operation", get("/v1/files/a%2Fb"), CodeNotFound, ""},
		// The path as sent is the client's, also next to a byte that Go
		// escapes, which url.URL.EscapedPath would write anew.
		{"an encoded slash next to a |", get("/v1/invoices%2Flatest|"), "operation_not_found path: encodedSlash", ""},
		{"an encoded slash next to a byte beyond ASCII", get("/v1/invoices%2Flatest\u00e4"), "operation_not_found path: encodedSlash", ""},
		{"an encoded ; after .. next to a |", get("/v1/files/..%3Bx|"), "request_invalid path name: pattern", "GET /files/{name}"},
		{"a ; after .. next to a |", get("/v1/files/..;x|"), "operation_not_found path: dotSegment", ""},
		// Tomcat and Spring drop the text from a ; to the end of a segment.
		{"a ; that leads to another operation", get("/v1/invoices/latest;x"), "operation_not_found path: pathSemicolon", ""},
		{"a session id that leads to another operation", get("/v1/invoices/latest;jsessionid=1"), "operation_not_found path: pathSemicolon", ""},
		{"a ; in an earlier segment", get("/v1/invoices;x/latest"), CodeNotFound, ""},
		{"a ; that leads to the same operation", get("/v1/invoices/7;x"), "request_invalid path id: type", "GET /invoices/{id}"},
		{"an encoded ;", get("/v1/invoices/latest%3Bx"), "request_invalid path id: type", "GET /invoices/{id}"},
		// A path in another case must not lead to another operation.
		{"a fixed path in another case", get("/v1/invoices/LATEST"), pathCase404, ""},
		{"a value in another case", get("/v1/invoices/7?verbose=true", withID...), "pass", "GET /invoices/{id}"},
		{"a path of the document in another case", get("/v1/R%C3%84UME/abc"), CodeNotFound, ""},
		{"a path that cannot be decoded", get("/%zz"), "request_invalid path: syntax", ""},
		{"a broken escape in a value", get("/v1/files/a%2"), "request_invalid path: syntax", ""},
		{"an absolute URL", get("http://invoices.example.com/v1/invoices"), "request_invalid path: syntax", ""},
		{"an asterisk", send("OPTIONS", "*", "", ""), "request_invalid path: syntax", ""},
		// A path of the document that a URL encodes matches in its encoded form.
		{"an encoded path of the document", get("/v1/r%C3%A4ume/abc"), "pass", "GET /räume/{id}"},
		{"the path of the document as it stands", get("/v1/räume/abc"), "pass", "GET /räume/{id}"},
	})
}

// Server variables, relative URLs, a document without servers and the
// servers of a path.
func TestCheckServers(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
servers:
  - url: "https://{host}.example.com/{stage}/api"
    variables:
      host: { default: invoices }
      stage: { default: live, enum: [live, test] }
  - url: /relative
paths:
  /a:
    get: { responses: { "204": { description: done } } }
  /b:
    servers: [ { url: "https://other.example.com/only" } ]
    get: { responses: { "204": { description: done } } }
`
	none := `openapi: %s
info: { title: t, version: "1" }
paths:
  /a:
    get: { responses: { "204": { description: done } } }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for target, want := range map[string]string{
			"/live/api/a": "pass", "/test/api/a": "pass", "/other/api/a": CodeNotFound,
			"/relative/a": "pass", "/a": CodeNotFound,
			"/only/b": "pass", "/live/api/b": CodeNotFound, "/relative/b": CodeNotFound,
		} {
			if _, got := outcome(t, c, get(target)); got != want {
				t.Errorf("%s, %s: %s, want %s", version, target, got, want)
			}
		}
		c = checkerOf(t, fmt.Sprintf(none, version), "")
		if _, got := outcome(t, c, get("/a")); got != "pass" {
			t.Errorf("%s, no servers: %s", version, got)
		}
	}
}

// A path that leads to another operation in another case is not found,
// unless pathCase is allow (spec 010, Finding the operation; decided,
// Andreas, 2026-12-28).
func TestCheckPathCase(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
servers: [ { url: /Api } ]
paths:
  /users/me:
    get: { responses: { "204": { description: done } } }
  /users/{id}:
    get:
      parameters: [ { name: id, in: path, required: true, schema: { type: string } } ]
      responses: { "204": { description: done } }
  /a/b:
    get: { responses: { "204": { description: done } } }
  /A/b:
    get: { responses: { "204": { description: done } } }
    post: { responses: { "204": { description: done } } }
  /c/{x}:
    get:
      parameters: [ { name: x, in: path, required: true, schema: { type: string } } ]
      responses: { "204": { description: done } }
  /C/{y}:
    post:
      parameters: [ { name: y, in: path, required: true, schema: { type: string } } ]
      responses: { "204": { description: done } }
  /x/me:
    post: { responses: { "204": { description: done } } }
  /X/me:
    get: { responses: { "204": { description: done } } }
  /x/{id}:
    get:
      parameters: [ { name: id, in: path, required: true, schema: { type: string } } ]
      responses: { "204": { description: done } }
  /posts/new:
    post: { responses: { "204": { description: done } } }
  /posts/{id}:
    get:
      parameters: [ { name: id, in: path, required: true, schema: { type: string } } ]
      responses: { "204": { description: done } }
  /r%%C3%%A4ume/eins:
    get: { responses: { "204": { description: done } } }
  /räume/{id}:
    get:
      parameters: [ { name: id, in: path, required: true, schema: { type: string } } ]
      responses: { "204": { description: done } }
  /k/s:
    get: { responses: { "204": { description: done } } }
  /k/k:
    get: { responses: { "204": { description: done } } }
  /k/{id}:
    get:
      parameters: [ { name: id, in: path, required: true, schema: { type: string } } ]
      responses: { "204": { description: done } }
  /v/me:
    servers: [ { url: /v2 } ]
    get: { responses: { "204": { description: done } } }
  /v/{id}:
    servers: [ { url: /v2 } ]
    get:
      parameters: [ { name: id, in: path, required: true, schema: { type: string } } ]
      responses: { "204": { description: done } }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for _, base := range []string{"", "/Base"} {
			prefix, own := "/Api", "/v2" // own is the server of a path
			if base != "" {
				prefix, own = base, base
			}
			c := checkerOf(t, fmt.Sprintf(doc, version), base)
			for _, x := range []struct {
				r           Request
				want, allow string
			}{
				{get(prefix + "/users/me"), "pass", "pass"},
				{get(prefix + "/users/ME"), pathCase404, "pass"},
				{get(prefix + "/users/Me"), pathCase404, "pass"},
				{send("HEAD", prefix+"/users/ME", "", ""), pathCase404, "pass"},
				{get(prefix + "/users/x"), "pass", "pass"},
				{get(prefix + "/a/b"), "pass", "pass"}, // two paths that fold to the same
				{get(prefix + "/A/b"), "pass", "pass"},
				{send("POST", prefix+"/A/b", "", ""), "pass", "pass"},
				{get(prefix + "/c/1"), "pass", "pass"},
				{send("POST", prefix+"/C/1", "", ""), "pass", "pass"},
				{get(prefix + "/posts/NEW"), "pass", "pass"}, // the other path has no GET
				{get(prefix + "/x/ME"), pathCase404, "pass"}, // the GET of /X/me, merged with /x/me
				{send("POST", prefix+"/x/me", "", ""), "pass", "pass"},
				{get(prefix + "/r%C3%A4ume/EINS"), pathCase404, "pass"},
				{get(prefix + "/r%C3%84ume/eins"), CodeNotFound, CodeNotFound},
				{get(prefix + "/r%C3%A4ume/zwei"), "pass", "pass"},
				{get(prefix + "/k/%C5%BF"), pathCase404, "pass"},    // ſ folds to s, though its lower case is ſ
				{get(prefix + "/k/%E2%84%AA"), pathCase404, "pass"}, // the Kelvin sign folds to k
				{get(prefix + "/k/x"), "pass", "pass"},
				{get(own + "/v/me"), "pass", "pass"},
				{get(own + "/v/ME"), pathCase404, "pass"},
				{get(own + "/v/x"), "pass", "pass"},
			} {
				if _, got := outcome(t, c, x.r); got != x.want {
					t.Errorf("%s %q, %s %s: %s, want %s", version, base, x.r.Method, x.r.Path, got, x.want)
				}
				if _, got := outcome(t, c.With(Options{AllowPathCase: true}), x.r); got != x.allow {
					t.Errorf("%s %q, pathCase allow, %s %s: %s, want %s", version, base, x.r.Method, x.r.Path, got, x.allow)
				}
			}
		}
	}
}

// A path value with a ; that the client did not encode is checked as sent
// and cut at its first ;, as Tomcat and Spring bind it (spec 010, Finding
// the operation).
func TestCheckPathSemicolon(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /items/{id}/{part}:
    get:
      parameters:
        - { name: id, in: path, required: true, schema: { type: string, minLength: 3 } }
        - { name: part, in: path, required: true, schema: { type: string, maxLength: 5 } }
        - { name: limit, in: query, required: true, schema: { type: integer } }
      responses: { "204": { description: done } }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for target, want := range map[string]string{
			"/items/abc/x?limit=1":       "pass",
			"/items/abc;d/x?limit=1":     "pass",
			"/items/ab;cdef/x?limit=1":   "request_invalid path id: minLength",
			"/items/ab%3Bcdef/x?limit=1": "pass", // an encoded ; is part of the value
			"/items/abc/x;v=1?limit=1":   "pass",
			"/items/abc/x;v=12?limit=1":  "request_invalid path part: maxLength", // as sent
			"/items/abc/;x?limit=1":      "pass",                                 // the cut path leads to no operation
			"/items/abc/x;v=1":           "request_invalid query limit: required",
			"/items/abc;1/x;v=1?limit=1": "pass",
			"/items/a;bcd/x;v=1?limit=1": "request_invalid path id: minLength",
			"/items/a;bcd/x?limit=x":     "request_invalid query limit: type", // the whole values first
		} {
			if _, got := outcome(t, c, get(target)); got != want {
				t.Errorf("%s, %s: %s, want %s", version, target, got, want)
			}
		}
	}
}

// A path with a dot segment once decoded or cut at each ; is not found:
// Tomcat removes it after it cuts and decodes (spec 010, Finding the
// operation).
func TestCheckDotSegments(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /api/{version}/{resource}:
    get:
      parameters:
        - { name: version, in: path, required: true, schema: { type: string } }
        - { name: resource, in: path, required: true, schema: { type: string } }
      responses: { "204": { description: done } }
  /admin:
    get: { responses: { "204": { description: done } } }
`
	const dot = "operation_not_found path: dotSegment"
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for target, want := range map[string]string{
			"/api/v1/users":      "pass",
			"/api/v1;x/users":    "pass",
			"/api/..;/admin":     dot,
			"/api/..;x/admin":    dot,
			"/api/.;/admin":      dot,
			"/api/..;/actuator":  dot,
			"/api/%2e%2e;/admin": dot,
			"/api/%2e%2e/admin":  dot,
			"/api/%2E/admin":     dot,
			"/api/v1/..;":        dot,
			"/api/...;/admin":    "pass", // no dot segment
			"/api/%2e%2ex/admin": "pass",
			"/api/v1/users%3B..": "pass", // an encoded ; is part of the value
			"/admin":             "pass",
		} {
			if _, got := outcome(t, c, get(target)); got != want {
				t.Errorf("%s, %s: %s, want %s", version, target, got, want)
			}
		}
	}
}

// A template variable matches whole bytes of the path in the form of the
// routes and never ends inside an escape (spec 010, Finding the operation).
// gorilla/mux gave each variable [^/]+, so with /one/{name}A9 the request
// /one/%C3%A9 gave name %C3%, a 400 syntax. Next to /two/{a}, the folded
// router matched the other path, a 404 pathCase; /low/%c2%a9 met it only
// there, because the folded path is in upper case. The servers of a path
// and a base path come before the variables in the same template.
func TestCheckPathEscapes(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /one/{name}A9:
    parameters: [ { name: name, in: path, required: true, schema: { type: string } } ]
    get: { responses: { "204": { description: done } } }
  /two/{a}:
    parameters: [ { name: a, in: path, required: true, schema: { type: string } } ]
    get: { responses: { "204": { description: done } } }
  /two/{name}A9:
    parameters: [ { name: name, in: path, required: true, schema: { type: string } } ]
    get: { responses: { "204": { description: done } } }
  /low/{a}:
    parameters: [ { name: a, in: path, required: true, schema: { type: string } } ]
    get: { responses: { "204": { description: done } } }
  /low/{name}a9:
    parameters: [ { name: name, in: path, required: true, schema: { type: string } } ]
    get: { responses: { "204": { description: done } } }
  /pair/{a}-{b}:
    parameters:
      - { name: a, in: path, required: true, schema: { type: string } }
      - { name: b, in: path, required: true, schema: { type: string } }
    get: { responses: { "204": { description: done } } }
  /{a}:
    servers: [ { url: /srv } ]
    parameters: [ { name: a, in: path, required: true, schema: { type: string } } ]
    get: { responses: { "204": { description: done } } }
  /{name}A9:
    servers: [ { url: /srv } ]
    parameters: [ { name: name, in: path, required: true, schema: { type: string } } ]
    get: { responses: { "204": { description: done } } }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for _, base := range []string{"", "/Base"} {
			prefix, own := "", "/srv" // own is the server of a path
			if base != "" {
				prefix, own = base, base
			}
			c := checkerOf(t, fmt.Sprintf(doc, version), base)
			for _, x := range []struct {
				target, op, want string
				values           map[string]string
			}{
				{prefix + "/one/%C3%A9", "", CodeNotFound, nil},
				{prefix + "/one/%c3%a9", "", CodeNotFound, nil},
				{prefix + "/one/%C3%A9%C3%A9", "", CodeNotFound, nil},
				{prefix + "/one/%C3%A9A9", "GET /one/{name}A9", "pass", map[string]string{"name": "é"}},
				{prefix + "/one/%C3%A9x%C3%A9A9", "GET /one/{name}A9", "pass", map[string]string{"name": "éxé"}},
				{prefix + "/one/%c3%a9x%c3%a9A9", "GET /one/{name}A9", "pass", map[string]string{"name": "éxé"}},
				{prefix + "/two/%C3%A9", "GET /two/{a}", "pass", map[string]string{"a": "é"}},
				{prefix + "/two/%C3%A9A9", "GET /two/{name}A9", "pass", map[string]string{"name": "é"}},
				{prefix + "/low/%c2%a9", "GET /low/{a}", "pass", map[string]string{"a": "©"}},
				{prefix + "/low/%C2%A9a9", "GET /low/{name}a9", "pass", map[string]string{"name": "©"}},
				{prefix + "/pair/a%20-%C3%A9", "GET /pair/{a}-{b}", "pass", map[string]string{"a": "a ", "b": "é"}},
				{prefix + "/pair/%C3%A9-%C3%A9", "GET /pair/{a}-{b}", "pass", map[string]string{"a": "é", "b": "é"}},
				{prefix + "/pair/a-b-c", "GET /pair/{a}-{b}", "pass", map[string]string{"a": "a-b", "b": "c"}},
				{prefix + "/pair/a--", "GET /pair/{a}-{b}", "pass", map[string]string{"a": "a", "b": "-"}},
				{own + "/%C3%A9", "GET /{a}", "pass", map[string]string{"a": "é"}},
				{own + "/%C3%A9A9", "GET /{name}A9", "pass", map[string]string{"name": "é"}},
			} {
				for _, allow := range []bool{false, true} {
					cc := c.With(Options{AllowPathCase: allow})
					if op, got := outcome(t, cc, get(x.target)); op != x.op || got != x.want {
						t.Errorf("%s %q, pathCase allow %v, GET %s: %q %s, want %q %s", version, base, allow, x.target, op, got, x.op, x.want)
					}
				}
				if x.values == nil {
					continue
				}
				u, sent, _ := target(x.target)
				if _, values, _, v, err := c.find("GET", u, sent); v != nil || err != nil || !maps.Equal(values, x.values) {
					t.Errorf("%s %q, GET %s: values %q, %+v, %v; want %q", version, base, x.target, values, v, err, x.values)
				}
			}
		}
	}
}

func checkerOf(t testing.TB, doc, basePath string) *Checker {
	t.Helper()
	c, err := mustLoad(t, files("openapi.yaml", doc), "openapi.yaml").Checker(basePath)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The rows on parameters of "What counts as a violation" (spec 010).
func TestCheckParameters(t *testing.T) {
	withID := []string{"x-request", "a"}
	run(t, checkers(t, ""), []checkCase{
		// Missing although required, in the order of the operation: the
		// parameters of the path item, then those of the operation.
		{"a missing header", get("/v1/invoices/7?verbose=true"), "request_invalid header X-Request: required", "GET /invoices/{id}"},
		{"a missing query parameter", get("/v1/invoices/7", withID...), "request_invalid query verbose: required", ""},
		{"the path item first", get("/v1/invoices/x"), "request_invalid path id: type", ""},
		{"all present", get("/v1/invoices/7?verbose=false", withID...), "pass", ""},
		// The value does not match the schema.
		{"maximum", get("/v1/invoices?limit=500"), "request_invalid query limit: maximum", ""},
		{"type", get("/v1/invoices?limit=x"), "request_invalid query limit: type", ""},
		{"a number for an integer", get("/v1/invoices?limit=1.5"), "request_invalid query limit: type", ""},
		{"an empty value", get("/v1/invoices?limit="), "request_invalid query limit: allowEmptyValue", ""},
		{"an empty value that is allowed", get("/v1/invoices?empty="), "pass", ""},
		{"a value next to allowEmptyValue", get("/v1/invoices?empty=a"), "request_invalid query empty: minLength", ""},
		{"enum", get("/v1/invoices?status=void"), "request_invalid query status: enum", ""},
		{"a path value", get("/v1/invoices/0?verbose=true", withID...), "request_invalid path id: minimum", ""},
		{"a boolean", get("/v1/invoices/7?verbose=yes", withID...), "request_invalid query verbose: type", ""},
		{"a pattern of the path", get("/v1/files/A"), "request_invalid path name: pattern", ""},
		{"a pattern of a header", get("/v1/invoices", "x-tenant", "ABC"), "request_invalid header X-Tenant: pattern", ""},
		{"a header", get("/v1/invoices", "x-tenant", "abc"), "pass", ""},
		{"a cookie", get("/v1/invoices", "cookie", "session=ab"), "request_invalid cookie session: minLength", ""},
		{"a valid cookie", get("/v1/invoices", "cookie", "other=1; session=abc"), "pass", ""},
		// Arrays and objects with style and explode.
		{"an exploded array", get("/v1/invoices?ids=1&ids=2"), "pass", ""},
		{"an item", get("/v1/invoices?ids=1&ids=x"), "request_invalid query ids/1: type", ""},
		{"maxItems", get("/v1/invoices?ids=1&ids=2&ids=3&ids=4"), "request_invalid query ids: maxItems", ""},
		{"an array with explode false", get("/v1/invoices?tags=a,b"), "pass", ""},
		{"an item with explode false", get("/v1/invoices?tags=a,bbbbbb"), "request_invalid query tags/1: maxLength", ""},
		{"a header array", get("/v1/invoices", "x-ids", "1,2"), "pass", ""},
		{"a header array on two lines", get("/v1/invoices", "x-ids", "1,2", "x-ids", "3"), "pass", ""},
		{"an item of a header array on its second line", get("/v1/invoices", "x-ids", "1", "x-ids", "20"), "request_invalid header X-Ids/1: maximum", ""},
		{"an item of a header", get("/v1/invoices", "x-ids", "1,20"), "request_invalid header X-Ids/1: maximum", ""},
		{"a deepObject", get("/v1/invoices?filter[status]=open&filter[amount][min]=0"), "pass", ""},
		{"a deepObject property", get("/v1/invoices?filter[status]=void"), "request_invalid query filter/status: enum", ""},
		{"a nested deepObject property", get("/v1/invoices?filter[amount][min]=-1"), "request_invalid query filter/amount/min: minimum", ""},
		{"a nested deepObject type", get("/v1/invoices?filter[amount][min]=x"), "request_invalid query filter/amount/min: type", ""},
		{"an object with explode false", get("/v1/invoices?range=from,1,to,2"), "pass", ""},
		{"a property of an object", get("/v1/invoices?range=from,x,to,2"), "request_invalid query range/from: type", ""},
		{"an object without its value", get("/v1/invoices?range=from,1,to"), "request_invalid query range: style", ""},
		{"an object without the value of an undeclared key", get("/v1/invoices?range=from,1,other"), "request_invalid query range: style", ""},
		// Sent more than once, unless an array with explode true.
		{"a query parameter twice", get("/v1/invoices?limit=5&limit=5"), "request_invalid query limit: repeated", ""},
		{"an array with explode false twice", get("/v1/invoices?tags=a&tags=b"), "request_invalid query tags: repeated", ""},
		{"a key of a deepObject twice", get("/v1/invoices?filter[status]=open&filter[status]=paid"), "request_invalid query filter: repeated", ""},
		{"a key of an object twice", get("/v1/invoices?range=from,1,from,2"), "request_invalid query range: repeated", ""},
		{"a content parameter twice", get(`/v1/invoices?q={}&q={}`), "request_invalid query q: repeated", ""},
		{"a header on two lines", get("/v1/invoices", "x-tenant", "abc", "x-tenant", "abc"), "request_invalid header X-Tenant: repeated", ""},
		{"a cookie twice", get("/v1/invoices", "cookie", "session=abc; session=abcd"), "request_invalid cookie session: repeated", ""},
		{"a cookie on two lines", get("/v1/invoices", "cookie", "session=abc", "cookie", "session=abc"), "request_invalid cookie session: repeated", ""},
		// Undeclared parameters and headers are no violation; undeclared
		// properties of an object parameter are, under additionalProperties
		// false, and the place is the object.
		{"an undeclared parameter", get("/v1/invoices?other=1&other=2", "x-other", "1", "x-other", "2", "cookie", "other=1; other=2"), "pass", ""},
		{"an undeclared deepObject key", get("/v1/invoices?filter[other]=1"), "request_invalid query filter: additionalProperties", ""},
		{"an undeclared nested key", get("/v1/invoices?filter[amount][other]=1"), "request_invalid query filter/amount: additionalProperties", ""},
		// The request writes the index of an array in a deepObject, so the
		// place stops at the array (spec 010, Errors: no values).
		{"a deepObject array", get("/v1/invoices?filter[cards][0][n]=1&filter[cards][1][n]=2"), "pass", ""},
		{"an undeclared key in an item", get("/v1/invoices?filter[cards][4111111111111111][zzz]=1"), "request_invalid query filter/cards: additionalProperties", ""},
		{"a type in an item", get("/v1/invoices?filter[cards][0][n]=x"), "request_invalid query filter/cards: type", ""},
		{"an index with a gap before it", get("/v1/invoices?filter[cards][7][n]=x"), "request_invalid query filter/cards: style", ""},
		{"indexes with a gap", get("/v1/invoices?filter[cards][0][n]=1&filter[cards][2][n]=1"), "request_invalid query filter/cards: style", ""},
		{"an index of many digits", get("/v1/invoices?filter[cards][99999999999999999999][n]=1"), "request_invalid query filter/cards: style", ""},
		{"a number in an item", get("/v1/invoices?filter[cards][0][n]=1.5"), "request_invalid query filter/cards: type", ""},
		{"too many items", get("/v1/invoices?filter[cards][0][n]=1&filter[cards][1][n]=2&filter[cards][2][n]=3"), "request_invalid query filter/cards: maxItems", ""},
		{"a minimum in an item", get("/v1/invoices?filter[cards][1][n]=-1&filter[cards][0][n]=1"), "request_invalid query filter/cards: minimum", ""},
		{"a name of digits", get("/v1/invoices?filter[2024]=x"), "request_invalid query filter/2024: type", ""},
		{"a required key of a deepObject", get("/v1/invoices?filter[period][to]=x"), "request_invalid query filter/period/from: required", ""},
		// Two keys that the library reads as one place, of which it checks
		// one, are style (spec 010, Parameters).
		{"an index with a leading zero", get("/v1/invoices?filter[cards][07][n]=1"), "request_invalid query filter/cards: style", ""}, // the library reads 7
		{"an index 00 next to 0", get("/v1/invoices?filter[cards][0][n]=1&filter[cards][00][n]=-5"), "request_invalid query filter/cards: style", ""},
		{"an index 01 next to 1", get("/v1/invoices?filter[cards][0][n]=1&filter[cards][1][n]=1&filter[cards][01][n]=-5"), "request_invalid query filter/cards: style", ""},
		{"an index +0", get("/v1/invoices?filter[cards][%2B0][n]=1"), "request_invalid query filter/cards: style", ""},
		{"an index -0", get("/v1/invoices?filter[cards][-0][n]=1"), "request_invalid query filter/cards: style", ""},
		{"an empty index", get("/v1/invoices?filter[cards][][n]=1"), "request_invalid query filter/cards: style", ""},
		{"text after the last bracket", get("/v1/invoices?filter[amount][min]=-5&filter[amount][min]x=1"), "request_invalid query filter/amount/min: style", ""},
		{"text between brackets", get("/v1/invoices?filter[amount][min]=-5&filter[amount]x[min]=1"), "request_invalid query filter/amount/min: style", ""},
		{"text after a property", get("/v1/invoices?filter[status]=bad&filter[status]x=open"), "request_invalid query filter/status: style", ""},
		{"a bracket that does not close", get("/v1/invoices?filter[amount][min=1"), "request_invalid query filter/amount: style", ""},
		{"U+001F in a key", get("/v1/invoices?filter[status%1Fx]=open"), "request_invalid query filter: style", ""},
		{"U+001F in a key of an open object", get("/v1/invoices?opts[a%1Fb]=1"), "request_invalid query opts: style", ""},
		{"an undeclared key of an object", get("/v1/invoices?range=from,1,other,2"), "request_invalid query range: additionalProperties", ""},
		// Query and cookie syntax, also for an undeclared name.
		{"a semicolon", get("/v1/invoices?limit=5;other=1"), "request_invalid query: semicolon", ""},
		{"an invalid escape", get("/v1/invoices?other=%zz"), "request_invalid query: syntax", ""},
		{"a cookie without =", get("/v1/invoices", "cookie", "session=abc; other"), "request_invalid cookie: syntax", ""},
		{"a cookie with a byte it may not hold", get("/v1/invoices", "cookie", "other=a\"b"), "request_invalid cookie: syntax", ""},
		{"a cookie with an empty name", get("/v1/invoices", "cookie", "=1"), "request_invalid cookie: syntax", ""},
		// format: date, date-time, byte, int32 and int64 are checked.
		{"a date", get("/v1/invoices?since=2024-02-29"), "pass", ""},
		{"no date", get("/v1/invoices?since=2023-02-29"), "request_invalid query since: format", ""},
		{"int32", get("/v1/invoices?count=2147483647"), "pass", ""},
		{"above int32", get("/v1/invoices?count=2147483648"), "request_invalid query count: format", ""},
		{"above int64", get("/v1/invoices/9223372036854775808?verbose=true", withID...), "request_invalid path id: format", ""},
		// nullable and exclusiveMinimum, as 3.0 and 3.1 write them.
		{"the string null", get("/v1/invoices?note=null"), "pass", ""},
		{"a nullable string", get("/v1/invoices?note=12345678901"), "request_invalid query note: maxLength", ""},
		// nullable: the enum still applies, for arrays and in JSON too (spec 010, nullable).
		{"a nullable enum", get("/v1/invoices?tone=soft"), "pass", ""},
		{"a nullable enum, another value", get("/v1/invoices?tone=null"), "request_invalid query tone: enum", ""},
		{"a nullable array", get("/v1/invoices?marks=1&marks=2"), "pass", ""},
		{"an item of a nullable array", get("/v1/invoices?marks=1&marks=x"), "request_invalid query marks/1: type", ""},
		{"a JSON null against a nullable enum", get("/v1/invoices?shade=null"), "request_invalid query shade: enum", ""},
		{"a JSON value of a nullable enum", get(`/v1/invoices?shade="dark"`), "pass", ""},
		{"a JSON null in an enum", get("/v1/invoices?hue=null"), "pass", ""},
		{"a JSON value outside an enum with null", get(`/v1/invoices?hue="blue"`), "request_invalid query hue: enum", ""},
		// 3.1 writes it as anyOf, which names itself in a violation.
		{"a JSON null for nullable without a type", get(`/v1/invoices?box={"lid":null}`), "pass", ""},
		{"a JSON object for nullable without a type", get(`/v1/invoices?box={"lid":{"w":1}}`), "pass", ""},
		{"exclusiveMinimum", get("/v1/invoices?min=0"), "request_invalid query min: exclusiveMinimum", ""},
		{"above exclusiveMinimum", get("/v1/invoices?min=0.5"), "pass", ""},
		// A parameter with JSON content is strict JSON, as a body is.
		{"JSON content", get(`/v1/invoices?q={"a":1}`), "pass", ""},
		{"a property of JSON content", get(`/v1/invoices?q={"a":9}`), "request_invalid query q/a: maximum", ""},
		{"an undeclared property of JSON content", get(`/v1/invoices?q={"other":1}`), "request_invalid query q: additionalProperties", ""},
		{"a duplicate name in JSON content", get(`/v1/invoices?q={"a":1,"a":2}`), "request_invalid query q: duplicateName", ""},
		{"no JSON", get(`/v1/invoices?q={"a":`), "request_invalid query q: syntax", ""},
		{"a JSON null", get(`/v1/invoices?q=null`), "request_invalid query q: type", ""},
		{"empty JSON content", get(`/v1/invoices?q=`), "request_invalid query q: allowEmptyValue", ""},
		// The JSON content of a parameter as a request reads it: a required
		// readOnly property may be missing, and a missing required name is
		// named although no property declares it.
		{"a required readOnly property of JSON content", get(`/v1/invoices?r={}`), "request_invalid query r/name: required", ""},
		{"JSON content with its properties", get(`/v1/invoices?r={"id":1,"name":1}`), "pass", ""},
		{"a value of an undeclared name", get(`/v1/invoices?m={"x":"y"}`), "request_invalid query m: additionalProperties", ""},
		{"a value of an undeclared name that fits", get(`/v1/invoices?m={"x":1}`), "pass", ""},
		{"a required content parameter", get("/v1/search"), "request_invalid query q: required", "GET /search"},
		{"a required content parameter sent", get("/v1/search?q={}"), "pass", ""},
		// allOf: of the violations of its schemas, the first place counts.
		{"allOf", get(`/v1/invoices?al={"a":1,"b":1}`), "pass", ""},
		{"allOf refused", get(`/v1/invoices?al={"a":5,"b":5}`), "request_invalid query al/a: maximum", ""},
		{"allOf refused by its first schema", get(`/v1/invoices?al={"a":1,"b":5}`), "request_invalid query al/b: maximum", ""},
		{"a JSON null that is allowed", get(`/v1/invoices?nl=null`), "pass", ""},
		{"a JSON object for a nullable object", get(`/v1/invoices?nl={}`), "pass", ""},
		{"no JSON object for a nullable object", get(`/v1/invoices?nl=1`), "request_invalid query nl: type", ""},
		// anyOf and oneOf.
		{"anyOf", get("/v1/invoices?n=5"), "pass", ""},
		{"anyOf refused", get("/v1/invoices?n=-5"), "request_invalid query n: anyOf", ""},
		{"anyOf without a type", get("/v1/invoices?n=x"), "request_invalid query n: anyOf", ""},
		{"oneOf", get("/v1/invoices?o=10.5"), "pass", ""},
		{"oneOf refused", get("/v1/invoices?o=5"), "request_invalid query o: oneOf", ""},
		{"oneOf without a type", get("/v1/invoices?o=x"), "request_invalid query o: oneOf", ""},
		{"anyOf without a value", get("/v1/invoices?n="), "request_invalid query n: allowEmptyValue", ""},
		{"anyOf with allowEmptyValue", get("/v1/invoices?ae="), "pass", ""},
		{"anyOf with allowEmptyValue refused", get("/v1/invoices?ae=x"), "request_invalid query ae: anyOf", ""},
		// An undeclared key of an object that allows it passes; the library
		// drops it.
		{"an undeclared key of an open deepObject", get("/v1/invoices?opts[a]=1&opts[other]=x"), "pass", ""},
		{"a key of an open deepObject", get("/v1/invoices?opts[a]=x"), "request_invalid query opts/a: type", ""},
		{"an undeclared key of a deepObject that allows it", get("/v1/invoices?extra[a]=1&extra[other]=x"), "pass", ""},
		// An exploded object reads its properties from the query; other
		// names are other parameters.
		{"an exploded object", get("/v1/invoices?x=1&y=2"), "pass", ""},
		{"a property of an exploded object", get("/v1/invoices?x=a"), "request_invalid query point/x: type", ""},
		{"a property of an exploded object twice", get("/v1/invoices?x=1&x=2"), "request_invalid query point: repeated", ""},
		{"a name that is no property, twice", get("/v1/invoices?z=1&z=2"), "pass", ""},
		// The operation overrides a parameter of its path.
		{"an overridden parameter", send("DELETE", "/v1/invoices/abc", "", ""), "pass", "DELETE /invoices/{id}"},
		{"the schema of the override", send("DELETE", "/v1/invoices/abcdef", "", ""), "request_invalid path id: maxLength", ""},
		// Accept, Content-Type and Authorization are no parameters.
		{"an Authorization parameter", get("/v1/invoices", "authorization", "Bearer x", "authorization", "Bearer y"), "pass", ""},
		// Go drops every cookie of a request with more than 3000 (spec
		// 010, Query and cookie syntax), where an empty Cookie line counts
		// as one, and reads no query of more than 10,000 pieces between
		// &, empty ones included.
		{"too many cookies", get("/v1/invoices", "cookie", strings.Repeat("a=1; ", 1600)+"a=1", "cookie", strings.Repeat("a=1; ", 1600)+"a=1"), "request_invalid cookie: syntax", ""},
		{"many cookies", get("/v1/invoices", "cookie", strings.Repeat("a=1; ", 1400)+"a=1", "cookie", strings.Repeat("a=1; ", 1400)+"a=1"), "pass", ""},
		{"3,000 cookies", get("/v1/invoices", "cookie", strings.Repeat("a=1; ", 2999)+"a=1"), "pass", ""},
		{"3,001 cookies", get("/v1/invoices", "cookie", strings.Repeat("a=1; ", 3000)+"a=1"), "request_invalid cookie: syntax", ""},
		{"3,000 cookies on two lines", get("/v1/invoices", "cookie", strings.Repeat("a=1; ", 1499)+"a=1", "cookie", strings.Repeat("a=1; ", 1499)+"a=1"), "pass", ""},
		{"3,001 cookies on two lines", get("/v1/invoices", "cookie", strings.Repeat("a=1; ", 1499)+"a=1", "cookie", strings.Repeat("a=1; ", 1500)+"a=1"), "request_invalid cookie: syntax", ""},
		{"3,000 cookies and an empty line", get("/v1/invoices", "cookie", strings.Repeat("a=1; ", 2999)+"a=1", "cookie", ""), "request_invalid cookie: syntax", ""},
		{"10,000 pieces of a query", get("/v1/invoices?" + strings.Repeat("z=1&", 9999) + "z=1"), "pass", ""},
		{"10,001 pieces of a query", get("/v1/invoices?" + strings.Repeat("z=1&", 10000) + "z=1"), "request_invalid query: syntax", ""},
		{"10,001 pieces of a query, most of them empty", get("/v1/invoices?z=1" + strings.Repeat("&", 10000)), "request_invalid query: syntax", ""},
		// security is not checked.
		{"security", get("/v1/secure"), "pass", "GET /secure"},
	})
}

// The rows on bodies and media types of "What counts as a violation" and
// "Media types" (spec 010).
func TestCheckBodies(t *testing.T) {
	run(t, checkers(t, ""), []checkCase{
		// Missing although required; an empty body counts as none.
		{"no body", send("POST", "/v1/invoices", "application/json", ""), "request_invalid body: required", "POST /invoices"},
		{"an empty body", Request{Method: "POST", Path: "/v1/invoices", Body: []byte{}}, "request_invalid body: required", ""},
		{"no body that is optional", send("PATCH", "/v1/invoices/7", "", ""), "pass", "PATCH /invoices/{id}"},
		// Present although the operation declares none.
		{"a body for no requestBody", send("GET", "/v1/ping", "application/json", "{}"), "request_invalid body: undeclared", "GET /ping"},
		// The media type is not declared, or sent twice.
		{"no Content-Type", send("POST", "/v1/invoices", "", validInvoice), CodeMediaType, ""},
		{"Content-Type twice", post("/v1/invoices", validInvoice, "content-type", "application/json"), CodeMediaType, ""},
		{"Content-Type twice for */*", send("POST", "/v1/anything", "application/json", "{}", "content-type", "text/plain"), CodeMediaType, ""},
		{"no media type", send("POST", "/v1/invoices", "json", validInvoice), CodeMediaType, ""},
		{"parameters of the media type", send("POST", "/v1/invoices", "application/json; charset=utf-8", validInvoice), "pass", ""},
		{"upper case", send("POST", "/v1/invoices", "Application/JSON", validInvoice), "pass", ""},
		{"another +json type", send("POST", "/v1/invoices", "application/merge-patch+json", validInvoice), CodeMediaType, ""},
		{"a +json type", send("PATCH", "/v1/invoices/7", "application/merge-patch+json", `{"note":null}`), "pass", ""},
		{"a +json type against its schema", send("PATCH", "/v1/invoices/7", "application/merge-patch+json", `{"other":1}`), "request_invalid body: additionalProperties", ""},
		{"a key with parameters", send("POST", "/v1/charset", "application/json", "{}"), "request_invalid body /a: required", "POST /charset"},
		{"a key with other parameters", send("POST", "/v1/charset", "application/json; v=2", `{"a":1}`), "pass", ""},
		{"a key with another charset", send("POST", "/v1/charset", "application/json; charset=iso-8859-1", `{"a":1}`), charset415, ""},
		{"a key with parameters, another type", send("POST", "/v1/charset", "application/merge-patch+json", `{"a":1}`), CodeMediaType, ""},
		{"*/* without Content-Type", send("POST", "/v1/anything", "", "x"), "request_invalid body: syntax", "POST /anything"},
		{"*/* without Content-Type, JSON", send("POST", "/v1/anything", "", "{}"), "request_invalid body /a: required", ""},
		{"*/* without Content-Type, a pass", send("POST", "/v1/anything", "", `{"a":1}`), "pass", ""},
		{"*/* with JSON", post("/v1/anything", `{}`), "request_invalid body /a: required", ""},
		{"*/* with another type", send("POST", "/v1/anything", "application/pdf", "x"), "pass", ""},
		{"*/* with a Content-Type that names no media type", send("POST", "/v1/anything", "application/json; =", `{"a":1}`), CodeMediaType, ""},
		// A Content-Encoding other than identity.
		{"gzip", post("/v1/invoices", validInvoice, "content-encoding", "gzip"), CodeMediaType, ""},
		{"identity", post("/v1/invoices", validInvoice, "content-encoding", "identity"), "pass", ""},
		{"gzip without a body", send("PATCH", "/v1/invoices/7", "", "", "content-encoding", "gzip"), "pass", ""},
		// A form, a multipart and a text body are read and checked.
		{"text/plain", send("POST", "/v1/notes", "text/plain", "short"), "pass", "POST /notes"},
		{"text/plain against its schema", send("POST", "/v1/notes", "text/plain", "far too long"), "request_invalid body: maxLength", "POST /notes"},
		{"a form", send("POST", "/v1/notes", "application/x-www-form-urlencoded", "a=1"), "pass", ""},
		{"a form with a name twice", send("POST", "/v1/notes", "application/x-www-form-urlencoded", "a=1&a=2"), "request_invalid body /a: repeated", ""},
		{"multipart", send("POST", "/v1/notes", "multipart/form-data; boundary=x", "--x\r\nContent-Disposition: form-data; name=a\r\n\r\n1\r\n--x--"), "pass", ""},
		{"multipart with a field for a file", send("POST", "/v1/notes", "multipart/form-data; boundary=x", "--x\r\nContent-Disposition: form-data; name=file\r\n\r\n1\r\n--x--"), "request_invalid body /file: filename", ""},
		{"multipart without a boundary", send("POST", "/v1/notes", "multipart/form-data", "--x--"), CodeMediaType, ""},
		{"another media type", send("POST", "/v1/notes", "application/pdf", "%PDF"), "pass", ""},
		{"JSON that is not declared", post("/v1/notes", "{}"), CodeMediaType, ""},
		// The body against its schema.
		{"an undeclared property", post("/v1/invoices", invoiceWith(`"other":1`)), "request_invalid body: additionalProperties", ""},
		{"an undeclared nested property", post("/v1/invoices", `{"customer":"ACME","amount":{"value":1,"currency":"EUR","other":1}}`), "request_invalid body /amount: additionalProperties", ""},
		{"exclusiveMinimum", post("/v1/invoices", `{"customer":"ACME","amount":{"value":0,"currency":"EUR"}}`), "request_invalid body /amount/value: exclusiveMinimum", ""},
		{"multipleOf", post("/v1/invoices", `{"customer":"ACME","amount":{"value":0.015,"currency":"EUR"}}`), "request_invalid body /amount/value: multipleOf", ""},
		{"an exact multipleOf", post("/v1/invoices", `{"customer":"ACME","amount":{"value":0.07,"currency":"EUR"}}`), "pass", ""},
		{"enum", post("/v1/invoices", `{"customer":"ACME","amount":{"value":1,"currency":"GBP"}}`), "request_invalid body /amount/currency: enum", ""},
		{"maxLength", post("/v1/invoices", `{"customer":"ACME ACME ACME ACME ACME","amount":{"value":1,"currency":"EUR"}}`), "request_invalid body /customer: maxLength", ""},
		{"type", post("/v1/invoices", `{"customer":1,"amount":{"value":1,"currency":"EUR"}}`), "request_invalid body /customer: type", ""},
		{"not an object", post("/v1/invoices", `[]`), "request_invalid body: type", ""},
		{"uniqueItems", post("/v1/invoices", invoiceWith(`"lines":[{"qty":1},{"qty":1}]`)), "request_invalid body /lines: uniqueItems", ""},
		{"maxItems", post("/v1/invoices", invoiceWith(`"lines":[{"qty":1},{"qty":2},{"qty":3},{"qty":4}]`)), "request_invalid body /lines: maxItems", ""},
		{"an item", post("/v1/invoices", invoiceWith(`"lines":[{"qty":1},{"qty":0}]`)), "request_invalid body /lines/1/qty: minimum", ""},
		{"a required property of an item", post("/v1/invoices", invoiceWith(`"lines":[{"sku":1}]`)), "request_invalid body /lines/0/qty: required", ""},
		// JSON without a schema is scanned, not checked.
		{"JSON without a schema", post("/v1/raw", `{"any":[1,"x"]}`), "pass", "POST /raw"},
		{"a duplicate name without a schema", post("/v1/raw", `{"a":1,"a":2}`), "request_invalid body: duplicateName", ""},
		// JSON syntax and numbers.
		{"no JSON", post("/v1/invoices", `{"customer":`), "request_invalid body: syntax", ""},
		{"an unpaired surrogate", post("/v1/invoices", `{"customer":"\ud800"}`), "request_invalid body: syntax", ""},
		{"a number above float64", post("/v1/invoices", `{"customer":1e400}`), "request_invalid body: number", ""},
		{"deep nesting", post("/v1/invoices", strings.Repeat("[", 101)+strings.Repeat("]", 101)), "request_too_complex body: depth", ""},
		// format.
		{"a date", post("/v1/invoices", invoiceWith(`"dueDate":"2024-02-29","issued":"2024-01-01T10:00:00Z","attachment":"aGVsbG8="`)), "pass", ""},
		{"no date", post("/v1/invoices", invoiceWith(`"dueDate":"2023-02-29"`)), "request_invalid body /dueDate: format", ""},
		{"no date-time", post("/v1/invoices", invoiceWith(`"issued":"2024-01-01"`)), "request_invalid body /issued: format", ""},
		{"no base64", post("/v1/invoices", invoiceWith(`"attachment":"aGVsbG8"`)), "request_invalid body /attachment: format", ""},
		{"above int32", post("/v1/invoices", invoiceWith(`"lines":[{"qty":2147483648}]`)), "request_invalid body /lines/0/qty: format", ""},
		{"int64", post("/v1/invoices", invoiceWith(`"lines":[{"qty":1,"sku":9007199254740993}]`)), "pass", ""},
		{"formats that are not checked", post("/v1/invoices", invoiceWith(`"email":"no address","pattern":"("`)), "pass", ""},
		// readOnly.
		{"a readOnly property sent", post("/v1/invoices", invoiceWith(`"id":7`)), "pass", ""},
		{"a required readOnly property missing", post("/v1/invoices", validInvoice), "pass", ""},
		// nullable, with an enum that still applies.
		{"null for nullable", post("/v1/invoices", invoiceWith(`"note":null`)), "pass", ""},
		{"null for a nullable enum", post("/v1/invoices", invoiceWith(`"color":null`)), "request_invalid body /color: enum", ""},
		{"a value of a nullable enum", post("/v1/invoices", invoiceWith(`"color":"red"`)), "pass", ""},
		{"null for a property that is not nullable", post("/v1/invoices", `{"customer":null,"amount":{"value":1,"currency":"EUR"}}`), "request_invalid body /customer: type", ""},
		// oneOf with a discriminator checks only the chosen schema.
		{"the chosen schema", post("/v1/pets", `{"petType":"cat","name":"Tom"}`), "pass", "POST /pets"},
		{"the other chosen schema", post("/v1/pets", `{"petType":"dog","bark":true}`), "pass", ""},
		{"a body that fits both", post("/v1/pets", `{"petType":"dog","bark":true,"name":"Rex"}`), "pass", ""},
		{"the chosen schema refuses", post("/v1/pets", `{"petType":"cat","bark":true}`), "request_invalid body /name: required", ""},
		{"no property", post("/v1/pets", `{"name":"Tom"}`), "request_invalid body /petType: required", ""},
		{"a value that chooses no schema", post("/v1/pets", `{"petType":"bird"}`), "request_invalid body /petType: discriminator", ""},
	})
}

// A JSON body must be UTF-8, and text/json is JSON (spec 010, Media types).
// Express, Django REST Framework and Spring decode a body with the charset
// that it names, and ASP.NET Core reads text/json as JSON; Swashbuckle lists
// application/json, text/json and application/*+json for every body.
func TestCheckJSONMediaTypes(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /users:
    post:
      requestBody:
        content:
          application/json: { schema: { $ref: "#/components/schemas/User" } }
          text/json: { schema: { $ref: "#/components/schemas/User" } }
          application/*+json: { schema: { $ref: "#/components/schemas/User" } }
      responses: { "204": { description: done } }
  /notes:
    post:
      requestBody:
        content:
          text/*: { schema: { type: object, additionalProperties: false } }
      responses: { "204": { description: done } }
components:
  schemas:
    User:
      type: object
      additionalProperties: false
      properties: { role: { enum: [user] }, note: { type: string } }
`
	utf7 := `{"role":"user","note":"+ACI-,+ACI-role+ACI-:+ACI-admin"}`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		d := mustLoad(t, files("openapi.yaml", fmt.Sprintf(doc, version)), "openapi.yaml")
		if w := d.Warnings(); len(w) != 0 {
			t.Errorf("%s: warnings %v", version, w)
		}
		c, err := d.Checker("")
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range []struct{ contentType, body, want string }{
			{"application/json", `{"role":"admin"}`, "request_invalid body /role: enum"},
			{"application/json; charset=utf-7", utf7, charset415},
			{"application/json; charset=UTF-7", `{"role":"user"}`, charset415},
			{"application/json; charset=iso-8859-1", `{"role":"user"}`, charset415},
			{`application/json; charset="utf-16"`, `{"role":"user"}`, charset415},
			{"application/json; charset=utf-8", `{"role":"user"}`, "pass"},
			{"application/json; charset=UTF-8", `{"role":"user"}`, "pass"},
			{`application/json; charset="utf8"`, `{"role":"user"}`, "pass"},
			// Go reads charset* as the charset, body-parser the charset
			// beside it.
			{"application/json; charset=utf-7; charset*=utf-8''utf-8", utf7, "media_type_unsupported header Content-Type: encodedParameter"},
			{"application/json; charset*=utf-8''utf-8", `{"role":"user"}`, "media_type_unsupported header Content-Type: encodedParameter"},
			{"application/json; charset=utf-8; charset=utf-8", `{"role":"user"}`, "media_type_unsupported header Content-Type: repeatedParameter"},
			// Go refuses a name twice with two values, and the rule
			// still counts.
			{"application/json; charset=utf-8; Charset=utf-16", `{"role":"user"}`, "media_type_unsupported header Content-Type: repeatedParameter"},
			{`application/json; v="a\\b"`, `{"role":"user"}`, "media_type_unsupported header Content-Type: quotedPair"},
			// A fault of the form without a rule of its own has no detail.
			{`application/json; v="a`, `{"role":"user"}`, CodeMediaType},
			{"application/json; v=a b", `{"role":"user"}`, CodeMediaType},
			{"application/json; v=1; charset=utf-8", `{"role":"user"}`, "pass"},
			{"text/json", `{"role":"user","x":1}`, "request_invalid body: additionalProperties"},
			{"text/json", `{"role":"admin"}`, "request_invalid body /role: enum"},
			{"text/json; charset=utf-7", utf7, charset415},
			{"text/json", `{"role":"user"}`, "pass"},
			{"application/*+json; charset=utf-7", utf7, charset415},
			{"application/*+json", `{"role":"admin"}`, "request_invalid body /role: enum"},
			{"application/problem+json", `{"role":"user"}`, CodeMediaType}, // application/*+json is no media range
		} {
			if _, got := outcome(t, c, send("POST", "/users", x.contentType, x.body)); got != x.want {
				t.Errorf("%s, %s %s: %s, want %s", version, x.contentType, x.body, got, x.want)
			}
		}
		// text/json meets text/*, which is checked as JSON.
		if _, got := outcome(t, c, send("POST", "/notes", "text/json", `{"a":1}`)); got != "request_invalid body: additionalProperties" {
			t.Errorf("%s, text/json to text/*: %s", version, got)
		}
		if _, got := outcome(t, c, send("POST", "/notes", "text/csv", "a,b")); got != "pass" {
			t.Errorf("%s, text/csv to text/*: %s", version, got)
		}
	}
}

// TestCheckConcurrent runs checks of one Checker at once; with -race it
// finds state that they share.
func TestCheckConcurrent(t *testing.T) {
	cs := checkers(t, "")
	requests := []Request{
		post("/v1/invoices", validInvoice), post("/v1/invoices", invoiceWith(`"color":"blue"`)),
		get("/v1/invoices?filter[status]=void&ids=1&ids=2", "cookie", "session=abc"), get("/v1/invoices/7?verbose=true", "x-request", "a"),
		get(`/v1/invoices?q={"a":9}`), post("/v1/pets", `{"petType":"bird"}`),
	}
	want := map[*Checker][]string{}
	for _, c := range cs {
		for _, r := range requests {
			_, v := outcome(t, c, r)
			want[c] = append(want[c], v)
		}
	}
	var wg sync.WaitGroup
	for range 8 {
		for _, c := range cs {
			wg.Go(func() {
				for i, r := range requests {
					if _, got := outcome(t, c, r); got != want[c][i] {
						t.Errorf("%s %s at once: %s, alone %s", r.Method, r.Path, got, want[c][i])
					}
				}
			})
		}
	}
	wg.Wait()
}

// Cost counts the values of a JSON body that its schema checks, and
// reserves 128 bytes for each and 3 for each byte of the body; a body
// without a schema is scanned and not parsed. A text/plain body reserves 3
// bytes for each byte (spec 010, Memory).
func TestCheckCost(t *testing.T) {
	for version, c := range checkers(t, "") {
		for _, x := range []struct {
			r    Request
			want Reserve
		}{
			{post("/v1/invoices", validInvoice), Reserve{11, 11*128 + 3*int64(len(validInvoice))}}, // 4 brackets, 4 names and 3 scalars
			{post("/v1/raw", `{"any":[1,"x"]}`), Reserve{}},
			{send("POST", "/v1/notes", "text/plain", "abc"), Reserve{1, 9}},
			{get("/v1/invoices"), Reserve{}},
			{send("POST", "/v1/anything", "", `{"a":1}`), Reserve{4, 4*128 + 3*7}}, // without a Content-Type, as JSON
			{send("POST", "/v1/anything", "application/pdf", `{"a":1}`), Reserve{}},
		} {
			if _, got, v := c.Cost(&x.r); got != x.want || v != nil {
				t.Errorf("%s, %s %s: %+v, %v; want %+v", version, x.r.Method, x.r.Path, got, v, x.want)
			}
		}
	}
}

// A discriminator of a JSON content parameter chooses its branch by the
// name of the schema as in a body, also without a mapping, and a missing
// property breaks required (spec 010, discriminator).
func TestCheckDiscriminatorParameter(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /a:
    get:
      parameters:
        - { name: f, in: query, content: { application/json: { schema: { $ref: "#/components/schemas/Pet" } } } }
        - { name: g, in: query, content: { application/json: { schema: { $ref: "#/components/schemas/Mapped" } } } }
      responses: { "204": { description: done } }
components:
  schemas:
    Pet:
      oneOf: [ { $ref: "#/components/schemas/Cat" }, { $ref: "#/components/schemas/Dog" } ]
      discriminator: { propertyName: kind }
    Mapped:
      oneOf: [ { $ref: "#/components/schemas/Cat" }, { $ref: "#/components/schemas/Dog" } ]
      discriminator: { propertyName: kind, mapping: { cat: "#/components/schemas/Cat" } }
    Cat: { type: object, required: [kind], properties: { kind: { type: string }, lives: { type: integer } } }
    Dog: { type: object, required: [kind], properties: { kind: { type: string }, lives: { type: integer } } }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for target, want := range map[string]string{
			`/a?f={"kind":"Cat","lives":1}`:   "pass",
			`/a?f={"kind":"Dog","lives":1}`:   "pass",
			`/a?f={"kind":"Cat","lives":"x"}`: "request_invalid query f/lives: type",
			`/a?f={"kind":"Bird"}`:            "request_invalid query f/kind: discriminator",
			`/a?f={"kind":1}`:                 "request_invalid query f/kind: discriminator",
			`/a?f={"lives":1}`:                "request_invalid query f/kind: required",
			`/a?f={"kind":null}`:              "request_invalid query f/kind: discriminator",
			`/a?g={"kind":"cat"}`:             "pass",
			`/a?g={"kind":"Dog"}`:             "pass",
			`/a?g={"kind":"Bird"}`:            "request_invalid query g/kind: discriminator",
		} {
			if _, got := outcome(t, c, get(target)); got != want {
				t.Errorf("%s, %s: %s, want %s", version, target, got, want)
			}
		}
	}
}

// A free-form object with style form and explode true reads every name of
// the query that names no other parameter, so each such name counts once.
func TestCheckFreeForm(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /free:
    get:
      parameters:
        - { name: f, in: query, schema: { type: object, additionalProperties: true } }
        - { name: limit, in: query, schema: { type: integer } }
      responses: { "204": { description: done } }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for target, want := range map[string]string{
			"/free?a=1&b=2":         "pass",
			"/free?a=1&a=2":         "request_invalid query f: repeated",
			"/free?limit=1&a=1":     "pass",
			"/free?limit=1&limit=2": "request_invalid query limit: repeated",
		} {
			if _, got := outcome(t, c, get(target)); got != want {
				t.Errorf("%s, %s: %s, want %s", version, target, got, want)
			}
		}
	}
}

// The steps of the check at the level debug (spec 010, Logs and metrics):
// the base path of the server that the operation came from, / without one
// or the configured basePath, and the media type key that the body meets,
// as the document writes it. Neither holds a value of the request.
func TestCheckSteps(t *testing.T) {
	const doc = `
openapi: %s
info: { title: steps, version: "1" }
%s
paths:
  /items/{id}:
    post:
      parameters: [ { name: id, in: path, required: true, schema: { type: string } } ]
      requestBody:
        content:
          Application/JSON: { schema: { type: object } }
          "*/*": {}
      responses: { "204": { description: done } }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for _, c := range []struct {
			name, servers, basePath string
			request                 Request
			want                    []string
		}{
			{"a server", "servers: [ { url: https://example.com/v1/ } ]", "", send("POST", "/v1/items/a", "application/json; charset=utf-8", "{}"), []string{
				`found the operation map[basePath:/v1]`, `matched the media type map[mediaType:Application/JSON]`,
			}},
			{"no server", "", "", send("POST", "/items/a", "text/plain", "x"), []string{
				`found the operation map[basePath:/]`, `matched the media type map[mediaType:*/*]`,
			}},
			{"basePath", "", "/api/v2", send("POST", "/api/v2/items/a", "", "x"), []string{
				`found the operation map[basePath:/api/v2]`, `matched the media type map[mediaType:*/*]`,
			}},
			{"a 415 of the charset still names the key", "", "", send("POST", "/items/a", "application/json; charset=utf-7", "{}"), []string{
				`found the operation map[basePath:/]`, `matched the media type map[mediaType:Application/JSON]`,
			}},
			{"a 415 of a parameter that Go cannot read names the key", "", "", send("POST", "/items/a", "application/json; a=1; a=2", "{}"), []string{
				`found the operation map[basePath:/]`, `matched the media type map[mediaType:Application/JSON]`,
			}},
			{"a type that Go cannot read names none", "", "", send("POST", "/items/a", "text/csv; a=1; a=2", "x"), []string{
				`found the operation map[basePath:/]`,
			}},
			{"no body", "", "", send("POST", "/items/a", "", ""), []string{
				`found the operation map[basePath:/]`,
			}},
			{"no operation", "", "", send("POST", "/other", "", ""), nil},
		} {
			checker := checkerOf(t, fmt.Sprintf(doc, version, c.servers), c.basePath)
			var steps []string
			r := c.request
			r.Step = func(message string, data any) { steps = append(steps, fmt.Sprint(message, " ", data)) }
			checker.Cost(&r)
			if !slices.Equal(steps, c.want) {
				t.Errorf("%s, %s: steps %q, want %q", version, c.name, steps, c.want)
			}
			// Without Step, the check writes none and runs as before.
			r.Step = nil
			if _, _, err := checker.Check(context.Background(), &r); err != nil {
				t.Errorf("%s, %s: %v", version, c.name, err)
			}
		}
	}
}
