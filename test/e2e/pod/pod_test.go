//go:build unix

// Package pod_test runs spg-agent as it runs in a pod: next to the real Envoy,
// with a real registry and a real Vault (spec 004, End-to-end tests). All of them
// are processes in one container that has no network. scripts/pod.sh builds it;
// without it the tests are skipped.
package pod_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
	"golang.org/x/net/dns/dnsmessage"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"

	"github.com/symplegate/symplegate/internal/bundle/sign/signtest"
)

// tools is the directory with the programs and modules of scripts/pod.sh.
var tools = os.Getenv("SPG_POD")

// The users of spec 011. All are in the group of Envoy.
const (
	agentUser = 10001
	envoyUser = 101
	group     = 101
)

const (
	bundles = "gateway/bundles/main"
	policy  = "gateway/policies/spg-client-contract"
	drain   = 3 * time.Second
)

// The values that nobody may ever see.
const (
	password = "pass-of-the-registry"
	oldKey   = "old-secret-of-the-shop"
	newKey   = "new-secret-of-the-shop"
)

type pod struct {
	*testing.T
	dir string
	ca  *authority
	// web trusts ca and signer signs bundles.
	web    *http.Client
	signer signtest.Key

	registry, vault, envoy, agent *process
	// environment is what the cluster gives every container, and config the
	// configuration of the agent.
	environment []string
	config      string
	// logs are what Envoy and every agent wrote.
	logs []*log

	mu sync.Mutex
	// asked are the names that somebody looked up.
	asked map[string]bool
}

// process is a program that runs.
type process struct {
	*exec.Cmd
	log  *log
	over chan struct{}
}

type log struct {
	mu sync.Mutex
	bytes.Buffer
}

func (l *log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.Buffer.Write(p)
}
func (l *log) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.Buffer.String() }

func (p *pod) must(err error) {
	p.Helper()
	if err != nil {
		p.Fatal(err)
	}
}

// start starts a program of tools as a user.
func (p *pod) start(user uint32, env []string, name string, args ...string) *process {
	p.Helper()
	l := &log{}
	c := &process{exec.Command(name, args...), l, make(chan struct{})}
	c.Env, c.Dir, c.Stdout, c.Stderr = env, "/", l, l
	if user != 0 {
		c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: user, Gid: group}}
	}
	p.must(c.Start())
	go func() { _ = c.Wait(); close(c.over) }()
	p.Cleanup(func() {
		_ = c.Process.Kill()
		<-c.over
		if p.Failed() {
			text := l.String()
			p.Logf("%s:\n%s", filepath.Base(name), text[max(0, len(text)-3000):])
		}
	})
	return c
}

// ends sends a signal to a program and waits for its end.
func (p *pod) ends(c *process, s os.Signal) {
	p.Helper()
	p.must(c.Process.Signal(s))
	select {
	case <-c.over:
	case <-time.After(20 * time.Second):
		p.Fatalf("%s does not end", c.Path)
	}
}

func (p *pod) eventually(what string, limit time.Duration, holds func() bool) {
	p.Helper()
	for end := time.Now().Add(limit); !holds(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			p.Fatalf("not within %s: %s", limit, what)
		}
	}
}

