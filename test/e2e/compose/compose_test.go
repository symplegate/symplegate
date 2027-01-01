// Package compose_test runs what spg workload render --format compose writes
// with Docker Compose (spec 016, Docker Compose). scripts/compose.sh builds
// the images and names them in the environment; without it the tests are
// skipped. TestDemo is the demo of spec 019, which scripts/demo.sh runs.
package compose_test

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"go.yaml.in/yaml/v4"
	"oras.land/oras-go/v2/content/oci"

	"github.com/symplegate/symplegate/internal/registry/registrytest"
)

const (
	// gatewayName is not main, because Compose finds a project by its name,
	// and a gateway main of the machine would go with it.
	gatewayName = "compose-test"
	project     = "symplegate-" + gatewayName
	agent       = "gateway-agent"
	envoy       = "envoy"
	invoices    = "invoices.example.com"
	orders      = "orders.example.com"
	agentURL    = "http://127.0.0.1:8081"
	// listener is not 8080, which something else on the machine may have.
	listener = "18080"
	poll     = 5 * time.Second

	// secret is that of the client shop. The entry of its credential holds a
	// $ besides, which the default format of an env_file replaces.
	secret  = "the-secret-of-the-shop"
	comment = `$x ${HOME} $$y 'z'`
	// pattern is the subject of a keyless signer, with every kind of $.
	pattern = `^a$(b)$$c$`
)

// machine is a directory with a configuration, on a machine with Docker.
type machine struct {
	*testing.T
	dir, tools string
	backend    string // its port
	moduleRef  string // the image of the Wasm policy with its digest
	module     []byte
	files      []string // the Compose files
}

func setup(t *testing.T) *machine {
	tools := os.Getenv("SPG_COMPOSE_TOOLS")
	if tools == "" {
		t.Skip("scripts/compose.sh runs these tests with Docker Compose")
	}
	m := &machine{T: t, dir: t.TempDir(), tools: tools, files: []string{"compose.yaml"}}
	// The agent, user 10001, reads the bundle below this directory.
	for _, dir := range []string{filepath.Dir(m.dir), m.dir} {
		m.must(os.Chmod(dir, 0o755))
	}
	// Envoy reaches the backend at an address of the machine, so it listens
	// on all of them.
	l, err := net.Listen("tcp", ":0")
	m.must(err)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "backend") })}
	go func() { _ = server.Serve(l) }()
	t.Cleanup(func() { server.Close() })
	m.backend = strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	m.module, err = os.ReadFile(tools + "/spg-client-contract.wasm")
	m.must(err)
	t.Cleanup(func() {
		if t.Failed() {
			m.T = t
			for _, args := range [][]string{{"ps", "-a"}, {"logs", "--no-color", "--tail", "20"}} {
				out, _ := m.compose(args...)
				t.Logf("docker compose %s:\n%s", strings.Join(args, " "), out)
			}
		}
		if out, err := m.compose("down", "--volumes", "--timeout", "1"); err != nil {
			t.Errorf("docker compose down: %v\n%s", err, out)
		}
	})
	return m
}

func (m *machine) must(err error) {
	m.Helper()
	if err != nil {
		m.Fatal(err)
	}
}

func (m *machine) write(name, text string) {
	m.Helper()
	path := filepath.Join(m.dir, name)
	m.must(os.MkdirAll(filepath.Dir(path), 0o755))
	m.must(os.WriteFile(path, []byte(text), 0o644))
}

// run runs a program in the directory and returns its output, standard error
// behind it.
func (m *machine) run(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = m.dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (m *machine) tool(name string, args ...string) string {
	m.Helper()
	out, err := m.run(name, args...)
	if err != nil {
		m.Fatalf("%s %s: %v\n%s", filepath.Base(name), strings.Join(args, " "), err, out)
	}
	return out
}

// compose runs Docker Compose from another directory, because a path in the
// file counts from the directory of the file.
func (m *machine) compose(args ...string) (string, error) {
	all := []string{"compose"}
	for _, f := range m.files {
		all = append(all, "-f", filepath.Join(m.dir, f))
	}
	cmd := exec.Command("docker", append(all, args...)...)
	cmd.Dir = os.TempDir()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// up starts everything and waits until Envoy serves. Compose itself waits
// only until Envoy runs, because Envoy has no health check there: whether it
// is ready says the agent (spec 016, Restarts).
func (m *machine) up() {
	m.Helper()
	begin := time.Now()
	if out, err := m.compose("up", "-d", "--wait", "--wait-timeout", "120"); err != nil {
		m.Fatalf("docker compose up: %v\n%s", err, out)
	}
	m.ready(begin)
}

// ready waits for Envoy after an up that has begun at a time.
func (m *machine) ready(begin time.Time) {
	m.Helper()
	after := time.Since(begin)
	m.eventually("Envoy is ready", 30*time.Second, func() bool {
		r, err := http.Get(agentURL + "/envoy/ready")
		if err != nil {
			return false
		}
		r.Body.Close()
		return r.StatusCode == http.StatusOK
	})
	m.Logf("up took %v, and Envoy was ready after %v", after.Round(100*time.Millisecond), time.Since(begin).Round(100*time.Millisecond))
}

func (m *machine) eventually(what string, timeout time.Duration, ok func() bool) {
	m.Helper()
	for end := time.Now().Add(timeout); !ok(); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			m.Fatalf("%s: not within %v", what, timeout)
		}
	}
}

