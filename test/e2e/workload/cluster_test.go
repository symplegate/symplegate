// Package workload_test checks the reference chart (spec 016) and runs what
// spg workload render writes in a kind cluster (spec 011, Cluster tests).
// scripts/cluster.sh names Helm, the cluster and the images in the
// environment; a test without what it needs is skipped.
package workload_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/registry/remote"
)

// The namespaces of the test. Only the gateways run in one that enforces
// the Pod Security Standard restricted (criterion 17).
const (
	gateways   = "spg-e2e"
	infra      = "spg-infra"
	monitoring = "spg-monitoring"
	other      = "spg-other"
)

const (
	registryHost = "bundles." + infra + ".svc.cluster.local"
	vaultHost    = "vault." + infra + ".svc.cluster.local"
	backendHost  = "backend." + infra + ".svc.cluster.local"
	drain        = 8 * time.Second
)

// cluster is a cluster that scripts/cluster.sh made, and the repository of
// the test.
type cluster struct {
	*testing.T
	kubeconfig, kubectl, spg string
	helm                     map[string]string // by major version
	agent, helper, validator image
	envoy, registry, vault   image
	saKey                    string // the key of the cluster that signs tokens
	repo                     string
	ca                       *authority
	push                     string // where spg push reaches the registry
	checks                   *atomic.Int64
}

// image is a reference with its digest.
type image struct{ name, digest string }

func (i image) String() string { return i.name + "@" + i.digest }

func parseImage(t *testing.T, ref string) image {
	t.Helper()
	name, digest, ok := strings.Cut(ref, "@")
	if !ok {
		t.Fatalf("%q has no digest", ref)
	}
	return image{name, digest}
}

func setup(t *testing.T) *cluster {
	kubeconfig := os.Getenv("SPG_CLUSTER_KUBECONFIG")
	if kubeconfig == "" {
		t.Skip("scripts/cluster.sh runs these tests in a cluster")
	}
	c := &cluster{T: t, kubeconfig: kubeconfig, kubectl: os.Getenv("KUBECTL"), spg: os.Getenv("SPG_CLUSTER_SPG"),
		helm: map[string]string{"3": os.Getenv("HELM3"), "4": os.Getenv("HELM4")}, saKey: os.Getenv("SPG_CLUSTER_SA_KEY"), repo: t.TempDir(), checks: &atomic.Int64{}}
	c.agent, c.helper = parseImage(t, os.Getenv("SPG_CLUSTER_AGENT")), parseImage(t, os.Getenv("SPG_CLUSTER_HELPER"))
	c.validator = parseImage(t, os.Getenv("SPG_CLUSTER_VALIDATOR"))
	envoy, err := os.ReadFile("../../../scripts/envoy-image.txt")
	if err != nil {
		t.Fatal(err)
	}
	c.envoy = parseImage(t, strings.TrimSpace(string(envoy)))
	images, err := os.ReadFile("../../../scripts/pod-images.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(images)), "\n") {
		ref, path, _ := strings.Cut(line, " ")
		switch path {
		case "/bin/registry":
			c.registry = parseImage(t, ref)
		case "/bin/vault":
			c.vault = parseImage(t, ref)
		}
	}
	c.ca = issue(t, "spg-cluster-test", nil)
	return c
}

// run runs kubectl with input on standard input.
func (c *cluster) run(input string, args ...string) (string, error) {
	cmd := exec.Command(c.kubectl, append([]string{"--kubeconfig", c.kubeconfig}, args...)...)
	cmd.Stdin = strings.NewReader(input)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("kubectl %s: %v: %s", strings.Join(args, " "), err, errs.String())
	}
	return out.String(), nil
}

func (c *cluster) must(args ...string) string {
	c.Helper()
	out, err := c.run("", args...)
	if err != nil {
		c.Fatal(err)
	}
	return out
}

// rollout waits until a Deployment is ready. If it is not, it logs the
// pods, the warnings and what the node has given out, and fails.
func (c *cluster) rollout(namespace, deployment string, timeout time.Duration) {
	c.Helper()
	if _, err := c.run("", "rollout", "status", "-n", namespace, deployment, "--timeout="+timeout.String()); err != nil {
		for _, args := range [][]string{
			{"get", "pods", "-A", "-o", "wide"},
			{"get", "events", "-A", "--field-selector", "type=Warning"},
			{"describe", "nodes"},
		} {
			out, _ := c.run("", args...)
			c.Logf("kubectl %s:\n%s", strings.Join(args, " "), out)
		}
		c.Fatal(err)
	}
}

func (c *cluster) apply(namespace, manifest string) {
	c.Helper()
	if _, err := c.run(manifest, "apply", "-n", namespace, "-f", "-"); err != nil {
		c.Fatal(err)
	}
}

func (c *cluster) eventually(what string, timeout time.Duration, ok func() bool) {
	c.Helper()
	for end := time.Now().Add(timeout); !ok(); time.Sleep(time.Second) {
		if time.Now().After(end) {
			c.Fatalf("%s: not within %v", what, timeout)
		}
	}
}

// tool runs spg, helm or another program in the repository.
func (c *cluster) tool(name string, args ...string) string {
	c.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = c.repo
	out, err := cmd.CombinedOutput()
	if err != nil {
		c.Fatalf("%s %s: %v\n%s", filepath.Base(name), strings.Join(args, " "), err, out)
	}
	return string(out)
}

func (c *cluster) write(name, text string) {
	c.Helper()
	path := filepath.Join(c.repo, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		c.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		c.Fatal(err)
	}
}

// check runs the helper as a client in a namespace and returns the line it
// prints. start and result split it for a client that runs while the test
// does something else.
func (c *cluster) check(namespace string, args ...string) map[string]any {
	c.Helper()
	return c.result(namespace, c.start(namespace, args...))
}