// authority issues the certificates of the registry, of the backend and of the
// gateway.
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
	}
	parent, signer := c, key
	if by != nil {
		parent, signer = by.cert, by.key
	}
	der, err := x509.CreateCertificate(rand.Reader, c, parent, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	if c, err = x509.ParseCertificate(der); err != nil {
		t.Fatal(err)
	}
	return &authority{c, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

func (a *authority) private(t *testing.T) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(a.key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func (a *authority) pair(t *testing.T) tls.Certificate {
	t.Helper()
	c, err := tls.X509KeyPair(a.pem, []byte(a.private(t)))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (p *pod) file(name string, content []byte) string {
	p.Helper()
	path := filepath.Join(p.dir, name)
	p.must(os.MkdirAll(filepath.Dir(path), 0o755))
	p.must(os.WriteFile(path, content, 0o644))
	return path
}

// names answers every question for a known host with 127.0.0.1.
func (p *pod) names() {
	c, err := net.ListenPacket("udp", "127.0.0.1:53")
	p.must(err)
	p.Cleanup(func() { c.Close() })
	p.must(os.WriteFile("/etc/resolv.conf", []byte("nameserver 127.0.0.1\noptions ndots:1\n"), 0o644))
	go func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := c.ReadFrom(buf)
			if err != nil {
				return
			}
			m := dnsmessage.Message{}
			if m.Unpack(buf[:n]) != nil || len(m.Questions) != 1 {
				continue
			}
			q := m.Questions[0]
			name := strings.TrimSuffix(q.Name.String(), ".")
			p.mu.Lock()
			p.asked[name] = true
			p.mu.Unlock()
			m.Response, m.Authoritative, m.Additionals = true, true, nil
			if q.Type == dnsmessage.TypeA {
				m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: q.Class, TTL: 1}, Body: &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}}}}
			}
			if out, err := m.Pack(); err == nil {
				_, _ = c.WriteTo(out, from)
			}
		}
	}()
}

// kubernetes listens where the API of the cluster would be. Nobody may come.
func (p *pod) kubernetes() []string {
	l, err := net.Listen("tcp", "127.0.0.1:6443")
	p.must(err)
	p.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			p.Error("somebody asks the Kubernetes API")
			c.Close()
		}
	}()
	return []string{"KUBERNETES_SERVICE_HOST=127.0.0.1", "KUBERNETES_SERVICE_PORT=6443"}
}

func (p *pod) startRegistry() {
	cert := issue(p.T, "registry.internal", p.ca)
	config := fmt.Sprintf(`version: 0.1
log: { level: warn }
storage: { filesystem: { rootdirectory: %s/registry } }
http: { addr: "127.0.0.1:5000", tls: { certificate: %s, key: %s } }
auth: { htpasswd: { realm: test, path: %s } }
`, p.dir, p.file("registry.crt", cert.pem), p.file("registry.key", []byte(cert.private(p.T))),
		p.file("htpasswd", []byte("user:$2y$04$aLmhGXptkVOfu/exmLyFtuUjkxG.Oi2M5D1qs5CR192cNgGkaGNeO\n")))
	p.registry = p.start(0, []string{"OTEL_TRACES_EXPORTER=none"}, tools+"/registry", "serve", p.file("registry.yaml", []byte(config)))
	p.eventually("the registry answers", 20*time.Second, func() bool {
		r, err := p.web.Get("https://registry.internal:5000/v2/")
		if err == nil {
			r.Body.Close()
		}
		return err == nil
	})
}

func (p *pod) repository(path string) *remote.Repository {
	p.Helper()
	r, err := remote.NewRepository("registry.internal:5000/" + path)
	p.must(err)
	r.Client = &auth.Client{Client: p.web, Credential: auth.StaticCredential("registry.internal:5000", auth.Credential{Username: "user", Password: password})}
	return r
}

// put stores a manifest with its blobs, under a tag unless that is "".
func (p *pod) put(repository, tag, mediaType string, manifest []byte, blobs ...[]byte) string {
	p.Helper()
	r := p.repository(repository)
	for _, b := range blobs {
		p.must(r.Push(p.Context(), ocispec.Descriptor{MediaType: "application/octet-stream", Digest: digest.FromBytes(b), Size: int64(len(b))}, bytes.NewReader(b)))
	}
	d := ocispec.Descriptor{MediaType: mediaType, Digest: digest.FromBytes(manifest), Size: int64(len(manifest))}
	if tag == "" {
		p.must(r.Push(p.Context(), d, bytes.NewReader(manifest)))
	} else {
		p.must(r.PushReference(p.Context(), d, bytes.NewReader(manifest), tag))
	}
	return d.Digest.String()
}