// ask requests an API from an address and returns 0 without an answer.
func ask(address, host, secret string) (int, string) {
	q, err := http.NewRequest(http.MethodGet, "http://"+address+"/", nil)
	if err != nil {
		return 0, err.Error()
	}
	q.Host = host
	if secret != "" {
		q.Header.Set("X-Client-Id", "shop")
		q.Header.Set("X-Client-Secret", secret)
	}
	r, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}).Do(q)
	if err != nil {
		return 0, err.Error()
	}
	defer r.Body.Close()
	body, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(body)
}

// serves reports whether both APIs answer through Envoy and the services.
func (m *machine) serves() bool {
	a, body := ask("127.0.0.1:"+listener, invoices, secret)
	b, _ := ask("127.0.0.1:"+listener, orders, "")
	return a == http.StatusOK && b == http.StatusOK && body == "backend"
}

// status returns /status of the agent, as text too.
func (m *machine) status() (s struct {
	Applied struct{ Digest string }
	InSync  bool
}, text string) {
	r, err := http.Get(agentURL + "/status")
	if err != nil {
		return s, err.Error()
	}
	defer r.Body.Close()
	data, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(data, &s)
	return s, string(data)
}

// container is what Docker says about the container of a service.
type container struct {
	ID           string `json:"Id"`
	RestartCount int
	State        struct {
		Pid       int
		StartedAt string
		Status    string
		Health    struct{ Status string }
	}
	Config struct {
		Env []string
	}
	HostConfig struct {
		ReadonlyRootfs, Privileged bool
		CapAdd, CapDrop            []string
		SecurityOpt                []string
		Memory, MemorySwap         int64
	}
	NetworkSettings struct {
		Networks map[string]struct{ IPAddress, Gateway string }
	}
}

func (m *machine) container(service string) container {
	m.Helper()
	var out []container
	m.must(json.Unmarshal([]byte(m.tool("docker", "inspect", project+"-"+service+"-1")), &out))
	return out[0]
}

func (c container) address() string {
	for _, n := range c.NetworkSettings.Networks {
		return n.IPAddress
	}
	return ""
}

func (c container) variable(name string) string {
	for _, v := range c.Config.Env {
		if value, ok := strings.CutPrefix(v, name+"="); ok {
			return value
		}
	}
	return ""
}

// service asks a local service over its port, from a container in the network
// of the services.
func (m *machine) service(name, path string) map[string]any {
	m.Helper()
	out := m.tool("docker", "run", "--rm", "--network", project+"_spg-services", os.Getenv("SPG_COMPOSE_HELPER"), "client", "get", "http://service-"+name+path)
	var answer struct {
		Body, Error string
	}
	m.must(json.Unmarshal([]byte(out), &answer))
	var body map[string]any
	if json.Unmarshal([]byte(answer.Body), &body) != nil && answer.Error == "" {
		m.Fatalf("%s%s answers %q", name, path, answer.Body)
	}
	return body
}

// image splits a reference into its name and its digest.
func image(ref string) (string, string) {
	name, digest, _ := strings.Cut(strings.TrimSpace(ref), "@")
	return name, digest
}

