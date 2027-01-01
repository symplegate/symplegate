package compose_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestDemo runs the gateway in the demo of spec 019. scripts/demo.sh has built, signed
// and copied the five example policies and has written their digests into a copy of the
// definitions. The bundle goes to the same registry, and the agent and Compose pull
// everything from there. The requests are those of the trial.
func TestDemo(t *testing.T) {
	demo, host := os.Getenv("SPG_DEMO"), os.Getenv("SPG_DEMO_HOST")
	if demo == "" {
		t.Skip("scripts/demo.sh runs this test with Docker Compose")
	}
	m := &machine{T: t, dir: t.TempDir(), files: []string{"word-filter/deploy/gateway.yaml", "word-filter/deploy/compose.yaml", "registry.yaml"}}
	for _, dir := range []string{filepath.Dir(m.dir), m.dir} {
		m.must(os.Chmod(dir, 0o755))
	}
	m.must(os.CopyFS(m.dir, os.DirFS(filepath.Join(demo, "policies"))))
	m.must(os.CopyFS(filepath.Join(m.dir, "word-filter/deploy/tls"), os.DirFS(filepath.Join(demo, "tls"))))

	// The backend on this machine keeps the headers of each request by its ID.
	var mu sync.Mutex
	received := map[string]http.Header{}
	l, err := net.Listen("tcp", ":0")
	m.must(err)
	server := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		received[r.Header.Get("x-correlation-id")] = r.Header.Clone()
	})}
	go func() { _ = server.Serve(l) }()
	t.Cleanup(func() { server.Close() })

	// What the platform changes: the agent of the release, the CA of its registry, the
	// backend, the port of these tests, and a name that no other gateway on this machine
	// has.
	agentImage, agentDigest := image(os.Getenv("SPG_DEMO_AGENT"))
	m.edit("configuration/platform/gateways/main.yaml",
		"  name: main\nspec:\n", "  name: demo\nspec:\n  listener: { port: "+listener+" }\n",
		"    image: registry.example.com/gateway/gateway-agent:0.1.0\n    digest: sha256:"+strings.Repeat("a", 64)+"\n",
		"    image: "+agentImage+"\n    digest: "+agentDigest+"\n    ca: ../certificates/policies-ca.pem\n")
	ca, err := os.ReadFile(filepath.Join(demo, "tls/ca.pem"))
	m.must(err)
	m.write("configuration/platform/certificates/policies-ca.pem", string(ca))
	m.edit("configuration/groups/billing/group.yaml", "http://backend.example.com", "http://host.docker.internal:"+strconv.Itoa(l.Addr().(*net.TCPAddr).Port))
	// The same content as at SPG_DEMO_HOST, with TLS and the name that the bundle holds.
	m.write("registry.yaml", `name: symplegate-demo
services:
  registry:
    image: `+os.Getenv("SPG_DEMO_REGISTRY")+`
    environment:
      REGISTRY_HTTP_ADDR: :443
      REGISTRY_HTTP_TLS_CERTIFICATE: /tls/registry.crt
      REGISTRY_HTTP_TLS_KEY: /tls/registry.key
    volumes: ["registry:/var/lib/registry", "`+demo+`/tls:/tls:ro"]
    networks: { default: { aliases: [registry.example.com] } }
volumes:
  registry: { name: `+os.Getenv("SPG_DEMO_VOLUME")+`, external: true }
`)

	spg := os.Getenv("SPG_DEMO_SPG")
	inputs := []string{"--platform", "configuration/platform"}
	policies := []string{"country-allow-list", "json-depth-limit", "request-tag", "response-stamp", "word-filter"}
	for _, p := range policies {
		inputs = append(inputs, "--platform", p+"/definition")
	}
	groups := slices.Concat(inputs, []string{"--source", "configuration/groups"})
	for _, args := range [][]string{
		slices.Concat([]string{"validate"}, groups),
		slices.Concat([]string{"render", "--env", "test", "-o", "out"}, groups),
		{"bundle", "out", "--revision", "111111111111", "-o", "bundle"},
		{"push", "bundle", "--to", host + "/gateway/bundles/main"},
		slices.Concat([]string{"workload", "render", "--env", "test", "--format", "compose", "-o", "word-filter/deploy/gateway.yaml"}, inputs),
	} {
		t.Logf("spg %s\n%s", args[0], m.tool(spg, args...))
	}
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := m.compose("logs", "--no-color", "--tail", "40")
			t.Logf("docker compose logs:\n%s", out)
		}
		if out, err := m.compose("down", "--volumes", "--timeout", "1"); err != nil {
			t.Errorf("docker compose down: %v\n%s", err, out)
		}
	})
	m.tool("docker", "compose", "-f", "registry.yaml", "up", "-d")
	begin := time.Now()
	m.tool("sh", "word-filter/deploy/up.sh", "--wait-timeout", "120")
	m.ready(begin)

	first := m.post("first", "DE", `{"customer":"ACME","lines":[1,2]}`)
	mu.Lock()
	tag := received["first"].Get("x-demo-tag")
	mu.Unlock()
	if first.status != 200 || first.stamp != "trial" || tag != "trial" {
		t.Errorf("the first request: %+v, and the backend has x-demo-tag %q", first, tag)
	}
	var lines []map[string]any
	m.eventually("five policies write a line", 20*time.Second, func() bool { lines = m.lines("first"); return len(lines) >= 5 })
	wrote, ids := []string{}, map[any]bool{}
	for _, l := range lines {
		wrote = append(wrote, fmt.Sprint(l["policy"], " ", l["result"]))
		ids[l["requestId"]] = true
	}
	slices.Sort(wrote)
	want := []string{}
	for _, p := range policies {
		want = append(want, p+" passed")
	}
	if !slices.Equal(wrote, want) || len(ids) != 1 || ids[nil] {
		t.Errorf("the lines are %q with the request IDs %v, want %q with one", wrote, slices.Collect(maps.Keys(ids)), want)
	}

	for _, c := range []struct {
		country, body, code string
		status              int
	}{
		{"FR", `{}`, "country_not_allowed", 403},
		{"DE", "[[[[[[]]]]]]", "json_too_deep", 400},
		{"DE", `{"customer":"forbidden"}`, "word_not_allowed", 400},
	} {
		if got := m.post(c.code, c.country, c.body); got.status != c.status || got.code != c.code {
			t.Errorf("%+v, want %d %s", got, c.status, c.code)
		}
	}
	for _, service := range []string{"service-json-depth-limit-1-0-0", "word-filter"} {
		m.must2(m.compose("stop", service))
		if got := m.post("without-"+service, "DE", "{}"); got.status != 503 || got.code != "policy_unavailable" {
			t.Errorf("without %s: %+v, want 503 policy_unavailable", service, got)
		}
		m.must2(m.compose("start", service))
		m.eventually(service+" answers again", 30*time.Second, func() bool { return m.post("with-"+service, "DE", "{}").status == 200 })
	}
	mu.Lock()
	defer mu.Unlock()
	for id := range received {
		if id != "first" && !strings.HasPrefix(id, "with-") {
			t.Errorf("the request %s has reached the backend", id)
		}
	}
}