// publish stores the artifact of an image layout as it is, and returns its digest.
func (p *pod) publish(repository, tag, layout string) string {
	p.Helper()
	blob := func(d digest.Digest) []byte { return must(os.ReadFile(layout + "/blobs/sha256/" + d.Encoded())) }
	var index ocispec.Index
	p.must(json.Unmarshal(must(os.ReadFile(layout+"/index.json")), &index))
	manifest := blob(index.Manifests[0].Digest)
	var m ocispec.Manifest
	p.must(json.Unmarshal(manifest, &m))
	return p.put(repository, tag, m.MediaType, manifest, blob(m.Config.Digest), blob(m.Layers[0].Digest))
}

// sign does what cosign does in the pipeline.
func (p *pod) sign(d string) {
	p.Helper()
	s := p.signer.Sign(p.T, d)
	p.put(bundles, "", ocispec.MediaTypeImageManifest, []byte(signtest.Manifest(d, s, "2027-06-01T00:00:00Z")), []byte("{}"), []byte(s))
}

const vaultToken = "root-token-of-the-vault"

func (p *pod) startVault() {
	certs := filepath.Join(p.dir, "vault")
	p.must(os.MkdirAll(certs, 0o755))
	p.vault = p.start(0, []string{"HOME=" + p.dir, "VAULT_DISABLE_MLOCK=true"}, tools+"/vault", "server", "-dev", "-dev-no-store-token", "-dev-root-token-id="+vaultToken,
		"-dev-listen-address=127.0.0.1:8200", "-dev-tls", "-dev-tls-cert-dir="+certs, "-dev-tls-san=vault.internal")
	p.eventually("Vault answers", 20*time.Second, func() bool {
		ca, err := os.ReadFile(certs + "/vault-ca.pem")
		if err != nil || !p.ca.trust(p.web, ca) {
			return false
		}
		r, err := p.web.Get("https://vault.internal:8200/v1/sys/health")
		if err == nil {
			r.Body.Close()
		}
		return err == nil && r.StatusCode == http.StatusOK
	})
	p.ca.pem = append(p.ca.pem, must(os.ReadFile(certs+"/vault-ca.pem"))...)

	// The login of a pod: a token that the cluster has signed. Vault checks it here
	// with the key of the cluster and not with the Kubernetes API.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	p.must(err)
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	p.must(err)
	p.tell("sys/auth/kubernetes", map[string]any{"type": "jwt"})
	p.tell("auth/kubernetes/config", map[string]any{"jwt_validation_pubkeys": []string{string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public}))}})
	p.tell("auth/kubernetes/role/gateway-agent", map[string]any{"role_type": "jwt", "bound_audiences": "vault", "user_claim": "sub", "bound_subject": "system:serviceaccount:gateway:main", "policies": "gateway", "ttl": "1h"})
	p.tell("sys/policies/acl/gateway", map[string]any{"policy": `path "kv/data/gateway/*" { capabilities = ["read"] }`})
	p.tell("sys/mounts/kv", map[string]any{"type": "kv", "options": map[string]any{"version": "2"}})
	part := func(v any) string { return base64.RawURLEncoding.EncodeToString(must(json.Marshal(v))) }
	text := part(map[string]any{"alg": "ES256", "typ": "JWT"}) + "." + part(map[string]any{"sub": "system:serviceaccount:gateway:main", "aud": "vault", "iat": time.Now().Unix(), "nbf": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()})
	sum := sha256.Sum256([]byte(text))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	p.must(err)
	token := "/var/run/secrets/spg/vault/token"
	p.must(os.MkdirAll(filepath.Dir(token), 0o755))
	p.must(os.WriteFile(token, []byte(text+"."+base64.RawURLEncoding.EncodeToString(append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...))), 0o644))
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// trust makes a client trust another authority as well.
func (a *authority) trust(c *http.Client, pem []byte) bool {
	pool := x509.NewCertPool()
	pool.AddCert(a.cert)
	ok := pool.AppendCertsFromPEM(pem)
	c.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}
	return ok
}