// configuration writes the gateway with two local services and a policy in
// Wasm, for two environments: local reads the bundle from a directory and the
// credentials from variables, files reads both from elsewhere.
func (m *machine) configuration() {
	m.Helper()
	envoyRef, err := os.ReadFile("../../../scripts/envoy-image.txt")
	m.must(err)
	envoyImage, envoyDigest := image(string(envoyRef))
	agentImage, agentDigest := image(os.Getenv("SPG_COMPOSE_AGENT"))
	helperImage, helperDigest := image(os.Getenv("SPG_COMPOSE_HELPER"))
	manifest := m.manifest()
	m.moduleRef = "registry.example.com/policies/spg-client-contract:1.3.0@" + digest.FromBytes(manifest).String()

	m.write("platform/gateways/main.yaml", `apiVersion: symplegate.org/v1alpha1
kind: Gateway
metadata: { name: `+gatewayName+` }
spec:
  apis: { selector: {} }
  listener: { port: `+listener+` }
  bundle: { repository: registry.example.com/bundles/main, allowedSources: [registry.example.com/policies/] }
  envoy: { image: "`+envoyImage+`", digest: "`+envoyDigest+`" }
  agent: { image: "`+agentImage+`", digest: "`+agentDigest+`", pollInterval: `+poll.String()+` }
  drainTime: 2s
  resources:
    envoy: { cpu: 250m, memory: 320Mi }
`)
	m.write("platform/gateways/main.local.yaml", `apiVersion: symplegate.org/v1alpha1
kind: GatewayOverride
metadata: { gateway: `+gatewayName+`, environment: local }
spec:
  compose: { layout: bundles/main, credentialsEnvFile: credentials.env }
`)
	m.write("platform/environments/local.yaml", `apiVersion: symplegate.org/v1alpha1
kind: Environment
metadata: { name: local }
spec:
  secretStore: { type: env }
  trust:
    signers:
      - { name: ci, keyless: { issuer: "https://token.example.com", subjectRegexp: '`+pattern+`', trustedRoot: files/root.json } }
    verify:
      bundle: { signers: [ci], mode: "off" }
`)
	m.write("platform/environments/files/root.json", `{ "mediaType": "application/vnd.dev.sigstore.trustedroot+json;version=0.1", "certificateAuthorities": [{ "uri": "https://fulcio.example.com" }] }`)
	for _, name := range []string{"acme-a", "acme-b"} {
		m.write("platform/definitions/"+name+".yaml", `apiVersion: symplegate.org/v1alpha1
kind: PolicyDefinition
metadata: { name: `+name+`, version: 1.0.0 }
spec:
  interface: { category: validation, directions: [request], capabilities: [can-reject], configSchema: { type: object } }
  implementation:
    type: extProc
    service: `+name+`
    local: { image: "`+helperImage+`", digest: "`+helperDigest+`", resources: { cpu: 10m, memory: 64Mi } }
    needs: [requestHeaders]
    timeout: 2s
    onFailure: deny
`)
	}
	definition, err := os.ReadFile("../render/testdata/definitions/spg-client-contract.yaml")
	m.must(err)
	ref, sum := image(m.moduleRef)
	m.write("platform/definitions/spg-client-contract.yaml", strings.NewReplacer(
		"registry.internal/gateway/policies/spg-client-contract:1.3.0", ref, "sha256:"+strings.Repeat("1", 64), sum).Replace(string(definition)))
	for _, name := range []string{"spg-rate-limit", "spg-contract-rate-limit"} { // for the plan
		data, err := os.ReadFile("../render/testdata/definitions/" + name + ".yaml")
		m.must(err)
		m.write("platform/definitions/"+name+".yaml", string(data))
	}
	m.write("groups/sales/group.yaml", "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata: { name: sales }\nspec: { owner: team@example.com, clients: { shop: {} } }\n")
	m.write("groups/billing/contracts/shop.yaml", "apiVersion: symplegate.org/v1alpha1\nkind: Contract\nspec: { client: \"sales:shop\", api: \"billing:invoices\", plan: gold }\n")
	m.group("")
	m.write("credentials.env", "# one credential per line\nSPG_CREDENTIAL_SALES_SHOP="+m.credential()+"\n")
}

func (m *machine) credential() string {
	sum := sha256.Sum256([]byte(secret))
	data, err := json.Marshal(map[string]string{"sha256": hex.EncodeToString(sum[:]), "comment": comment})
	m.must(err)
	return string(data)
}

// group writes the APIs. note changes the bundle and nothing that Envoy does.
func (m *machine) group(note string) {
	m.Helper()
	extra := ""
	if note != "" {
		extra = "    " + note + ": { host: " + note + ".example.com, upstream: \"http://host.docker.internal:" + m.backend + "\" }\n"
	}
	m.write("groups/billing/group.yaml", `apiVersion: symplegate.org/v1alpha1
kind: Group
metadata: { name: billing }
spec:
  owner: team@example.com
  apis:
    invoices:
      host: `+invoices+`
      upstream: http://host.docker.internal:`+m.backend+`
      plans: { gold: { rateLimit: { requests: 1000, per: 1s } } }
      policies: [ { ref: spg-client-contract@1 }, { ref: acme-a@1 }, { ref: acme-b@1 } ]
    orders:
      host: `+orders+`
      upstream: http://host.docker.internal:`+m.backend+`
      policies: [ { ref: acme-a@1 } ]
`+extra)
}

