package render_test

import (
	"fmt"
	"strings"
	"testing"
)

// TestValidatorDocuments applies a bundle with a changed document while
// requests run (spec 010, acceptance criterion 13). The new version lets an
// invoice have a memo. Each request is checked against exactly one version,
// and none fails because of the change.
func TestValidatorDocuments(t *testing.T) {
	needValidators(t)
	invoices := serve(t, nil)
	repo := catalog(t, platform(t)).group("billing", `  apis:
    invoices:
      openapi: files/invoices/1.4.2/openapi.yaml
      host: invoices.example.com
      upstream: http://invoices.internal
      policies: [ { ref: gwr-oas-validation@1 } ]
`)
	older, newer := repoFile(t, "test/e2e/render/testdata/validators/memo-1.4.2.yaml"), repoFile(t, "test/e2e/render/testdata/validators/memo-1.5.0.yaml")
	repo["groups/billing/files/invoices/1.4.2/openapi.yaml"] = older
	g := startValidators(t, setup{repo: repo, validators: []string{"oas"}, backends: map[string]*backend{"invoices.internal": invoices}})
	v := g.validator("oas")

	// Each client sends a plain invoice and then one with a memo, each with
	// an ID that says which.
	stop := g.traffic(8, func(client, n int) request {
		kind, body := "plain", `{"customer":"ACME"}`
		if n%2 == 1 {
			kind, body = "memo", `{"customer":"ACME","memo":"paid in advance"}`
		}
		return request{method: "POST", path: "/invoices", body: []byte(body),
			headers: [][2]string{{"content-type", "application/json"}, {"x-correlation-id", fmt.Sprintf("%s-%d-%d", kind, client, n)}}}
	})
	// memoChecked waits until a request with a memo has been checked against
	// a version: then both versions are certain among them, whatever the
	// speed of the machine.
	memoChecked := func(version string) {
		g.eventually("a memo checked against "+version, func() bool {
			for _, l := range v.lines("event", "policy") {
				if strings.HasPrefix(field(l, "correlationId"), "memo-") && field(l, "data.document") == version {
					return true
				}
			}
			return false
		})
	}
	memoChecked("1.4.2")
	delete(repo, "groups/billing/files/invoices/1.4.2/openapi.yaml")
	repo["groups/billing/files/invoices/1.5.0/openapi.yaml"] = newer
	repo.edit(t, "groups/billing/group.yaml", "files/invoices/1.4.2/openapi.yaml", "files/invoices/1.5.0/openapi.yaml")
	g.change()
	g.clean()
	memoChecked("1.5.0")
	sent := stop()

	ids := make([]string, len(sent))
	for i, e := range sent {
		ids[i] = e.got.id
	}
	byID := v.verdicts(ids...)
	seen := map[string]int{}
	for _, e := range sent {
		kind, _, _ := strings.Cut(e.got.id, "-")
		got := byID[e.got.id]
		if len(got) != 1 {
			t.Errorf("%s has %d lines: %v", e.got.id, len(got), got)
			continue
		}
		version := field(got[0], "data.document")
		seen[kind+" "+version]++
		want := "200 passed"
		if kind == "memo" && version == "1.4.2" {
			want = "400 rejected request_invalid body: additionalProperties"
		}
		if have := strings.TrimSpace(fmt.Sprintf("%d %s %s", e.got.status, field(got[0], "result"), strings.TrimSpace(field(got[0], "code")+" "+e.got.detail()))); have != want || version != "1.4.2" && version != "1.5.0" {
			t.Errorf("%s against %q: %s, want %s", e.got.id, version, have, want)
		}
	}
	t.Logf("requests by kind and version: %v", seen)
	for _, kind := range []string{"plain 1.4.2", "plain 1.5.0", "memo 1.4.2", "memo 1.5.0"} {
		if seen[kind] == 0 {
			t.Errorf("no request %s", kind)
		}
	}
	if failed := v.lines("result", "failed"); len(failed) > 0 {
		t.Errorf("%d lines failed: %v", len(failed), failed[0])
	}
	g.noneDropped()
}
