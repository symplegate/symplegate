package render_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/andreaseri/gatewright/internal/extproc"
)

// TestValidatorLifecycle stops and starts the validators (spec 010,
// acceptance criteria 14 and 18). A killed service leaves its socket, its
// requests fail with a line policy_failed (spec 003, criterion 24, with
// deny), and it starts again on the old file. A request for a document that
// is not loaded yet waits for it and passes; a document that cannot be
// loaded fails its API alone.
func TestValidatorLifecycle(t *testing.T) {
	needValidators(t)
	invoices, shipments := serve(t, nil), serve(t, nil)
	repo := catalog(t, platform(t)).group("billing", `  apis:
    invoices:
      openapi: files/invoices.yaml
      host: invoices.example.com
      upstream: http://invoices.internal
      policies: [ { ref: gwr-oas-validation@1 } ]
    broken:
      openapi: files/broken.yaml
      host: broken.example.com
      upstream: http://invoices.internal
      policies: [ { ref: gwr-oas-validation@1 } ]
`).group("shipping", `  apis:
    shipments:
      wsdl: files/shipments.wsdl
      wsdlVersion: 1.0.0
      host: shipments.example.com
      upstream: http://shipments.internal
      policies: [ { ref: gwr-wsdl-validation@1 } ]
`)
	document := repoFile(t, "internal/oas/testdata/check/invoices-3.0.yaml")
	repo["groups/billing/files/invoices.yaml"] = document
	repo["groups/billing/files/broken.yaml"] = document
	repo["groups/shipping/files/shipments.wsdl"] = repoFile(t, "internal/wsdl/testdata/check/shipments/svc.wsdl")
	g := startValidators(t, setup{repo: repo, validators: []string{"oas", "wsdl"}, debug: true,
		backends: map[string]*backend{"invoices.internal": invoices, "shipments.internal": shipments},
		// A document that is no OpenAPI is never preloaded (criterion 14).
		written: func(g *gateway) {
			for _, path := range g.onDisk("billing", "broken.yaml") {
				if err := os.WriteFile(path, []byte("no: openapi\n"), 0o644); err != nil {
					g.t.Fatal(err)
				}
			}
		}})
	requests := map[string]request{
		"oas": {path: "/v1/invoices/latest"},
		"wsdl": {method: "POST", host: "shipments.example.com", path: "/shop", headers: [][2]string{{"content-type", soapType(11)}, {"soapaction", shipmentAction}},
			body: []byte(soapEnvelope(11, shopNS, "", validShipment))},
	}

	// killed kills a service and checks what a request meets until it runs
	// again: its socket, 503 and a line policy_failed.
	killed := func(t *testing.T, kind string) {
		v := g.validator(kind)
		v.kill()
		socketOf(t, v.socket(), v.uid)
		r := g.send(requests[kind])
		r.expect(t, "a request to a killed service", 503, "policy_unavailable")
		got := g.settled(func() []map[string]any {
			return slices.DeleteFunc(g.access(r.requestID()), func(l map[string]any) bool { return l["event"] != "policy_failed" })
		})
		if len(got) != 1 {
			t.Fatalf("%d lines policy_failed: %v", len(got), got)
		}
		policies, _ := got[0]["policies"].(map[string]any)
		opened, _ := got[0]["failedOpen"].(map[string]any)
		var names, open []any
		for slot, name := range policies {
			names, open = append(names, name), append(open, opened[slot])
		}
		if got[0]["level"] != "error" || got[0]["status"] != 503.0 || !slices.Equal(names, []any{kinds[kind].definition + "@1.0.0"}) ||
			!strings.HasPrefix(field(got[0], "details"), "ext_proc_error") || !slices.Equal(open, []any{"0"}) {
			t.Errorf("the line policy_failed: %v", got[0])
		}
	}
	// again checks that a started service took its old socket and answers.
	again := func(t *testing.T, kind string) {
		v := g.validator(kind)
		socketOf(t, v.socket(), v.uid)
		g.eventually("a request passes again", func() bool { return g.send(requests[kind]).status == 200 })
		g.send(requests[kind]).expect(t, "a request after the start", 200, "")
	}

	g.subtest("criterion_18", func(t *testing.T) {
		killed(t, "wsdl")
		v := g.validator("wsdl")
		v.start()
		v.ready()
		again(t, "wsdl")
		// The walks of the WSDL validator would disturb the watch of
		// criterion 14.
		v.kill()
		killed(t, "oas")
	})

	g.subtest("criterion_14a", func(t *testing.T) {
		v := g.validator("oas")
		pack := filepath.Dir(g.onDisk("billing", "invoices.yaml")[0])
		group, held := filepath.Dir(pack), filepath.Join(extproc.FilesDir, ".held")
		rename := func(from, to string) {
			if err := os.Rename(from, to); err != nil {
				t.Fatal(err)
			}
		}
		for round := 1; ; round++ {
			if round > 1 {
				v.kill()
			}
			// The walk does not look at .held, so no preload finds the
			// document.
			rename(pack, held)
			v.start()
			v.ready()
			// Once a walk has listed the group, the next comes two seconds
			// later (pollEvery). A load opens the group too, but does not
			// list it.
			w := watch(t)
			walked := func(e event) bool { return e.path == group && e.isDir() && e.mask&syscall.IN_ACCESS != 0 }
			w.add(group, syscall.IN_ACCESS)
			w.await("a walk of the group", 0, walked)
			mark := w.mark()
			rename(held, pack)
			answers := make([]response, 10)
			parallel(len(answers), func(i int) { answers[i], _ = g.try(requests["oas"]) })
			if slices.ContainsFunc(w.upToNow(mark), walked) {
				// A preload may have found the document: the round says
				// nothing.
				if round == 3 {
					t.Fatal("a walk came between the document and the requests in three rounds")
				}
				t.Logf("round %d: a walk came between the document and the requests", round)
				continue
			}
			for _, a := range answers {
				a.expect(t, "a request for a document that is not loaded yet", 200, "")
			}
			all := lines(v.log, "type", "extProc")
			last := 0
			for i, l := range all {
				if l["event"] == "started" {
					last = i
				}
			}
			loads, waited := 0, 0
			for _, l := range all[last:] {
				switch {
				case l["event"] == "document_loaded" && field(l, "data.path") == filepath.Join(pack, "invoices.yaml"):
					loads++
				case l["event"] == "policy_step" && l["message"] == "waited for the document":
					waited++
				}
			}
			if loads != 1 || waited == 0 {
				t.Errorf("after the start: %d lines document_loaded, %d steps that waited for the document", loads, waited)
			}
			return
		}
	})

	g.subtest("criterion_14b", func(t *testing.T) {
		v := g.validator("oas")
		r := g.send(request{host: "broken.example.com", path: "/v1/invoices/latest"})
		r.refused(t, "a document that cannot be loaded", 503, "policy_unavailable", "")
		if l := v.verdict(r.id); fields(l, "level", "result", "code") != "error failed policy_unavailable" {
			t.Errorf("the line of a request for a document that cannot be loaded: %v", l)
		}
		if got := v.lines("event", "document_failed"); len(got) != 1 || field(got[0], "level") != "error" {
			t.Errorf("the lines document_failed: %v", got)
		}
		g.send(requests["oas"]).expect(t, "a request for another document", 200, "")
		for _, path := range []string{"/healthz", "/ready"} {
			if status := v.get(path); status != 200 {
				t.Errorf("%s: %d", path, status)
			}
		}
		if n := v.metric("gwr_proc_documents", map[string]string{"state": "failed"}); n != 1 {
			t.Errorf("gwr_proc_documents counts %v failed documents", n)
		}
	})
	g.noneDropped()
}
