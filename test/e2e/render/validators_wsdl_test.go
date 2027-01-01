package render_test

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// The namespaces that the messages of the tests declare, as in the tests of
// spg-wsdl-validation.
const (
	shopNS = ` xmlns:t="urn:shop"`
	upNS   = ` xmlns:t="urn:up" xmlns:xop="http://www.w3.org/2004/08/xop/include"`
	wssNS  = ` xmlns:wsse="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd" xmlns:wsu="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd" xmlns:ds="http://www.w3.org/2000/09/xmldsig#" xmlns:a="http://www.w3.org/2005/08/addressing"`
	// validShipment is the content of Body of a valid message to Shipments.
	validShipment  = `<t:getShipment priority="1"><t:id>A1</t:id><t:carrier>DHL</t:carrier><t:weight>1.5</t:weight></t:getShipment>`
	shipmentAction = `"urn:shop/getShipment"`
)

// TestValidatorWSDL sends the messages of acceptance criteria 6, 7, 8, 10
// and 19 of spec 010 through Envoy to the WSDL validator, in SOAP 1.1 and
// 1.2, and lets spg-soap-fault turn its refusals into SOAP faults (spec 003,
// criterion 22).
func TestValidatorWSDL(t *testing.T) {
	needValidators(t)
	backends := map[string]*backend{}
	for _, name := range []string{"shipments", "uploads", "strict", "fault", "check"} {
		backends[name+".internal"] = serve(t, nil)
	}
	// The stand-in that may reject but not change headers sets three of
	// them on its 405 (spec 010, Errors).
	check := &service{decide: func(message) verdict {
		return verdict{status: 405, code: "method_not_allowed", set: map[string]string{"allow": "POST", "retry-after": "1", "x-other": "1"}}
	}}
	api := func(name, document, backend, policies string) string {
		return "    " + name + ":\n      wsdl: files/" + document + "\n      wsdlVersion: 1.0.0\n      host: " + name + ".example.com\n      upstream: http://" + backend + ".internal\n      policies: [ " + policies + " ]\n"
	}
	const (
		validator = "{ ref: spg-wsdl-validation@1 }"
		limit     = "{ ref: spg-size-limit@1, config: { maxRequestBytes: 104857600 } }"
		faults    = "{ ref: spg-soap-fault@1 }"
	)
	repo := catalog(t, platform(t)).group("shipping", "  apis:\n"+
		api("shipments", "shipments.wsdl", "shipments", validator)+
		api("uploads", "uploads.wsdl", "uploads", validator+", "+limit)+
		api("strict", "shipments.wsdl", "strict", "{ ref: spg-wsdl-validation@1, config: { rules: { wsdlRequests: reject } } }")+
		api("fault", "shipments.wsdl", "fault", validator+", "+faults)+
		api("upfault", "uploads.wsdl", "fault", validator+", "+limit+", "+faults)+
		"    check: { host: check.example.com, upstream: http://check.internal, policies: [ { ref: acme-check@1 } ] }\n")
	repo["groups/shipping/files/shipments.wsdl"] = repoFile(t, "internal/wsdl/testdata/check/shipments/svc.wsdl")
	repo["groups/shipping/files/uploads.wsdl"] = repoFile(t, "internal/wsdl/testdata/check/mtom/svc.wsdl")
	g := startValidators(t, setup{repo: repo, validators: []string{"wsdl"}, backends: backends, services: map[string]*service{"acme-check": check}})
	v := g.validator("wsdl")

	shop := func(version int, host, header, body string, headers ...[2]string) request {
		return request{method: "POST", host: host + ".example.com", path: "/shop", headers: append([][2]string{{"content-type", soapType(version)}}, headers...),
			body: []byte(soapEnvelope(version, shopNS+wssNS, header, body))}
	}
	action := [2]string{"soapaction", shipmentAction}
	upload := func(version int, host, element string, data []byte) request {
		r := request{method: "POST", host: host + ".example.com", path: "/up"}
		r.headers, r.body = mtom(version, soapEnvelope(version, upNS, "", `<t:upload><t:name>a</t:name><t:`+element+`><xop:Include href="cid:p1@x"/></t:`+element+`></t:upload>`), "urn:up/upload", data)
		return r
	}
	binary := []byte("\x00\xff\r\n--\r\n\x7f\x80") // 10 bytes
	// operation fails a test unless the line of a request names an
	// operation, none if it is empty.
	operation := func(what string, got response, want string) {
		g.t.Helper()
		if l := v.verdict(got.id); field(l, "data.operation") != want {
			g.t.Errorf("%s: the line names the operation %q, want %q: %v", what, field(l, "data.operation"), want, l)
		}
	}

	g.subtest("criterion_6", func(t *testing.T) {
		shipments := backends["shipments.internal"]
		var ids []string
		for _, version := range []int{11, 12} {
			name := " (SOAP " + strconv.Itoa(version) + ")"
			for _, c := range []struct {
				what      string
				r         request
				code      string
				detail    string
				operation string
			}{
				{"an unknown element in Body", shop(version, "shipments", "", `<t:getShipment><t:id>A1</t:id><t:other/></t:getShipment>`), "request_invalid", "/Envelope/Body/getShipment: element", "Shipments/getShipment"},
				{"a second element in Body", shop(version, "shipments", "", validShipment+validShipment), "request_invalid", "/Envelope/Body: element", "Shipments/getShipment"},
				{"an invalid value", shop(version, "shipments", "", `<t:getShipment><t:id>a1</t:id></t:getShipment>`), "request_invalid", "/Envelope/Body/getShipment/id: facet", "Shipments/getShipment"},
				{"an unknown operation", shop(version, "shipments", "", `<t:cancelShipment/>`), "operation_not_found", "", ""},
				{"the SOAPAction of another operation", shop(version, "shipments", "", validShipment, [2]string{"soapaction", `"urn:shop/ping"`}), "action_mismatch", "header SOAPAction: action", ""},
			} {
				got := g.send(c.r)
				got.refused(t, c.what+name, 400, c.code, c.detail)
				operation(c.what+name, got, c.operation)
				ids = append(ids, got.id)
			}
		}
		shipments.untouched(t, ids...)
		if n := shipments.connections(); n != 0 {
			t.Errorf("the backend has %d connections after the refusals", n)
		}
		for _, version := range []int{11, 12} {
			valid := shop(version, "shipments", "", validShipment, action)
			chunked, waits := valid, valid
			chunked.chunked, waits.expect100 = true, true
			for what, r := range map[string]request{"with Content-Length": valid, "in chunks": chunked, "after 100 Continue": waits} {
				what = "a valid message of SOAP " + strconv.Itoa(version) + " " + what
				got := g.send(r)
				shipments.reached(t, what, r, got)
				operation(what, got, "Shipments/getShipment")
				if r.expect100 && !got.continued {
					t.Errorf("%s: no 100 Continue", what)
				}
			}
		}
	})

	g.subtest("criterion_7", func(t *testing.T) {
		shipments := backends["shipments.internal"]
		for _, version := range []int{11, 12} {
			name := " (SOAP " + strconv.Itoa(version) + ")"
			for what, header := range map[string]string{
				"wsse:Security with mustUnderstand":           `<wsse:Security s:mustUnderstand="1"/>`,
				"a declared header block with mustUnderstand": `<t:ctx s:mustUnderstand="1"><t:user>u</t:user></t:ctx>`,
			} {
				r := shop(version, "shipments", header, validShipment, action)
				shipments.reached(t, what+name, r, g.send(r))
			}
			got := g.send(shop(version, "shipments", `<t:ctx s:mustUnderstand="1"><t:name>u</t:name></t:ctx>`, validShipment, action))
			got.refused(t, "a declared header block with wrong content"+name, 400, "request_invalid", "/Envelope/Header/ctx: element")
			operation("a declared header block with wrong content"+name, got, "Shipments/getShipment")
			shipments.untouched(t, got.id)
		}
		// SOAP 1.1 also writes mustUnderstand as true (spec 010, Checking
		// SOAP requests).
		r := shop(11, "shipments", `<wsse:Security s:mustUnderstand="true"/>`, validShipment, action)
		shipments.reached(t, `mustUnderstand="true" in SOAP 1.1`, r, g.send(r))
	})

	g.subtest("criterion_8", func(t *testing.T) {
		uploads := backends["uploads.internal"]
		for _, version := range []int{11, 12} {
			name := " (SOAP " + strconv.Itoa(version) + ")"
			r := upload(version, "uploads", "data", binary)
			got := g.send(r)
			uploads.reached(t, "an attachment of 10 bytes"+name, r, got)
			operation("an attachment of 10 bytes"+name, got, "Uploads/upload")
			for _, c := range []struct {
				what, code, detail string
				r                  request
			}{
				{"an attachment of 11 bytes for maxLength 10", "request_invalid", "/Envelope/Body/upload/data: facet", upload(version, "uploads", "data", append(bytes.Clone(binary), 'x'))},
				{"a reference to no part", "attachment_invalid", "/Envelope/Body/upload/data: href", upload(version, "uploads", "data", nil)},
			} {
				got := g.send(c.r)
				got.refused(t, c.what+name, 400, c.code, c.detail)
				operation(c.what+name, got, "Uploads/upload")
				uploads.untouched(t, got.id)
			}
			// 40 MB need 200 MB of the 268 MB that the checks of 1 GiB
			// have (spec 010, Memory), and the gRPC server takes them.
			r = upload(version, "uploads", "blob", bytes.Repeat([]byte{0x00, 0xff, '\r', '\n', '-', '-'}, 40_000_000/6))
			uploads.reached(t, "attachments of 40 MB"+name, r, g.send(r))
		}
	})

	g.subtest("criterion_10", func(t *testing.T) {
		got := g.send(request{host: "shipments.example.com", path: "/shop?wsdl"})
		got.expect(t, "a GET for the WSDL", 200, "")
		if calls := backends["shipments.internal"].got(got.id); len(calls) != 1 || calls[0].method != "GET" || calls[0].path != "/shop?wsdl" {
			t.Errorf("a GET for the WSDL reached the backend as %+v", calls)
		}
		got = g.send(request{host: "strict.example.com", path: "/shop?wsdl"})
		got.refused(t, "a GET for the WSDL with wsdlRequests: reject", 405, "method_not_allowed", "path: wsdlRequests")
		head := g.send(request{method: "HEAD", host: "strict.example.com", path: "/shop?xsd=xsd0.xsd"})
		if head.status != 405 {
			t.Errorf("a HEAD for a schema with wsdlRequests: reject: %v", head)
		}
		for _, r := range []response{got, head} {
			if len(r.header.Values("allow")) > 0 {
				t.Errorf("a 405 with an Allow header: %v", r.header)
			}
		}
		backends["strict.internal"].untouched(t, got.id, head.id)

		// Envoy drops every header but Retry-After of a rejection by a
		// service without modifies-headers.
		got = g.send(request{method: "POST", host: "check.example.com", body: []byte("{}")})
		got.expect(t, "a 405 of the stand-in", 405, "method_not_allowed")
		if got.header.Get("retry-after") != "1" || len(got.header.Values("allow")) > 0 || len(got.header.Values("x-other")) > 0 {
			t.Errorf("the headers of a 405 of the stand-in: %v", got.header)
		}
	})

	g.subtest("criterion_19", func(t *testing.T) {
		for _, version := range []int{11, 12} {
			name := " (SOAP " + strconv.Itoa(version) + ")"
			// Short names keep the nesting below 1 MiB.
			nested := `<t:getShipment>` + strings.Repeat("<a>", 100_000) + strings.Repeat("</a>", 100_000) + `</t:getShipment>`
			large := shop(version, "", "", validShipment, action)
			large.body = append(large.body, bytes.Repeat([]byte(" "), 1<<20+1-len(large.body))...)
			gzip := shop(version, "", "", validShipment, action, [2]string{"content-encoding", "gzip"})
			other := shop(version, "", "", validShipment, action)
			other.body = []byte(soapEnvelope(map[int]int{11: 12, 12: 11}[version], shopNS, "", validShipment))
			for _, c := range []struct {
				what   string
				r      request
				status int
				code   string
				detail string
			}{
				{"an unknown element", shop(version, "", "", `<t:getShipment><t:id>A1</t:id><t:other/></t:getShipment>`), 400, "request_invalid", "/Envelope/Body/getShipment: element"},
				{"an unknown operation", shop(version, "", "", `<t:cancelShipment/>`), 400, "operation_not_found", ""},
				{"the action of another operation", shop(version, "", "", validShipment, [2]string{"soapaction", `"urn:shop/ping"`}), 400, "action_mismatch", "header SOAPAction: action"},
				{"an envelope of the other version", other, 415, "media_type_unsupported", "/Envelope: version"},
				{"Content-Encoding gzip", gzip, 415, "media_type_unsupported", "header Content-Encoding: unsupported"},
				{"100,000 nested elements", shop(version, "", "", nested), 400, "request_too_complex", "depth"},
				{"1 MiB and a byte without a size limit", large, 413, "request_too_large", ""},
				{"a reference to no part", upload(version, "", "data", nil), 400, "attachment_invalid", "/Envelope/Body/upload/data: href"},
			} {
				host := "shipments"
				if c.r.path == "/up" {
					host = "uploads"
				}
				c.r.host = host + ".example.com"
				got := g.send(c.r)
				got.refused(t, c.what+name, c.status, c.code, c.detail)
				backends[host+".internal"].untouched(t, got.id)
				if c.code == "request_too_complex" {
					// The element in Body names the operation before the
					// nesting passes the bound (shipments/requests.txt, O38).
					operation(c.what+name, got, "Shipments/getShipment")
				}

				// The same violation as a SOAP fault of the version of the
				// request: Client and 500 in 1.1, Sender and 400 in 1.2.
				c.r.host = map[string]string{"shipments": "fault", "uploads": "upfault"}[host] + ".example.com"
				got = g.send(c.r)
				f := fault(t, got)
				want := map[int]soap{11: {version: "1.1", code: "Client"}, 12: {version: "1.2", code: "Sender"}}[version]
				status := map[int]int{11: http.StatusInternalServerError, 12: http.StatusBadRequest}[version]
				if f.version != want.version || f.code != want.code || got.status != status || !strings.Contains(string(got.body), c.code) || !strings.Contains(f.detail, c.detail) {
					t.Errorf("%s%s as a SOAP fault: %+v in %v", c.what, name, f, got)
				}
				backends["fault.internal"].untouched(t, got.id)
			}
		}
		got := g.send(request{host: "strict.example.com", path: "/shop?wsdl"})
		got.refused(t, "a GET for the WSDL with wsdlRequests: reject", 405, "method_not_allowed", "path: wsdlRequests")
	})
	g.noneDropped()
}