func (c *cluster) start(namespace string, args ...string) string {
	c.Helper()
	name := fmt.Sprintf("check-%d", c.checks.Add(1))
	command, _ := json.Marshal(append([]string{"/helper", "client"}, args...))
	c.apply(namespace, fmt.Sprintf(`apiVersion: v1
kind: Pod
metadata: { name: %s }
spec:
  restartPolicy: Never
  containers: [ { name: client, image: %q, command: %s } ]
`, name, c.helper, command))
	return name
}

func (c *cluster) result(namespace, name string) map[string]any {
	c.Helper()
	c.eventually("check "+name+" ends", 5*time.Minute, func() bool {
		phase, _ := c.run("", "get", "pod", "-n", namespace, name, "-o", "jsonpath={.status.phase}")
		return phase == "Succeeded" || phase == "Failed"
	})
	logs := c.must("logs", "-n", namespace, name)
	c.must("delete", "pod", "-n", namespace, name, "--wait=false")
	lines := strings.Split(strings.TrimSpace(logs), "\n")
	var out map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &out); err != nil {
		c.Fatalf("check %s printed %q", name, logs)
	}
	return out
}

// pod returns the name and the address of the ready pod of a gateway.
func (c *cluster) pod(instance string) (string, string) {
	c.Helper()
	var name, ip string
	c.eventually("a ready pod of "+instance, 3*time.Minute, func() bool {
		out, err := c.run("", "get", "pods", "-n", gateways, "-l", "app.kubernetes.io/instance="+instance, "-o", "json")
		if err != nil {
			return false
		}
		var list struct {
			Items []struct {
				Metadata struct {
					Name              string  `json:"name"`
					DeletionTimestamp *string `json:"deletionTimestamp"`
				} `json:"metadata"`
				Status struct {
					PodIP      string `json:"podIP"`
					Conditions []struct{ Type, Status string }
				} `json:"status"`
			} `json:"items"`
		}
		if json.Unmarshal([]byte(out), &list) != nil {
			return false
		}
		for _, p := range list.Items {
			if p.Metadata.DeletionTimestamp == nil && slices.ContainsFunc(p.Status.Conditions, func(x struct{ Type, Status string }) bool { return x.Type == "Ready" && x.Status == "True" }) {
				name, ip = p.Metadata.Name, p.Status.PodIP
				return true
			}
		}
		return false
	})
	return name, ip
}

func TestCluster(t *testing.T) {
	c := setup(t)
	// The helpers of c fail the test that runs.
	run := func(name string, f func(*testing.T)) bool {
		return t.Run(name, func(t *testing.T) {
			parent := c.T
			c.T = t
			defer func() { c.T = parent }()
			f(t)
		})
	}
	c.namespaces()
	c.repository()
	ok := run("formats", c.formats)
	ok = run("word-filter", c.wordFilter) && ok
	c.infrastructure()
	c.deploy()
	ok = run("traffic", c.traffic) && ok
	if !ok {
		t.FailNow()
	}
	for _, test := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"validator", c.validates},
		{"upgrade", c.upgrade},
		{"rights", c.rights},
		{"metrics", c.metrics},
		{"network policy", c.networkPolicy},
		{"two bundles", c.twoBundles},
		{"connection limit", c.connectionLimit},
		{"overload", c.overload},
		{"restart", c.restart},
		{"order", c.order},
		{"drain", c.drain},
	} {
		run(test.name, test.run)
	}
}

func (c *cluster) namespaces() {
	c.Helper()
	c.apply("default", `apiVersion: v1
kind: Namespace
metadata:
  name: `+gateways+`
  labels:
    pod-security.kubernetes.io/enforce: restricted
    pod-security.kubernetes.io/warn: restricted
---
apiVersion: v1
kind: Namespace
metadata: { name: `+infra+` }
---
apiVersion: v1
kind: Namespace
metadata: { name: `+monitoring+` }
---
apiVersion: v1
kind: Namespace
metadata: { name: `+other+` }
---
apiVersion: v1
kind: Namespace
metadata:
  name: policies # of word-filter
  labels:
    pod-security.kubernetes.io/enforce: restricted
    pod-security.kubernetes.io/warn: restricted
`)
}

