package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/extproc"
	"github.com/andreaseri/gatewright/internal/extproc/proctest"
	"github.com/andreaseri/gatewright/internal/policylog"
	"github.com/andreaseri/gatewright/internal/policylog/logtest"
	"github.com/andreaseri/gatewright/internal/wsdl"
)

// digest is the @<digest> directory of the documents in the tests, other
// one of another document.
const (
	digest = "@0123456789ab"
	other  = "@aaaaaaaaaaaa"
)

// pathOf is the path of a document in that directory, as a configuration
// names it.
func pathOf(name string) string { return extproc.FilesDir + "billing/" + digest + "/" + name }

// configOf is the configuration of an instance for a document, with the
// switches of rules, a JSON object.
func configOf(name, mode, rules string) string {
	return fmt.Sprintf(`{"spec":%s,"mode":%s,"rules":%s}`, strconv.Quote(pathOf(name)), strconv.Quote(mode), rules)
}

// otherSwitches sets every switch to the value other than its default.
const otherSwitches = `{"charsetMissing":"allow","encryptedHeader":"allow","schemaLocation":"allow","targetAction":"allow","wsdlRequests":"reject"}`

// filesWith returns a directory of files, the one behind extproc.FilesDir,
// that holds the files of src in the @<digest> directory.
func filesWith(t *testing.T, src string) string {
	t.Helper()
	files := t.TempDir()
	err := filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return writeFile(files, filepath.ToSlash(rel), data)
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// writeFile writes a file below the @<digest> directory of files.
func writeFile(files, name string, data []byte) error { return writeIn(files, digest, name, data) }

// writeIn writes a file below an @<digest> directory of files.
func writeIn(files, dir, name string, data []byte) error {
	p := filepath.Join(files, "billing", dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}

// service is the service as main runs it, on a directory of files.
func service(files string) proctest.Service {
	return proctest.Service{Configure: configure, Loader: loader{}, Files: files}
}

// line is a line of the service, as far as the tests read it.
type line struct {
	Level, Event, Result, Message, Code string
	Status                              int
	Data                                map[string]any
}

// linesOf parses the lines of a service.
func linesOf(t *testing.T, out []byte) []line {
	t.Helper()
	var ls []line
	for raw := range bytes.Lines(out) {
		var l line
		if err := json.Unmarshal(raw, &l); err != nil {
			t.Fatalf("a line that is no JSON: %s", raw)
		}
		ls = append(ls, l)
	}
	return ls
}

// verdictOf writes what came of a request as the tables expect it: the
// answer, and the operation that the line of the request names.
func verdictOf(t *testing.T, r proctest.Result) string {
	t.Helper()
	out := "pass"
	if r.Status != 0 {
		d := r.Detail
		if d == "" {
			d = "-"
		}
		out = fmt.Sprintf("%s %d %s", r.Code, r.Status, d)
	}
	var verdicts []line
	for _, l := range linesOf(t, r.Lines) {
		if l.Event == "policy" {
			verdicts = append(verdicts, l)
		}
	}
	if len(verdicts) != 1 {
		t.Fatalf("%d lines for the request:\n%s", len(verdicts), r.Lines)
	}
	if op, _ := verdicts[0].Data["operation"].(string); op != "" {
		out += " @ " + op
	}
	return out
}

// TestTables sends every request of the tables of internal/wsdl through the
// library, for SOAP 1.1 and 1.2. Each gets the answer that the package
// gives, with its status, code and detail, and the line names the
// operation; a request that passes reaches the backend byte by byte, and its
// headers, content-length among them, pass unchanged (criteria 6 to 10 and
// 19).
func TestTables(t *testing.T) {
	dirs, err := filepath.Glob(tables + "/*")
	if err != nil || len(dirs) < 6 {
		t.Fatalf("tables: %v %v", dirs, err)
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			t.Parallel()
			files := filesWith(t, dir)
			loads, byLoad := readRequests(t, filepath.Join(dir, "requests.txt"))
			if len(loads) == 0 || len(byLoad[loads[0]]) == 0 {
				t.Fatal("no requests")
			}
			for _, name := range loads {
				for _, r := range byLoad[name] {
					got, err := proctest.Do(service(files), proctest.Call{
						Config: configOf(name, "reject", r.rules), MaxRequestBytes: 64 << 20, TimeoutMs: 60_000,
						Method: r.method, Path: r.path, Headers: r.headers, Body: r.body,
					})
					if err != nil {
						t.Errorf("requests.txt:%d %s: %v", r.line, r.title, err)
						continue
					}
					if v := verdictOf(t, got); v != r.want {
						t.Errorf("requests.txt:%d %s:\n got %s\nwant %s", r.line, r.title, v, r.want)
					}
					if got.Status == 0 && !bytes.Equal(got.Passed, r.body) {
						t.Errorf("requests.txt:%d %s: the body changed", r.line, r.title)
					}
				}
			}
		})
	}
}

// TestConfigure checks that the configuration is read strictly (spec 010,
// rules, Strict) and that a refusal has a fixed text, which quotes nothing
// of it.
func TestConfigure(t *testing.T) {
	m := logtest.Marker
	every := wsdl.Options{AllowCharsetMissing: true, AllowEncryptedHeader: true, AllowSchemaLocation: true, AllowTargetAction: true, RejectWSDLRequests: true}
	for _, c := range []struct {
		config string
		want   instance
	}{
		{`{"spec":"s"}`, instance{spec: "s"}},
		{`{"spec":"s","mode":"reject"}`, instance{spec: "s"}},
		{`{"spec":"s","mode":"report"}`, instance{spec: "s", report: true}},
		{`{"spec":"s","rules":{}}`, instance{spec: "s"}},
		{`{"spec":"s","rules":{"charsetMissing":"reject","encryptedHeader":"reject","schemaLocation":"reject","targetAction":"reject","wsdlRequests":"allow"}}`, instance{spec: "s"}},
		{`{"spec":"s","rules":{"charsetMissing":"allow"}}`, instance{spec: "s", opts: wsdl.Options{AllowCharsetMissing: true}}},
		{`{"spec":"s","rules":{"encryptedHeader":"allow"}}`, instance{spec: "s", opts: wsdl.Options{AllowEncryptedHeader: true}}},
		{`{"spec":"s","rules":{"schemaLocation":"allow"}}`, instance{spec: "s", opts: wsdl.Options{AllowSchemaLocation: true}}},
		{`{"spec":"s","rules":{"targetAction":"allow"}}`, instance{spec: "s", opts: wsdl.Options{AllowTargetAction: true}}},
		{`{"spec":"s","rules":{"wsdlRequests":"reject"}}`, instance{spec: "s", opts: wsdl.Options{RejectWSDLRequests: true}}},
		{`{"spec":"s","mode":"report","rules":` + otherSwitches + `}`, instance{spec: "s", report: true, opts: every}},
		{` { "rules" : { "wsdlRequests" : "reject" } , "spec" : "s" } `, instance{spec: "s", opts: wsdl.Options{RejectWSDLRequests: true}}},
		{`{"spec":"s","rules":{"targetAction":"\u0061llow"}}`, instance{spec: "s", opts: wsdl.Options{AllowTargetAction: true}}},
	} {
		got, err := configure(&policylog.Document{Config: json.RawMessage(c.config)})
		i, ok := got.(*instance)
		if err != nil || !ok || *i != c.want {
			t.Errorf("%s: %+v, %v", c.config, got, err)
			continue
		}
		if i.DocumentPath() != i.spec || i.Report() != i.report {
			t.Errorf("%s: the path %q and report %v", c.config, i.DocumentPath(), i.Report())
		}
	}
	const (
		object = "the configuration must be an object with spec, mode and rules only"
		noSpec = "the configuration names no document in spec"
		mode   = "mode must be reject or report"
		rules  = "rules must be an object with charsetMissing, encryptedHeader, schemaLocation, targetAction and wsdlRequests only"
	)
	for _, c := range []struct{ config, want string }{
		{`{"spec":"s","` + m + `":"1"}`, object},
		{`{"spec":"s","Mode":"report"}`, object},
		{`{"spec":"s","mode":"report","mode":"reject"}`, object},
		{`{"spec":"s","spec":"` + m + `"}`, object},
		{`{"spec":"s"} {}`, object},
		{`{"spec":"s"},`, object},
		{`{"spec":"` + m, object},
		{`{"spec":"\ud800` + m + `"}`, object},
		{"{\"spec\":\"\xff" + m + "\"}", object},
		{`[]`, object},
		{`"` + m + `"`, object},
		{`null`, noSpec},
		{`{}`, noSpec},
		{`{"spec":""}`, noSpec},
		{`{"spec":1}`, noSpec},
		{`{"spec":null}`, noSpec},
		{`{"spec":["s"]}`, noSpec},
		{`{"spec":"s","mode":"` + m + `"}`, mode},
		{`{"spec":"s","mode":"Report"}`, mode},
		{`{"spec":"s","mode":" reject"}`, mode},
		{`{"spec":"s","mode":null}`, mode},
		{`{"spec":"s","mode":true}`, mode},
		{`{"spec":"s","mode":""}`, mode},
		{`{"spec":"s","rules":null}`, rules},
		{`{"spec":"s","rules":[]}`, rules},
		{`{"spec":"s","rules":"allow"}`, rules},
		{`{"spec":"s","rules":1}`, rules},
		{`{"spec":"s","rules":{"` + m + `":"allow"}}`, rules},
		{`{"spec":"s","rules":{"WSDLRequests":"reject"}}`, rules},
		{`{"spec":"s","rules":{"alias":"allow"}}`, rules},
		{`{"spec":"s","rules":{"wsdlRequests":"reject","wsdlRequests":"allow"}}`, object},
		{`{"spec":"s","rules":{"targetAction":"yes"}}`, "rules.targetAction must be allow or reject"},
		{`{"spec":"s","rules":{"targetAction":"` + m + `"}}`, "rules.targetAction must be allow or reject"},
		{`{"spec":"s","rules":{"targetAction":true}}`, "rules.targetAction must be allow or reject"},
		{`{"spec":"s","rules":{"targetAction":null}}`, "rules.targetAction must be allow or reject"},
		{`{"spec":"s","rules":{"targetAction":"Allow"}}`, "rules.targetAction must be allow or reject"},
		{`{"spec":"s","rules":{"targetAction":""}}`, "rules.targetAction must be allow or reject"},
		{`{"spec":"s","rules":{"charsetMissing":null}}`, "rules.charsetMissing must be allow or reject"},
		{`{"spec":"s","rules":{"encryptedHeader":1}}`, "rules.encryptedHeader must be allow or reject"},
		{`{"spec":"s","rules":{"schemaLocation":["allow"]}}`, "rules.schemaLocation must be allow or reject"},
		{`{"spec":"s","rules":{"wsdlRequests":"ALLOW"}}`, "rules.wsdlRequests must be allow or reject"},
		{`{"spec":"s","rules":{"wsdlRequests":{}}}`, "rules.wsdlRequests must be allow or reject"},
		// The option that rules replaced is unknown now, and so are the
		// options of the other validator.
		{`{"spec":"s","wsdlRequests":"allow"}`, object},
		{`{"spec":"s","wsdlRequests":"reject"}`, object},
		{`{"spec":"s","basePath":"/"}`, object},
		{`{"spec":"s","targetAction":"allow"}`, object},
	} {
		got, err := configure(&policylog.Document{Config: json.RawMessage(c.config)})
		if err == nil || err.Error() != c.want || got != nil {
			t.Errorf("%s: %v, %v, want %s", c.config, got, err, c.want)
		}
	}
}

