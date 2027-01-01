package render_test

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/oas"
)

// TestValidatorMemory holds the OpenAPI validator to its 512 MiB with a
// cgroup of its own, without swap (spec 010, acceptance criterion 11).
//
// In the first phase 100 clients send the headers and the first 64 KiB of
// 8 MB of [{"a":1},…], the worst body of the memory table. The validator
// reserves each body by its Content-Length: 16 fill the share for bodies,
// and the others wait. A small valid request then passes at once. The rest
// of the bodies follow once the 84 others have waited out their time limit,
// so 16 end with request_too_complex, because their check could never fit,
// and 84 with policy_overloaded.
//
// In the second phase 100 requests send, 20 each, the bodies of the memory
// table that reserve about 90 % of the share for checks, and multipart bodies
// with a file of 8 MB, for which Cost reserves nothing. Each passes alone.
// Together the checks run one after the other, so a request may also end
// with policy_overloaded, or with policy_unavailable after its time limit.
//
// The cgroup counts no OOM, and the validator still runs. The test logs the
// most memory that the kernel could not take back from the validator, but
// does not judge it: Go's soft limit at 90 % holds Go's own memory near that
// mark, the kernel adds its share on top, and how close the whole comes to
// the limit depends on how fast the collector keeps up, so on the machine.
func TestValidatorMemory(t *testing.T) {
	needValidators(t)
	limit := kinds["oas"].limit
	share := limit / 4 // for bodies and for checks alike
	cg := newCgroup(t, "oas", limit)
	backends := map[string]*backend{}
	for _, name := range []string{"bulk", "uploads", "invoices"} {
		backends[name+".internal"] = serve(t, nil)
	}
	repo := catalog(t, platform(t)).group("memory", `  apis:
    bulk:
      openapi: files/memory.yaml
      host: bulk.example.com
      upstream: http://bulk.internal
      policies: [ { ref: spg-oas-validation@1 }, { ref: spg-size-limit@1, config: { maxRequestBytes: 8000000 } } ]
    uploads:
      openapi: files/memory.yaml
      host: uploads.example.com
      upstream: http://uploads.internal
      policies: [ { ref: spg-oas-validation@1 }, { ref: spg-size-limit@1, config: { maxRequestBytes: 16777216 } } ]
    invoices:
      openapi: files/invoices.yaml
      host: invoices.example.com
      upstream: http://invoices.internal
      policies: [ { ref: spg-oas-validation@1 } ]
`)
	repo["groups/memory/files/memory.yaml"] = repoFile(t, "test/e2e/render/testdata/validators/memory.yaml")
	repo["groups/memory/files/invoices.yaml"] = repoFile(t, "internal/oas/testdata/check/invoices-3.0.yaml")
	g := startValidators(t, setup{repo: repo, validators: []string{"oas"}, debug: true, backends: backends,
		written: func(g *gateway) { g.validator("oas").prepare = cg.into }})
	v := g.validator("oas")
	if !cg.holds(v.cmd.Process.Pid) {
		t.Fatalf("the validator does not run in the cgroup %s", cg.path)
	}
	samples := cg.sample()
	asJSON := [][2]string{{"content-type", "application/json"}}
	small := request{method: "POST", path: "/v1/invoices", headers: asJSON, body: []byte(validInvoice)}

	g.subtest("phase_1", func(t *testing.T) {
		samples.at("phase 1")
		gate := make(chan struct{})
		var open sync.Once
		release := func() { open.Do(func() { close(gate) }) }
		defer release() // a test that fails early lets its clients end
		big := request{method: "POST", host: "bulk.example.com", path: "/bulk/pairs", headers: asJSON, body: jsonArray(`{"a":1}`, 8_000_000), gate: gate}
		answers := make(chan response, 100)
		var clients sync.WaitGroup
		for range 100 {
			clients.Go(func() {
				r, err := g.try(big)
				if err != nil {
					t.Errorf("a body of 8 MB: %v", err)
				}
				answers <- r
			})
		}
		body := map[string]string{"budget": "body"}
		g.eventually("16 bodies of 8 MB hold the share for bodies", func() bool { return v.metric("spg_proc_reserved_bytes", body) == 16*8_000_000 })
		got := g.send(small)
		backends["invoices.internal"].reached(t, "a small valid request while 16 bodies hold the share", small, got)
		var answered []response
		for timeout := time.After(time.Minute); len(answered) < 84; {
			select {
			case r := <-answers:
				answered = append(answered, r)
			case <-timeout:
				t.Fatalf("%d of 84 requests that wait for the share for bodies have their answer after a minute", len(answered))
			}
		}
		release()
		clients.Wait()
		close(answers)
		for r := range answers {
			answered = append(answered, r)
		}
		complex, overloaded := 0, 0
		ids := []string{got.id}
		for _, r := range answered {
			ids = append(ids, r.id)
			switch {
			case r.status == 400:
				r.refused(t, "a body of 8 MB that holds the share for bodies", 400, "request_too_complex", "")
				complex++
			case r.status == 503:
				r.refused(t, "a body of 8 MB that waits for the share for bodies", 503, "policy_overloaded", "")
				if r.header.Get("retry-after") != "1" {
					t.Errorf("policy_overloaded without Retry-After: 1: %v", r)
				}
				overloaded++
			default:
				t.Errorf("a body of 8 MB: %v", r)
			}
		}
		if complex != 16 || overloaded != 84 {
			t.Errorf("%d request_too_complex and %d policy_overloaded, want 16 and 84", complex, overloaded)
		}
		backends["bulk.internal"].untouched(t, ids[1:]...)
		lines := v.verdicts(ids...)
		for _, r := range answered {
			want := "rejected request_too_complex"
			if r.status == 503 {
				want = "failed policy_overloaded"
			}
			if l := lines[r.id]; len(l) != 1 || fields(l[0], "result", "code") != want {
				t.Errorf("the lines of %s: %v, want one %s", r.id, l, want)
			}
		}
	})

	// Each body of phase 2, with what Cost reserves for it.
	type load struct {
		name   string
		r      request
		cost   int64
		answer response
	}
	target := share * 9 / 10
	contentType, form := formData(formFields(90, 11_000, 8_000_000)...)
	loads := []load{
		{name: "invoices", r: bulkJSON(t, "/bulk/invoices", `{"id":"INV-2027-000001","customer":"ACME Corporation","amount":{"value":1234.5,"currency":"EUR"},"date":"2027-06-01","note":"payable within thirty days"}`, target)},
		{name: "zeros", r: bulkJSON(t, "/bulk/zeros", "0", target)},
		{name: "empties", r: bulkJSON(t, "/bulk/empties", "{}", target)},
		{name: "pairs", r: bulkJSON(t, "/bulk/pairs", `{"a":1}`, target)},
		{name: "multipart", r: request{method: "POST", host: "uploads.example.com", path: "/bulk/uploads", headers: [][2]string{{"content-type", contentType}}, body: form}},
	}
	backend := func(l load) *backend { return backends[strings.TrimSuffix(l.r.host, ".example.com")+".internal"] }

	g.subtest("phase_2", func(t *testing.T) {
		samples.at("phase 2 alone")
		for i, l := range loads {
			got := g.send(l.r)
			backend(l).reached(t, l.name+" alone", l.r, got)
			loads[i].cost = v.reserved(got.id)
			switch {
			case l.name == "multipart":
				// Nothing for the file: 3 bytes for each byte of the fields and
				// 512 for each part.
				if loads[i].cost > 4_000_000 {
					t.Errorf("multipart: Cost reserves %d bytes for %d bytes of fields", loads[i].cost, len(l.r.body)-8_000_000)
				}
			case loads[i].cost < share*85/100 || loads[i].cost > share*95/100:
				t.Errorf("%s: Cost reserves %d bytes, want about 90 %% of %d", l.name, loads[i].cost, share)
			}
			t.Logf("%s: %d bytes, Cost reserves %d", l.name, len(l.r.body), loads[i].cost)
		}

		samples.at("phase 2 at once")
		sent := make([]load, 100)
		parallel(len(sent), func(i int) {
			sent[i] = loads[i%len(loads)]
			var err error
			if sent[i].answer, err = g.try(sent[i].r); err != nil {
				t.Errorf("%s at once: %v", sent[i].name, err)
			}
		})
		ids := make([]string, len(sent))
		for i, s := range sent {
			ids[i] = s.answer.id
		}
		lines := v.verdicts(ids...)
		outcomes := map[string]int{}
		for _, s := range sent {
			a, l := s.answer, lines[s.answer.id]
			if len(l) != 1 {
				t.Errorf("%s at once: %d lines: %v", s.name, len(l), l)
				continue
			}
			var outcome string
			switch {
			case a.status == 200:
				backend(s).reached(t, s.name+" at once", s.r, a)
				outcome = "passed"
			case a.code() == "policy_overloaded":
				a.refused(t, s.name+" at once", 503, "policy_overloaded", "")
				if a.header.Get("retry-after") != "1" {
					t.Errorf("policy_overloaded without Retry-After: 1: %v", a)
				}
				outcome = "overloaded"
			case a.code() == "policy_unavailable" && field(l[0], "message") == "the check took longer than the time limit":
				a.refused(t, s.name+" at once", 503, "policy_unavailable", "")
				outcome = "past its time limit"
			default:
				t.Errorf("%s at once: %v, with the line %v", s.name, a, l[0])
				continue
			}
			outcomes[s.name+" "+outcome]++
		}
		t.Logf("100 at once: %v", outcomes)
	})

	most, sample, n := samples.end()
	events := cg.values("memory.events")
	t.Logf("of %d samples of memory.stat, the most that the kernel cannot take back is %d bytes, %.1f %% of the limit: %v; by phase %v; memory.peak %d; memory.events %v",
		n, most, 100*float64(most)/float64(limit), keep(sample, unreclaimable), samples.phases(), cg.value("memory.peak"), events)
	if events["oom"] != 0 || events["oom_kill"] != 0 {
		t.Errorf("memory.events: %v", events)
	}
	select {
	case <-v.ended:
		t.Fatalf("the validator has ended: %v", v.cmd.ProcessState)
	default:
	}
	if n := len(v.started()); n != 1 {
		t.Errorf("%d lines started", n)
	}
	if status := v.get("/healthz"); status != 200 {
		t.Errorf("/healthz answers %d", status)
	}
	backends["invoices.internal"].reached(t, "a small valid request after the load", small, g.send(small))
	g.noneDropped()
}