// repository writes the platform and the groups: the gateway main with the
// bundles finance and sales, the two stand-ins and the OpenAPI validator; limits
// with two connections, and overload for the uploads that Envoy buffers, both
// with the two stand-ins alone.
func (c *cluster) repository() {
	c.Helper()
	gateway := func(name, load, listener, spec string) string {
		return `apiVersion: symplegate.org/v1alpha1
kind: Gateway
metadata: { name: ` + name + ` }
spec:
  apis: { selector: { load: "In [` + load + `]" } }
  listener: { port: 8080` + listener + ` }
  bundle: { repository: ` + registryHost + `/symplegate/` + name + ` }
  envoy: { image: "` + c.envoy.name + `", digest: "` + c.envoy.digest + `" }
  agent: { image: "` + c.agent.name + `", digest: "` + c.agent.digest + `", ca: ../files/ca.pem, pollInterval: 5s }
  drainTime: ` + drain.String() + `
  replicas: 1
  kubernetes: { monitoringNamespaces: [` + monitoring + `] }
` + spec
	}
	c.write("platform/gateways/main.yaml", gateway("main", "normal, validated", "", `  bundles:
    finance: { groups: [billing] }
    sales: { groups: [sales] }
  resources:
    envoy: { cpu: 50m, memory: 320Mi }
    agent: { cpu: 20m, memory: 128Mi }
`))
	c.write("platform/gateways/limits.yaml", gateway("limits", "normal", ", maxConnections: 2", `  policyContainers: [acme-a, acme-b]
  resources:
    envoy: { cpu: 50m, memory: 288Mi }
    agent: { cpu: 20m, memory: 128Mi }
`))
	c.write("platform/gateways/overload.yaml", gateway("overload", "uploads", "", `  policyContainers: [acme-a, acme-b]
  resources:
    envoy: { cpu: 200m, memory: 512Mi }
    agent: { cpu: 20m, memory: 128Mi }
`))
	c.write("platform/definitions/spg-size-limit.yaml", `apiVersion: symplegate.org/v1alpha1
kind: PolicyDefinition
metadata: { name: spg-size-limit, version: 1.0.0 }
spec:
  interface:
    category: traffic
    directions: [request]
    capabilities: []
    configSchema: { type: object, properties: { maxRequestBytes: { type: integer, x-merge: override, default: 1048576 } } }
  implementation: { type: envoy, filter: envoy.filters.http.buffer }
`)
	for _, name := range []string{"acme-a", "acme-b"} {
		c.write("platform/definitions/"+name+".yaml", `apiVersion: symplegate.org/v1alpha1
kind: PolicyDefinition
metadata: { name: `+name+`, version: 1.0.0 }
spec:
  interface:
    category: validation
    directions: [request]
    capabilities: [can-reject]
    configSchema: { type: object }
  implementation:
    type: extProc
    service: `+name+`
    local:
      image: "`+strings.TrimSuffix(c.helper.name, ":test")+`:1.0.0"
      digest: "`+c.helper.digest+`"
      resources: { cpu: 10m, memory: 64Mi }
    needs: [requestHeaders]
    timeout: 2s
    onFailure: deny
`)
	}
	// The validator with the image of this tree, and with little memory and CPU.
	const validation = "spg-oas-validation"
	definition, err := os.ReadFile("../../../catalog/policy-definitions/" + validation + "/1.0.0.yaml")
	if err != nil {
		c.Fatal(err)
	}
	local := regexp.MustCompile(`(?m)^( +)image: .*\n +digest: .*\n +resources: .*$`)
	if n := len(local.FindAllIndex(definition, -1)); n != 1 {
		c.Fatalf("the definition of %s names %d images", validation, n)
	}
	c.write("platform/definitions/"+validation+".yaml", local.ReplaceAllString(string(definition), `${1}image: "`+c.validator.name+`"
${1}digest: "`+c.validator.digest+`"
${1}resources: { cpu: 10m, memory: 128Mi }`))
	c.write("platform/environments/test.yaml", `apiVersion: symplegate.org/v1alpha1
kind: Environment
metadata: { name: test }
spec:
  secretStore:
    type: vault
    address: https://`+vaultHost+`:8200
    auth: { method: kubernetes, role: gateway-agent, audience: vault }
    pathPrefix: kv/gateway
`)
	c.write("groups/billing/group.yaml", `apiVersion: symplegate.org/v1alpha1
kind: Group
metadata: { name: billing }
spec:
  owner: team@example.com
  apis:
    invoices:
      host: invoices.example.com
      upstream: https://`+backendHost+`:8443
      upstreamTls: { clientCertificate: { credential: tls/billing }, ca: files/ca.pem }
      labels: { load: normal }
      policies: [ { ref: acme-a@1 }, { ref: acme-b@1 } ]
`)
	c.write("groups/billing/files/ca.pem", string(c.ca.pem))
	// infrastructure adds the authority of Vault.
	c.write("platform/files/ca.pem", string(c.ca.pem))
	c.write("groups/sales/group.yaml", `apiVersion: symplegate.org/v1alpha1
kind: Group
metadata: { name: sales }
spec:
  owner: team@example.com
  apis:
    orders:
      host: orders.example.com
      upstream: http://`+backendHost+`
      labels: { load: normal }
      policies: [ { ref: acme-a@1 } ]
    returns:
      host: returns.example.com
      upstream: http://`+backendHost+`
      openapi: files/returns.yaml
      labels: { load: validated }
      policies: [ { ref: `+validation+`@1 } ]
`)
	c.write("groups/sales/files/returns.yaml", `openapi: 3.1.0
info: { title: Returns, version: 1.0.0 }
paths:
  /returns:
    get:
      parameters: [ { name: status, in: query, schema: { type: string, enum: [open, closed] } } ]
      responses: { "200": { description: The returns } }
`)
	c.write("groups/uploads/group.yaml", `apiVersion: symplegate.org/v1alpha1
kind: Group
metadata: { name: uploads }
spec:
  owner: team@example.com
  apis:
    uploads:
      host: uploads.example.com
      upstream: http://`+backendHost+`
      labels: { load: uploads }
      policies: [ { ref: spg-size-limit@1, config: { maxRequestBytes: 10485760 } } ]
`)
	c.tool(c.spg, "validate", "--platform", "platform", "--source", "groups")
}

// workload renders the workload of a gateway.
func (c *cluster) workload(format, gateway, bundle string) string {
	c.Helper()
	args := []string{"workload", "render", "--platform", "platform", "--gateway", gateway, "--env", "test", "--format", format}
	if bundle != "" {
		args = append(args, "--bundle", bundle)
	}
	cmd := exec.Command(c.spg, args...)
	cmd.Dir = c.repo
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		c.Fatalf("spg %s: %v\n%s", strings.Join(args, " "), err, errs.String())
	}
	return out.String()
}