// manifest is that of the image with the Wasm module.
func (m *machine) manifest() []byte {
	return fmt.Appendf(nil, `{"schemaVersion":2,"mediaType":%q,"config":{"mediaType":"application/vnd.wasm.config.v0+json","digest":%q,"size":2},"layers":[{"mediaType":"application/wasm","digest":%q,"size":%d}]}`,
		ocispec.MediaTypeImageManifest, digest.FromString("{}"), digest.FromBytes(m.module), len(m.module))
}

// render writes the workload of an environment.
func (m *machine) render(env string) {
	m.Helper()
	m.tool(m.tools+"/spg", "workload", "render", "--platform", "platform", "--env", env, "--format", "compose", "-o", "compose.yaml")
}

// bundle builds the bundle of an environment as the spec shows it: remove the
// layout, build it again and copy the Wasm module into it, as oras cp
// --to-oci-layout does. It returns the digest of the bundle.
func (m *machine) bundle(env, layout string) string {
	m.Helper()
	for _, dir := range []string{"out", layout} {
		m.must(os.RemoveAll(filepath.Join(m.dir, dir)))
	}
	m.tool(m.tools+"/spg", "render", "--platform", "platform", "--source", "groups", "--env", env, "-o", "out")
	m.tool(m.tools+"/spg", "bundle", "out", "--revision", strings.Repeat("a", 40), "-o", layout)
	var index ocispec.Index
	data, err := os.ReadFile(filepath.Join(m.dir, layout, "index.json"))
	m.must(err)
	m.must(json.Unmarshal(data, &index))
	store, err := oci.New(filepath.Join(m.dir, layout))
	m.must(err)
	for _, part := range []struct {
		mediaType string
		data      []byte
	}{{"application/vnd.wasm.config.v0+json", []byte("{}")}, {"application/wasm", m.module}, {ocispec.MediaTypeImageManifest, m.manifest()}} {
		d := ocispec.Descriptor{MediaType: part.mediaType, Digest: digest.FromBytes(part.data), Size: int64(len(part.data))}
		if ok, err := store.Exists(m.Context(), d); err != nil || ok {
			m.must(err)
			continue
		}
		m.must(store.Push(m.Context(), d, bytes.NewReader(part.data)))
	}
	return index.Manifests[0].Digest.String()
}

// otherAddress returns an IPv4 address of the machine that is not of its
// loopback interface.
func otherAddress(t *testing.T) string {
	t.Helper()
	all, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			return n.IP.String()
		}
	}
	t.Fatal("the machine has no address besides its loopback interface")
	return ""
}

func open(address string) bool {
	c, err := net.DialTimeout("tcp", address, 2*time.Second)
	if err == nil {
		c.Close()
	}
	return err == nil
}

// A gateway with a bundle from a directory and an env store (spec 016,
// criteria 7 to 13).
func TestCompose(t *testing.T) {
	m := setup(t)
	m.configuration()
	m.render("local")
	run := func(name string, f func(*machine)) {
		t.Run(name, func(t *testing.T) {
			parent := m.T
			m.T = t
			defer func() { m.T = parent }()
			f(m)
		})
		if t.Failed() {
			t.FailNow() // the next steps build on this one
		}
	}
	run("missing directory", (*machine).missingDirectory)
	run("no bundle", (*machine).noBundle)
	run("start", (*machine).start)
	run("dollar signs", (*machine).dollars)
	run("rights", (*machine).rights)
	run("ports", (*machine).ports)
	run("restarts", (*machine).restarts)
	run("new bundle", (*machine).newBundle)
	run("another list of services", (*machine).otherServices)
	run("restart of Docker", (*machine).restartDocker)
}