// jsonArray returns an array of an item, with blanks before its end to a
// size.
func jsonArray(item string, size int) []byte {
	n := (size - 1) / (len(item) + 1)
	out := make([]byte, 0, size)
	out = append(out, '[')
	for i := range n {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, item...)
	}
	out = append(out, bytes.Repeat([]byte(" "), size-len(out)-1)...)
	return append(out, ']')
}

// bulkJSON returns a request to the API bulk with an array of an item, as
// long as Cost lets it reserve a number of bytes: 128 for each value of the
// scan and 3 for each byte (spec 010, Memory).
func bulkJSON(t *testing.T, path, item string, reserve int64) request {
	t.Helper()
	cost := func(body []byte) int64 {
		values, v := oas.ScanJSON(body)
		if v != nil {
			t.Fatalf("%s: %+v", body[:min(len(body), 100)], v)
		}
		return 128*values + 3*int64(len(body))
	}
	one, two := cost([]byte("["+item+"]")), cost([]byte("["+item+","+item+"]"))
	n := (reserve-one)/(two-one) + 1
	body := jsonArray(item, int(n)*(len(item)+1)+1)
	if got := cost(body); got > reserve || got <= reserve-(two-one) {
		t.Fatalf("%s: %d items reserve %d, want up to %d", path, n, got, reserve)
	}
	return request{method: "POST", host: "bulk.example.com", path: path, headers: [][2]string{{"content-type", "application/json"}}, body: body}
}

// formFields returns the parts of a form: text fields of a size, and a
// file.
func formFields(n, size, file int) []part {
	out := make([]part, 0, n+1)
	for i := range n {
		out = append(out, part{name: fmt.Sprintf("note%02d", i), body: bytes.Repeat([]byte("a"), size)})
	}
	return append(out, part{name: "file", filename: "scan.bin", contentType: "application/octet-stream", body: bytes.Repeat([]byte{0xa5}, file)})
}

// reserved returns what Cost reserved for a request: the bytes of the step
// "scanned the request" at the level debug.
func (v *validator) reserved(id string) int64 {
	v.g.t.Helper()
	v.verdicts(id)
	for _, l := range v.lines("correlationId", id) {
		if l["event"] == "policy_step" && l["message"] == "scanned the request" {
			data, _ := l["data"].(map[string]any)
			n, _ := data["bytes"].(float64)
			return int64(n)
		}
	}
	v.g.t.Errorf("no step scanned the request for %s", id)
	return 0
}

// keep returns the values of some keys.
func keep(values map[string]int64, keys []string) map[string]int64 {
	out := map[string]int64{}
	for k, n := range values {
		if slices.Contains(keys, k) {
			out[k] = n
		}
	}
	return out
}