// Criterion 2: a server-side dry run accepts the format kubernetes, and
// Helm 3 and 4 with the template of the spec and Kustomize on a minimal
// Deployment give the same pod.
func (c *cluster) formats(t *testing.T) {
	manifests := c.workload("kubernetes", "main", "finance")
	c.dryRun(t, manifests)
	want := podOf(t, manifests)

	c.write("chart/Chart.yaml", "apiVersion: v2\nname: gateway\nversion: 0.1.0\n")
	c.write("chart/templates/deployment.yaml", `{{- $g := required "pass the values file of spg workload render" .Values.symplegate }}
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ $g.name }}
spec:
  selector:
    matchLabels: {{- toYaml $g.labels | nindent 6 }}
  template:
    metadata:
      labels: {{- toYaml $g.labels | nindent 8 }}
    spec:
      {{- toYaml $g.pod | nindent 6 }}
      initContainers: {{- toYaml $g.initContainers | nindent 8 }}
      containers:
        - name: envoy
          {{- toYaml $g.envoy | nindent 10 }}
      volumes: {{- toYaml $g.volumes | nindent 8 }}
`)
	c.write("values.yaml", c.workload("helm-values", "main", "finance"))
	for _, major := range []string{"3", "4"} {
		out := c.tool(c.helm[major], "template", "gateway", "chart", "-f", "values.yaml")
		if got := podOf(t, out); !reflect.DeepEqual(got, want) {
			t.Errorf("Helm %s gives another pod:\n%v\nwant\n%v", major, got, want)
		}
		if got := parse(t, out)["Deployment/symplegate-main--finance"]; got == nil || !reflect.DeepEqual(at(got, "spec", "selector"), at(parse(t, manifests)["Deployment/symplegate-main--finance"], "spec", "selector")) {
			t.Errorf("Helm %s gives another name or selector:\n%s", major, out)
		}
	}

	// The sidecars come in front of an init container of the base, and the
	// Envoy container of the base is replaced.
	c.write("kustomize/base.yaml", `apiVersion: apps/v1
kind: Deployment
metadata: { name: symplegate-main--finance }
spec:
  selector: { matchLabels: { app: gateway } }
  template:
    metadata: { labels: { app: gateway } }
    spec:
      initContainers: [ { name: setup, image: busybox } ]
      containers: [ { name: envoy, image: envoy, args: [--old] } ]
`)
	c.write("kustomize/patch.yaml", c.workload("kustomize-patch", "main", "finance"))
	c.write("kustomize/kustomization.yaml", "resources: [base.yaml]\npatches: [ { path: patch.yaml } ]\n")
	got := podOf(t, c.tool(c.kubectl, "kustomize", "kustomize"))
	inits := got["initContainers"].([]any)
	if last := inits[len(inits)-1].(map[string]any); last["name"] != "setup" {
		t.Errorf("Kustomize puts %v last, want setup", last["name"])
	}
	got["initContainers"] = inits[:len(inits)-1]
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Kustomize gives another pod:\n%v\nwant\n%v", got, want)
	}
}

// dryRun fails a test unless the server would take the manifests into the
// namespace of the gateways, without a warning.
func (c *cluster) dryRun(t *testing.T, manifests string) {
	t.Helper()
	dry := exec.Command(c.kubectl, "--kubeconfig", c.kubeconfig, "apply", "--dry-run=server", "--validate=strict", "-n", gateways, "-f", "-")
	dry.Stdin = strings.NewReader(manifests)
	accepted(t, dry)
}

// accepted runs a dry run, which must pass without a warning.
func accepted(t *testing.T, dry *exec.Cmd) {
	t.Helper()
	// kubectl writes the warnings of the server, among them those of the
	// Pod Security Standard, to standard error.
	if out, err := dry.CombinedOutput(); err != nil {
		t.Fatalf("the dry run refuses the manifests: %v\n%s", err, out)
	} else if strings.Contains(string(out), "Warning") {
		t.Errorf("the dry run warns: %s", out)
	}
}

// Spec 019, The examples: the deployment of a service of its own.
func (c *cluster) wordFilter(t *testing.T) {
	bin := t.TempDir()
	if err := os.Symlink(c.kubectl, filepath.Join(bin, "kubectl")); err != nil {
		t.Fatal(err)
	}
	dry := exec.Command("sh", "../../../examples/policies/word-filter/deploy/apply.sh", "--dry-run=server", "--validate=strict")
	dry.Env = append(os.Environ(), "KUBECONFIG="+c.kubeconfig, "PATH="+bin+":"+os.Getenv("PATH"))
	accepted(t, dry)
}

// podOf returns the pod template of the Deployment in a stream of manifests.
func podOf(t *testing.T, manifests string) map[string]any {
	t.Helper()
	dec := yaml.NewDecoder(strings.NewReader(manifests))
	for {
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			t.Fatalf("no Deployment: %v", err)
		}
		if doc["kind"] == "Deployment" {
			return doc["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
		}
	}
}

