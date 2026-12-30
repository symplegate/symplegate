package workload

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	bootstrapv3 "github.com/envoyproxy/go-control-plane/envoy/config/bootstrap/v3"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/andreaseri/gatewright/internal/agent/config"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
)

const (
	header = "apiVersion: gatewright.org/v1alpha1\n"
	digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	key    = `"-----BEGIN PUBLIC KEY-----\nMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEICXtitBk5ZF+xFeRsPSGiXY8foXd\nzRO0SNDe34IEe/+ElD1d8UbZ9ZLHuM8VNVpFgHoQ5sGtE+15hl2FVuKTzQ==\n-----END PUBLIC KEY-----\n"`
	vault  = "secretStore: { type: vault, address: \"https://vault.internal:8200\", auth: { method: kubernetes, role: r }, pathPrefix: kv/gateway }"
)

// gatewayText is a Gateway with a rest of its spec.
func gatewayText(name, rest string) string {
	return header + "kind: Gateway\nmetadata: { name: " + name + " }\nspec:\n  apis: { selector: {} }\n  bundle: { repository: r.io/b/" + name + " }\n" +
		"  envoy: { image: \"envoyproxy/envoy:v1.40.2\", digest: \"" + digest + "\" }\n  agent: { image: \"r.io/agent:0.1.0\", digest: \"" + digest + "\" }\n" + rest
}

func environmentText(spec string) string {
	return header + "kind: Environment\nmetadata: { name: prod }\nspec: { " + spec + " }\n"
}

func definitionText(name, service, resources string) string {
	return header + "kind: PolicyDefinition\nmetadata: { name: " + name + ", version: 1.0.0 }\nspec:\n" +
		"  interface: { category: traffic, directions: [request], capabilities: [], configSchema: true }\n" +
		"  implementation: { type: extProc, service: " + service + ", timeout: 1s, onFailure: deny, local: { image: \"r.io/" + name + ":1.0.0\", digest: \"" + digest + "\"" + resources + " } }\n"
}

// fromFiles builds the workload of a gateway from platform files, for prod
// and a bundle, "" for none.
func fromFiles(t *testing.T, gw, bundle string, files map[string]string) (*Workload, error) {
	t.Helper()
	return fromFilesWith(t, gw, bundle, files, false)
}

