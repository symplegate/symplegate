package render_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/policylog/logtest"
)

// The forms of the marker of TestValidatorMarker: as logtest has it, without
// < and > for a name or a token, escaped for a URL and for XML, and a
// number.
const (
	marker = logtest.Marker
	bare   = "MARKER7f3a"
	card   = "4111111111111111"
)

var (
	inURL = url.QueryEscape(marker)
	inXML = strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(marker)
)

// TestValidatorMarker sends a marker in every place of an OpenAPI and a
// SOAP request through Envoy to both validators, and finds it in none of
// their outputs (spec 010, acceptance criterion 12). Each request is one
// that a check refuses, or reports in report mode, so that the code that
// describes a violation runs; one passes with the marker in what the check
// does not read, one is larger than the check takes, and one meets a
// document that cannot be loaded. The validators write their steps too.
//
// The test searches the output and the errors of both services, their
// metrics, Envoy's log, the access lines without the path and the method,
// which they hold on purpose, and every answer that no backend gave. It
// searches for the word without regard to case, which also finds what
// escaping makes of it, for its base64 and for the number as a float would
// write it.
func TestValidatorMarker(t *testing.T) {
	needValidators(t)
	names := []string{"orders", "reports", "broken", "shipments", "soapreports", "faults", "uploads", "upreports", "upfaults"}
	backends := map[string]*backend{}
	for _, name := range names {
		backends[name+".internal"] = serve(t, nil)
	}
	api := func(name, document, policies string) string {
		kind := "openapi"
		if strings.HasSuffix(document, ".wsdl") {
			kind = "wsdl"
		}
		out := "    " + name + ":\n      " + kind + ": files/" + document + "\n"
		if kind == "wsdl" {
			out += "      wsdlVersion: 1.0.0\n"
		}
		return out + "      host: " + name + ".example.com\n      upstream: http://" + name + ".internal\n      policies: [ { ref: gwr-access-log@1 }, " + policies + " ]\n"
	}
	const (
		oasReject  = "{ ref: gwr-oas-validation@1 }"
		oasReport  = "{ ref: gwr-oas-validation@1, config: { mode: report } }"
		wsdlReject = "{ ref: gwr-wsdl-validation@1 }"
		wsdlReport = "{ ref: gwr-wsdl-validation@1, config: { mode: report } }"
		limit      = ", { ref: gwr-size-limit@1, config: { maxRequestBytes: 104857600 } }"
		faults     = ", { ref: gwr-soap-fault@1 }"
	)
	repo := catalog(t, platform(t)).group("shop", "  apis:\n"+
		api("orders", "orders.yaml", oasReject)+
		api("reports", "orders.yaml", oasReport)+
		api("broken", "broken.yaml", oasReject)+
		api("shipments", "shipments.wsdl", wsdlReject)+
		api("soapreports", "shipments.wsdl", wsdlReport)+
		api("faults", "shipments.wsdl", wsdlReject+faults)+
		api("uploads", "uploads.wsdl", wsdlReject+limit)+
		api("upreports", "uploads.wsdl", wsdlReport+limit)+
		api("upfaults", "uploads.wsdl", wsdlReject+limit+faults))
	orders := repoFile(t, "test/e2e/render/testdata/validators/marker.yaml")
	repo["groups/shop/files/orders.yaml"] = orders
	repo["groups/shop/files/broken.yaml"] = orders
	repo["groups/shop/files/shipments.wsdl"] = repoFile(t, "internal/wsdl/testdata/check/shipments/svc.wsdl")
	repo["groups/shop/files/uploads.wsdl"] = repoFile(t, "internal/wsdl/testdata/check/mtom/svc.wsdl")
	g := startValidators(t, setup{repo: repo, validators: []string{"oas", "wsdl"}, debug: true, backends: backends,
		written: func(g *gateway) {
			for _, path := range g.onDisk("shop", "broken.yaml") {
				if err := os.WriteFile(path, []byte("no: openapi\n"), 0o644); err != nil {
					g.t.Fatal(err)
				}
			}
		}})

	// Each request, what it should get and what its line should say.
	type sent struct {
		what, kind   string // kind is that of the validator
		r            request
		status       int
		code, detail string // of the answer
		result, line string // the result and the code of the line
		got          response
	}
	var all []*sent
	send := func(s sent) { all = append(all, &s) }
	// refusal is a request that a check refuses, with its answer in reject
	// mode.
	type refusal struct {
		what         string
		r            request
		status       int
		code, detail string
	}

	// The OpenAPI requests, to the host of reject mode and of report mode.
	get := func(path string, headers ...[2]string) request { return request{path: path, headers: headers} }
	post := func(contentType, body string, headers ...[2]string) request {
		return request{method: "POST", path: "/orders", headers: append([][2]string{{"content-type", contentType}}, headers...), body: []byte(body)}
	}
	asJSON := func(body string, headers ...[2]string) request { return post("application/json", body, headers...) }
	form := func(body string) request { return post("application/x-www-form-urlencoded", body) }
	multipart := func(parts ...part) request {
		contentType, body := formData(parts...)
		return post(contentType, string(body))
	}
	boundary := multipart(part{name: "qty", body: []byte(marker)})
	boundary.headers[0][1] = strings.ReplaceAll(boundary.headers[0][1], formBoundary, bare)
	boundary.body = bytes.ReplaceAll(boundary.body, []byte(formBoundary), []byte(bare))
	for _, c := range []refusal{
		{"a path segment", get("/orders/" + inURL), 400, "request_invalid", "path id: type"},
		{"an undeclared path", get("/" + inURL + "/orders"), 404, "operation_not_found", ""},
		{"a query name and a value", get("/orders?" + inURL + "=1&limit=" + inURL), 400, "request_invalid", "query limit: type"},
		{"a number in the query", get("/orders?limit=" + card), 400, "request_invalid", "query limit: maximum"},
		{"a key of a deepObject in the query", get("/orders?filter%5B" + inURL + "%5D=open"), 400, "request_invalid", "query filter: additionalProperties"},
		{"a header name and a value", get("/orders", [2]string{bare, marker}, [2]string{"x-tenant", marker}), 400, "request_invalid", "header X-Tenant: pattern"},
		{"a cookie name and a value", get("/orders", [2]string{"cookie", bare + "=1; session=" + marker}), 400, "request_invalid", "cookie session: pattern"},
		{"a charset", post(`application/json; charset="`+marker+`"`, `{"qty":1}`), 415, "media_type_unsupported", "header Content-Type: charset"},
		{"a media type", post("application/"+bare, `{"qty":1}`), 415, "media_type_unsupported", ""},
		{"a parameter of the media type", post(`application/json; `+bare+`="`+marker+`"`, `{"qty":`+card+`}`), 400, "request_invalid", "body /qty: maximum"},
		{"a content encoding", asJSON(`{"qty":1}`, [2]string{"content-encoding", bare}), 415, "media_type_unsupported", ""},
		{"a method override", asJSON(`{"qty":1}`, [2]string{"x-http-method-override", bare}), 400, "request_invalid", "header X-HTTP-Method-Override: methodOverride"},
		{"a string over its maxLength", asJSON(`{"note":"` + marker + marker + `"}`), 400, "request_invalid", "body /note: maxLength"},
		{"a number for a string", asJSON(`{"note":` + card + `}`), 400, "request_invalid", "body /note: type"},
		{"a number over its maximum", asJSON(`{"qty":` + card + `}`), 400, "request_invalid", "body /qty: maximum"},
		{"an undeclared name", asJSON(`{"` + marker + `":1}`), 400, "request_invalid", "body: additionalProperties"},
		{"a name twice", asJSON(`{"` + marker + `":1,"` + marker + `":2}`), 400, "request_invalid", "body: duplicateName"},
		{"a nested undeclared name", asJSON(`{"customer":{"` + marker + `":1}}`), 400, "request_invalid", "body /customer: additionalProperties"},
		{"a name in another case", asJSON(`{"` + marker + `":1,"` + strings.ToLower(marker) + `":2}`), 400, "request_invalid", "body: duplicateName"},
		{"a name of a form", form(inURL + "=1"), 400, "request_invalid", "body: additionalProperties"},
		{"a value of a form", form("qty=" + inURL), 400, "request_invalid", "body /qty: type"},
		{"a key of a deepObject in a form", form("filter%5B" + inURL + "%5D=open"), 400, "request_invalid", "body /filter: additionalProperties"},
		{"a name of a part", multipart(part{name: marker, body: []byte("1")}), 400, "request_invalid", "body: additionalProperties"},
		{"a filename", multipart(part{name: "file", filename: marker + ".bin", body: []byte(marker)}, part{name: "qty", body: []byte(card)}), 400, "request_invalid", "body /qty: maximum"},
		{"a header of a part", multipart(part{name: "qty", header: [][2]string{{"x-" + bare, marker}}, body: []byte(card)}), 400, "request_invalid", "body /qty: maximum"},
		{"the media type of a part", multipart(part{name: "qty", contentType: "application/" + bare, body: []byte("2")}), 400, "request_invalid", "body /qty: contentType"},
		{"the content of a part", multipart(part{name: "qty", body: []byte(marker)}), 400, "request_invalid", "body /qty: type"},
		{"a boundary", boundary, 400, "request_invalid", "body /qty: type"},
		{"a text body", post("text/plain", marker+marker), 400, "request_invalid", "body: maxLength"},
	} {
		r := c.r
		r.host = "orders.example.com"
		send(sent{what: c.what, kind: "oas", r: r, status: c.status, code: c.code, detail: c.detail, result: "rejected", line: c.code})
		r.host = "reports.example.com"
		send(sent{what: c.what + " in report mode", kind: "oas", r: r, status: 200, result: "reported", line: c.code})
	}
	large := asJSON(string(padded(`{"note":"`+strings.Repeat("a", 2<<20)+marker+`"}`, 20_000_000)))
	large.host = "reports.example.com"
	send(sent{what: "20 MB in report mode", kind: "oas", r: large, status: 200, result: "unchecked"})
	broken := get("/orders?limit=" + inURL)
	broken.host = "broken.example.com"
	send(sent{what: "a document that cannot be loaded", kind: "oas", r: broken, status: 503, code: "policy_unavailable", result: "failed", line: "policy_unavailable"})
	// What no check reads: its line has the request ID in place of the
	// correlation ID, and no trace ID.
	passes := get("/orders?limit=5", [2]string{"x-other", marker}, [2]string{"user-agent", marker}, [2]string{"x-correlation-id", marker},
		[2]string{"traceparent", "00-" + marker + "-0000000000000001-01"}, [2]string{"x-request-id", marker}, [2]string{"x-forwarded-for", marker})
	passes.host = "orders.example.com"
	send(sent{what: "what no check reads", kind: "oas", r: passes, status: 200, result: "passed"})

	// The SOAP requests, in both versions, to the hosts of reject mode, of
	// report mode and of SOAP faults.
	for _, version := range []int{11, 12} {
		// shop returns a message to Shipments, in 1.1 with the SOAPAction of
		// getShipment unless the headers hold another.
		shop := func(header, body string, headers ...[2]string) request {
			r := request{method: "POST", path: "/shop", headers: append([][2]string{{"content-type", soapType(version)}}, headers...),
				body: []byte(soapEnvelope(version, shopNS+` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"`, header, body))}
			if _, ok := r.header("soapaction"); !ok && version == 11 {
				r.headers = append(r.headers, [2]string{"soapaction", shipmentAction})
			}
			return r
		}
		before := func(prolog string) request {
			r := shop("", validShipment)
			r.body = append([]byte(prolog), r.body...)
			return r
		}
		action, actionDetail := shop("", validShipment, [2]string{"soapaction", strconv.Quote(marker)}), "header SOAPAction: action"
		if version == 12 {
			action, actionDetail = shop("", validShipment), "header Content-Type: action"
			action.headers[0][1] += `; action="` + marker + `"`
		}
		charset := shop("", validShipment)
		charset.headers[0][1] = strings.Replace(charset.headers[0][1], "utf-8", strconv.Quote(marker), 1)
		mediaType := shop("", validShipment)
		mediaType.headers[0][1] = "application/" + bare
		parameter := shop("", validShipment)
		parameter.headers[0][1] += "; " + bare + `="` + marker + `"`
		// A piece of the path or of the query that names another operation
		// breaks targetAction; the marker stands next to it.
		piece := shop("", validShipment)
		piece.path = "/services/" + inURL + "/ping"
		query := shop("", validShipment)
		query.path = "/shop?" + inURL + "=Shipments/ping"
		shipment := func(content string) string {
			return `<t:getShipment><t:id>A1</t:id>` + content + `</t:getShipment>`
		}
		wrong := func(id string) string { return `<t:getShipment><t:id>` + id + `</t:id></t:getShipment>` }
		cases := []refusal{
			{"an undeclared element in Body", shop("", shipment(`<t:`+bare+`>`+inXML+`</t:`+bare+`>`)), 400, "request_invalid", "/Envelope/Body/getShipment: element"},
			{"an undeclared element as the operation", shop("", `<t:`+bare+`/>`), 400, "operation_not_found", ""},
			{"an undeclared element in a header block", shop(`<t:ctx><t:`+bare+`>`+inXML+`</t:`+bare+`></t:ctx>`, validShipment), 400, "request_invalid", "/Envelope/Header/ctx: element"},
			{"an undeclared attribute", shop("", `<t:getShipment `+bare+`="`+inXML+`"><t:id>A1</t:id></t:getShipment>`), 400, "request_invalid", "/Envelope/Body/getShipment: attribute"},
			{"a value of an attribute", shop("", `<t:getShipment priority="`+bare+`"><t:id>A1</t:id></t:getShipment>`), 400, "request_invalid", "/Envelope/Body/getShipment: facet"},
			{"a type", shop("", `<t:getShipment xsi:type="t:`+bare+`"><t:id>A1</t:id></t:getShipment>`), 400, "request_invalid", "/Envelope/Body/getShipment: type"},
			{"an undeclared prefix", shop("", shipment(`<`+bare+`:x/>`)), 400, "request_invalid", "syntax"},
			{"a namespace", shop("", shipment(`<n:x xmlns:n="urn:`+bare+`"/>`)), 400, "request_invalid", "/Envelope/Body/getShipment: element"},
			{"text", shop("", wrong(inXML)), 400, "request_invalid", "/Envelope/Body/getShipment/id: facet"},
			{"a comment", shop("", `<!--`+marker+`-->`+wrong("a1")), 400, "request_invalid", "/Envelope/Body/getShipment/id: facet"},
			{"a processing instruction", shop("", `<?`+bare+` `+marker+`?>`+validShipment), 400, "request_invalid", "/Envelope/Body: processingInstruction"},
			{"CDATA", shop("", wrong(`<![CDATA[`+marker+`]]>`)), 400, "request_invalid", "/Envelope/Body/getShipment/id: facet"},
			{"an encoding", before(`<?xml version="1.0" encoding="` + bare + `"?>`), 400, "request_invalid", "encoding"},
			{"a DOCTYPE", before(`<!DOCTYPE s:Envelope SYSTEM "` + marker + `">`), 400, "request_invalid", "doctype"},
			{"a SOAPAction", action, 400, "action_mismatch", actionDetail},
			{"a charset", charset, 415, "media_type_unsupported", "header Content-Type: charset"},
			{"a media type", mediaType, 415, "media_type_unsupported", "header Content-Type: unsupported"},
			{"a parameter of the media type", parameter, 415, "media_type_unsupported", "header Content-Type: unknownParameter"},
			{"a content encoding", shop("", validShipment, [2]string{"content-encoding", marker}), 415, "media_type_unsupported", "header Content-Encoding: unsupported"},
			{"a piece of the path", piece, 400, "action_mismatch", "path: targetAction"},
			{"a key of the query", query, 400, "action_mismatch", "path: targetAction"},
		}
		// Requests without a message: a GET that asks for no WSDL, and one
		// for a schema whose path names an operation.
		if version == 11 {
			cases = append(cases,
				refusal{"a key of a GET", request{path: "/shop?" + inURL}, 405, "method_not_allowed", ""},
				refusal{"a request for a schema", request{path: "/services/ping/" + inURL + "?xsd=" + inURL}, 405, "method_not_allowed", "path: targetAction"})
		}
		// MTOM: the Content-ID of the envelope and of a part, start, an
		// href to no part, the content of a part, the boundary, start-info,
		// a parameter of the root part, and the media type and the transfer
		// encoding of an attachment.
		upload := func(href string, data []byte) request {
			r := request{method: "POST", path: "/up"}
			r.headers, r.body = mtom(version, soapEnvelope(version, upNS, "", `<t:upload><t:name>a</t:name><t:data><xop:Include href="cid:`+href+`"/></t:data></t:upload>`), "urn:up/upload", data)
			r.headers[0][1] = strings.ReplaceAll(r.headers[0][1], "root@x", bare+"@x")
			r.body = bytes.ReplaceAll(bytes.ReplaceAll(r.body, []byte("root@x"), []byte(bare+"@x")), []byte("<p1@x>"), []byte("<"+bare+"@p>"))
			return r
		}
		// edited is a message that is valid otherwise, with old replaced by
		// with n times in its Content-Type and in its body, or every time
		// for a negative n.
		edited := func(href, old, with string, n int) request {
			r := upload(href, []byte("a"))
			r.headers[0][1] = strings.Replace(r.headers[0][1], old, with, n)
			r.body = bytes.Replace(r.body, []byte(old), []byte(with), n)
			return r
		}
		startInfo := `start-info="text/xml"`
		if version == 12 {
			startInfo = `start-info="application/soap+xml"`
		}
		// The last "binary" is the Content-Transfer-Encoding of the
		// attachment.
		encoding := upload(bare+"@p", []byte("a"))
		at := bytes.LastIndex(encoding.body, []byte("binary"))
		encoding.body = slices.Concat(encoding.body[:at], []byte(bare), encoding.body[at+len("binary"):])
		uploads := []refusal{
			{"the content of an attachment", upload(bare+"@p", []byte(marker)), 400, "request_invalid", "/Envelope/Body/upload/data: facet"},
			{"an href to no part", upload(bare+"@z", []byte("a")), 400, "attachment_invalid", "/Envelope/Body/upload/data: href"},
			{"a boundary", edited(bare+"@z", mtomBoundary, bare, -1), 400, "attachment_invalid", "/Envelope/Body/upload/data: href"},
			{"a start-info", edited(bare+"@p", startInfo, `start-info="`+marker+`"`, 1), 415, "media_type_unsupported", "header Content-Type: syntax"},
			{"a parameter of the root part", edited(bare+"@p", "charset=UTF-8;", "charset=UTF-8; "+bare+`="`+marker+`";`, 1), 400, "attachment_invalid", "part 1: unknownParameter"},
			{"the media type of an attachment", edited(bare+"@p", "application/octet-stream", "application/"+marker, 1), 400, "attachment_invalid", "part 2: syntax"},
			{"the transfer encoding of an attachment", encoding, 400, "attachment_invalid", "part 2: transferEncoding"},
		}
		name := fmt.Sprintf(" (SOAP %d)", version)
		// Each case goes to the host of reject mode, of report mode and of
		// SOAP faults.
		each := func(hosts [3]string, c refusal) {
			r := c.r
			r.host = hosts[0] + ".example.com"
			send(sent{what: c.what + " on " + hosts[0] + name, kind: "wsdl", r: r, status: c.status, code: c.code, detail: c.detail, result: "rejected", line: c.code})
			r.host = hosts[1] + ".example.com"
			send(sent{what: c.what + " on " + hosts[1] + name, kind: "wsdl", r: r, status: 200, result: "reported", line: c.code})
			r.host = hosts[2] + ".example.com"
			send(sent{what: c.what + " on " + hosts[2] + name, kind: "wsdl", r: r, status: c.status, code: c.code, detail: c.detail, result: "rejected", line: c.code})
		}
		for _, c := range cases {
			each([3]string{"shipments", "soapreports", "faults"}, c)
		}
		for _, c := range uploads {
			each([3]string{"uploads", "upreports", "upfaults"}, c)
		}
		// An undeclared header block passes, even with mustUnderstand.
		passes := shop(`<t:`+bare+` s:mustUnderstand="1">`+inXML+`</t:`+bare+`>`, validShipment, [2]string{"x-other", marker})
		passes.host = "shipments.example.com"
		send(sent{what: "what no check reads" + name, kind: "wsdl", r: passes, status: 200, result: "passed"})
		if version == 11 {
			schema := request{host: "shipments.example.com", path: "/shop/" + inURL + "?xsd=" + inURL}
			send(sent{what: "a request for a schema that passes", kind: "wsdl", r: schema, status: 200, result: "passed"})
		}
	}

	// Each request gets its planned status and code, and its line.
	for _, s := range all {
		s.got = g.send(s.r)
		backend := backends[strings.TrimSuffix(s.r.host, ".example.com")+".internal"]
		switch {
		case s.status == 200:
			backend.reached(t, s.what, s.r, s.got)
		case strings.HasPrefix(s.r.host, "faults.") || strings.HasPrefix(s.r.host, "upfaults."):
			// The fault is of the version that the media type names, also as
			// start-info: Client and 500 in 1.1, Sender and 400 in 1.2.
			contentType, _ := s.r.header("content-type")
			want := soap{version: "1.1", code: "Client"}
			status := 500
			if strings.Contains(contentType, "application/soap+xml") {
				want, status = soap{version: "1.2", code: "Sender"}, 400
			}
			if f := fault(t, s.got); f.version != want.version || f.code != want.code || s.got.status != status || !strings.Contains(string(s.got.body), s.code) || !strings.Contains(f.detail, s.detail) {
				t.Errorf("%s: %+v in %v, want a fault of %s with %d, %s and %q", s.what, f, s.got, want.version, status, s.code, s.detail)
			}
			backend.untouched(t, s.got.id)
		default:
			s.got.refused(t, s.what, s.status, s.code, s.detail)
			backend.untouched(t, s.got.id)
		}
	}
	results := map[string]bool{}
	for _, kind := range []string{"oas", "wsdl"} {
		v := g.validator(kind)
		var ids []string
		for _, s := range all {
			if _, own := s.r.header("x-correlation-id"); s.kind == kind && !own {
				ids = append(ids, s.got.id)
			}
		}
		lines := v.verdicts(ids...)
		for _, s := range all {
			if s.kind != kind {
				continue
			}
			got := lines[s.got.id]
			if _, own := s.r.header("x-correlation-id"); own {
				// The line takes the request ID for the correlation ID that
				// it cannot hold, and has no trace ID.
				got = v.byRequest(backends["orders.internal"], s.got.id)
				if len(got) == 1 && (field(got[0], "correlationId") != field(got[0], "requestId") || field(got[0], "traceId") != "") {
					t.Errorf("%s: the IDs of %v", s.what, got[0])
				}
			}
			if len(got) != 1 || field(got[0], "result") != s.result || field(got[0], "code") != s.line {
				t.Errorf("%s: the lines %v, want one %s %s", s.what, got, s.result, s.line)
				continue
			}
			results[s.result] = true
		}
	}
	for _, r := range []string{"passed", "rejected", "reported", "unchecked", "failed"} {
		if !results[r] {
			t.Errorf("no line %s", r)
		}
	}
	g.noneDropped()

	// The outputs.
	outputs := map[string]string{}
	for _, kind := range []string{"oas", "wsdl"} {
		v := g.validator(kind)
		outputs[v.log], outputs[v.errors], outputs[v.service+" /metrics"] = read(t, v.log), read(t, v.errors), v.metrics()
	}
	// Envoy writes its access log once a second.
	access := filepath.Join(g.dir, "access.log")
	g.eventually("an access line for each request", func() bool { return len(lines(access, "event", "access")) >= len(all) })
	g.settled(func() []map[string]any { return lines(access, "event", "access") })
	outputs["envoy.log"] = read(t, filepath.Join(g.dir, "envoy.log"))
	outputs["access.log"] = withoutPaths(t, read(t, access))
	var answers strings.Builder
	for _, s := range all {
		if s.status != 200 {
			fmt.Fprintf(&answers, "%s: %d %v %s\n", s.what, s.got.status, s.got.header, s.got.body)
		}
	}
	outputs["the answers of the gateway"] = answers.String()
	for name, text := range outputs {
		for _, hit := range leaks(text) {
			t.Errorf("%s, line %d: %s", name, hit.line, hit.text)
		}
	}
}