// infrastructure starts what the gateways need around them: the registry,
// Vault and the backend.
func (c *cluster) infrastructure() {
	c.Helper()
	registry, backend := issue(c.T, registryHost, c.ca), issue(c.T, backendHost, c.ca)
	client := issue(c.T, "gateway", c.ca)
	secret := func(name string, a *authority) string {
		return fmt.Sprintf("apiVersion: v1\nkind: Secret\nmetadata: { name: %s }\ntype: kubernetes.io/tls\nstringData:\n  tls.crt: %q\n  tls.key: %q\n", name, a.pem, a.private(c.T))
	}
	c.apply(infra, secret("registry-tls", registry)+"---\n"+secret("backend-tls", backend))
	c.apply(infra, `apiVersion: apps/v1
kind: Deployment
metadata: { name: bundles }
spec:
  selector: { matchLabels: { app: bundles } }
  template:
    metadata: { labels: { app: bundles } }
    spec:
      volumes:
        - { name: data, emptyDir: {} }
        - { name: tls, secret: { secretName: registry-tls } }
      containers:
        - name: tls
          image: "`+c.registry.String()+`"
          env:
            - { name: REGISTRY_HTTP_ADDR, value: ":5000" }
            - { name: REGISTRY_HTTP_TLS_CERTIFICATE, value: /tls/tls.crt }
            - { name: REGISTRY_HTTP_TLS_KEY, value: /tls/tls.key }
            - { name: REGISTRY_HTTP_DEBUG_ADDR, value: ":5101" }
            - { name: OTEL_TRACES_EXPORTER, value: none }
          volumeMounts: [ { name: data, mountPath: /var/lib/registry }, { name: tls, mountPath: /tls } ]
        - name: plain
          image: "`+c.registry.String()+`"
          env:
            - { name: REGISTRY_HTTP_ADDR, value: ":5002" }
            - { name: REGISTRY_HTTP_DEBUG_ADDR, value: ":5102" }
            - { name: OTEL_TRACES_EXPORTER, value: none }
          volumeMounts: [ { name: data, mountPath: /var/lib/registry } ]
---
apiVersion: v1
kind: Service
metadata: { name: bundles }
spec:
  selector: { app: bundles }
  ports:
    - { name: https, port: 443, targetPort: 5000 }
    - { name: plain, port: 5002, targetPort: 5002 }
---
apiVersion: apps/v1
kind: Deployment
metadata: { name: vault }
spec:
  selector: { matchLabels: { app: vault } }
  template:
    metadata: { labels: { app: vault } }
    spec:
      volumes: [ { name: certs, emptyDir: {} } ]
      containers:
        - name: vault
          image: "`+c.vault.String()+`"
          args: [server, -dev, -dev-no-store-token, -dev-root-token-id=root, "-dev-listen-address=0.0.0.0:8200", -dev-tls, -dev-tls-cert-dir=/tmp/certs, -dev-tls-san=`+vaultHost+`]
          env:
            - { name: VAULT_DISABLE_MLOCK, value: "true" }
            - { name: HOME, value: /tmp }
          volumeMounts: [ { name: certs, mountPath: /tmp/certs } ]
---
apiVersion: v1
kind: Service
metadata: { name: vault }
spec:
  selector: { app: vault }
  ports: [ { port: 8200 } ]
---
apiVersion: apps/v1
kind: Deployment
metadata: { name: backend }
spec:
  selector: { matchLabels: { app: backend } }
  template:
    metadata: { labels: { app: backend } }
    spec:
      volumes: [ { name: tls, secret: { secretName: backend-tls } } ]
      containers:
        - name: backend
          image: "`+c.helper.String()+`"
          args: [backend]
          volumeMounts: [ { name: tls, mountPath: /tls } ]
---
apiVersion: v1
kind: Service
metadata: { name: backend }
spec:
  selector: { app: backend }
  ports:
    - { name: http, port: 80, targetPort: 8080 }
    - { name: https, port: 8443, targetPort: 8443 }
`)
	for _, name := range []string{"bundles", "vault", "backend"} {
		c.rollout(infra, "deploy/"+name, 5*time.Minute)
	}

	// Vault checks the tokens of the pods with the key of the cluster.
	key, err := os.ReadFile(c.saKey)
	if err != nil {
		c.Fatal(err)
	}
	vault := func(input string, args ...string) {
		c.Helper()
		env := []string{"env", "VAULT_ADDR=https://127.0.0.1:8200", "VAULT_CACERT=/tmp/certs/vault-ca.pem", "VAULT_TOKEN=root", "vault"}
		if _, err := c.run(input, slices.Concat([]string{"exec", "-i", "-n", infra, "deploy/vault", "--"}, env, args)...); err != nil {
			c.Fatal(err)
		}
	}
	c.eventually("Vault answers", time.Minute, func() bool {
		_, err := c.run("", "exec", "-n", infra, "deploy/vault", "--", "env", "VAULT_ADDR=https://127.0.0.1:8200", "VAULT_CACERT=/tmp/certs/vault-ca.pem", "vault", "status")
		return err == nil
	})
	vault("", "auth", "enable", "-path=kubernetes", "jwt")
	vault(string(key), "write", "auth/kubernetes/config", "jwt_validation_pubkeys=-")
	vault("", "write", "auth/kubernetes/role/gateway-agent", "role_type=jwt", "bound_audiences=vault", "user_claim=sub", "policies=gateway", "ttl=1h")
	vault(`path "kv/data/gateway/*" { capabilities = ["read"] }`, "policy", "write", "gateway", "-")
	vault("", "secrets", "enable", "-path=kv", "-version=2", "kv")
	vault("", "kv", "put", "kv/gateway/tls/billing", "certificate="+string(client.pem), "privateKey="+client.private(c.T))
	vaultCA := c.must("exec", "-n", infra, "deploy/vault", "--", "cat", "/tmp/certs/vault-ca.pem")
	c.write("platform/files/ca.pem", string(c.ca.pem)+vaultCA)

	// spg push reaches the registry through a port on this machine, with
	// plain HTTP, which spg allows only for a loopback address.
	ctx, cancel := context.WithCancel(context.Background())
	c.Cleanup(cancel)
	forward := exec.CommandContext(ctx, c.kubectl, "--kubeconfig", c.kubeconfig, "port-forward", "-n", infra, "svc/bundles", ":5002")
	out, err := forward.StdoutPipe()
	if err != nil {
		c.Fatal(err)
	}
	if err := forward.Start(); err != nil {
		c.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		c.Fatal(err)
	}
	// Forwarding from 127.0.0.1:50123 -> 5002
	fields := strings.Fields(line)
	if len(fields) < 3 {
		c.Fatalf("port-forward says %q", line)
	}
	c.push = fields[2]
}

// deliver renders a bundle and pushes it to the repository of a gateway,
// or to another one.
func (c *cluster) deliver(gateway, bundle, revision, to string) {
	c.Helper()
	dir := fmt.Sprintf("out/%s-%s-%s", gateway, bundle, revision)
	args := []string{"render", "--platform", "platform", "--source", "groups", "--gateway", gateway, "--env", "test", "-o", dir + "/render"}
	if bundle != "" {
		args = append(args, "--bundle", bundle)
	}
	c.tool(c.spg, args...)
	c.tool(c.spg, "bundle", dir+"/render", "--revision", revision, "-o", dir+"/layout")
	c.tool(c.spg, "push", dir+"/layout", "--to", c.push+"/symplegate/"+to)
}

