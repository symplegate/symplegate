package render_test

import (
	"encoding/json"
	"io/fs"
	"maps"
	"net"
	"os"
	"os/exec"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/bundle/ocilayout"
)

// examples are the policies of spec 019, The examples, and whether each is a Wasm
// module.
var examples = map[string]bool{
	"country-allow-list": true, "response-stamp": true, "json-depth-limit": false, "request-tag": false, "word-filter": false,
}

// imageDigest finds the digest in the definition of a module.
var imageDigest = regexp.MustCompile(`digest: (sha256:[0-9a-f]{64})`)

// TestExternalPolicies is the trial of spec 019: requests through a gateway with all
// five examples, two of them Wasm modules, two services in the pod and one service of its
// own with TLS. scripts/e2e-validators.sh has built and packed them as an author does, and
// has written the digests of the modules into the definitions.
func TestExternalPolicies(t *testing.T) {
	needValidators(t)
	dir, packed := filepath.Join(root, "examples/policies"), filepath.Join(tools, "modules")
	platforms := []string{}
	for _, name := range slices.Sorted(maps.Keys(examples)) {
		platforms = append(platforms, "--platform", name+"/definition")
	}
	validate := exec.Command(spg, append([]string{"validate", "--platform", "configuration/platform", "--source", "configuration/groups"}, platforms...)...)
	validate.Dir = dir
	if out, err := validate.CombinedOutput(); err != nil {
		t.Fatalf("spg validate: %v\n%s", err, out)
	}

	// The configuration as it lies in the repository, but for the digests and the CA of
	// the service of its own.
	repo := repository{}
	for from, to := range map[string]string{"configuration/platform": "platform", "configuration/groups": "groups"} {
		repo.add(t, filepath.Join(dir, from), to)
	}
	layout, err := ocilayout.Open(packed)
	if err != nil {
		t.Fatal(err)
	}
	// The recorded lines name the digests of the definitions in the repository, which
	// scripts/e2e-validators.sh puts below examples/committed.
	digests := map[string]string{}
	for name, wasm := range examples {
		repo.add(t, filepath.Join(dir, name, "definition"), name+"/definition")
		if !wasm {
			continue
		}
		digest := imageDigest.FindStringSubmatch(repo[name+"/definition/"+name+"/1.0.0.yaml"])
		if digest == nil {
			t.Fatalf("the definition of %s has no digest", name)
		}
		module, err := layout.Module(digest[1])
		if err != nil {
			t.Fatal(err)
		}
		committed, err := os.ReadFile(filepath.Join(root, "examples/committed", name, "definition", name, "1.0.0.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if c := imageDigest.FindSubmatch(committed); c != nil {
			digests[digest[1]] = string(c[1])
		} else {
			t.Fatalf("the definition of %s in the repository has no digest", name)
		}
		if modules[name], err = os.ReadFile(module); err != nil {
			t.Fatal(err)
		}
	}
	private := &ca{}
	private.make(t)
	repo["platform/certificates/policies-ca.pem"] = string(private.pem)

	const host = "word-filter.policies.svc.cluster.local"
	invoices, port := serve(t, nil), freePort(t)
	g := startValidators(t, setup{
		repo: repo, validators: []string{"json-depth-limit", "request-tag"},
		args:     append([]string{"--env", "test", "--validation-dir", "check", "--wasm-dir", packed}, platforms...),
		backends: map[string]*backend{"backend.example.com": invoices, host + ":8443": {port: port}},
	})
	words := g.newValidator("word-filter")
	words.env = []string{"SPG_PROC_ADDRESS=127.0.0.1:" + strconv.Itoa(port)}
	cert, key := texts(t, private.issue(t, host))
	for name, text := range map[string]string{"SPG_PROC_TLS_CERT": cert, "SPG_PROC_TLS_KEY": key} {
		file := filepath.Join(g.dir, name+".pem")
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		words.env = append(words.env, name+"="+file)
	}
	words.start()
	words.ready()

	from := func(country, body string) request {
		return request{method: "POST", path: "/v1/invoices", headers: [][2]string{{"content-type", "application/json"}, {"x-country", country}}, body: []byte(body)}
	}
	rec := newRecorder(t, filepath.Join(root, "site/examples/external-policies/trial"), digests)
	defer rec.done()
	flat := from("DE", `{"customer":"ACME","lines":[1,2]}`)
	first := g.send(flat)
	rec.answer("passes", flat, first)
	invoices.reached(t, "the first request", flat, first)
	if calls := invoices.got(first.id); len(calls) == 1 && calls[0].header.Get("x-demo-tag") != "trial" {
		t.Errorf("the backend has received x-demo-tag %q", calls[0].header.Get("x-demo-tag"))
	}
	if got := first.header.Get("x-demo-stamp"); got != "trial" {
		t.Errorf("the answer carries x-demo-stamp %q", got)
	}

	// Each policy writes one line about it, with the same request ID.
	var written []string
	ids := map[string]bool{}
	for _, l := range g.settled(func() []map[string]any {
		return slices.Concat(g.logged(first.id), g.validator("json-depth-limit").lines("correlationId", first.id),
			g.validator("request-tag").lines("correlationId", first.id), words.lines("correlationId", first.id))
	}) {
		written = append(written, fields(l, "policy", "event", "result"))
		ids[field(l, "requestId")] = true
	}
	slices.Sort(written)
	want := []string{}
	for _, name := range slices.Sorted(maps.Keys(examples)) {
		want = append(want, fields(map[string]any{"policy": name, "event": "policy", "result": "passed"}, "policy", "event", "result"))
	}
	if !slices.Equal(written, want) || len(ids) != 1 || ids[""] {
		t.Errorf("the lines are %q with the request IDs %v, want %q with one", written, slices.Collect(maps.Keys(ids)), want)
	}
	logs := []string{filepath.Join(g.dir, "envoy.log")}
	for _, v := range []*validator{g.validator("json-depth-limit"), g.validator("request-tag"), words} {
		logs = append(logs, v.log)
	}
	recorded := map[string]string{}
	for _, file := range logs {
		for _, text := range rawLines(file, "correlationId", first.id) {
			var l map[string]any
			if err := json.Unmarshal([]byte(text), &l); err == nil && l["event"] == "policy" {
				recorded[field(l, "policy")] = text
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(examples)) {
		if recorded[name] == "" {
			t.Errorf("no line of %s to record", name)
			continue
		}
		rec.line(name, recorded[name])
	}

	for _, c := range []struct {
		name   string // of the recorded file
		what   string
		send   request
		status int
		code   string
		detail string // the library names the rule
	}{
		{"another-country", "another country", from("FR", `{}`), 403, "country_not_allowed", ""},
		{"deep-body", "a deep body", from("DE", strings.Repeat("[", 6)+strings.Repeat("]", 6)), 400, "json_too_deep", "body: maxDepth"},
		{"word-of-the-list", "a word of the list", from("DE", `{"customer":"forbidden"}`), 400, "word_not_allowed", "body: words"},
	} {
		got := g.send(c.send)
		got.refused(t, c.what, c.status, c.code, c.detail)
		rec.answer(c.name, c.send, got)
		invoices.untouched(t, got.id)
	}

	// Without a service, no request passes. Once it is back, all do, without a new
	// configuration.
	for _, v := range []*validator{g.validator("json-depth-limit"), words} {
		name := strings.TrimSuffix(v.service, "-1-0-0")
		v.stop()
		got := g.send(flat)
		got.refused(t, "without "+v.service, 503, "policy_unavailable", "")
		rec.answer("without-"+name, flat, got)
		invoices.untouched(t, got.id)
		v.start()
		v.ready()
		g.eventually(v.service+" answers again", func() bool { return g.send(flat).status == 200 })
	}

	// What the contract with the pod asks of a service without the library as well: its
	// metrics, and a stop within 10 seconds, also while a connection says nothing.
	tag := g.validator("request-tag")
	for _, v := range []*validator{g.validator("json-depth-limit"), tag, words} {
		if v.dropped() != 0 {
			t.Errorf("%s has dropped lines", v.service)
		}
	}
	silent, err := net.Dial("unix", tag.socket())
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	began := time.Now()
	tag.stop()
	if took, code := time.Since(began), tag.cmd.ProcessState.ExitCode(); took > 10*time.Second || code != 0 || len(tag.lines("event", "stopped")) != 1 {
		t.Errorf("request-tag ended with %d after %v", code, took)
	}
}

// add adds the files below a directory under a path of the repository.
func (r repository) add(t *testing.T, dir, to string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		r[pathpkg.Join(to, filepath.ToSlash(rel))] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