// tell writes to Vault.
func (p *pod) tell(path string, body any) {
	p.Helper()
	q := must(http.NewRequestWithContext(p.Context(), http.MethodPost, "https://vault.internal:8200/v1/"+path, bytes.NewReader(must(json.Marshal(body)))))
	q.Header.Set("X-Vault-Token", vaultToken)
	r, err := p.web.Do(q)
	p.must(err)
	defer r.Body.Close()
	if text, _ := io.ReadAll(r.Body); r.StatusCode >= 300 {
		p.Fatalf("%s: %s %s", path, r.Status, text)
	}
}

func hash(secret string) string {
	s := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(s[:])
}

// secret sets the value at a path in Vault.
func (p *pod) secret(path string, value map[string]string) {
	p.Helper()
	p.tell("kv/data/gateway/"+path, map[string]any{"data": value})
}

// spg runs the CLI as the pipeline does.
func (p *pod) spg(args ...string) {
	p.Helper()
	c := exec.Command(tools+"/spg", args...)
	c.Dir = p.dir
	c.Env = []string{"HOME=" + p.dir, "SSL_CERT_FILE=" + p.dir + "/ca.pem", "DOCKER_CONFIG=" + p.dir}
	if out, err := c.CombinedOutput(); err != nil {
		p.Fatalf("spg %q: %v\n%s", args, err, out)
	}
}

// build renders the configuration, packs it, and pushes it for its signature. It
// returns the digest and the immutable tag.
func (p *pod) build(apis string) (d, tag string) {
	p.Helper()
	p.file("groups/billing/group.yaml", []byte("apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata: { name: billing }\nspec:\n  owner: team@example.com\n"+apis))
	for _, dir := range []string{"out", "layout"} {
		p.must(os.RemoveAll(filepath.Join(p.dir, dir)))
	}
	p.spg("render", "--platform", "platform", "--source", "groups", "--env", "prod", "--now", time.Now().UTC().Format(time.DateOnly), "-o", "out")
	p.spg("bundle", "out", "--revision", hash(apis)[:40], "-o", "layout")
	p.spg("push", "layout", "--to", "registry.internal:5000/"+bundles, "--hold")
	index := ocispec.Index{}
	p.must(json.Unmarshal(must(os.ReadFile(p.dir+"/layout/index.json")), &index))
	d = index.Manifests[0].Digest.String()
	r := p.repository(bundles)
	p.must(r.Tags(p.Context(), "", func(tags []string) error {
		for _, t := range tags {
			if found, err := r.Resolve(p.Context(), t); err == nil && found.Digest.String() == d {
				tag = t
			}
		}
		return nil
	}))
	return d, tag
}

// deliver brings a bundle to the environment.
func (p *pod) deliver(apis string) string {
	p.Helper()
	d, tag := p.build(apis)
	p.sign(d)
	p.spg("push", "--existing", tag, "--platform", "platform", "--to", "registry.internal:5000/"+bundles)
	return d
}

func (p *pod) startAgent(env ...string) {
	p.Helper()
	bootstrap := `{"node":{"id":"main","cluster":"main-prod"},"admin":{"address":{"pipe":{"path":"/var/run/envoy/admin.sock","mode":432}}},` +
		`"bootstrap_extensions":[{"name":"envoy.bootstrap.internal_listener","typed_config":{"@type":"type.googleapis.com/envoy.extensions.bootstrap.internal_listener.v3.InternalListener"}}],` +
		`"typed_dns_resolver_config":{"name":"envoy.network.dns_resolver.cares","typed_config":{"@type":"type.googleapis.com/envoy.extensions.network.dns_resolver.cares.v3.CaresDnsResolverConfig","query_timeout_seconds":2,"query_tries":2}},` +
		`"layered_runtime":{"layers":[{"name":"spg","static_layer":{"re2.max_program_size.error_level":1000}}]},` +
		`"dynamic_resources":{"lds_config":{"resource_api_version":"V3","path_config_source":{"path":"/etc/envoy/generated/lds.yaml"}},"cds_config":{"resource_api_version":"V3","path_config_source":{"path":"/etc/envoy/generated/cds.yaml"}}}}`
	p.agent = p.start(agentUser, append(p.environment, append(env, "SPG_AGENT_CONFIG="+p.config, "SPG_ENVOY_BOOTSTRAP="+bootstrap)...), tools+"/spg-agent")
	p.logs = append(p.logs, p.agent.log)
}