// install installs a gateway with the reference chart, or upgrades it, with
// more values in YAML. Its release has the name of its resources.
func (c *cluster) install(major, gateway, bundle, more string) {
	c.Helper()
	chart, err := filepath.Abs(chartDir)
	if err != nil {
		c.Fatal(err)
	}
	release := "symplegate-" + gateway
	if bundle != "" {
		release += "--" + bundle
	}
	values, options := "values/"+release+".yaml", "values/"+release+".options.yaml"
	c.write(values, c.workload("helm-values", gateway, bundle))
	c.write(options, more)
	c.tool(c.helm[major], "upgrade", "--install", release, chart, "--kubeconfig", c.kubeconfig, "--namespace", gateways, "-f", values, "-f", options)
}

// deploy installs the workloads, half of them with Helm 3 and half with
// Helm 4, and pushes their bundles.
func (c *cluster) deploy() {
	c.Helper()
	for i, g := range [][2]string{{"main", "finance"}, {"main", "sales"}, {"limits", ""}, {"overload", ""}} {
		c.install([]string{"3", "4"}[i%2], g[0], g[1], "")
		to := g[0]
		if g[1] != "" {
			to += "/" + g[1]
		}
		c.deliver(g[0], g[1], "111111111111", to)
	}
	for _, name := range []string{"main--finance", "main--sales", "limits", "overload"} {
		c.rollout(gateways, "deploy/symplegate-"+name, 10*time.Minute)
	}
}

func status(r map[string]any) int {
	n, _ := r["status"].(float64)
	return int(n)
}

// through asks for a URL of a Service until something answers, for a minute
// at most, and returns the last answer. A node refuses connections to a
// Service until it has learned of a ready pod, and that can be a moment
// after kubectl has reported the rollout.
func (c *cluster) through(url, host string) map[string]any {
	c.Helper()
	for end := time.Now().Add(time.Minute); ; time.Sleep(time.Second) {
		if r := c.check(other, "get", url, host); r["error"] == nil || time.Now().After(end) {
			return r
		}
	}
}

// Criterion 3, and 17 for the agent: the pods start in the namespace that
// enforces restricted, and a request passes Envoy and both services. The
// agent got the client certificate from Vault, so it found its token.
func (c *cluster) traffic(t *testing.T) {
	r := c.through("http://symplegate-main--finance."+gateways+".svc:8080/invoices", "invoices.example.com")
	if status(r) != 200 || !strings.HasPrefix(fmt.Sprint(r["body"]), "backend "+backendHost) {
		t.Fatalf("a request through the gateway: %v", r)
	}
	if r := c.through("http://symplegate-main--sales."+gateways+".svc:8080/orders", "orders.example.com"); status(r) != 200 {
		t.Errorf("a request through the bundle sales: %v", r)
	}
	_, ip := c.pod("main--finance")
	for _, port := range []string{"8091", "8092"} {
		r := c.check(monitoring, "get", "http://"+ip+":"+port+"/metrics")
		if status(r) != 200 || strings.Contains(r["body"].(string), "spg_helper_requests_total 0\n") {
			t.Errorf("the service on %s got no request: %v", port, r)
		}
	}
}

// The OpenAPI validator of spec 010 in a pod: it runs under restricted, and the
// answers show that Envoy reaches it and that it has read its document.
func (c *cluster) validates(t *testing.T) {
	const url = "http://symplegate-main--sales." + gateways + ".svc:8080/returns?status="
	if r := c.through(url+"open", "returns.example.com"); status(r) != 200 || !strings.HasPrefix(fmt.Sprint(r["body"]), "backend ") {
		t.Errorf("a request that the document allows: %v", r)
	}
	if r := c.check(other, "get", url+"lost", "returns.example.com"); status(r) != 400 || !strings.Contains(fmt.Sprint(r["body"]), `"request_invalid"`) {
		t.Errorf("a request that the document does not allow: %v", r)
	}
}

// Spec 016, criterion 4: an upgrade that only adds a disruption budget
// replaces no pod.
func (c *cluster) upgrade(t *testing.T) {
	for _, g := range [][2]string{{"3", "finance"}, {"4", "sales"}} {
		major, bundle := g[0], g[1]
		instance := "main--" + bundle
		revision := func() string {
			return c.must("get", "-n", gateways, "deploy/symplegate-"+instance, "-o", "jsonpath={.metadata.generation}")
		}
		pod, _ := c.pod(instance)
		before := revision()
		c.install(major, "main", bundle, "podDisruptionBudget: { create: true }\n")
		if n := c.must("get", "pdb", "-n", gateways, "symplegate-"+instance, "-o", "jsonpath={.spec.maxUnavailable}"); n != "1" {
			t.Errorf("Helm %s: the disruption budget allows %s", major, n)
		}
		if after := revision(); after != before {
			t.Errorf("Helm %s changes the Deployment from generation %s to %s", major, before, after)
		}
		if again, _ := c.pod(instance); again != pod {
			t.Errorf("Helm %s replaces the pod %s by %s", major, pod, again)
		}
	}
}

// Criteria 5 and 17: a service sees neither the files of Envoy, nor the
// admin socket, nor a token, cannot write outside its volumes and cannot
// replace the socket of another service; Envoy finds no token either.
func (c *cluster) rights(t *testing.T) {
	name, ip := c.pod("main--finance")
	r := c.check(monitoring, "get", "http://"+ip+":8091/checks")
	var seen map[string]any
	if err := json.Unmarshal([]byte(fmt.Sprint(r["body"])), &seen); err != nil {
		t.Fatalf("checks: %v", r)
	}
	want := map[string]any{"generated": false, "adminSocket": false, "token": false, "writeRoot": false, "writeTmp": false, "writeProc": true, "otherSockets": 2.0, "replacedOthers": false}
	if !reflect.DeepEqual(seen, want) {
		t.Errorf("a service can\n%v\nwant\n%v", seen, want)
	}
	for _, path := range []string{"/var/run/secrets/kubernetes.io/serviceaccount/token", "/var/run/secrets/spg/vault/token"} {
		if _, err := c.run("", "exec", "-n", gateways, name, "-c", "envoy", "--", "test", "-e", path); err == nil {
			t.Errorf("Envoy finds %s", path)
		}
	}
	if _, err := c.run("", "exec", "-n", gateways, name, "-c", "envoy", "--", "touch", "/envoy-was-here"); err == nil {
		t.Error("Envoy writes to its root file system")
	}
	// The image of the agent has no shell, so the pod says it for all.
	ro := c.must("get", "pod", "-n", gateways, name, "-o", `jsonpath={range .spec.initContainers[*]}{.name}={.securityContext.readOnlyRootFilesystem} {end}{range .spec.containers[*]}{.name}={.securityContext.readOnlyRootFilesystem} {end}`)
	for _, field := range strings.Fields(ro) {
		if !strings.HasSuffix(field, "=true") {
			t.Errorf("a container can write to its root file system: %s", field)
		}
	}
}

