package render_test

import (
	"bytes"
	"cmp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// validInvoice passes the document of the check tests of internal/oas.
const validInvoice = `{"customer":"ACME","amount":{"value":12.5,"currency":"EUR"}}`

// TestValidatorOAS sends the requests of acceptance criteria 1, 2, 3 and 5
// of spec 010 through Envoy to the OpenAPI validator, and bodies as spec 003
// hands them to it: large ones behind a size limit, a size limit behind the
// validator, a slow upload and a trailer (spec 003, criterion 20 and
// Request bodies).
func TestValidatorOAS(t *testing.T) {
	needValidators(t)
	backends := map[string]*backend{}
	for _, name := range []string{"invoices", "report", "servers", "uploads", "text", "limited", "slow"} {
		backends[name+".internal"] = serve(t, nil)
	}
	api := func(name, document, config string, more ...string) string {
		policies := "{ ref: spg-oas-validation@1" + config + " }"
		for _, m := range more {
			policies += ", " + m
		}
		return "    " + name + ":\n      openapi: files/" + document + "\n      host: " + name + ".example.com\n      upstream: http://" + name + ".internal\n      policies: [ " + policies + " ]\n"
	}
	limit := func(n int) string {
		return "{ ref: spg-size-limit@1, config: { maxRequestBytes: " + strconv.Itoa(n) + " } }"
	}
	repo := catalog(t, platform(t)).group("billing", "  apis:\n"+
		api("invoices", "invoices.yaml", "")+
		api("report", "invoices.yaml", ", config: { mode: report }")+
		api("servers", "other.yaml", "")+
		strings.Replace(api("rooted", "other.yaml", ", config: { basePath: / }"), "rooted.internal", "servers.internal", 1)+
		api("uploads", "invoices.yaml", "", limit(52428800))+
		api("text", "text.yaml", "")+
		api("limited", "invoices.yaml", "", limit(10485760))+
		api("slow", "invoices.yaml", ""))
	document := repoFile(t, "internal/oas/testdata/check/invoices-3.0.yaml")
	repo["groups/billing/files/invoices.yaml"] = document
	// The same document for another host than the one of the API (criterion 5).
	repo["groups/billing/files/other.yaml"] = strings.Replace(document, "url: https://invoices.example.com/v1", "url: https://other.example.com/v1", 1)
	repo["groups/billing/files/text.yaml"] = versioned(t, repoFile(t, "testdata/oas/text/text-3.0.yaml"))
	g := startValidators(t, setup{repo: repo, validators: []string{"oas"}, backends: backends})
	v := g.validator("oas")
	asJSON := [][2]string{{"content-type", "application/json"}}
	post := func(host, path, body string, headers ...[2]string) request {
		return request{method: "POST", host: host + ".example.com", path: path, headers: append(headers, asJSON...), body: []byte(body)}
	}
	valid := post("invoices", "/v1/invoices", validInvoice)

	// The upload of 6 s runs beside the other subtests: its time limit starts
	// at the end of the body.
	slow := post("slow", "/v1/invoices", string(padded(validInvoice, 6000)))
	slow.pieces, slow.pace = 60, 100*time.Millisecond
	uploaded := make(chan response, 1)
	go func() {
		r, err := g.try(slow)
		if err != nil {
			t.Errorf("an upload of 6 s: %v", err)
		}
		uploaded <- r
	}()

	// The four refusals of criterion 1, with the codes and details that
	// internal/oas gives for them (TestCheckCriterion1).
	refusals := []struct {
		what    string
		r       request
		status  int
		code    string
		detail  string
		operate string // data.operation of the line
	}{
		{"a missing required property", post("invoices", "/v1/invoices", `{"customer":"ACME","amount":{"value":12.5}}`), 400, "request_invalid", "body /amount/currency: required", "POST /invoices"},
		{"an undeclared path", post("invoices", "/v1/orders", validInvoice), 404, "operation_not_found", "", ""},
		{"an undeclared method", request{method: "PUT", path: "/v1/invoices", headers: asJSON, body: []byte(validInvoice)}, 405, "method_not_allowed", "", ""},
		{"text/plain instead of JSON", request{method: "POST", path: "/v1/invoices", headers: [][2]string{{"content-type", "text/plain"}}, body: []byte(validInvoice)}, 415, "media_type_unsupported", "", "POST /invoices"},
	}

	g.subtest("criterion_1", func(t *testing.T) {
		invoices := backends["invoices.internal"]
		var ids []string
		for _, c := range refusals {
			r := g.send(c.r)
			r.refused(t, c.what, c.status, c.code, c.detail)
			if len(r.header.Values("allow")) > 0 {
				t.Errorf("%s: an Allow header: %v", c.what, r.header)
			}
			if l := v.verdict(r.id); fields(l, "result", "code", "data.operation") != "rejected "+c.code+" "+c.operate {
				t.Errorf("%s: the line %v", c.what, l)
			}
			ids = append(ids, r.id)
		}
		invoices.untouched(t, ids...)
		if n := invoices.connections(); n != 0 {
			t.Errorf("the backend has %d connections after the refusals", n)
		}
		chunked, waits := valid, valid
		chunked.chunked, waits.expect100 = true, true
		for what, r := range map[string]request{"with Content-Length": valid, "in chunks": chunked, "after 100 Continue": waits} {
			got := g.send(r)
			invoices.reached(t, "a valid invoice "+what, r, got)
			if r.expect100 && !got.continued {
				t.Error("no 100 Continue")
			}
		}
	})

	g.subtest("criterion_2", func(t *testing.T) {
		report := backends["report.internal"]
		for _, c := range refusals {
			c.r.host = "report.example.com"
			before := v.counted("report", "reported", c.code)
			r := g.send(c.r)
			report.reached(t, c.what+" in report mode", c.r, r)
			if l := v.verdict(r.id); fields(l, "level", "result", "code", "message") != "warning reported "+c.code+" "+cmp.Or(c.detail, c.code) {
				t.Errorf("%s in report mode: the line %v", c.what, l)
			}
			if n := v.counted("report", "reported", c.code) - before; n != 1 {
				t.Errorf("%s in report mode: counted %v times", c.what, n)
			}
		}
		// 20 MB above the limit of 1 MiB of a route without a size limit.
		large := post("report", "/v1/invoices", string(padded(validInvoice, 20_000_000)))
		chunked := large
		chunked.chunked = true
		before := v.counted("report", "unchecked", "*")
		for what, r := range map[string]request{"with Content-Length": large, "in chunks": chunked} {
			got := g.send(r)
			report.reached(t, "20 MB "+what, r, got)
			if l := v.verdict(got.id); fields(l, "level", "result") != "warning unchecked" {
				t.Errorf("20 MB %s: the line %v", what, l)
			}
		}
		if n := v.counted("report", "unchecked", "*") - before; n != 2 {
			t.Errorf("20 MB counted %v times as unchecked, want 2", n)
		}
	})

	g.subtest("criterion_3", func(t *testing.T) {
		invoices := backends["invoices.internal"]
		var ids []string
		for _, c := range []struct {
			what   string
			r      request
			code   string
			detail string
		}{
			{"a name twice", post("invoices", "/v1/invoices", `{"a":1,"a":2}`), "request_invalid", "body: duplicateName"},
			{"invalid UTF-8", post("invoices", "/v1/invoices", "{\"customer\":\"\xff\"}"), "request_invalid", "body: utf8"},
			{"two values", post("invoices", "/v1/invoices", `{}{}`), "request_invalid", "body: trailingData"},
			{"a byte order mark", post("invoices", "/v1/invoices", "\xef\xbb\xbf"+validInvoice), "request_invalid", "body: byteOrderMark"},
			{"a parameter that is no array, twice", request{path: "/v1/invoices?limit=5&limit=500"}, "request_invalid", "query limit: repeated"},
			// plan.md, a tested statement of the decoder.
			{"an unpaired surrogate", post("invoices", "/v1/invoices", `{"customer":"\ud800"}`), "request_invalid", "body: syntax"},
			// spec.md, Memory, Fixed limits: the verdict, not the time.
			{"100,000 nested brackets", post("invoices", "/v1/invoices", strings.Repeat("[", 100_000)+strings.Repeat("]", 100_000)), "request_too_complex", "body: depth"},
		} {
			r := g.send(c.r)
			r.refused(t, c.what, 400, c.code, c.detail)
			ids = append(ids, r.id)
		}
		invoices.untouched(t, ids...)
	})

	g.subtest("criterion_5", func(t *testing.T) {
		servers := backends["servers.internal"]
		for _, c := range []struct {
			host, path string
			status     int
		}{
			{"servers", "/v1/invoices", 200}, {"servers", "/invoices", 404},
			{"rooted", "/invoices", 200}, {"rooted", "/v1/invoices", 404},
		} {
			r := post(c.host, c.path, validInvoice)
			got := g.send(r)
			what := "POST " + c.path + " on " + c.host
			if c.status == 200 {
				servers.reached(t, what, r, got)
				continue
			}
			got.refused(t, what, 404, "operation_not_found", "")
			servers.untouched(t, got.id)
		}
	})

	g.subtest("bodies", func(t *testing.T) {
		uploads := backends["uploads.internal"]
		// The body budget and the share of the checks are 134,217,728 bytes
		// each; Cost reserves nothing for a file, and the gRPC server takes
		// messages above 4 MiB (spec 010, Library for local services).
		csv := request{method: "POST", host: "uploads.example.com", path: "/v1/notes", headers: [][2]string{{"content-type", "text/csv"}}, body: bytes.Repeat([]byte("a,b\n"), 12_000_000)}
		r := g.send(csv)
		r.refused(t, "48 MB of text/csv", 415, "media_type_unsupported", "")
		uploads.untouched(t, r.id)
		if n := uploads.connections(); n != 0 {
			t.Errorf("the backend has %d connections after the refusal of 48 MB", n)
		}
		_, overhead := formData(part{name: "file", filename: "a.bin", contentType: "application/octet-stream"})
		contentType, form := formData(part{name: "file", filename: "a.bin", contentType: "application/octet-stream", body: bytes.Repeat([]byte{0xa5}, 48_000_000-len(overhead))})
		upload := request{method: "POST", host: "uploads.example.com", path: "/v1/notes", headers: [][2]string{{"content-type", contentType}}, body: form}
		uploads.reached(t, "a multipart body of 48 MB with a file", upload, g.send(upload))

		// Without a size limit the validator collects at most 1 MiB.
		text := backends["text.internal"]
		exact := request{method: "POST", host: "text.example.com", path: "/raw", headers: [][2]string{{"content-type", "text/plain"}}, body: bytes.Repeat([]byte("a"), 1<<20)}
		text.reached(t, "1 MiB of text", exact, g.send(exact))
		above := exact
		above.body = append(bytes.Clone(exact.body), 'a')
		r = g.send(above)
		r.refused(t, "1 MiB and a byte of text", 413, "request_too_large", "")
		text.untouched(t, r.id)

		// A size limit behind the validator: the validator gets its limit,
		// and its line shows that the 413 is its own, not the size limit's.
		limited := backends["limited.internal"]
		at := post("limited", "/v1/invoices", string(padded(validInvoice, 10485760)))
		over := post("limited", "/v1/invoices", string(padded(validInvoice, 10485761)))
		overChunked := over
		overChunked.chunked = true
		for what, r := range map[string]request{"with Content-Length": over, "in chunks": overChunked} {
			got := g.send(r)
			got.refused(t, "a byte above the limit "+what, 413, "request_too_large", "")
			limited.untouched(t, got.id)
			if l := v.verdict(got.id); fields(l, "level", "result", "code") != "warning rejected request_too_large" {
				t.Errorf("a byte above the limit %s: the line %v", what, l)
			}
		}
		limited.reached(t, "a body at the limit", at, g.send(at))

		// An HTTP/1.1 trailer: Envoy drops it before the policy, on the hop
		// to the listener of the group, which has no trailers enabled.
		trailed := valid
		trailed.chunked, trailed.trailer = true, [][2]string{{"x-checksum", "1"}}
		backends["invoices.internal"].reached(t, "a body with a trailer", trailed, g.send(trailed))

		got := <-uploaded
		backends["slow.internal"].reached(t, "an upload of 6 s", slow, got)
	})
	g.noneDropped()
}