// byRequest returns the lines with the verdict of a request that a backend
// got, by the request ID that Envoy gave it.
func (v *validator) byRequest(b *backend, id string) []map[string]any {
	v.g.t.Helper()
	calls := b.got(id)
	if len(calls) != 1 {
		v.g.t.Errorf("%d requests with the correlation ID %s at the backend", len(calls), id)
		return nil
	}
	request := calls[0].header.Get("x-request-id")
	v.g.eventually("the line of "+request, func() bool { return len(lines(v.log, "requestId", request)) > 0 })
	v.quiet()
	return slices.DeleteFunc(lines(v.log, "requestId", request), func(l map[string]any) bool { return l["event"] != "policy" })
}

// read returns the text of a file.
func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// withoutPaths returns the lines of Envoy's access log without the path and
// the method of the lines of requests, which hold them on purpose (spec 003,
// Access log).
func withoutPaths(t *testing.T, text string) string {
	t.Helper()
	var out strings.Builder
	for line := range strings.Lines(text) {
		var fields map[string]any
		if json.Unmarshal([]byte(line), &fields) == nil && fields["event"] == "access" {
			delete(fields, "path")
			delete(fields, "method")
			data, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			line = string(data) + "\n"
		}
		out.WriteString(line)
	}
	return out.String()
}