func (p *pod) startEnvoy() {
	p.Helper()
	p.envoy = p.start(envoyUser, p.environment, "/usr/local/bin/envoy", "-c", "/etc/envoy/generated/bootstrap.yaml", "--concurrency", "2",
		"--drain-time-s", fmt.Sprint(int(drain.Seconds())), "--file-flush-interval-msec", "1000", "--disable-hot-restart")
	p.logs = append(p.logs, p.envoy.log)
}

// ask asks the agent and returns the status and the body.
func (p *pod) ask(method, url string) (int, string) {
	p.Helper()
	// The answer to /envoy/drain takes as long as the drain.
	r, err := (&http.Client{Timeout: drain + 10*time.Second}).Do(must(http.NewRequestWithContext(p.Context(), method, "http://127.0.0.1"+url, nil)))
	if err != nil {
		return 0, err.Error()
	}
	defer r.Body.Close()
	body, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(body)
}

// says reports whether an address of the agent answers with a status.
func (p *pod) says(url string, status int) func() bool {
	return func() bool { got, _ := p.ask(http.MethodGet, url); return got == status }
}

// applied returns the digest that /status shows as applied, and whether the
// agent wants no other.
func (p *pod) applied() (string, bool) {
	var s struct {
		Applied struct{ Digest string }
		InSync  bool
	}
	_, body := p.ask(http.MethodGet, ":8081/status")
	_ = json.Unmarshal([]byte(body), &s)
	return s.Applied.Digest, s.InSync
}

// sync tells the agent to look now. It may have been told a moment ago.
func (p *pod) sync() {
	p.Helper()
	p.eventually("the agent takes POST /sync", 10*time.Second, func() bool {
		status, _ := p.ask(http.MethodPost, ":8081/sync")
		return status == http.StatusAccepted
	})
}

// request asks the gateway for an API with a secret of the shop.
func (p *pod) request(host, secret string) int {
	p.Helper()
	q := must(http.NewRequestWithContext(p.Context(), http.MethodGet, "http://127.0.0.1:8080/", nil))
	q.Host = host
	q.Header.Set("X-Client-Id", "shop")
	q.Header.Set("X-Client-Secret", secret)
	r, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 20 * time.Second}).Do(q)
	if err != nil {
		p.Logf("a request: %v", err)
		return 0
	}
	defer r.Body.Close()
	_, _ = io.Copy(io.Discard, r.Body)
	return r.StatusCode
}

// logged reports whether the agent that runs has logged a code.
func (p *pod) logged(code string) func() bool {
	return func() bool { return strings.Contains(p.agent.log.String(), `"`+code+`"`) }
}