// Criterion 18: a pod in a monitoring namespace reads the metrics of the
// agent, of Envoy and of every service.
func (c *cluster) metrics(t *testing.T) {
	_, ip := c.pod("main--finance")
	for _, path := range []string{":8081/metrics", ":8081/envoy/metrics", ":8091/metrics", ":8092/metrics", ":8093/metrics"} {
		if r := c.check(monitoring, "get", "http://"+ip+path); status(r) != 200 {
			t.Errorf("%s: %v", path, r)
		}
	}
}

// Criterion 16: the listener is open to every namespace, 8081 and the
// ports of the services only to the monitoring namespaces, 8082 to none.
func (c *cluster) networkPolicy(t *testing.T) {
	_, ip := c.pod("main--finance")
	for _, x := range []struct {
		namespace, port string
		open            bool
	}{
		{other, "8080", true}, {other, "8081", false}, {other, "8082", false}, {other, "8091", false},
		{monitoring, "8080", true}, {monitoring, "8081", true}, {monitoring, "8082", false}, {monitoring, "8092", true},
	} {
		if r := c.check(x.namespace, "open", ip+":"+x.port); r["open"] != x.open {
			t.Errorf("from %s to %s: %v, want open %t", x.namespace, x.port, r, x.open)
		}
	}
}

// agentStatus returns the status of the agent of a gateway.
func (c *cluster) agentStatus(instance string) string {
	c.Helper()
	_, ip := c.pod(instance)
	return fmt.Sprint(c.check(monitoring, "get", "http://"+ip+":8081/status")["body"])
}

// Criterion 19: the pods of both bundles run in one namespace, and the
// agent of finance refuses the bundle sales. spg push refuses to put it
// there, so the test copies it in the registry.
func (c *cluster) twoBundles(t *testing.T) {
	repository := func(path string) *remote.Repository {
		r, err := remote.NewRepository(c.push + "/symplegate/main/" + path)
		if err != nil {
			t.Fatal(err)
		}
		r.PlainHTTP = true
		return r
	}
	if _, err := oras.Copy(context.Background(), repository("sales"), "test", repository("finance"), "test", oras.DefaultCopyOptions); err != nil {
		t.Fatal(err)
	}
	c.eventually("the agent of finance refuses the bundle sales", 2*time.Minute, func() bool {
		return strings.Contains(c.agentStatus("main--finance"), "AGENT_TARGET")
	})
	if r := c.check(other, "get", "http://symplegate-main--finance."+gateways+".svc:8080/invoices", "invoices.example.com"); status(r) != 200 {
		t.Errorf("finance after the refusal: %v", r)
	}
	c.deliver("main", "finance", "222222222222", "main/finance")
	c.eventually("the agent of finance takes its own bundle again", 2*time.Minute, func() bool {
		var s struct {
			Applied struct{ Revision string }
			InSync  bool
		}
		return json.Unmarshal([]byte(c.agentStatus("main--finance")), &s) == nil && s.InSync && s.Applied.Revision == "222222222222"
	})
}

// Criterion 12: with maxConnections 2 the third connection is closed, and
// the two others reach their group.
func (c *cluster) connectionLimit(t *testing.T) {
	r := c.check(other, "connections", "symplegate-limits."+gateways+".svc:8080", "orders.example.com", "3")
	got := fmt.Sprint(r["results"])
	if got != "[HTTP/1.1 200 HTTP/1.1 200 closed]" {
		t.Errorf("three connections: %s", got)
	}
}

// Criterion 11: with a heap above the upper threshold a request gets 503
// gateway_overloaded, and /envoy/ready still answers 200. The uploads wait
// in Envoy behind the size limit for their last byte; the helper explains
// how it sends them.
func (c *cluster) overload(t *testing.T) {
	_, ip := c.pod("overload")
	r := c.check(monitoring, "flood", "http://"+ip+":8080/", "uploads.example.com", "http://"+ip+":8081")
	if status(r) != 503 || !strings.Contains(fmt.Sprint(r["body"]), "gateway_overloaded") || r["ready"] != 200.0 {
		t.Errorf("an overloaded Envoy: %v", r)
	}
	t.Logf("%v uploads, heap pressure %v %%", r["uploads"], r["pressure"])
	if n := c.must("get", "pods", "-n", gateways, "-l", "app.kubernetes.io/instance=overload", "-o", `jsonpath={.items[*].status.containerStatuses[?(@.name=="envoy")].restartCount}`); n != "0" {
		t.Errorf("Envoy restarted %s times", n)
	}
}

// Criterion 6: a service that crashed restarts in its container, and
// requests pass again without a new pod.
func (c *cluster) restart(t *testing.T) {
	name, ip := c.pod("main--finance")
	c.check(monitoring, "get", "http://"+ip+":8091/crash")
	c.eventually("the service has restarted", 2*time.Minute, func() bool {
		n, _ := c.run("", "get", "pod", "-n", gateways, name, "-o", "jsonpath={.status.initContainerStatuses[?(@.name==\"service-acme-a\")].restartCount}")
		return n != "" && n != "0"
	})
	c.eventually("requests pass again", 2*time.Minute, func() bool {
		return status(c.check(other, "get", "http://"+ip+":8080/invoices", "invoices.example.com")) == 200
	})
	if again, _ := c.pod("main--finance"); again != name {
		t.Errorf("a new pod %s replaced %s", again, name)
	}
}

