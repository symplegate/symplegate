package render_test

import (
	"os"
	"slices"
	"testing"
)

// TestValidatorLines checks the lines of the OpenAPI validator as spec 003,
// criterion 23, hands them to spec 010: on a route with two Wasm policies in
// front of it, the line of the service carries the IDs, the place and the
// client that the lines of the Wasm policies carry, and each result has the
// level of the table of spec 003.
func TestValidatorLines(t *testing.T) {
	needValidators(t)
	invoices := serve(t, nil)
	api := func(name, document, config string) string {
		return "    " + name + ":\n      openapi: files/" + document + "\n      host: " + name + ".example.com\n      upstream: http://invoices.internal\n" +
			"      plans: { gold: { rateLimit: { requests: 1000, per: 1s } } }\n" +
			"      policies: [ { ref: gwr-client-contract@1 }, { ref: acme-probe@1 }, { ref: gwr-oas-validation@1" + config + " } ]\n"
	}
	repo := catalog(t, platform(t)).group("sales", "  clients: { shop: {} }\n").group("billing", "  apis:\n"+
		api("invoices", "invoices.yaml", "")+api("report", "invoices.yaml", ", config: { mode: report }")+api("broken", "broken.yaml", ""))
	for _, name := range []string{"invoices", "report", "broken"} {
		repo.contract("sales:shop", "billing:"+name, "gold", "")
	}
	document := repoFile(t, "internal/oas/testdata/check/invoices-3.0.yaml")
	repo["groups/billing/files/invoices.yaml"] = document
	repo["groups/billing/files/broken.yaml"] = document
	g := startValidators(t, setup{repo: repo, validators: []string{"oas"}, backends: map[string]*backend{"invoices.internal": invoices},
		credentials: map[string][]string{"sales.shop": {"secret-1"}},
		// A document that is no OpenAPI is never preloaded; the first request
		// fails to load it.
		written: func(g *gateway) {
			for _, path := range g.onDisk("billing", "broken.yaml") {
				if err := os.WriteFile(path, []byte("no: openapi\n"), 0o644); err != nil {
					g.t.Fatal(err)
				}
			}
		}})
	v := g.validator("oas")
	send := func(host, body string) response {
		t.Helper()
		h := append(credential("shop", "secret-1"), [2]string{"traceparent", "00-" + traced + "-00f067aa0ba902b7-01"}, [2]string{"content-type", "application/json"})
		r := request{method: "POST", host: host + ".example.com", path: "/v1/invoices", headers: h, body: []byte(body)}
		if len(body) > 1<<20 {
			r.body = padded(validInvoice, len(body))
		}
		return g.send(r)
	}

	// The line of the service carries what those of the Wasm policies carry.
	r := send("invoices", validInvoice)
	r.expect(t, "a valid invoice", 200, "")
	line := v.verdict(r.id)
	wasm := g.settled(func() []map[string]any { return g.logged(r.id) })
	probe := slices.IndexFunc(wasm, func(l map[string]any) bool { return l["policy"] == "acme-probe" && l["direction"] == "request" })
	calls := invoices.got(r.id)
	if probe < 0 || len(calls) != 1 {
		t.Fatalf("no line of acme-probe or no request at the backend: %v, %v", wasm, calls)
	}
	shared := []string{"requestId", "correlationId", "traceId", "gateway", "environment", "group", "api", "route", "clientId", "plan", "direction"}
	if got, want := fields(line, shared...), fields(wasm[probe], shared...); got != want {
		t.Errorf("the line of the service has\n%s\nwhere the Wasm policies have\n%s", got, want)
	}
	if got, want := fields(line, "requestId", "correlationId", "traceId", "gateway", "environment", "group", "api", "clientId", "plan"),
		calls[0].header.Get("x-request-id")+" "+r.id+" "+traced+" main test billing billing:invoices shop gold"; got != want {
		t.Errorf("the line of the service has %s, want %s", got, want)
	}
	if got := fields(line, "event", "policy", "version", "type", "level", "result"); got != "policy gwr-oas-validation 1.0.0 extProc info passed" {
		t.Errorf("the line of a valid invoice: %s", got)
	}

	// The levels of the results (spec 003, Logs).
	for _, c := range []struct {
		what, host, body string
		want             string
	}{
		{"a refusal", "invoices", `{"customer":"ACME","amount":{"value":12.5}}`, "warning rejected request_invalid"},
		{"a report", "report", `{"customer":"ACME","amount":{"value":12.5}}`, "warning reported request_invalid"},
		{"20 MB in report mode", "report", string(make([]byte, 20_000_000)), "warning unchecked "},
		{"a document that cannot be loaded", "broken", validInvoice, "error failed policy_unavailable"},
	} {
		r := send(c.host, c.body)
		l := v.verdict(r.id)
		if got := fields(l, "level", "result", "code"); got != c.want {
			t.Errorf("%s: %s, want %s", c.what, got, c.want)
		}
		if got := fields(l, "clientId", "plan", "traceId", "api"); got != "shop gold "+traced+" billing:"+c.host {
			t.Errorf("%s: the line has %s", c.what, got)
		}
	}
	g.noneDropped()
}