// The whole way of a configuration: the pipeline renders, packs, pushes and signs
// it, the agent verifies it and fills in the credentials, and Envoy serves it
// (spec 004, End-to-end tests).
func TestPod(t *testing.T) {
	if tools == "" {
		t.Skip("needs the container of scripts/pod.sh")
	}
	p := &pod{T: t, dir: t.TempDir(), ca: issue(t, "test ca", nil), web: &http.Client{}, signer: signtest.NewKey(t), asked: map[string]bool{}}
	p.must(os.Chmod(filepath.Dir(p.dir), 0o755))
	p.must(os.Chmod(p.dir, 0o755))
	root := slices.Clone(p.ca.pem)
	p.ca.trust(p.web, nil)
	p.names()
	p.environment = p.kubernetes()
	// The volumes of the pod. Kubernetes gives an emptyDir the mode 0777.
	for _, dir := range []string{"/etc/envoy/generated", "/etc/spg/files", "/var/run/envoy", "/var/run/spg/proc", "/var/lib/spg"} {
		p.must(os.MkdirAll(dir, 0o777))
		p.must(os.Chmod(dir, 0o777))
	}

	// The backend wants the certificate of the gateway.
	client := issue(t, "gateway.example.com", p.ca)
	pool := x509.NewCertPool()
	pool.AddCert(p.ca.cert)
	backend := must(tls.Listen("tcp", "127.0.0.1:443", &tls.Config{Certificates: []tls.Certificate{issue(t, "invoices.internal", p.ca).pair(t)}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert}))
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { fmt.Fprint(w, q.URL.Path) })}
	go func() { _ = server.Serve(backend) }()
	defer server.Close()

	p.startRegistry()
	p.startVault()
	p.file("ca.pem", p.ca.pem)
	login := `{"auths":{"registry.internal:5000":{"auth":"` + base64.StdEncoding.EncodeToString([]byte("user:"+password)) + `"}}}`
	p.file("config.json", []byte(login))
	p.must(os.MkdirAll("/var/run/secrets/spg/registry", 0o755))
	p.must(os.WriteFile("/var/run/secrets/spg/registry/config.json", []byte(login), 0o644))

	pinned := p.publish(policy, "1.3.0", tools+"/module")
	p.secret("sales/shop", map[string]string{"sha256": hash(oldKey)})
	p.secret("tls/billing", map[string]string{"certificate": string(client.pem), "privateKey": client.private(t)})
	key := string(must(json.Marshal(p.signer.Public(t))))
	trust := `{"signers":[{"name":"pipeline","publicKey":` + key + `}],"verify":{"bundle":{"signers":["pipeline"]}}}`
	store := `{"type":"vault","address":"https://vault.internal:8200","auth":{"method":"kubernetes","role":"gateway-agent"},"pathPrefix":"kv/gateway"}`
	p.file("platform/prod.yaml", []byte("apiVersion: symplegate.org/v1alpha1\nkind: Environment\nmetadata: { name: prod }\nspec: "+`{"secretStore":`+store+`,"trust":`+trust+"}\n"))
	p.file("platform/main.yaml", []byte(`apiVersion: symplegate.org/v1alpha1
kind: Gateway
metadata: { name: main }
spec:
  apis: { selector: {} }
  bundle: { repository: registry.internal:5000/`+bundles+`, allowedSources: [registry.internal:5000/gateway/policies/] }
  envoy: { image: "envoyproxy/envoy:v1.40.2", digest: "sha256:`+strings.Repeat("a", 64)+`" }
  agent: { image: "registry.internal:5000/gateway-agent:0.1.0", digest: "sha256:`+strings.Repeat("b", 64)+`" }
`))
	definition := strings.NewReplacer(
		"registry.internal/gateway/policies/spg-client-contract:1.3.0", "registry.internal:5000/"+policy+":1.3.0",
		"sha256:"+strings.Repeat("1", 64), pinned,
	).Replace(string(must(os.ReadFile(tools + "/spg-client-contract.yaml"))))
	p.file("platform/spg-client-contract.yaml", []byte(definition))
	for _, name := range []string{"spg-rate-limit.yaml", "spg-contract-rate-limit.yaml"} {
		p.file("platform/"+name, must(os.ReadFile(tools+"/"+name)))
	}
	p.file("groups/sales/group.yaml", []byte("apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata: { name: sales }\nspec:\n  owner: team@example.com\n  clients: { shop: {} }\n"))
	p.file("groups/billing/contracts/shop.yaml", []byte("apiVersion: symplegate.org/v1alpha1\nkind: Contract\nspec: { client: \"sales:shop\", api: \"billing:invoices\", plan: gold }\n"))
	p.file("groups/billing/files/ca/ca.pem", root)
	p.config = `{"gateway":"main","environment":"prod","envoy":{"version":"1.40.2"},"bundle":{"repository":"registry.internal:5000/` + bundles + `","pollInterval":"5s"},` +
		`"registry":{"authFile":"/var/run/secrets/spg/registry/config.json","allowedSources":["registry.internal:5000/` + bundles + `","registry.internal:5000/gateway/policies/"]},` +
		`"caBundle":` + string(must(json.Marshal(string(p.ca.pem)))) + `,"trust":` + trust + `,"secretStore":` + store + `,"drainTime":"` + drain.String() + `"}`

	const api = `  apis:
    invoices:
      host: invoices.example.com
      upstream: https://invoices.internal
      upstreamTls: { clientCertificate: { credential: tls/billing }, ca: files/ca/ca.pem }
      plans: { gold: { rateLimit: { requests: 1000, per: 1s } } }
      policies: [ { ref: spg-client-contract@1 } ]
`
	const more = api + `    reports:
      host: reports.example.com
      upstream: https://invoices.internal
      upstreamTls: { clientCertificate: { credential: tls/billing }, ca: files/ca/ca.pem }
`
	const invoices, reports = "invoices.example.com", "reports.example.com"

	t.Log("a pod starts")
	first := p.deliver(api)
	p.startAgent()
	p.eventually("the agent has written the files", time.Minute, p.says(":8081/ready", 200))
	p.startEnvoy()
	p.eventually("Envoy is ready", time.Minute, p.says(":8081/envoy/ready", 200))
	if got, ok := p.applied(); got != first || !ok {
		t.Fatalf("applied %s, in sync %t, want %s", got, ok, first)
	}
	want := func(what string, status int, host, secret string) {
		t.Helper()
		if got := p.request(host, secret); got != status {
			t.Errorf("%s: %d, want %d", what, got, status)
		}
	}
	want("the secret of the shop", 200, invoices, oldKey)
	want("another secret", 401, invoices, newKey)
	want("a host without an API", 404, reports, oldKey)
	_, body := p.ask(http.MethodGet, ":8081/envoy/metrics")
	parser := expfmt.NewTextParser(model.UTF8Validation)
	families, err := parser.TextToMetricFamilies(strings.NewReader(body))
	p.must(err)
	for name, label := range map[string][2]string{
		"envoy_http_downstream_rq_total":  {"envoy_http_conn_manager_prefix", "billing"},
		"envoy_cluster_upstream_rq_total": {"envoy_cluster_name", "upstream---billing---invoices"},
	} {
		n := 0.0
		for _, m := range families[name].GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == label[0] && l.GetValue() == label[1] {
					n += m.GetCounter().GetValue()
				}
			}
		}
		if n == 0 {
			t.Errorf("no %s for %s", name, label[1])
		}
	}

	t.Log("a bundle without a signature")
	second, tag := p.build(more)
	r := p.repository(bundles)
	p.must(r.Tag(t.Context(), must(r.Resolve(t.Context(), tag)), "prod"))
	p.eventually("the agent refuses the bundle", 30*time.Second, p.logged("AGENT_SIGNATURE"))
	if got, ok := p.applied(); got != first || ok {
		t.Errorf("applied %s, in sync %t", got, ok)
	}
	want("the bundle before", 200, invoices, oldKey)
	p.sign(second)
	p.eventually("the agent applies the bundle with its signature", time.Minute, func() bool { got, ok := p.applied(); return got == second && ok })
	want("the new API", 200, reports, oldKey)

	t.Log("a secret changes")
	p.secret("sales/shop", map[string]string{"sha256": hash(newKey), "sha256Previous": hash(oldKey)})
	p.sync()
	p.eventually("the new secret counts", time.Minute, func() bool { return p.request(invoices, newKey) == 200 })
	want("the old secret at the same time", 200, invoices, oldKey)
	p.secret("sales/shop", map[string]string{"sha256": hash(newKey)})
	p.sync()
	p.eventually("the old secret is over", time.Minute, func() bool { return p.request(invoices, oldKey) == 401 })
	want("the new secret", 200, invoices, newKey)

	t.Log("somebody changes a file")
	path := "/etc/envoy/generated/cds.yaml"
	before := must(os.ReadFile(path))
	p.must(os.WriteFile(path, []byte("resources: []\n"), 0o640))
	p.eventually("the agent writes it again", 90*time.Second, func() bool { got, err := os.ReadFile(path); return err == nil && bytes.Equal(got, before) })
	p.eventually("the agent reports it", 10*time.Second, p.logged("AGENT_DRIFT"))
	p.eventually("Envoy has it", time.Minute, p.says(":8081/envoy/ready", 200))
	want("after it", 200, invoices, newKey)

	t.Log("the agent starts again without registry and Vault")
	metrics := []string{}
	for _, url := range []string{":8081/status", ":8081/metrics", ":8081/envoy/metrics"} {
		status, body := p.ask(http.MethodGet, url)
		if status != 200 {
			t.Errorf("%s: %d %s", url, status, body)
		}
		metrics = append(metrics, body)
	}
	p.ends(p.registry, os.Kill)
	p.ends(p.vault, os.Kill)
	p.ends(p.agent, os.Kill)
	want("without the agent", 200, invoices, newKey)
	p.startAgent()
	p.eventually("the agent is ready", 30*time.Second, p.says(":8081/ready", 200))
	p.eventually("the agent misses the registry", 30*time.Second, p.logged("AGENT_REGISTRY"))
	p.eventually("Envoy is ready", 30*time.Second, p.says(":8081/envoy/ready", 200))
	if got, _ := p.applied(); got != second {
		t.Errorf("applied %s, want %s", got, second)
	}

	t.Log("the registry is back")
	p.startRegistry()
	p.eventually("the agent sees it", 5*time.Minute, func() bool { _, ok := p.applied(); return ok })

	t.Log("the pod ends")
	drained := make(chan int, 1)
	begin := time.Now()
	go func() { status, _ := p.ask(http.MethodGet, ":8082/envoy/drain"); drained <- status }()
	p.eventually("the pod is not ready", drain, p.says(":8081/envoy/ready", 503))
	want("during the drain", 200, invoices, newKey)
	if status := <-drained; status != 200 || time.Since(begin) < drain {
		t.Errorf("the drain ends with %d after %s", status, time.Since(begin))
	}
	p.ends(p.envoy, syscall.SIGTERM)
	p.ends(p.agent, syscall.SIGTERM)
	if code := p.agent.ProcessState.ExitCode(); code != 0 {
		t.Errorf("the agent ends with %d", code)
	}

	// Nobody has told a value, and nobody has looked for another host (criteria 14
	// and 15).
	texts := map[string]string{"the answers of the agent": strings.Join(metrics, "\n")}
	for i, l := range p.logs {
		texts[fmt.Sprintf("log %d", i)] = l.String()
	}
	p.must(filepath.WalkDir("/var/lib/spg", func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		texts[path] = string(data)
		return err
	}))
	token := string(must(os.ReadFile("/var/run/secrets/spg/vault/token")))
	private := strings.Split(client.private(t), "\n")[1]
	for where, text := range texts {
		if text == "" {
			t.Errorf("%s is empty", where)
		}
		for name, value := range map[string]string{"password": password, "old secret": oldKey, "new secret": newKey, "old hash": hash(oldKey), "new hash": hash(newKey), "private key": private, "token": token, "token of Vault": "hvs."} {
			if strings.Contains(text, value) {
				t.Errorf("%s holds the %s", where, name)
			}
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for name := range p.asked {
		if !slices.Contains([]string{"registry.internal", "vault.internal", "invoices.internal"}, name) {
			t.Errorf("somebody looked for %s", name)
		}
	}
}