// Criterion 4: with the agent in front of the services the new pod never
// becomes ready, while the old one keeps serving.
func (c *cluster) order(t *testing.T) {
	deployment := "deploy/symplegate-main--sales"
	old, _ := c.pod("main--sales")
	names := strings.Fields(c.must("get", "-n", gateways, deployment, "-o", "jsonpath={.spec.template.spec.initContainers[*].name}"))
	agent := slices.Index(names, "gateway-agent")
	if agent < 1 {
		t.Fatalf("the sidecars are %v", names)
	}
	c.must("patch", "-n", gateways, deployment, "--type=json", "-p",
		fmt.Sprintf(`[{"op":"move","from":"/spec/template/spec/initContainers/%d","path":"/spec/template/spec/initContainers/0"}]`, agent))
	defer func() {
		c.must("rollout", "undo", "-n", gateways, deployment)
		c.rollout(gateways, deployment, 5*time.Minute)
	}()
	first := c.must("get", "-n", gateways, deployment, "-o", "jsonpath={.spec.template.spec.initContainers[0].name}")
	if first != "gateway-agent" {
		t.Fatalf("the first sidecar is %s", first)
	}
	time.Sleep(90 * time.Second)
	ready := c.must("get", "pods", "-n", gateways, "-l", "app.kubernetes.io/instance=main--sales", "-o", `jsonpath={range .items[*]}{.metadata.name}={.status.conditions[?(@.type=="Ready")].status} {end}`)
	if strings.Count(ready, "=True") != 1 || !strings.Contains(ready, old+"=True") {
		t.Errorf("pods: %s, want only %s ready", ready, old)
	}
	if r := c.check(other, "get", "http://symplegate-main--sales."+gateways+".svc:8080/orders", "orders.example.com"); status(r) != 200 {
		t.Errorf("the old pod during the rollout: %v", r)
	}
}

// Criterion 7: a deleted pod serves for drainTime, then Envoy, the agent
// and the services stop in this order within the grace period.
func (c *cluster) drain(t *testing.T) {
	name, ip := c.pod("main--finance")
	var logs [2]*bytes.Buffer
	var follows []*exec.Cmd
	for i, service := range []string{"service-acme-a", "service-acme-b"} {
		logs[i] = &bytes.Buffer{}
		cmd := exec.Command(c.kubectl, "--kubeconfig", c.kubeconfig, "logs", "-f", "-n", gateways, name, "-c", service, "--tail=0")
		cmd.Stdout = logs[i]
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		follows = append(follows, cmd)
	}
	watcher := c.start(other, "watch", "http://"+ip+":8080/invoices", "invoices.example.com", "20000")
	time.Sleep(3 * time.Second)
	deleted := time.Now().UnixMilli()
	c.must("delete", "pod", "-n", gateways, name, "--wait=false")
	r := c.result(other, watcher)
	for _, f := range follows {
		_ = f.Wait()
	}
	statuses, _ := r["statuses"].(map[string]any)
	began, _ := r["failureBegan"].(float64)
	failure, _ := r["failureEnded"].(float64)
	t.Logf("the first request that failed began %d ms after the deletion and ended after %d ms: %v; %v connections before it got no answer at first",
		int64(began)-deleted, int64(failure)-deleted, r["reason"], r["unanswered"])
	if statuses["200"] == nil || int64(began)-deleted < drain.Milliseconds()-500 {
		t.Errorf("requests failed %d ms after the deletion, before the drain of %v: %v", int64(began)-deleted, drain, r)
	}
	// The network of the cluster loses one now and then. More would be Envoy's.
	if n, _ := r["unanswered"].(float64); n > 3 {
		t.Errorf("%v connections got no answer at first", n)
	}
	// Envoy asks the clients to close their connections while it drains,
	// and not before.
	if first, _ := r["firstClose"].(float64); r["close"] == 0.0 || int64(first) < deleted {
		t.Errorf("answers asked to close their connection %d ms after the deletion: %v", int64(first)-deleted, r)
	}
	grace := (drain + 15*time.Second).Milliseconds()
	for i, l := range logs {
		var stop struct {
			Sigterm, AgentGone         int64
			AgentListens, EnvoyListens bool
		}
		if err := json.Unmarshal(bytes.TrimSpace(l.Bytes()), &stop); err != nil {
			t.Errorf("service %d said %q", i, l.String())
			continue
		}
		t.Logf("service %d: Envoy failed after %d ms, the agent ended after %d ms, SIGTERM after %d ms", i, int64(failure)-deleted, stop.AgentGone-deleted, stop.Sigterm-deleted)
		switch {
		case stop.EnvoyListens || stop.AgentListens:
			t.Errorf("service %d stopped before Envoy or the agent: %+v", i, stop)
		case stop.AgentGone < int64(failure)-100:
			t.Errorf("the agent stopped %d ms before Envoy", int64(failure)-stop.AgentGone)
		case stop.Sigterm-deleted > grace:
			t.Errorf("service %d stopped %d ms after the deletion, after the grace period", i, stop.Sigterm-deleted)
		}
	}
}

// authority is a certificate with its key: a CA, or one that it issued.
type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func issue(t *testing.T, name string, by *authority) *authority {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), BasicConstraintsValid: true,
		IsCA: by == nil, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	parent, signer := c, key
	if by != nil {
		parent, signer = by.cert, by.key
	}
	der, err := x509.CreateCertificate(rand.Reader, c, parent, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &authority{cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

func (a *authority) private(t *testing.T) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(a.key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}