// hit is a line that holds a form of the marker.
type hit struct {
	line int
	text string
}

// leaks returns the lines of a text that hold a form of the marker: the
// word in any case, which escaping keeps, its base64 at the three places it
// can start, and the number, also as a float writes it.
func leaks(text string) []hit {
	forms := []string{"marker", card, "4.111111111111111e+15", "4.111111111111111e15"}
	for i := range 3 {
		part := marker[i:]
		part = part[:len(part)/3*3]
		forms = append(forms, strings.ToLower(base64.StdEncoding.EncodeToString([]byte(part))), strings.ToLower(base64.URLEncoding.EncodeToString([]byte(part))))
	}
	var out []hit
	n := 0
	for line := range strings.Lines(text) {
		n++
		lower := strings.ToLower(line)
		if slices.ContainsFunc(forms, func(f string) bool { return strings.Contains(lower, f) }) {
			out = append(out, hit{n, strings.TrimSpace(line)})
		}
	}
	return out
}

// The search finds each form of the marker, at each place where its base64
// can start, and names the line.
func TestMarkerForms(t *testing.T) {
	texts := []string{marker, bare, inURL, inXML, `MARKER\u003c7f3a\u003e`, card, "4.111111111111111e+15", "4.111111111111111E+15", "4.111111111111111e15", card + ".0"}
	for i := range 3 {
		data := []byte(strings.Repeat("x", i) + marker + "y")
		texts = append(texts, base64.StdEncoding.EncodeToString(data), base64.URLEncoding.EncodeToString(data))
	}
	for _, text := range texts {
		if hits := leaks("a\nb " + text + " c\n"); len(hits) != 1 || hits[0].line != 2 {
			t.Errorf("%s: %v", text, hits)
		}
	}
	if hits := leaks("MARK 7f3a 411111111111111 4.11e+15 " + base64.StdEncoding.EncodeToString([]byte("MARKE"))); len(hits) != 0 {
		t.Errorf("%v", hits)
	}
}