// edit replaces texts that stand exactly once in a file: old, new, old, new and so on.
func (m *machine) edit(name string, texts ...string) {
	m.Helper()
	data, err := os.ReadFile(filepath.Join(m.dir, name))
	m.must(err)
	for pair := range slices.Chunk(texts, 2) {
		if bytes.Count(data, []byte(pair[0])) != 1 {
			m.Fatalf("%q does not stand once in %s", pair[0], name)
		}
		data = bytes.Replace(data, []byte(pair[0]), []byte(pair[1]), 1)
	}
	m.write(name, string(data))
}

func (m *machine) must2(out string, err error) {
	m.Helper()
	if err != nil {
		m.Fatalf("%v\n%s", err, out)
	}
}

// answer is what the client of the demo gets.
type answer struct {
	status      int
	code, stamp string
}

// post sends a request with an ID of its own to the gateway.
func (m *machine) post(id, country, body string) answer {
	m.Helper()
	q, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:"+listener+"/v1/invoices", strings.NewReader(body))
	m.must(err)
	q.Host = invoices
	for name, value := range map[string]string{"content-type": "application/json", "x-country": country, "x-correlation-id": id} {
		q.Header.Set(name, value)
	}
	r, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 10 * time.Second}).Do(q)
	if err != nil {
		return answer{code: err.Error()}
	}
	defer r.Body.Close()
	data, _ := io.ReadAll(r.Body)
	var problem struct{ Code string }
	_ = json.Unmarshal(data, &problem)
	return answer{r.StatusCode, problem.Code, r.Header.Get("x-demo-stamp")}
}

// lines returns the lines of the policies about a request, from the logs of all
// containers. Envoy puts its own prefix in front of a line of a Wasm policy.
func (m *machine) lines(id string) (out []map[string]any) {
	m.Helper()
	logs, err := m.compose("logs", "--no-color", "--no-log-prefix")
	m.must2(logs, err)
	for text := range strings.Lines(logs) {
		l := map[string]any{}
		if at := strings.IndexByte(text, '{'); at >= 0 && json.Unmarshal([]byte(text[at:]), &l) == nil && l["event"] == "policy" && l["correlationId"] == id {
			out = append(out, l)
		}
	}
	return out
}