// Without the directory above the layout, up stops and names it. Docker would
// otherwise create it for root.
func (m *machine) missingDirectory() {
	out, err := m.compose("up", "-d", "--wait", "--wait-timeout", "20")
	if err == nil || !strings.Contains(out, "bundles") || !strings.Contains(out, "does not exist") {
		m.Errorf("without the directory: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "bundles")); err == nil {
		m.Error("somebody created the directory bundles")
	}
}

// Criterion 12.
func (m *machine) noBundle() {
	m.must(os.Mkdir(filepath.Join(m.dir, "bundles"), 0o755))
	// Compose before 5.8 takes a wait that runs out for a success at times,
	// and starts Envoy, which restarts until the files of the agent are there.
	_, err := m.compose("up", "-d", "--wait", "--wait-timeout", "20")
	m.Logf("up: %v, and Envoy is %s", err, m.container(envoy).State.Status)
	if h := m.container(agent).State.Health.Status; h != "starting" {
		m.Errorf("the agent is %s", h)
	}
	if m.serves() {
		m.Error("requests succeed without a bundle")
	}
	if _, text := m.status(); !strings.Contains(text, `"AGENT_REGISTRY"`) {
		m.Errorf("/status has no AGENT_REGISTRY: %s", text)
	}
	if out, err := m.compose("logs", agent); err != nil || !strings.Contains(out, "bundle.layout: no such file or directory") {
		m.Errorf("the log of the agent does not name the layout: %v\n%s", err, out)
	}
}

// Criterion 7, and the second half of 12.
func (m *machine) start() {
	want := m.bundle("local", "bundles/main")
	m.up()
	if code, body := ask("127.0.0.1:"+listener, invoices, secret); code != 200 || body != "backend" {
		m.Errorf("a request: %d %s", code, body)
	}
	if s, text := m.status(); s.Applied.Digest != want || !s.InSync {
		m.Errorf("applied is %s, want %s: %s", s.Applied.Digest, want, text)
	}
	if code, body := ask("127.0.0.1:"+listener, "nobody.example.com", ""); code != 404 {
		m.Errorf("a host without an API: %d %s", code, body)
	}
	// Both services saw the request. The file system of a volume in memory has
	// the owner and mode of the spec.
	for _, name := range []string{"acme-a:8091", "acme-b:8092"} {
		out := m.tool("docker", "run", "--rm", "--network", project+"_spg-services", os.Getenv("SPG_COMPOSE_HELPER"), "client", "get", "http://service-"+name+"/metrics")
		if !strings.Contains(out, "spg_helper_requests_total ") || strings.Contains(out, "spg_helper_requests_total 0") {
			m.Errorf("%s saw no request: %s", name, out)
		}
	}
	for volume, want := range map[string]string{"spg-generated": "10001:101 750", "spg-admin": "101:101 750", "spg-proc": "0:101 1770", "spg-files": "10001:101 755", "spg-state": "10001:101 755"} {
		out := m.tool("docker", "run", "--rm", "--network", "none", "--user", "0", "-v", project+"_"+volume+":/v", "--entrypoint", "stat", m.envoyImage(), "-c", "%u:%g %a", "/v")
		if strings.TrimSpace(out) != want {
			m.Errorf("%s has %s, want %s", volume, strings.TrimSpace(out), want)
		}
	}
}

func (m *machine) envoyImage() string {
	m.Helper()
	data, err := os.ReadFile("../../../scripts/envoy-image.txt")
	m.must(err)
	return strings.TrimSpace(string(data))
}

// Criterion 13.
func (m *machine) dollars() {
	c := m.container(agent)
	var config struct {
		Trust struct {
			Signers []struct {
				Keyless struct{ SubjectRegexp string }
			}
		}
	}
	m.must(json.Unmarshal([]byte(c.variable("SPG_AGENT_CONFIG")), &config))
	if s := config.Trust.Signers; len(s) != 1 || s[0].Keyless.SubjectRegexp != pattern {
		m.Errorf("the pattern reaches the agent as %+v, want %s", s, pattern)
	}
	if got := c.variable("SPG_CREDENTIAL_SALES_SHOP"); got != m.credential() {
		m.Errorf("the credential reaches the agent as\n%s\nwant\n%s", got, m.credential())
	}
	if code, body := ask("127.0.0.1:"+listener, invoices, "another"); code != 401 {
		m.Errorf("another secret: %d %s", code, body)
	}
	// Nobody but the agent has the credentials.
	for _, service := range []string{"service-acme-a", "service-acme-b", envoy} {
		if m.container(service).variable("SPG_CREDENTIAL_SALES_SHOP") != "" {
			m.Errorf("%s has the credential of the shop", service)
		}
	}
}

// Criterion 8.
func (m *machine) rights() {
	for name, port := range map[string]string{"acme-a": "8091", "acme-b": "8092"} {
		got := m.service(name+":"+port, "/checks")
		want := map[string]any{"generated": false, "adminSocket": false, "token": false, "writeRoot": false, "writeTmp": false, "writeProc": true, "otherSockets": 1.0, "replacedOthers": false}
		for k, v := range want {
			if got[k] != v {
				m.Errorf("%s: %s is %v, want %v", name, k, got[k], v)
			}
		}
	}
	for _, service := range []string{"service-acme-a", "service-acme-b", agent, envoy} {
		h := m.container(service).HostConfig
		if !h.ReadonlyRootfs || h.Privileged || len(h.CapAdd) > 0 || !slices.Equal(h.CapDrop, []string{"ALL"}) || !slices.Contains(h.SecurityOpt, "no-new-privileges:true") {
			m.Errorf("%s is not hardened: %+v", service, h)
		}
		if h.Memory == 0 || h.MemorySwap != h.Memory {
			m.Errorf("%s may use %d bytes of memory, and %d with swap", service, h.Memory, h.MemorySwap)
		}
	}
	reach := func(address string) bool { return m.service("acme-a:8091", "/open?address="+address)["open"] == true }
	if !reach("service-acme-b:8092") {
		m.Error("the check for a connection finds none")
	}
	for what, address := range map[string]string{
		"the agent": m.container(agent).address() + ":8081", "the drain port": m.container(agent).address() + ":8082",
		"Envoy": m.container(envoy).address() + ":" + listener, "the backend": "host.docker.internal:" + m.backend,
		"an address outside": "1.1.1.1:443",
	} {
		if reach(address) {
			m.Errorf("a service reaches %s at %s", what, address)
		}
	}
	for service, c := range map[string]container{agent: m.container(agent), envoy: m.container(envoy)} {
		if len(c.NetworkSettings.Networks) != 1 || c.address() == "" {
			m.Errorf("%s has the networks %v", service, c.NetworkSettings.Networks)
		}
	}
	// The machine itself: at an address of its own, and at the one that
	// Docker on Linux gives it in an ordinary internal network, the first of
	// the network.
	var network []struct {
		IPAM struct{ Config []struct{ Subnet string } }
	}
	m.must(json.Unmarshal([]byte(m.tool("docker", "network", "inspect", project+"_spg-services")), &network))
	subnet, err := netip.ParsePrefix(network[0].IPAM.Config[0].Subnet)
	m.must(err)
	for _, address := range []string{otherAddress(m.T), subnet.Masked().Addr().Next().String()} {
		if reach(address + ":" + m.backend) {
			m.Errorf("a service reaches the machine at %s", address)
		}
	}
}

// Criterion 9.
func (m *machine) ports() {
	elsewhere := otherAddress(m.T)
	if !open(elsewhere + ":" + m.backend) {
		m.Fatalf("the backend does not answer on %s, so this test finds nothing", elsewhere)
	}
	for _, port := range []string{listener, "8081"} {
		if !open("127.0.0.1:" + port) {
			m.Errorf("127.0.0.1:%s does not answer", port)
		}
		if open(elsewhere + ":" + port) {
			m.Errorf("%s:%s answers", elsewhere, port)
		}
	}
	for _, port := range []string{"8082", "8091", "8092"} {
		for _, address := range []string{"127.0.0.1", elsewhere} {
			if open(address + ":" + port) {
				m.Errorf("%s:%s answers", address, port)
			}
		}
	}
	// Linux has a route to the containers, so the machine reaches what is
	// not published as well. Nobody may drain Envoy this way.
	container := m.container(agent).address()
	m.Logf("the machine reaches the containers at their addresses: %t", open(container+":8081"))
	if open(container + ":8082") {
		m.Errorf("%s:8082 answers", container)
	}
}

// Criterion 10: a process that ends is started again. docker kill is no
// crash: Docker takes it for the wish of a user.
func (m *machine) restarts() {
	for _, service := range []string{"service-acme-a", agent, envoy} {
		before := m.container(service)
		m.tool("docker", "run", "--rm", "--privileged", "--pid", "host", "--network", "none", "--user", "0", "--entrypoint", "sh", m.envoyImage(), "-c", "kill -9 "+strconv.Itoa(before.State.Pid))
		begin := time.Now()
		m.eventually(service+" runs again and requests succeed", time.Minute, func() bool {
			after := m.container(service)
			return after.State.Status == "running" && after.State.Pid != before.State.Pid && after.RestartCount == before.RestartCount+1 && m.serves()
		})
		m.Logf("%s: requests succeed %v after it was killed", service, time.Since(begin).Round(100*time.Millisecond))
	}
	m.eventually("the agent has its bundle", 30*time.Second, func() bool { s, _ := m.status(); return s.InSync })
}

// Criterion 11.
func (m *machine) newBundle() {
	services := []string{"service-acme-a", "service-acme-b", agent, envoy}
	before := map[string]container{}
	for _, s := range services {
		before[s] = m.container(s)
	}
	m.group("reports")
	want := m.bundle("local", "bundles/main")
	begin := time.Now()
	m.eventually("the agent applies the new bundle", 2*poll, func() bool { s, _ := m.status(); return s.Applied.Digest == want && s.InSync })
	m.Logf("applied after %v", time.Since(begin).Round(100*time.Millisecond))
	if code, body := ask("127.0.0.1:"+listener, "reports.example.com", ""); code != 200 {
		m.Errorf("the new API: %d %s", code, body)
	}

	known := map[string]bool{want: true}
	for i, end := 0, time.Now().Add(time.Minute); time.Now().Before(end); i++ {
		next := time.Now().Add(time.Second)
		m.group("r" + strconv.Itoa(i))
		want = m.bundle("local", "bundles/main")
		known[want] = true
		if s, text := m.status(); !known[s.Applied.Digest] {
			m.Errorf("the agent applied %q: %s", s.Applied.Digest, text)
		}
		if !m.serves() {
			m.Error("a request fails while the layout changes")
		}
		time.Sleep(time.Until(next))
	}
	m.eventually("the agent has the last bundle", 6*poll, func() bool { s, _ := m.status(); return s.Applied.Digest == want && s.InSync })
	m.Logf("%d bundles", len(known))
	for _, s := range services {
		if after := m.container(s); after.ID != before[s].ID || after.State.StartedAt != before[s].State.StartedAt {
			m.Errorf("%s was started again at %s", s, after.State.StartedAt)
		}
	}
}

// A service that sorts first gives every other one another user, while the
// volume with their sockets stays mounted. Without it the old users are back.
func (m *machine) otherServices() {
	const definition = "platform/definitions/acme-0.yaml"
	data, err := os.ReadFile(filepath.Join(m.dir, "platform/definitions/acme-a.yaml"))
	m.must(err)
	for _, tt := range []struct {
		what   string
		change func()
		port   string // of acme-a
		others float64
	}{
		{"a new service", func() { m.write(definition, strings.ReplaceAll(string(data), "acme-a", "acme-0")) }, "8092", 2},
		{"a removed service", func() { m.must(os.Remove(filepath.Join(m.dir, definition))) }, "8091", 1},
	} {
		tt.change()
		m.render("local")
		if out, err := m.compose("up", "-d", "--wait", "--wait-timeout", "120", "--remove-orphans"); err != nil {
			m.Fatalf("%s: docker compose up: %v\n%s", tt.what, err, out)
		}
		m.eventually(tt.what+": requests succeed", 30*time.Second, m.serves)
		if got := m.service("acme-a:"+tt.port, "/checks"); got["otherSockets"] != tt.others || got["replacedOthers"] != false {
			m.Errorf("%s: acme-a sees %v", tt.what, got)
		}
	}
}

// Criterion 10, the restart of Docker.
func (m *machine) restartDocker() {
	command := os.Getenv("SPG_COMPOSE_RESTART")
	if command == "" {
		m.Skip("SPG_COMPOSE_RESTART names no command that restarts Docker")
	}
	before := m.container(envoy).State.StartedAt
	m.tool("sh", "-c", command)
	m.eventually("Docker answers", time.Minute, func() bool { _, err := m.run("docker", "info"); return err == nil })
	begin := time.Now()
	m.eventually("requests succeed", 2*time.Minute, m.serves)
	m.Logf("requests succeed %v after Docker answers", time.Since(begin).Round(100*time.Millisecond))
	if after := m.container(envoy).State.StartedAt; after == before {
		m.Error("Docker was not restarted")
	}
}

// A bundle from a registry with a login, a file store, and a second Compose
// file of the platform (spec 016, The compose block of the Gateway).
func TestComposeFiles(t *testing.T) {
	m := setup(t)
	m.configuration()

	// The registry asks for the login of the agent.
	const host, user, password = "registry.example.com", "gateway", "password-of-the-gateway"
	cert, _ := registrytest.NewCertificate(t)
	r := registrytest.New()
	l, err := net.Listen("tcp", ":0")
	m.must(err)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if u, p, _ := q.BasicAuth(); u != user || p != password {
			w.Header().Set("WWW-Authenticate", `Basic realm="registry"`)
			registrytest.Fail(w, http.StatusUnauthorized, "UNAUTHORIZED")
			return
		}
		r.ServeHTTP(w, q)
	}))
	server.Listener.Close()
	server.Listener, server.TLS = l, &tls.Config{Certificates: []tls.Certificate{*cert}}
	server.StartTLS()
	defer server.Close()
	name := host + ":" + strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	m.write("platform/files/ca.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]})))
	m.write("platform/environments/files.yaml", `apiVersion: symplegate.org/v1alpha1
kind: Environment
metadata: { name: files }
spec: { secretStore: { type: file, pathPrefix: /var/run/secrets/gateway } }
`)
	m.write("platform/gateways/main.files.yaml", `apiVersion: symplegate.org/v1alpha1
kind: GatewayOverride
metadata: { gateway: `+gatewayName+`, environment: files }
spec:
  bundle: { repository: `+name+`/bundles/main, allowedSources: [`+name+`/policies/] }
  agent: { ca: ../files/ca.pem }
  compose: { credentialsDirectory: "secrets: $x", registryAuthFile: login.json }
`)
	definition := filepath.Join(m.dir, "platform/definitions/spg-client-contract.yaml")
	data, err := os.ReadFile(definition)
	m.must(err)
	m.must(os.WriteFile(definition, bytes.ReplaceAll(data, []byte(host+"/"), []byte(name+"/")), 0o644))
	m.write("secrets: $x/sales/shop", m.credential())
	m.write("login.json", `{"auths":{"`+name+`":{"auth":"`+base64.StdEncoding.EncodeToString([]byte(user+":"+password))+`"}}}`)

	want := m.bundle("files", "layout")
	m.push(r, "bundles/main", "policies/spg-client-contract", "files", want)
	m.render("files")
	elsewhere := otherAddress(t)
	// The registry has no name in a DNS. The listener faces the network.
	m.write("site.yaml", `services:
  gateway-agent:
    extra_hosts: ["`+host+`:host-gateway"]
  envoy:
    ports: !override ["18081:`+listener+`"]
`)
	m.files = append(m.files, "site.yaml")
	m.up()
	if s, text := m.status(); s.Applied.Digest != want || !s.InSync {
		t.Errorf("applied is %s, want %s: %s", s.Applied.Digest, want, text)
	}
	for _, address := range []string{"127.0.0.1:18081", elsewhere + ":18081"} {
		if code, body := ask(address, invoices, secret); code != 200 {
			t.Errorf("%s: a request: %d %s", address, code, body)
		}
	}
	if code, _ := ask("127.0.0.1:18081", invoices, "another"); code != 401 {
		t.Errorf("another secret: %d", code)
	}
	if open("127.0.0.1:" + listener) {
		t.Error("the port of the output is still published")
	}
}