// fromFilesWith builds for a pod or for Compose.
func fromFilesWith(t *testing.T, gw, bundle string, files map[string]string, compose bool) (*Workload, error) {
	t.Helper()
	t.Chdir(t.TempDir())
	for name, text := range files {
		path := filepath.Join("platform", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, fs, err := index.Build([]load.Input{{Value: "platform/", Path: "platform", Platform: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) > 0 {
		t.Fatalf("findings: %v", fs)
	}
	in := input(t, b, gw, "prod", bundle)
	in.Compose = compose
	return Build(in)
}

func mustBuild(t *testing.T, gw, bundle string, files map[string]string) *Workload {
	t.Helper()
	w, err := fromFiles(t, gw, bundle, files)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// agentConfigOf reads the configuration of the agent as the agent does.
func agentConfigOf(t *testing.T, w *Workload) *config.Config {
	t.Helper()
	c, err := config.Read(w.AgentConfig)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A named bundle has the name in the resources, the node, the repository and
// the configuration of the agent.
func TestNamedBundle(t *testing.T) {
	files := map[string]string{
		"main.yaml": gatewayText("main", "  bundles: { finance: { groups: [billing] }, sales: { groups: [sales] } }\n  bundle: { repository: r.io/b/main, allowedSources: [r.io/policies/, r.io/b/main] }\n"),
		"prod.yaml": environmentText(vault),
	}
	files["main.yaml"] = strings.Replace(files["main.yaml"], "  bundle: { repository: r.io/b/main }\n", "", 1)
	w := mustBuild(t, "main", "finance", files)
	if w.Name != "gatewright-main--finance" || w.Instance != "main--finance" || w.Pod.ServiceAccountName != w.Name {
		t.Errorf("names %q, %q, %q", w.Name, w.Instance, w.Pod.ServiceAccountName)
	}
	c := agentConfigOf(t, w)
	if c.Bundle.Name != "finance" || c.Bundle.Repository != "r.io/b/main/finance" {
		t.Errorf("bundle %+v", c.Bundle)
	}
	if want := []string{"r.io/b/main/finance", "r.io/policies/", "r.io/b/main"}; !slices.Equal(c.Registry.AllowedSources, want) {
		t.Errorf("allowed sources %q, want %q", c.Registry.AllowedSources, want)
	}
	var b bootstrapv3.Bootstrap
	if err := protojson.Unmarshal([]byte(w.Bootstrap), &b); err != nil {
		t.Fatal(err)
	}
	if b.Node.Id != "main/finance" || b.Node.Cluster != "main/finance-prod" {
		t.Errorf("node %v", b.Node)
	}
}

// credentials is the volume of the test below in any format.
var credentials = regexp.MustCompile(`(?m)^ *- name: gwr-credentials\n *secret:\n *secretName: gateway-credentials$`)

// A credentials volume from a Secret has the key secret, which the volumes
// of the pod have too; every format writes it.
func TestSecretCredentialsVolume(t *testing.T) {
	w := mustBuild(t, "main", "", map[string]string{
		"main.yaml": gatewayText("main", "  kubernetes: { credentialsVolume: { secret: { secretName: gateway-credentials } } }\n"),
		"prod.yaml": environmentText("secretStore: { type: file, pathPrefix: /var/run/secrets/gateway }"),
	})
	for _, format := range Formats {
		if format == Compose {
			continue
		}
		out, err := w.Write(format)
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if !credentials.Match(out) {
			t.Errorf("%s:\n%s", format, out)
		}
	}
}

// Without a registry Secret nothing names one, and a store of type file has
// its volume where the store looks.
func TestFileStore(t *testing.T) {
	w := mustBuild(t, "main", "", map[string]string{
		"main.yaml": gatewayText("main", "  kubernetes: { serviceAccount: edge, credentialsVolume: { csi: { driver: secrets-store.csi.k8s.io, readOnly: true, volumeAttributes: { secretProviderClass: gw } } } }\n"),
		"prod.yaml": environmentText("secretStore: { type: file, pathPrefix: /var/run/secrets/gateway }"),
	})
	if w.Pod.ServiceAccountName != "edge" || w.Pod.ImagePullSecrets != nil {
		t.Errorf("pod %+v", w.Pod)
	}
	var names []string
	for _, v := range w.Volumes {
		names = append(names, v.Name)
	}
	if want := []string{"gwr-generated", "gwr-admin", "gwr-proc", "gwr-files", "gwr-state", "gwr-credentials"}; !slices.Equal(names, want) {
		t.Errorf("volumes %q, want %q", names, want)
	}
	if csi, ok := w.Volumes[5].Source["csi"].(map[string]any); !ok || csi["driver"] != "secrets-store.csi.k8s.io" || csi["readOnly"] != true {
		t.Errorf("credentials volume %v", w.Volumes[5].Source)
	}
	agent := w.InitContainers[len(w.InitContainers)-1]
	if m := agent.VolumeMounts[len(agent.VolumeMounts)-1]; m != (VolumeMount{"gwr-credentials", "/var/run/secrets/gateway", true}) {
		t.Errorf("mount %+v", m)
	}
	c := agentConfigOf(t, w)
	if c.Registry.AuthFile != "" || c.SecretStore.Type != "file" || c.SecretStore.PathPrefix != "/var/run/secrets/gateway" {
		t.Errorf("configuration %+v", c)
	}
	data, err := w.Write("containers")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "- name: gwr-credentials\n  csi:\n    driver: secrets-store.csi.k8s.io\n    readOnly: true\n") {
		t.Errorf("the volume is not written as it is:\n%s", data)
	}
}

// A store that a pod cannot use builds nothing; WORKLOAD_SECRET_STORE says
// why.
func TestStoreWithoutPod(t *testing.T) {
	for name, store := range map[string]string{
		"env":                   "secretStore: { type: env }",
		"file without a volume": "secretStore: { type: file, pathPrefix: /var/run/x }",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := fromFiles(t, "main", "", map[string]string{"main.yaml": gatewayText("main", ""), "prod.yaml": environmentText(store)}); err == nil {
				t.Error("no error")
			}
		})
	}
}

// Trust keeps the classes bundle and wasm with the signers that they name,
// and embeds the trusted roots (spec 007).
func TestTrust(t *testing.T) {
	root := `{"mediaType": "application/vnd.dev.sigstore.trustedroot+json;version=0.1", "certificateAuthorities": [{"uri": "https://fulcio.example", "n": 1}]}`
	w := mustBuild(t, "main", "", map[string]string{
		"main.yaml": gatewayText("main", ""),
		"prod.yaml": environmentText(vault + `, trust: { signers: [
			{ name: images, publicKey: ` + key + ` },
			{ name: pipeline, publicKey: ` + key + ` },
			{ name: ci, keyless: { issuer: "https://token.actions.githubusercontent.com", subjectRegexp: "^https://github\\.com/org/x/.+$", trustedRoot: files/root.json } },
			{ name: unused, publicKey: ` + key + ` } ],
			verify: { bundle: { signers: [pipeline, ci], mode: warn }, wasm: { signers: [ci], mode: "off" }, image: { signers: [images] } } }`),
		"files/root.json": root,
	})
	c := agentConfigOf(t, w)
	var names []string
	for _, s := range c.Trust.Signers {
		names = append(names, s.Name)
	}
	if want := []string{"pipeline", "ci"}; !slices.Equal(names, want) {
		t.Errorf("signers %q, want %q", names, want)
	}
	if b, wasm := c.Trust.Verify.Bundle, c.Trust.Verify.Wasm; b == nil || b.Mode != "warn" || !slices.Equal(b.Signers, []string{"pipeline", "ci"}) || wasm == nil || wasm.Mode != "off" {
		t.Errorf("classes %+v, %+v", b, wasm)
	}
	k := c.Trust.Signers[1].Keyless
	if k == nil || k.SubjectRegexp != `^https://github\.com/org/x/.+$` || k.Issuer != "https://token.actions.githubusercontent.com" {
		t.Fatalf("keyless %+v", k)
	}
	var got, want any
	if json.Unmarshal(k.TrustedRoot, &got) != nil || json.Unmarshal([]byte(root), &want) != nil || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("trusted root %s", k.TrustedRoot)
	}
	if strings.Contains(w.AgentConfig, "image") || strings.Contains(w.AgentConfig, "unused") {
		t.Errorf("more than bundle and wasm: %s", w.AgentConfig)
	}
	if !strings.Contains(c.Trust.Bundles().Mode, "warn") {
		t.Errorf("the agent does not verify bundles: %+v", c.Trust.Bundles())
	}
}

// Without trust, or without the two classes, the agent gets none.
func TestNoTrust(t *testing.T) {
	for name, env := range map[string]string{
		"none":          vault,
		"other classes": vault + ", trust: { signers: [{ name: images, publicKey: " + key + " }], verify: { image: { signers: [images] } } }",
	} {
		t.Run(name, func(t *testing.T) {
			w := mustBuild(t, "main", "", map[string]string{"main.yaml": gatewayText("main", ""), "prod.yaml": environmentText(env)})
			if strings.Contains(w.AgentConfig, `"trust"`) {
				t.Errorf("trust in %s", w.AgentConfig)
			}
		})
	}
}

// Criterion 9: Envoy gets 512 MiB and the budgets, and its CPU rounded up as
// workers.
func TestEnvoyResources(t *testing.T) {
	for _, tt := range []struct {
		rest, memory, cpu, concurrency string
		heap                           uint64
	}{
		{"", "640Mi", "1", "1", 640 << 20 / 10 * 9},
		{"  resources: { envoy: { cpu: 1500m } }\n", "640Mi", "1500m", "2", 640 << 20 / 10 * 9},
		{"  resources: { envoy: { cpu: 100m, memory: 1G } }\n", "1000000000", "100m", "1", 900000000},
		{"  resources: { envoy: { cpu: \"2\" } }\n", "640Mi", "2", "2", 640 << 20 / 10 * 9},
	} {
		w := mustBuild(t, "main", "", map[string]string{
			"main.yaml": gatewayText("main", tt.rest), "prod.yaml": environmentText(vault),
			"oas.yaml": definitionText("oas", "oas-1", ""),
		})
		e := w.Envoy
		if e.Resources.Requests.Memory != tt.memory || e.Resources.Limits.Memory != tt.memory || e.Resources.Requests.CPU != tt.cpu {
			t.Errorf("%q: resources %+v", tt.rest, e.Resources)
		}
		if i := slices.Index(e.Args, "--concurrency"); e.Args[i+1] != tt.concurrency {
			t.Errorf("%q: args %q", tt.rest, e.Args)
		}
		var b bootstrapv3.Bootstrap
		if err := protojson.Unmarshal([]byte(w.Bootstrap), &b); err != nil {
			t.Fatal(err)
		}
		if err := b.ValidateAll(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(w.Bootstrap, fmt.Sprintf(`"max_heap_size_bytes":"%d"`, tt.heap)) {
			t.Errorf("%q: heap is not %d: %s", tt.rest, tt.heap, w.Bootstrap)
		}
	}
}

// Users and ports follow the order of the names, and a long name is
// shortened.
func TestServices(t *testing.T) {
	long := strings.Repeat("v", 56)
	w := mustBuild(t, "main", "", map[string]string{
		"main.yaml": gatewayText("main", "  drainTime: 1m\n  listener: { maxConnections: 2 }\n"), "prod.yaml": environmentText(vault),
		"b.yaml": definitionText("b", "b-1", ", resources: { cpu: 300m }"), "a.yaml": definitionText("a", long, ""),
	})
	var got []string
	for _, c := range w.InitContainers {
		got = append(got, fmt.Sprintf("%s %d %d", c.Name, c.Ports[0].ContainerPort, c.SecurityContext.RunAsUser))
	}
	if want := []string{"service-b-1 8091 10101", shortened("service-"+long) + " 8092 10102", "gateway-agent 8081 10001"}; !slices.Equal(got, want) {
		t.Errorf("containers %q, want %q", got, want)
	}
	if n := w.InitContainers[1].Name; len(n) != 63 || !regexp.MustCompile(`^service-v{42}-[0-9a-f]{12}$`).MatchString(n) {
		t.Errorf("name %q", n)
	}
	if w.Pod.TerminationGracePeriodSeconds != 75 || !slices.Contains(w.Envoy.Args, "60") {
		t.Errorf("drain: grace %d, args %q", w.Pod.TerminationGracePeriodSeconds, w.Envoy.Args)
	}
	if c := agentConfigOf(t, w); c.DrainTime != config.Duration(60e9) {
		t.Errorf("drainTime of the agent %v", c.DrainTime)
	}
	if !strings.Contains(w.Bootstrap, `"max_active_downstream_connections":"2"`) {
		t.Errorf("connections: %s", w.Bootstrap)
	}
	if !slices.Equal(w.Metrics, []int{8081, 8091, 8092}) {
		t.Errorf("metrics %v", w.Metrics)
	}
}

// A drain of 0 seconds reaches the agent as 0s, not as its default.
func TestNoDrain(t *testing.T) {
	w := mustBuild(t, "main", "", map[string]string{"main.yaml": gatewayText("main", "  drainTime: 0s\n"), "prod.yaml": environmentText(vault)})
	if c := agentConfigOf(t, w); c.DrainTime != 0 || !strings.Contains(w.AgentConfig, `"drainTime":"0s"`) {
		t.Errorf("drainTime of the agent %v in %s", c.DrainTime, w.AgentConfig)
	}
	if w.Pod.TerminationGracePeriodSeconds != 15 || !slices.Contains(w.Envoy.Args, "0") {
		t.Errorf("grace %d, args %q", w.Pod.TerminationGracePeriodSeconds, w.Envoy.Args)
	}
}

func TestShortened(t *testing.T) {
	if got := shortened(strings.Repeat("a", 63)); got != strings.Repeat("a", 63) {
		t.Errorf("63 characters: %q", got)
	}
	long := "gatewright-" + strings.Repeat("g", 63) + "--" + strings.Repeat("b", 63)
	if got := shortened(long); len(got) != 63 || !strings.HasPrefix(got, long[:50]+"-") || got == shortened(long+"x") {
		t.Errorf("shortened %q", got)
	}
}

func TestQuantities(t *testing.T) {
	for bytes, want := range map[int64]string{1: "1", 1023: "1023", 1024: "1Ki", 1536: "1536", 1 << 20: "1Mi", 640 << 20: "640Mi", 1 << 30: "1Gi", 3 << 40: "3Ti", 1000000000: "1000000000", 1 << 62: "4Ei"} {
		if got := Memory(bytes); got != want {
			t.Errorf("Memory(%d) = %q, want %q", bytes, got, want)
		}
	}
	for m, want := range map[int64]string{1: "1m", 100: "100m", 1000: "1", 1500: "1500m", 2000: "2"} {
		if got := CPU(m); got != want {
			t.Errorf("CPU(%d) = %q, want %q", m, got, want)
		}
	}
	for m, want := range map[int64]int64{1: 1, 999: 1, 1000: 1, 1001: 2, 1500: 2, 2000: 2} {
		if got := concurrency(m); got != want {
			t.Errorf("concurrency(%d) = %d, want %d", m, got, want)
		}
	}
}

// expand does what Kubernetes does with the value of an environment
// variable or an argument: $$ becomes $, and $(NAME) the value of NAME if
// it is defined (documented, Kubernetes, Define dependent environment
// variables).
func expand(s string, defined map[string]string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '$' || i+1 == len(s) {
			out.WriteByte(s[i])
			continue
		}
		switch s[i+1] {
		case '$':
			out.WriteByte('$')
			i++
			continue
		case '(':
			if end := strings.IndexByte(s[i+2:], ')'); end >= 0 {
				if v, ok := defined[s[i+2:i+2+end]]; ok {
					out.WriteString(v)
					i += 2 + end
					continue
				}
			}
		}
		out.WriteByte('$')
	}
	return out.String()
}

// Every text comes through the expansion of Kubernetes as it is, also one
// that names a variable that is defined.
func TestEscape(t *testing.T) {
	defined := map[string]string{"A": "x", "GWR_AGENT_CONFIG": "y", "": "z"}
	if expand("$(A)$$(A)$$$(B)$", defined) != "x$(A)$$(B)$" {
		t.Fatal("expand is wrong")
	}
	for _, s := range []string{"", "$", "$$", "^a$(b)$$c$", "$(A)", "$$(A)", "$()", "$(", "a$", `"$(A)"`} {
		if got := expand(escape(s), defined); got != s {
			t.Errorf("%q comes through as %q", s, got)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	alphabet := []byte(`$()A"'\ x`)
	for range 10000 {
		b := make([]byte, r.IntN(12))
		for i := range b {
			b[i] = alphabet[r.IntN(len(alphabet))]
		}
		if got := expand(escape(string(b)), defined); got != string(b) {
			t.Fatalf("%q comes through as %q", b, got)
		}
	}
}

// Criterion 8: a pattern with $ reaches the agent as it is.
func TestDollarInTrust(t *testing.T) {
	w := mustBuild(t, "main", "", map[string]string{
		"main.yaml": gatewayText("main", ""),
		"prod.yaml": environmentText(vault + `, trust: { signers: [{ name: ci, keyless: { issuer: "https://issuer.example", subjectRegexp: "^a$(b)$$c$", trustedRoot: root.json } }], verify: { bundle: { signers: [ci] } } }`),
		"root.json": `{"mediaType": "application/vnd.dev.sigstore.trustedroot+json;version=0.1", "certificateAuthorities": [{}]}`,
	})
	agent := w.InitContainers[len(w.InitContainers)-1]
	env := map[string]string{}
	for _, e := range agent.Env {
		env[e.Name] = e.Value
	}
	got := expand(env["GWR_AGENT_CONFIG"], map[string]string{"b": "B", "GWR_ENVOY_BOOTSTRAP": "x"})
	c, err := config.Read(got)
	if err != nil {
		t.Fatal(err)
	}
	if r := c.Trust.Signers[0].Keyless.SubjectRegexp; r != "^a$(b)$$c$" {
		t.Errorf("the pattern is %q", r)
	}
}

// A comment in a certificate can hold any character. Those that YAML takes
// only with an escape are escaped in the JSON already, and the agent reads
// the same text.
func TestControlCharactersInCA(t *testing.T) {
	cert, err := os.ReadFile("../../testdata/workload/example/repo/platform/gateways/files/ca-certificates/internal.pem")
	if err != nil {
		t.Fatal(err)
	}
	ca := "# F\u00c5\u0091 \u007f \u0080 \u0085 \u009f \u00a0 \ufffe \uffff \U0001f600\n" + string(cert)
	w := mustBuild(t, "main", "", map[string]string{
		"main.yaml": strings.Replace(gatewayText("main", ""), "agent: {", "agent: { ca: ca.pem,", 1),
		"prod.yaml": environmentText(vault),
		"ca.pem":    ca,
	})
	for _, r := range w.AgentConfig {
		if r >= 0x7f && r <= 0x9f || r == 0xfffe || r == 0xffff {
			t.Errorf("the configuration holds %U", r)
		}
	}
	if got := agentConfigOf(t, w).CABundle; got != ca {
		t.Errorf("the agent reads %q, want %q", got, ca)
	}
}

func TestFitsEnv(t *testing.T) {
	name := "GWR_AGENT_CONFIG"
	most := 128<<10 - len(name) - 2
	if !FitsEnv(name, strings.Repeat("x", most)) || FitsEnv(name, strings.Repeat("x", most+1)) {
		t.Error("the limit is not 128 KiB with name, = and the zero byte")
	}
}