// xmlMarker is the marker of the log test as the text of an element.
const xmlMarker = "MARKER&lt;7f3a&gt;"

// TestLogTest runs the log test of spec 003 with the service as main runs
// it, for every result (criterion 20). The marker of the log test stands in
// values, names and the configuration; no line may hold it.
func TestLogTest(t *testing.T) {
	files := filesWith(t, filepath.Join(tables, "shipments"))
	if err := writeIn(files, other, "svc.wsdl", []byte("<!DOCTYPE definitions>\n<definitions xmlns=\"http://schemas.xmlsoap.org/wsdl/\"/>\n")); err != nil {
		t.Fatal(err)
	}
	reject, report := configOf("svc.wsdl", "reject", `{}`), configOf("svc.wsdl", "report", `{}`)
	rejectWSDL, allowTarget := configOf("svc.wsdl", "reject", `{"wsdlRequests":"reject"}`), configOf("svc.wsdl", "reject", `{"targetAction":"allow"}`)
	allowAll := configOf("svc.wsdl", "reject", otherSwitches)
	m := logtest.Marker
	broken := `{"spec":"` + extproc.FilesDir + `billing/` + other + `/svc.wsdl"}`
	env := func(body string) string { return envelope(11, shopNS, "", body) }
	valid := env(`<t:listShipments><t:from>2026-12-28</t:from><t:note>` + xmlMarker + `</t:note></t:listShipments>`)
	bad := env(`<t:getShipment><t:id>` + xmlMarker + `</t:id></t:getShipment>`)
	large := env(`<t:listShipments><t:from>2026-12-28</t:from><t:note>` + strings.Repeat(xmlMarker, 1<<20/len(xmlMarker)) + `</t:note></t:listShipments>`)
	deep := env(strings.Repeat("<t:getShipment>", 101) + strings.Repeat("</t:getShipment>", 101))
	soap := map[string]string{"content-type": "text/xml; charset=utf-8"}
	with := func(h map[string]string) map[string]string {
		out := map[string]string{"content-type": "text/xml; charset=utf-8"}
		maps.Copy(out, h)
		return out
	}
	mtom := with(map[string]string{"content-type": `multipart/related; type="application/xop+xml"; boundary=b; start-info="text/xml"`})
	mtomBody := "--b\r\nContent-Type: application/xop+xml; type=\"text/xml\"\r\n\r\n" + valid + "\r\n--b\r\nContent-ID: <MARKERx7f3a>\r\n\r\n" + logtest.Marker + "\r\n--b--\r\n"
	proctest.Check(t, service(files), []policylog.Result{policylog.Passed, policylog.Rejected, policylog.Reported, policylog.Unchecked, policylog.Failed}, []logtest.Case{
		{Name: "passed", Config: reject, Headers: soap, Body: valid, Want: policylog.Pass("", nil)},
		{Name: "passed with the action", Config: reject, Headers: with(map[string]string{"soapaction": `"urn:shop:list"`}), Body: valid, Want: policylog.Pass("", nil)},
		{Name: "a GET for the WSDL", Config: reject, Headers: map[string]string{":method": "GET", ":path": "/shop?wsdl"}, Want: policylog.Pass("", nil)},
		{Name: "a value against the schemas", Config: reject, Headers: soap, Body: bad, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "an element of no operation", Config: reject, Headers: soap, Body: env(`<t:MARKERx7f3a/>`), Want: policylog.Reject(400, "operation_not_found", "", nil)},
		{Name: "the action of another operation", Config: reject, Headers: with(map[string]string{"soapaction": `"urn:shop/ping"`}), Body: valid, Want: policylog.Reject(400, "action_mismatch", "", nil)},
		{Name: "another method", Config: reject, Headers: with(map[string]string{":method": "PUT"}), Body: valid, Want: policylog.Reject(405, "method_not_allowed", "", nil)},
		{Name: "another media type", Config: reject, Headers: map[string]string{"content-type": "text/plain"}, Body: valid, Want: policylog.Reject(415, "media_type_unsupported", "", nil)},
		{Name: "an attachment that nothing refers to", Config: reject, Headers: mtom, Body: mtomBody, Want: policylog.Reject(400, "attachment_invalid", "", nil)},
		{Name: "too deep", Config: reject, Headers: soap, Body: deep, Want: policylog.Reject(400, "request_too_complex", "", nil)},
		{Name: "too large", Config: reject, Headers: soap, Body: large, Want: policylog.Reject(413, "request_too_large", "", nil)},
		{Name: "reported", Config: report, Headers: soap, Body: bad, Want: policylog.Verdict{Result: policylog.Reported, Code: "request_invalid"}},
		{Name: "unchecked", Config: report, Headers: soap, Body: large, Want: policylog.Verdict{Result: policylog.Unchecked}},
		{Name: "a document that cannot be loaded", Config: broken, Headers: soap, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "a document that cannot be loaded, with onFailure allow", Config: broken, Headers: soap, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectPassed, OnFailure: "allow"},
		{Name: "a refused mode", Config: `{"spec":"` + pathOf("svc.wsdl") + `","mode":"MARKERx7f3a"}`, Headers: soap, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "an unknown option", Config: `{"spec":"` + pathOf("svc.wsdl") + `","MARKERx7f3a":"1"}`, Headers: soap, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "a path of another form", Config: `{"spec":"` + extproc.FilesDir + `MARKERx7f3a/svc.wsdl"}`, Headers: soap, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		// The switches of rules.
		{Name: "a GET for the WSDL, refused", Config: rejectWSDL, Headers: map[string]string{":method": "GET", ":path": "/shop?wsdl&" + m}, Want: policylog.Reject(405, "method_not_allowed", "", nil)},
		{Name: "a GET for the WSDL whose path names an operation", Config: reject, Headers: map[string]string{":method": "GET", ":path": "/shop/ping?wsdl&" + m}, Want: policylog.Reject(405, "method_not_allowed", "", nil)},
		{Name: "a GET for the WSDL whose path names an operation, allowed", Config: allowTarget, Headers: map[string]string{":method": "GET", ":path": "/shop/ping?wsdl&" + m}, Want: policylog.Pass("", nil)},
		{Name: "a GET for the WSDL whose path names an operation, with every switch away from its default", Config: allowAll, Headers: map[string]string{":method": "GET", ":path": "/shop/ping?wsdl&" + m}, Want: policylog.Reject(405, "method_not_allowed", "", nil)},
		{Name: "a path that names another operation", Config: reject, Headers: with(map[string]string{":path": "/shop/ping?" + m}), Body: valid, Want: policylog.Reject(400, "action_mismatch", "", nil)},
		{Name: "a path that names another operation, allowed", Config: allowAll, Headers: with(map[string]string{":path": "/shop/ping?" + m}), Body: valid, Want: policylog.Pass("", nil)},
		{Name: "no charset", Config: reject, Headers: with(map[string]string{"content-type": "text/xml"}), Body: env(`<t:listShipments><t:from>2026-12-28</t:from><t:note>` + xmlMarker + "\u00e4</t:note></t:listShipments>"), Want: policylog.Reject(415, "media_type_unsupported", "", nil)},
		{Name: "no charset, allowed", Config: allowAll, Headers: with(map[string]string{"content-type": "text/xml"}), Body: env(`<t:listShipments><t:from>2026-12-28</t:from><t:note>` + xmlMarker + "\u00e4</t:note></t:listShipments>"), Want: policylog.Pass("", nil)},
		{Name: "an encrypted header block", Config: reject, Headers: soap, Body: envelope(11, shopNS, `<h:EncryptedHeader xmlns:h="http://docs.oasis-open.org/wss/oasis-wss-wssecurity-secext-1.1.xsd">`+xmlMarker+`</h:EncryptedHeader>`, `<t:listShipments><t:from>2026-12-28</t:from></t:listShipments>`), Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "an encrypted header block, allowed", Config: allowAll, Headers: soap, Body: envelope(11, shopNS, `<h:EncryptedHeader xmlns:h="http://docs.oasis-open.org/wss/oasis-wss-wssecurity-secext-1.1.xsd">`+xmlMarker+`</h:EncryptedHeader>`, `<t:listShipments><t:from>2026-12-28</t:from></t:listShipments>`), Want: policylog.Pass("", nil)},
		{Name: "a schema hint", Config: reject, Headers: soap, Body: env(`<t:listShipments xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:schemaLocation="urn:shop MARKERx7f3a.xsd"><t:from>2026-12-28</t:from></t:listShipments>`), Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "a schema hint, allowed", Config: allowAll, Headers: soap, Body: env(`<t:listShipments xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:schemaLocation="urn:shop MARKERx7f3a.xsd"><t:from>2026-12-28</t:from></t:listShipments>`), Want: policylog.Pass("", nil)},
		{Name: "a refused switch", Config: `{"spec":"` + pathOf("svc.wsdl") + `","rules":{"targetAction":"MARKERx7f3a"}}`, Headers: soap, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "a switch that is null", Config: `{"spec":"` + pathOf("svc.wsdl") + `","rules":{"wsdlRequests":null}}`, Headers: soap, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "an unknown switch", Config: `{"spec":"` + pathOf("svc.wsdl") + `","rules":{"MARKERx7f3a":"allow"}}`, Headers: soap, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "rules that are null", Config: `{"spec":"` + pathOf("svc.wsdl") + `","rules":null}`, Headers: soap, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "the old option", Config: `{"spec":"` + pathOf("svc.wsdl") + `","wsdlRequests":"allow"}`, Headers: soap, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
	})
}

// TestLogRules checks that the line of report mode names the rule of each
// switch, also for a 405 and a 415 (spec 010, rules, The rule in report
// mode), so that a team sees which rules its clients break.
func TestLogRules(t *testing.T) {
	files := filesWith(t, filepath.Join(tables, "shipments"))
	config, rejectWSDL := configOf("svc.wsdl", "report", `{}`), configOf("svc.wsdl", "report", `{"wsdlRequests":"reject"}`)
	list := `<t:listShipments><t:from>2026-12-28</t:from></t:listShipments>`
	beyond := envelope(11, shopNS, "", `<t:listShipments><t:from>2026-12-28</t:from><t:note>`+"\u00e4"+`</t:note></t:listShipments>`)
	root := "--b\r\nContent-Type: application/xop+xml; type=\"text/xml\"\r\n\r\n" + beyond + "\r\n--b--\r\n"
	xenc := envelope(11, shopNS+` xmlns:xenc="http://www.w3.org/2001/04/xmlenc#"`, `<xenc:EncryptedData/>`, list)
	hint := envelope(11, shopNS+` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"`, "", `<t:listShipments xsi:noNamespaceSchemaLocation="x.xsd"><t:from>2026-12-28</t:from></t:listShipments>`)
	soap := func(path, contentType, body string) proctest.Call {
		return proctest.Call{Path: path, Headers: []extproc.Header{{Name: "content-type", Value: contentType}}, Body: []byte(body)}
	}
	for _, c := range []struct {
		name, config string
		call         proctest.Call
		want         string
	}{
		{"a GET for the WSDL", rejectWSDL, proctest.Call{Method: "GET", Path: "/shop?wsdl"}, `{"in":"path","rule":"wsdlRequests"}`},
		{"a GET for the WSDL whose path names an operation", config, proctest.Call{Method: "GET", Path: "/shop/ping?wsdl"}, `{"in":"path","rule":"targetAction"}`},
		{"a path that names another operation", config, soap("/shop/ping", "text/xml; charset=utf-8", envelope(11, shopNS, "", list)), `{"in":"path","rule":"targetAction"}`},
		{"no charset", config, soap("/shop", "text/xml", beyond), `{"in":"header","at":"Content-Type","rule":"charsetMissing"}`},
		{"no charset in the root part", config, soap("/shop", `multipart/related; type="application/xop+xml"; boundary=b`, root), `{"in":"part","at":"1","rule":"charsetMissing"}`},
		{"an encrypted header block", config, soap("/shop", "text/xml; charset=utf-8", xenc), `{"in":"message","at":"/Envelope/Header","rule":"encryptedHeader"}`},
		{"a schema hint", config, soap("/shop", "text/xml; charset=utf-8", hint), `{"in":"message","at":"/Envelope/Body/listShipments","rule":"schemaLocation"}`},
		// The rules without a switch.
		{"a GET for the WSDL with a body", config, proctest.Call{Method: "GET", Path: "/shop?wsdl", Headers: []extproc.Header{{Name: "content-type", Value: "text/xml; charset=utf-8"}}, Body: []byte(envelope(11, shopNS, "", list))}, `{"in":"path","rule":"wsdlBody"}`},
		{"a REST type of Axis2", config, soap("/shop", `text/xml; charset=utf-8; action="application/xml"`, envelope(11, shopNS, "", list)), `{"in":"header","at":"Content-Type","rule":"restType"}`},
	} {
		c.call.Config = c.config
		got, err := proctest.Do(service(files), c.call)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got.Status != 0 {
			t.Errorf("%s: status %d in report mode", c.name, got.Status)
		}
		found := false
		for _, l := range bytes.Split(got.Lines, []byte("\n")) {
			var line struct {
				Result string `json:"result"`
				Data   struct {
					Violations []json.RawMessage `json:"violations"`
				} `json:"data"`
			}
			if json.Unmarshal(l, &line) != nil || line.Result != string(policylog.Reported) {
				continue
			}
			found = len(line.Data.Violations) == 1 && string(line.Data.Violations[0]) == c.want
		}
		if !found {
			t.Errorf("%s: no reported line with the violation %s:\n%s", c.name, c.want, got.Lines)
		}
	}
}

// envelope is a SOAP envelope of a version with the namespace declarations
// decls on it.
func envelope(v int, decls, header, body string) string {
	ns := nsEnvelope11
	if v == 12 {
		ns = nsEnvelope12
	}
	if header != "" {
		header = "<s:Header>" + header + "</s:Header>"
	}
	return `<s:Envelope xmlns:s="` + ns + `"` + decls + `>` + header + `<s:Body>` + body + `</s:Body></s:Envelope>`
}

// mediaType is the media type of a version.
func mediaType(v int) string {
	if v == 12 {
		return "application/soap+xml; charset=utf-8"
	}
	return "text/xml; charset=utf-8"
}

// The parts of an MTOM message: the boundary, the root with its Content-ID,
// and a part p1@x.
const (
	boundary = "part-boundary"
	rootPart = "--" + boundary + "\r\nContent-Type: application/xop+xml; charset=UTF-8; type=\"%s\"\r\nContent-Transfer-Encoding: binary\r\nContent-ID: <root@x>\r\n\r\n"
	dataPart = "\r\n--" + boundary + "\r\nContent-Type: application/octet-stream\r\nContent-Transfer-Encoding: binary\r\nContent-ID: <p1@x>\r\n\r\n"
)

// mtomCall is an MTOM message of a version for /up with an envelope and,
// unless data is nil, the part p1@x.
func mtomCall(v int, env string, data []byte) proctest.Call {
	t := "text/xml"
	if v == 12 {
		t = "application/soap+xml"
	}
	body := fmt.Sprintf(rootPart, t) + env
	if data != nil {
		body += dataPart + string(data)
	}
	body += "\r\n--" + boundary + "--\r\n"
	ct := `multipart/related; type="application/xop+xml"; boundary=` + boundary + `; start="<root@x>"; start-info="` + t + `"`
	return proctest.Call{Path: "/up", Headers: []extproc.Header{{Name: "content-type", Value: ct}, {Name: "soapaction", Value: `"urn:up/upload"`}}, Body: []byte(body)}
}

// soapCall is a message of a version without MTOM.
func soapCall(v int, path, env string, headers ...extproc.Header) proctest.Call {
	return proctest.Call{Path: path, Headers: append([]extproc.Header{{Name: "content-type", Value: mediaType(v)}}, headers...), Body: []byte(env)}
}

// The namespaces that the messages of the tests declare.
const (
	shopNS = ` xmlns:t="urn:shop"`
	upNS   = ` xmlns:t="urn:up" xmlns:xop="http://www.w3.org/2004/08/xop/include"`
	wssNS  = ` xmlns:wsse="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd" xmlns:wsu="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd" xmlns:ds="http://www.w3.org/2000/09/xmldsig#" xmlns:a="http://www.w3.org/2005/08/addressing"`
)

// signed is a message signed as WS-Security signs it: wsu:Id on the parts
// that the signature names, mustUnderstand on every header block. The
// check leaves these attributes out of pass 2, and the backend must get the
// bytes that the signature covers.
const signed = `<s:Header>
<a:Action s:mustUnderstand="1" wsu:Id="A-1">urn:shop/getShipment</a:Action>
<a:MessageID wsu:Id="M-1">urn:uuid:5f1a9b7c-0000-4b8e-9c1d-2f0e3a4b5c6d</a:MessageID>
<t:ctx s:mustUnderstand="1" wsu:Id="C-1"><t:user>u</t:user></t:ctx>
<wsse:Security s:mustUnderstand="1">
<wsu:Timestamp wsu:Id="TS-1"><wsu:Created>2026-12-28T10:00:00Z</wsu:Created><wsu:Expires>2026-12-28T10:05:00Z</wsu:Expires></wsu:Timestamp>
<ds:Signature Id="SIG-1"><ds:SignedInfo><ds:CanonicalizationMethod Algorithm="http://www.w3.org/2001/10/xml-exc-c14n#"/><ds:SignatureMethod Algorithm="http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"/><ds:Reference URI="#Body-1"><ds:Transforms><ds:Transform Algorithm="http://www.w3.org/2001/10/xml-exc-c14n#"/></ds:Transforms><ds:DigestMethod Algorithm="http://www.w3.org/2001/04/xmlenc#sha256"/><ds:DigestValue>AAAA</ds:DigestValue></ds:Reference></ds:SignedInfo><ds:SignatureValue>AAAA</ds:SignatureValue></ds:Signature>
</wsse:Security>
</s:Header>`

// TestCriteria sends the messages of criteria 6, 7 and 8 through the
// library for SOAP 1.1 and 1.2. A message that passes reaches the backend
// byte by byte, and its headers pass unchanged, so it keeps its
// content-length: Do fails on any change of the headers.
func TestCriteria(t *testing.T) {
	files := filesWith(t, filepath.Join(tables, "shipments"))
	up, err := os.ReadFile(filepath.Join(tables, "mtom", "svc.wsdl"))
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFile(files, "up.wsdl", up); err != nil {
		t.Fatal(err)
	}
	binary := []byte("\x00\xff\r\n--\r\n\x7f\x80") // 10 bytes
	for _, v := range []int{11, 12} {
		shop := func(header, body string, headers ...extproc.Header) proctest.Call {
			return soapCall(v, "/shop", envelope(v, shopNS+wssNS, header, body), headers...)
		}
		upload := func(data []byte) proctest.Call {
			return mtomCall(v, envelope(v, upNS, "", `<t:upload><t:name>a</t:name><t:data><xop:Include href="cid:p1@x"/></t:data></t:upload>`), data)
		}
		valid := `<t:getShipment priority="1"><t:id>A1</t:id><t:carrier>DHL</t:carrier><t:weight>1.5</t:weight></t:getShipment>`
		action := extproc.Header{Name: "soapaction", Value: `"urn:shop/getShipment"`}
		for _, c := range []struct {
			name, doc string
			call      proctest.Call
			want      string
		}{
			{"6: a valid message", "svc.wsdl", shop("", valid, action), "pass @ Shipments/getShipment"},
			{"6: an unknown element in Body", "svc.wsdl", shop("", `<t:getShipment><t:id>A1</t:id><t:other/></t:getShipment>`), "request_invalid 400 /Envelope/Body/getShipment: element @ Shipments/getShipment"},
			{"6: a second element in Body", "svc.wsdl", shop("", valid+valid), "request_invalid 400 /Envelope/Body: element @ Shipments/getShipment"},
			{"6: an invalid value", "svc.wsdl", shop("", `<t:getShipment><t:id>a1</t:id></t:getShipment>`), "request_invalid 400 /Envelope/Body/getShipment/id: facet @ Shipments/getShipment"},
			{"6: an unknown operation", "svc.wsdl", shop("", `<t:cancelShipment/>`), "operation_not_found 400 -"},
			{"6: the SOAPAction of another operation", "svc.wsdl", shop("", valid, extproc.Header{Name: "soapaction", Value: `"urn:shop/ping"`}), "action_mismatch 400 header SOAPAction: action"},
			{"7: wsse:Security with mustUnderstand", "svc.wsdl", shop(`<wsse:Security s:mustUnderstand="1"/>`, valid), "pass @ Shipments/getShipment"},
			{"7: a declared header block with mustUnderstand", "svc.wsdl", shop(`<t:ctx s:mustUnderstand="1"><t:user>u</t:user></t:ctx>`, valid), "pass @ Shipments/getShipment"},
			{"7: a declared header block with wrong content", "svc.wsdl", shop(`<t:ctx s:mustUnderstand="1"><t:name>u</t:name></t:ctx>`, valid), "request_invalid 400 /Envelope/Header/ctx: element @ Shipments/getShipment"},
			{"a signed message with attributes the check leaves out", "svc.wsdl", soapCall(v, "/shop", strings.Replace(envelope(v, shopNS+wssNS, "", `<t:getShipment wsu:Id="P-1"><t:id>A1</t:id></t:getShipment>`), "<s:Body>", signed+`<s:Body wsu:Id="Body-1">`, 1), action), "pass @ Shipments/getShipment"},
			{"8: an MTOM message with a binary attachment", "up.wsdl", upload(binary), "pass @ Uploads/upload"},
			{"8: 11 bytes for maxLength 10", "up.wsdl", upload(append(binary, 'x')), "request_invalid 400 /Envelope/Body/upload/data: facet @ Uploads/upload"},
			{"8: a reference to no part", "up.wsdl", upload(nil), "attachment_invalid 400 /Envelope/Body/upload/data: href @ Uploads/upload"},
		} {
			t.Run(fmt.Sprintf("%s (SOAP %d)", c.name, v), func(t *testing.T) {
				c.call.Config = configOf(c.doc, "reject", `{}`)
				got, err := proctest.Do(service(files), c.call)
				if err != nil {
					t.Fatal(err)
				}
				if v := verdictOf(t, got); v != c.want {
					t.Errorf("got %s\nwant %s", v, c.want)
				}
				if got.Status == 0 && !bytes.Equal(got.Passed, c.call.Body) {
					t.Error("the body changed")
				}
			})
		}
	}
}

// TestSteps checks that the steps of the check reach the lines at the level
// debug: the media type as the validator spells it, the elements of the
// envelope, the SOAP version, MTOM and the parts, and the time of each
// pass (spec 010, Logs and metrics). No step holds the marker of the
// request.
func TestSteps(t *testing.T) {
	files := filesWith(t, filepath.Join(tables, "mtom"))
	m := logtest.Marker
	valid := func(v int) string {
		return envelope(v, upNS, "", `<t:upload><t:name>a</t:name><t:data><xop:Include href="cid:p1@x"/></t:data></t:upload>`)
	}
	get := proctest.Call{Method: "GET", Path: "/up?wsdl"}
	charset := soapCall(11, "/up?"+m, valid(11))
	charset.Headers[0].Value = `Text/XML; charset="` + m + `"`
	for _, c := range []struct {
		name string
		call proctest.Call
		want map[string][]string // what the data of a step holds, by its message, as JSON
		none []string            // the messages of steps that the request does not write
	}{
		{"SOAP 1.1", mtomCall(11, valid(11), []byte("0123456789")), map[string][]string{
			"matched the media type": {`{"mediaType":"multipart/related"}`}, "counted the elements": {`{"elements":6}`},
			"read the message": {`"version":"1.1"`, `"mtom":true`, `"parts":2`, `"edits":1`, `"longestToken":`}, "checked the schemas": {`"ms":`},
		}, nil},
		{"SOAP 1.2", soapCall(12, "/up", strings.Replace(valid(12), `<t:data><xop:Include href="cid:p1@x"/></t:data>`, "", 1)), map[string][]string{
			"matched the media type": {`{"mediaType":"application/soap+xml"}`}, "counted the elements": {`{"elements":4}`},
			"read the message": {`"version":"1.2"`, `"mtom":false`, `"parts":0`, `"edits":0`}, "checked the schemas": {`"ms":`},
		}, nil},
		{"a 415 of a charset still names the media type", charset, map[string][]string{
			"matched the media type": {`{"mediaType":"text/xml"}`},
		}, []string{"counted the elements", "read the message"}},
		{"a GET for the WSDL", get, map[string][]string{"wsdl request": {`{}`}}, []string{"matched the media type", "counted the elements"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.call.Config, c.call.LogLevel = configOf("svc.wsdl", "report", `{}`), policylog.Debug
			got, err := proctest.Do(service(files), c.call)
			if err != nil || got.Status != 0 {
				t.Fatalf("%+v, %v", got, err)
			}
			if bytes.Contains(got.Lines, []byte(m)) {
				t.Errorf("a line holds the marker:\n%s", got.Lines)
			}
			seen := map[string]string{}
			for raw := range bytes.Lines(got.Lines) {
				var l struct {
					Event, Message string
					Data           json.RawMessage
				}
				if json.Unmarshal(raw, &l) == nil && l.Event == "policy_step" {
					seen[l.Message] = string(l.Data)
				}
			}
			for message, parts := range c.want {
				for _, part := range parts {
					if !strings.Contains(seen[message], part) {
						t.Errorf("the step %q has %s, want %s in it", message, seen[message], part)
					}
				}
			}
			for _, message := range c.none {
				if _, ok := seen[message]; ok {
					t.Errorf("a step %q", message)
				}
			}
		})
	}
}

// TestCostReserved checks that the library reserves what Cost returns. An
// attachment of 27 MiB needs 5 times its bytes, more than the share of the
// checks, a quarter of the 512 MiB of proctest: the request is
// request_too_complex before it is checked (spec 010, Memory).
func TestCostReserved(t *testing.T) {
	files := filesWith(t, filepath.Join(tables, "mtom"))
	data := bytes.Repeat([]byte("0123456789abcdef"), 27<<20/16)
	c := mtomCall(11, envelope(11, upNS, "", `<t:upload><t:name>a</t:name><t:blob><xop:Include href="cid:p1@x"/></t:blob></t:upload>`), data)
	c.Config, c.MaxRequestBytes, c.TimeoutMs = configOf("svc.wsdl", "reject", `{}`), 64<<20, 60_000
	got, err := proctest.Do(service(files), c)
	if err != nil {
		t.Fatal(err)
	}
	if v := verdictOf(t, got); v != "request_too_complex 400 -" {
		t.Errorf("got %s", v)
	}
}

// including is a WSDL whose schema includes a schema file.
func including(location string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<definitions xmlns="http://schemas.xmlsoap.org/wsdl/"
    xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/"
    xmlns:xs="http://www.w3.org/2001/XMLSchema"
    xmlns:tns="urn:t" targetNamespace="urn:t">
  <types>
    <xs:schema targetNamespace="urn:t" elementFormDefault="qualified">
      <xs:include schemaLocation="` + location + `"/>
    </xs:schema>
  </types>
  <message name="Ping"><part name="body" element="tns:ping"/></message>
  <portType name="Pings"><operation name="ping"><input message="tns:Ping"/></operation></portType>
  <binding name="PingsSoap" type="tns:Pings">
    <soap:binding transport="http://schemas.xmlsoap.org/soap/http" style="document"/>
    <operation name="ping"><soap:operation soapAction="urn:t/ping"/><input><soap:body use="literal"/></input></operation>
  </binding>
</definitions>
`
}

// includeLine is the line of the xs:include in including.
const includeLine = 8

const pingSchema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t" elementFormDefault="qualified"><xs:element name="ping" type="xs:string"/></xs:schema>`

var ping = envelope(11, ` xmlns:t="urn:t"`, "", `<t:ping>a</t:ping>`)

// failedLoad sends a message for the document of files and checks that it
// fails with policy_unavailable, after a line document_failed that names
// the file and the line of the cause and holds the text want.
func failedLoad(t *testing.T, files, want string) {
	t.Helper()
	c := soapCall(11, "/ping", ping)
	c.Config = configOf("svc.wsdl", "reject", `{}`)
	got, err := proctest.Do(service(files), c)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != 503 || got.Code != "policy_unavailable" {
		t.Errorf("the answer is %d %s", got.Status, got.Code)
	}
	for _, l := range linesOf(t, got.Lines) {
		if l.Event != "document_failed" {
			continue
		}
		if l.Data["file"] != "svc.wsdl" || l.Data["line"] != float64(includeLine) || !strings.Contains(l.Message, want) {
			t.Errorf("the line is %+v, want svc.wsdl:%d and %q", l, includeLine, want)
		}
		return
	}
	t.Errorf("no line document_failed:\n%s", got.Lines)
}

// TestOutOfTheDirectory checks that an xs:include out of the @<digest>
// directory fails the load, also if the file exists, through the file
// system that the library gives the loader (criterion 23).
func TestOutOfTheDirectory(t *testing.T) {
	for _, location := range []string{"../" + other + "/types.xsd", "%2e%2e/" + other + "/types.xsd", extproc.FilesDir + "billing/" + other + "/types.xsd", "file:///etc/hosts"} {
		t.Run(location, func(t *testing.T) {
			files := t.TempDir()
			if err := writeFile(files, "svc.wsdl", []byte(including(location))); err != nil {
				t.Fatal(err)
			}
			if err := writeIn(files, other, "types.xsd", []byte(pingSchema)); err != nil {
				t.Fatal(err)
			}
			failedLoad(t, files, location)
		})
	}
	// The same document loads with the schema in its directory.
	files := t.TempDir()
	for _, f := range []struct{ name, data string }{{"svc.wsdl", including("types.xsd")}, {"types.xsd", pingSchema}} {
		if err := writeFile(files, f.name, []byte(f.data)); err != nil {
			t.Fatal(err)
		}
	}
	c := soapCall(11, "/ping", ping)
	c.Config = configOf("svc.wsdl", "reject", `{}`)
	if got, err := proctest.Do(service(files), c); err != nil || verdictOf(t, got) != "pass @ Pings/ping" {
		t.Errorf("the schema in the directory: %+v, %v", got, err)
	}
}

// TestWithoutDocument checks an instance whose request has no WSDL
// document: Cost reserves nothing, and Check fails.
func TestWithoutDocument(t *testing.T) {
	i := &instance{spec: pathOf("svc.wsdl")}
	for _, d := range []extproc.Document{nil, otherDocument{}} {
		r := &extproc.Request{Method: "POST", Body: []byte(ping), Document: d}
		if n, v := i.Cost(r); n != 0 || v != nil {
			t.Errorf("%T: Cost %d, %v", d, n, v)
		}
		if o, err := i.Check(t.Context(), r); err == nil || err.Error() != "no document" || len(o.Violations) != 0 {
			t.Errorf("%T: Check %+v, %v", d, o, err)
		}
	}
}

// TestCheckEnded checks that a check that cannot end, here because its
// context is done, is an error and no outcome: the library then answers
// policy_unavailable, never a pass.
func TestCheckEnded(t *testing.T) {
	dir, err := os.OpenRoot(filepath.Join(tables, "shipments"))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	d, err := wsdl.Load(dir.FS(), "svc.wsdl")
	if err != nil {
		t.Fatal(err)
	}
	c := soapCall(11, "/shop", envelope(11, shopNS, "", `<t:getShipment><t:id>A1</t:id></t:getShipment>`))
	r := &extproc.Request{Method: "POST", Path: c.Path, Headers: c.Headers, Body: c.Body, Document: d}
	i := &instance{}
	if o, err := i.Check(t.Context(), r); err != nil || len(o.Violations) != 0 || o.Operation != "Shipments/getShipment" {
		t.Fatalf("the valid request: %+v, %v", o, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if o, err := i.Check(ctx, r); !errors.Is(err, context.Canceled) || len(o.Violations) != 0 {
		t.Errorf("an ended check: %+v, %v", o, err)
	}
}

// otherDocument is a document of another type.
type otherDocument struct{}

func (otherDocument) Version() string { return "1" }
func (otherDocument) Bytes() int64    { return 1 }

// TestLoader checks the loader: it knows a WSDL by its root, and a load that
// fails gives no document but an error with the place of its cause.
func TestLoader(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string]string{"svc.wsdl": including("types.xsd"), "types.xsd": pingSchema, "broken.wsdl": including("missing.xsd")} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	fsys := root.FS()
	if !(loader{}).Is(fsys, "svc.wsdl") || (loader{}).Is(fsys, "types.xsd") {
		t.Error("Is does not tell a WSDL from a schema")
	}
	if d, err := (loader{}).Load(fsys, "svc.wsdl"); err != nil || d == nil || d.Bytes() <= 0 || d.Version() != "" {
		t.Errorf("the valid document: %v, %v", d, err)
	}
	d, err := (loader{}).Load(fsys, "broken.wsdl")
	var p interface{ Position() (string, int) }
	if d != nil || !errors.As(err, &p) {
		t.Fatalf("the broken document: %v, %v", d, err)
	}
	if file, line := p.Position(); file != "broken.wsdl" || line != includeLine {
		t.Errorf("the place is %s:%d", file, line)
	}
}

// marker is a marker that is a valid XML name and URI: logtest.Marker is
// neither, so it could not stand in a name.
const marker = "MARKERx7f3a"

// TestMarker sends a marker in every place of a request that design 7.6
// lists, as SOAP 1.1 and 1.2, inline and with MTOM, and checks that no line
// and no detail holds it, at the level debug and in both modes (criterion
// 12). The requests end in many different verdicts, so they reach every
// stage of the check.
func TestMarker(t *testing.T) {
	files := filesWith(t, filepath.Join(tables, "mtom"))
	const m = marker
	children := []string{
		`<t:name>` + m + `</t:name>`,
		`<t:name><![CDATA[` + m + `]]></t:name>`,
		`<t:name><!--` + m + `--></t:name>`,
		`<t:name><?` + m + ` x?></t:name>`,
		`<t:name>a</t:name><t:` + m + `/>`,
		`<t:name>a</t:name><t:note><t:` + m + `/></t:note>`,
		`<t:name>a</t:name><x:` + m + ` xmlns:x="urn:` + m + `"/>`,
		`<t:name ` + m + `="1">a</t:name>`,
		`<t:name t:` + m + `="1">a</t:name>`,
		`<t:name t:a="` + m + `">a</t:name>`,
		`<t:name xmlns:` + m + `="urn:up"><` + m + `:x/></t:name>`,
		`<t:name xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="t:` + m + `">a</t:name>`,
		`<t:name xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:q="urn:` + m + `" xsi:type="q:x">a</t:name>`,
		`<t:name xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:schemaLocation="urn:up ` + m + `.xsd">a</t:name>`,
		`<t:name>a</t:name><t:data><xop:Include href="cid:` + m + `"/></t:data>`,
		`<t:name>a</t:name><t:data><xop:Include href="cid:%` + m + `"/></t:data>`,
		`<t:name>a</t:name><t:data><xop:Include href="` + m + `:x"/></t:data>`,
		`<t:name>a</t:name><t:data><xop:Include href="cid:p1@x"><x:` + m + ` xmlns:x="urn:x"/></xop:Include></t:data>`,
		`<t:name>a</t:name><t:data><xop:Include href="cid:p1@x" ` + m + `="1"/></t:data>`,
		`<t:name><xop:` + m + `/></t:name>`,
		`<t:name>a</t:name><t:data>` + m + `<xop:Include href="cid:p1@x"/></t:data>`,
		`<t:name>a</t:name><t:count>` + m + `</t:count>`,
		`<t:name>a</t:name><t:count>` + strings.Repeat(m, 1000) + `</t:count>`,
	}
	var calls []proctest.Call
	for _, v := range []int{11, 12} {
		upload := func(header, children string) string {
			return envelope(v, upNS, header, `<t:upload>`+children+`</t:upload>`)
		}
		valid := upload("", `<t:name>a</t:name><t:data><xop:Include href="cid:p1@x"/></t:data>`)
		envs := []string{
			`<!DOCTYPE ` + m + `>` + valid,
			`<?` + m + `?>` + valid,
			envelope(v, upNS, "", `<t:`+m+`/>`),
			envelope(v, ` xmlns:t="urn:`+m+`"`, "", `<t:upload/>`),
			envelope(v, upNS, "", `<xenc:EncryptedData xmlns:xenc="http://www.w3.org/2001/04/xmlenc#">`+m+`</xenc:EncryptedData>`),
			upload(`<x:`+m+` xmlns:x="urn:x" s:mustUnderstand="1" x:`+m+`="`+m+`">`+m+`</x:`+m+`>`, `<t:name>a</t:name>`),
			upload(`<x:h xmlns:x="urn:x"><x:`+m+`/></x:h>`, `<t:name>a</t:name>`),
			upload(`<a:Action xmlns:a="http://www.w3.org/2005/08/addressing">`+m+`</a:Action>`, `<t:name>a</t:name>`),
			upload(`<a:Action xmlns:a="http://www.w3.org/2005/08/addressing">urn:up/upload<a:`+m+`/></a:Action>`, `<t:name>a</t:name>`),
			upload(`<a:Action xmlns:a="http://schemas.xmlsoap.org/ws/2004/03/addressing">`+m+`</a:Action>`, `<t:name>a</t:name>`),
			upload(`<h:EncryptedHeader xmlns:h="http://docs.oasis-open.org/wss/oasis-wss-wssecurity-secext-1.1.xsd" h:`+m+`="1">`+m+`</h:EncryptedHeader>`, `<t:name>a</t:name>`),
			`<` + m + ` xmlns="` + nsEnvelope11 + `"/>`,
			`<s:Envelope xmlns:s="urn:` + m + `"/>`,
		}
		for _, c := range children {
			envs = append(envs, upload("", c))
		}
		for _, env := range envs {
			calls = append(calls, soapCall(v, "/up", env, extproc.Header{Name: "soapaction", Value: `"urn:up/upload"`}), mtomCall(v, env, []byte("0123456789")))
		}
		// A body beyond ASCII without a charset, inline and in the root
		// part.
		beyond := upload("", `<t:name>`+m+"\u00e4</t:name>")
		inline := soapCall(v, "/up", beyond)
		inline.Headers[0].Value, _ = strings.CutSuffix(inline.Headers[0].Value, "; charset=utf-8")
		root := mtomCall(v, beyond, nil)
		root.Body = bytes.Replace(root.Body, []byte("; charset=UTF-8"), nil, 1)
		calls = append(calls, inline, root)
		// A charset name in upper case, and charset= in a value.
		upper := soapCall(v, "/up", valid)
		upper.Headers[0].Value = strings.Replace(upper.Headers[0].Value, "charset=utf-8", "CHARSET="+m, 1)
		inValue := soapCall(v, "/up", valid)
		inValue.Headers[0].Value += `; action="urn:up/upload;charset=` + m + `"`
		calls = append(calls, upper, inValue)
		// The method, the path and the headers.
		for _, edit := range []func(c *proctest.Call){
			func(c *proctest.Call) { c.Method = m },
			func(c *proctest.Call) { c.Method = logtest.Marker },
			func(c *proctest.Call) { c.Path = "/" + m + "?" + m + "=" + logtest.Marker },
			func(c *proctest.Call) { c.Path = "/" + m + "/scan?" + logtest.Marker },
			func(c *proctest.Call) { c.Path = "/" + m + "/upload" },
			func(c *proctest.Call) { c.Path = "/" + m + "/scan/" + logtest.Marker + "/upload" },
			func(c *proctest.Call) { c.Path = "/" + m + "/urn:up:Uploads:scan" },
			func(c *proctest.Call) { c.Path = "/" + m + "?" + logtest.Marker + "=/scan?" + m },
			func(c *proctest.Call) {
				c.Method, c.Path, c.Body = "GET", "/"+m+"?wsdl&"+logtest.Marker+"=/urn:up:Uploads:scan", nil
			},
			func(c *proctest.Call) { c.Method, c.Path, c.Body = "GET", "/up?"+m, nil },
			func(c *proctest.Call) { c.Method, c.Path, c.Body = "GET", "/"+m+"/scan?wsdl&"+logtest.Marker, nil },
			func(c *proctest.Call) { c.Method, c.Path = "GET", "/up?wsdl&"+m },
			func(c *proctest.Call) {
				c.Headers = append(c.Headers, extproc.Header{Name: "content-encoding", Value: logtest.Marker})
			},
			func(c *proctest.Call) { c.Headers[1].Value = `"` + m + `"` },
			func(c *proctest.Call) { c.Headers[1].Value = logtest.Marker },
			func(c *proctest.Call) { c.Headers = append(c.Headers, extproc.Header{Name: "soapaction", Value: m}) },
			func(c *proctest.Call) {
				c.Headers = append(c.Headers, extproc.Header{Name: "content-type", Value: logtest.Marker})
			},
			func(c *proctest.Call) { c.Headers[0].Value = logtest.Marker },
			func(c *proctest.Call) { c.Headers[0].Value = m + "/" + m },
			func(c *proctest.Call) { c.Headers[0].Value += "; action=" + m },
			func(c *proctest.Call) { c.Headers[0].Value += "; action=\"" + logtest.Marker + "\"" },
			func(c *proctest.Call) { c.Headers[0].Value += "; charset=" + m },
			func(c *proctest.Call) { c.Headers[0].Value += "; " + m + "=1" },
			func(c *proctest.Call) { c.Headers[0].Value += "; " + m + "*=1" },
			func(c *proctest.Call) { c.Headers[0].Value += `; x="action=` + m + `"` },
			func(c *proctest.Call) { c.Headers[0].Value += `; action="urn:up/upload;charset=` + m + `"` },
			func(c *proctest.Call) { c.Headers[0].Value += `; action="multipart/form-data;` + m + `"` },
			func(c *proctest.Call) {
				c.Headers[0].Value = strings.Replace(c.Headers[0].Value, boundary, "application/xml"+m, 1)
			},
			func(c *proctest.Call) {
				c.Headers[0].Value = strings.Replace(c.Headers[0].Value, "<root@x>", "charset="+m, 1)
			},
			func(c *proctest.Call) { c.Headers[0].Value = strings.Replace(c.Headers[0].Value, boundary, m, 1) },
			func(c *proctest.Call) {
				c.Headers[0].Value = strings.Replace(c.Headers[0].Value, "<root@x>", "<"+m+">", 1)
			},
			func(c *proctest.Call) {
				c.Headers[0].Value = strings.Replace(c.Headers[0].Value, `start-info="`, `start-info="`+m+`/x; a=`, 1)
			},
			func(c *proctest.Call) {
				c.Headers[0].Value = strings.Replace(c.Headers[0].Value, `start-info="text/xml`, `start-info="text/xml; action=\"`+m+`\"`, 1)
				c.Headers[0].Value = strings.Replace(c.Headers[0].Value, `start-info="application/soap+xml`, `start-info="application/soap+xml; action=\"`+m+`\"`, 1)
			},
			func(c *proctest.Call) {
				c.Headers[0].Value = strings.Replace(c.Headers[0].Value, `type="application/xop+xml"`, `type="`+m+`"`, 1)
			},
			func(c *proctest.Call) {
				c.Headers = append(c.Headers, extproc.Header{Name: "x-correlation-id", Value: logtest.Marker}, extproc.Header{Name: "traceparent", Value: logtest.Marker},
					extproc.Header{Name: ":authority", Value: logtest.Marker}, extproc.Header{Name: "cookie", Value: logtest.Marker}, extproc.Header{Name: "x-" + m, Value: logtest.Marker})
			},
		} {
			c := mtomCall(v, valid, []byte("0123456789"))
			edit(&c)
			calls = append(calls, c)
		}
		// The parts.
		for _, edit := range [][2]string{
			{"--" + boundary + "\r\n", logtest.Marker + "\r\n--" + boundary + "\r\n"},
			{"--" + boundary + "--\r\n", "--" + boundary + "--\r\n" + logtest.Marker},
			{"--" + boundary + "--\r\n", "--" + boundary + "--" + m},
			{"--" + boundary + "\r\n", "--" + boundary + m + "\r\n"},
			{"Content-ID: <root@x>", "Content-ID: <" + m + ">"},
			{"Content-ID: <root@x>", "Content-ID: <" + m + "(" + m + ")>"},
			{"Content-ID: <p1@x>", "Content-ID: <" + m + ">"},
			{"Content-ID: <p1@x>", "Content-ID: <" + m + " " + m + ">"},
			{"Content-ID: <p1@x>", "Content-ID: <p1@x>\r\nContent-ID: <" + m + ">"},
			{"Content-ID: <p1@x>", "Content-ID: <p1@x>\r\nX-" + m + ": " + logtest.Marker},
			{"Content-ID: <p1@x>", "Content-ID: <p1@x>\r\n" + m},
			{"Content-ID: <p1@x>", "Content-ID: <p1@x>\r\n " + m},
			{"Content-Transfer-Encoding: binary\r\nContent-ID: <p1@x>", "Content-Transfer-Encoding: " + m + "\r\nContent-ID: <p1@x>"},
			{"Content-Type: application/octet-stream", "Content-Type: " + m + "/" + m + "; " + m + "=" + m},
			{"Content-Type: application/octet-stream", "Content-Type: " + m + "/x; " + m + "*=1"},
			{"Content-Type: application/octet-stream", "Content-Type: " + logtest.Marker},
			{"charset=UTF-8", `charset=UTF-8; action="application/x-www-form-urlencoded;` + m + `"`},
			{"Content-Type: application/xop+xml", "Content-Type: " + m + "/" + m},
			{"charset=UTF-8", "charset=" + m},
			{"charset=UTF-8", "action=" + m + "; " + m + "=1"},
			{"charset=UTF-8", "action=" + m + "; " + m + "*=1"},
			{"charset=UTF-8", "CHARSET=" + m},
			{"charset=UTF-8", `charset=UTF-8; action="charset=` + m + `"`},
			{`type="text/xml"`, `type="` + m + `/x"`},
			{`type="text/xml"`, `type="text/xml; action=\"` + m + `\""`},
			{`type="application/soap+xml"`, `type="application/soap+xml; action=\"` + m + `\""`},
			{`type="application/soap+xml"`, `type="application/soap+xml; ` + m + `=1"`},
			{"0123456789", m},
			{"0123456789", logtest.Marker},
			{"0123456789", m + "\r\n--" + boundary + m},
		} {
			c := mtomCall(v, valid, []byte("0123456789"))
			if !bytes.Contains(c.Body, []byte(edit[0])) {
				continue // a type of the other version
			}
			c.Body = bytes.Replace(c.Body, []byte(edit[0]), []byte(edit[1]), 1)
			calls = append(calls, c)
		}
	}
	verdicts := map[string]bool{}
	for _, c := range calls {
		for _, config := range []string{configOf("svc.wsdl", "reject", `{}`), configOf("svc.wsdl", "report", `{"wsdlRequests":"reject"}`), configOf("svc.wsdl", "report", otherSwitches)} {
			c.Config, c.LogLevel, c.TimeoutMs = config, policylog.Debug, 60_000
			got, err := proctest.Do(service(files), c)
			if err != nil {
				t.Fatalf("%s %s %q: %v", c.Method, c.Path, c.Headers, err)
			}
			if bytes.Contains(got.Lines, []byte("MARKER")) || strings.Contains(got.Detail, "MARKER") {
				t.Errorf("the marker is in the answer %q or the lines:\n%s\nrequest %s %s %q\n%q", got.Detail, got.Lines, c.Method, c.Path, c.Headers, c.Body)
			}
			if !bytes.Contains(got.Lines, []byte(`"event":"policy_step"`)) {
				t.Errorf("no steps:\n%s", got.Lines)
			}
			verdicts[verdictLine(t, got)] = true
		}
	}
	t.Logf("%d requests with %d verdicts", len(calls), len(verdicts))
	if len(calls) < 200 || len(verdicts) < 40 {
		t.Errorf("%d requests with %d verdicts", len(calls), len(verdicts))
	}
}

// verdictLine is the result, code and violations that the line of a
// request names, and the answer.
func verdictLine(t *testing.T, r proctest.Result) string {
	t.Helper()
	for _, l := range linesOf(t, r.Lines) {
		if l.Event == "policy" {
			return fmt.Sprintf("%d %s %s %s %v", r.Status, r.Detail, l.Result, l.Code, l.Data["violations"])
		}
	}
	t.Fatalf("no line for the request:\n%s", r.Lines)
	return ""
}

// The codes of section 5 of the design, with their status.
var codes = map[string]int{
	wsdl.CodeNotFound: 400, wsdl.CodeMethod: 405, wsdl.CodeMediaType: 415, wsdl.CodeInvalid: 400,
	wsdl.CodeAction: 400, wsdl.CodeAttachment: 400, wsdl.CodeTooComplex: 400,
}

// The document of FuzzCheck: shaped like a BiPRO transfer service.
const biproLike = "../../internal/wsdl/testdata/families/bipro-like"

// FuzzCheck runs Cost and then Check of the instance on any request against
// a fixed document shaped like BiPRO (design 7.3), with the default switches
// and with every switch at its other value. They must not panic, give the
// same answer twice, leave the body as it was, and answer only with a code
// of section 5 and its status. A violation of Cost is the one of Check.
func FuzzCheck(f *testing.F) {
	root, err := os.OpenRoot(biproLike)
	if err != nil {
		f.Fatal(err)
	}
	defer root.Close()
	d, err := wsdl.Load(root.FS(), "wsdl/TransferService.wsdl")
	if err != nil {
		f.Fatal(err)
	}
	const decls = ` xmlns:tr="http://www.example.com/bipro-like/transfer" xmlns:n="http://www.example.com/bipro-like/nachrichten"` + wssNS
	list := envelope(11, decls, `<wsse:Security s:mustUnderstand="1"><wsu:Timestamp wsu:Id="TS-1"><wsu:Created>2026-12-28T10:00:00Z</wsu:Created></wsu:Timestamp></wsse:Security>`,
		`<tr:listShipments wsu:Id="B-1"><n:Version>2.7.0</n:Version><tr:OnlyUnacknowledged>true</tr:OnlyUnacknowledged></tr:listShipments>`)
	get := envelope(11, decls, "", `<tr:getShipment><n:Version>2.7.0</n:Version><tr:ShipmentId>S1</tr:ShipmentId></tr:getShipment>`)
	upload := mtomCall(11, envelope(11, decls+` xmlns:xop="http://www.w3.org/2004/08/xop/include"`, "",
		`<tr:uploadDocument><n:Version>2.7.0</n:Version><tr:Document id="D1"><tr:Name>a.pdf</tr:Name><tr:MimeType>application/pdf</tr:MimeType><tr:Content><xop:Include href="cid:p1@x"/></tr:Content></tr:Document></tr:uploadDocument>`), []byte("%PDF-1.7\n"))
	for _, s := range []struct{ method, path, contentType, action, body string }{
		{"POST", "/transfer", "text/xml; charset=utf-8", `"urn:listShipments"`, list},
		{"POST", "/transfer", "text/xml", "urn:getShipment", get},
		{"POST", "/transfer", "text/xml", `"urn:listShipments"`, get},
		{"POST", "/transfer", "application/soap+xml", "", get},
		{"POST", "/transfer", upload.Headers[0].Value, `"urn:uploadDocument"`, string(upload.Body)},
		{"GET", "/transfer?wsdl", "", "", ""},
		{"GET", "/transfer?wsdl", "text/xml", "", get},
		{"POST", "/transfer", "text/xml", "", `<!DOCTYPE x>` + get},
		{"POST", "/transfer", "text/xml", "", strings.Repeat("<a>", 200)},
	} {
		f.Add(s.method, s.path, s.contentType, s.action, []byte(s.body))
	}
	spec := pathOf("wsdl/TransferService.wsdl")
	instances := []*instance{{spec: spec}, {spec: spec, opts: wsdl.Options{AllowCharsetMissing: true, AllowEncryptedHeader: true, AllowSchemaLocation: true, AllowTargetAction: true, RejectWSDLRequests: true}}}
	f.Fuzz(func(t *testing.T, method, path, contentType, action string, body []byte) {
		for _, i := range instances {
			fuzzCheck(t, i, d, method, path, contentType, action, body)
		}
	})
}

// fuzzCheck checks one input of FuzzCheck with one instance.
func fuzzCheck(t *testing.T, i *instance, d *wsdl.Document, method, path, contentType, action string, body []byte) {
	r := &extproc.Request{Method: method, Path: path, Body: body, Document: d}
	if contentType != "" {
		r.Headers = append(r.Headers, extproc.Header{Name: "content-type", Value: contentType})
	}
	if action != "" {
		r.Headers = append(r.Headers, extproc.Header{Name: "soapaction", Value: action})
	}
	before := bytes.Clone(body)
	type answer struct {
		cost      int64
		violation *extproc.Violation
		outcome   extproc.Outcome
	}
	run := func() answer {
		var a answer
		a.cost, a.violation = i.Cost(r)
		o, err := i.Check(t.Context(), r)
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}
		a.outcome = o
		return a
	}
	first, second := run(), run()
	if !bytes.Equal(body, before) {
		t.Fatal("the body changed")
	}
	if first.cost != second.cost || !equalViolations(first.violation, second.violation) || !equalOutcomes(first.outcome, second.outcome) {
		t.Fatalf("two answers: %+v and %+v", first, second)
	}
	o := first.outcome
	if len(o.Violations) > 1 || o.Total != len(o.Violations) {
		t.Fatalf("the outcome %+v", o)
	}
	if v := first.violation; v != nil {
		if first.cost != 0 || len(o.Violations) != 1 || o.Violations[0] != *v || o.Operation != "" {
			t.Fatalf("Cost found %+v and %d, Check %+v", v, first.cost, o)
		}
	} else if first.cost < 0 {
		t.Fatalf("Cost %d", first.cost)
	}
	for _, v := range o.Violations {
		if status, ok := codes[v.Code]; !ok || v.Status != status {
			t.Fatalf("the violation %+v", v)
		}
	}
}

func equalViolations(a, b *extproc.Violation) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func equalOutcomes(a, b extproc.Outcome) bool {
	return a.Total == b.Total && a.Document == b.Document && a.Operation == b.Operation && slices.Equal(a.Violations, b.Violations)
}