// push stores every blob of the layout in the registry, the bundle under the
// tag of its environment.
func (m *machine) push(r *registrytest.Registry, bundles, policies, env, want string) {
	m.Helper()
	m.must(filepath.WalkDir(filepath.Join(m.dir, "layout/blobs"), func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if "sha256:"+e.Name() == want {
			r.Put(bundles, env, ocispec.MediaTypeImageManifest, data)
			return nil
		}
		r.PutBlob(bundles, data)
		r.PutBlob(policies, data)
		return nil
	}))
	r.Put(policies, "1.3.0", ocispec.MediaTypeImageManifest, m.manifest())
}

// Docker Compose reads every expected file of the golden tests, and what it
// reads names only what the pod has (spec 016, criterion 6).
func TestComposeConfig(t *testing.T) {
	if os.Getenv("SPG_COMPOSE_TOOLS") == "" {
		t.Skip("scripts/compose.sh runs these tests with Docker Compose")
	}
	golden, err := filepath.Glob("../../../testdata/workload/*/*.compose.yaml")
	if err != nil || len(golden) < 4 {
		t.Fatalf("%d golden files, %v", len(golden), err)
	}
	for _, path := range golden {
		t.Run(filepath.Base(filepath.Dir(path))+"/"+filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			for name, text := range map[string]string{"compose.yaml": string(data), "credentials.env": ""} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("docker", "compose", "config", "--services")
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			var file struct{ Services map[string]any }
			if err := yaml.Unmarshal(data, &file); err != nil {
				t.Fatal(err)
			}
			got := strings.Fields(string(out))
			if len(got) != len(file.Services) || !slices.Contains(got, agent) || !slices.Contains(got, envoy) || !slices.Contains(got, "spg-volumes") {
				t.Errorf("Compose reads the services %q", got)
			}
		})
	}
}
