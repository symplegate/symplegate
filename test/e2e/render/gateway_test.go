// Package render_test lets Envoy run what gwr render writes, and sends
// requests to it (spec 003, Acceptance criteria). The tests need the binary of
// Envoy in $ENVOY and are skipped without it: make e2e runs them. The tests
// TestValidator* also need the validators in $GWR_VALIDATORS and the paths of
// a pod: make e2e-validators runs them in a container (spec 010, plan,
// Testing).
package render_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/agent/apply"
	"github.com/andreaseri/gatewright/internal/bundle"
)

const (
	root = "../../.."
	// now is the reference date of every run without one in its options.
	now = "2027-06-01"
)

var (
	envoy = os.Getenv("ENVOY")
	// tools holds gwr, the validators and the Wasm modules, built for Linux;
	// without it the tests build gwr and the modules themselves.
	tools = os.Getenv("GWR_VALIDATORS")
	// gwr and modules are built once: the program, and the Wasm modules by the
	// name of their definition.
	gwr     string
	modules = map[string][]byte{}
)

func TestMain(m *testing.M) { os.Exit(run(m)) }

func run(m *testing.M) int {
	if envoy == "" {
		return m.Run()
	}
	dir := tools
	if dir == "" {
		temp, err := os.MkdirTemp("", "gwr-e2e-")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(temp)
		dir = temp
	}
	gwr = filepath.Join(dir, "gwr")
	if tools == "" {
		build(root, nil, "-o", gwr, "./cmd/gwr")
	}
	for name, path := range map[string]string{"gwr-client-contract": "./policies/gwr-client-contract", "acme-probe": "./probe"} {
		file := filepath.Join(dir, name+".wasm")
		if tools == "" {
			build(root+"/wasm", []string{"GOOS=wasip1", "GOARCH=wasm"}, "-buildmode=c-shared", "-o", file, path)
		}
		var err error
		if modules[name], err = os.ReadFile(file); err != nil {
			panic(err)
		}
		if runtime.GOOS != "linux" {
			modules[name] = bounded(modules[name])
		}
	}
	return m.Run()
}

func build(dir string, env []string, args ...string) {
	cmd := exec.Command("go", append([]string{"build"}, args...)...)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		panic(fmt.Sprintf("go build %s: %v\n%s", args, err, out))
	}
}

// bounded gives the memory of a module 64 MiB at the start: the engine for Wasm
// in builds of Envoy for macOS does not let it grow, and Go stops when it is
// full.
func bounded(module []byte) []byte {
	out := slices.Clone(module[:8]) // magic number and version
	for rest := module[8:]; len(rest) > 0; {
		id := rest[0]
		size, n := binary.Uvarint(rest[1:])
		end := 1 + n + int(size)
		content := rest[1+n : end]
		if id == 5 { // one memory, with a limit, in pages of 64 KiB
			content = binary.AppendUvarint(binary.AppendUvarint([]byte{1, 1}, 1024), 16384)
		}
		out = append(binary.AppendUvarint(append(out, id), uint64(len(content))), content...)
		rest = rest[end:]
	}
	return out
}

// repository is a configuration repository: contents by path.
type repository map[string]string

// example returns the example of spec 001, of which a test changes files.
func example(t *testing.T) repository {
	t.Helper()
	dir, out := root+"/testdata/render/example/repo", repository{}
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		out[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// platform returns a repository with an environment test, the gateway main for
// all APIs and the definitions of testdata/definitions, for tests that write
// their own groups.
func platform(t *testing.T) repository {
	t.Helper()
	files, err := filepath.Glob("testdata/definitions/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no definitions: %v", err)
	}
	out := repository{
		"platform/test.yaml": `apiVersion: gatewright.org/v1alpha1
kind: Environment
metadata: { name: test }
spec: { secretStore: { type: env } }
`,
		"platform/main.yaml": `apiVersion: gatewright.org/v1alpha1
kind: Gateway
metadata: { name: main }
spec:
  apis: { selector: {} }
  bundle: { repository: registry.internal/bundles/main, allowedSources: [registry.internal/] }
  envoy: { image: "envoyproxy/envoy:v1.40.2", digest: "sha256:` + strings.Repeat("a", 64) + `" }
  agent: { image: "registry.internal/gateway-agent:0.1.0", digest: "sha256:` + strings.Repeat("b", 64) + `" }
`,
		"groups/files/.keep": "",
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out["platform/definitions/"+filepath.Base(f)] = string(data)
	}
	return out
}

// group adds a group of the platform repository with the text of its spec.
func (r repository) group(name, spec string) repository {
	r["groups/"+name+"/group.yaml"] = "apiVersion: gatewright.org/v1alpha1\nkind: Group\nmetadata: { name: " + name + " }\nspec:\n  owner: team@example.com\n" + spec
	return r
}

// contract adds a contract. more are further fields.
func (r repository) contract(client, api, plan, more string) repository {
	r["groups/contracts/"+strings.NewReplacer("/", "-", ":", "-").Replace(client+"."+api)+".yaml"] = "apiVersion: gatewright.org/v1alpha1\nkind: Contract\nspec: { client: \"" + client + "\", api: \"" + api + "\", plan: " + plan + more + " }\n"
	return r
}

// edit replaces a text that occurs exactly once in a file.
func (r repository) edit(t *testing.T, path, old, new string) {
	t.Helper()
	if strings.Count(r[path], old) != 1 {
		t.Fatalf("%q does not stand once in %s", old, path)
	}
	r[path] = strings.Replace(r[path], old, new, 1)
}

// setup is what a test decides before its gateway starts.
type setup struct {
	repo repository
	// args are further options of gwr render, --env test if empty.
	args []string
	// backends are the servers behind the hosts of the configuration, with a
	// port if it is not that of http or https. No other host is reachable.
	backends map[string]*backend
	// services are the processes in the pod by their names.
	services map[string]*service
	// credentials are the values of the secret store by the id in the
	// manifest: secrets of clients, or the one value of anything else.
	credentials map[string][]string
	// pairs are the client certificates and their keys by the path in the
	// secret store.
	pairs map[string][2]string
	// drain is the drain time in seconds, 2 if it is 0.
	drain int
	// dns is the port of the DNS server that Envoy asks for unresolved, a host
	// of the configuration. It asks for no other.
	dns        int
	unresolved string
	// tamper changes a file of the bundle before the agent reads it.
	tamper func(path string, data []byte) []byte
	// validators are the real services that startValidators runs: oas,
	// wsdl or both.
	validators []string
	// written runs once Envoy has confirmed the first write of the agent,
	// before the validators start; it can change the files they find, their
	// working directory or how they start.
	written func(*gateway)
	// debug sets the level of the validators' lines to debug in the gateway
	// file, platform/main.yaml.
	debug bool
}

// gateway is a running Envoy with the files of an agent.
type gateway struct {
	setup
	t *testing.T
	// dir holds the files of the test, and sockets those of the services: the
	// path of a socket has at most 104 characters.
	dir, sockets string
	// root is the directory below which the agent writes: dir, or "" for the
	// paths of a pod.
	root    string
	port    int
	agent   *agent
	process *exec.Cmd
	ended   chan struct{}
	// pod says that the paths, users and groups are those of a pod, and
	// procs holds the validators by their kind.
	pod   bool
	procs map[string]*validator
}

// needEnvoy skips a test without the binary, before it opens a socket.
func needEnvoy(t *testing.T) {
	t.Helper()
	if envoy == "" {
		t.Skip("ENVOY names no binary: run make e2e")
	}
}

// start renders the repository and starts Envoy with the slice of today.
func start(t *testing.T, s setup) *gateway {
	t.Helper()
	needEnvoy(t)
	g := &gateway{setup: s, t: t, dir: t.TempDir(), port: freePort(t)}
	g.root = g.dir
	sockets, err := os.MkdirTemp("", "gwr")
	if err != nil {
		t.Fatal(err)
	}
	g.sockets = sockets
	t.Cleanup(func() { os.RemoveAll(sockets) })
	for name, s := range g.services {
		s.start(t, filepath.Join(sockets, name+".sock"))
	}
	g.newAgent()
	g.render()
	g.write(now)
	g.launch()
	return g
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// render runs gwr render on the repository.
func (g *gateway) render() {
	g.t.Helper()
	dir := g.t.TempDir()
	for path, content := range g.repo {
		path = filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			g.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			g.t.Fatal(err)
		}
	}
	args := g.args
	if len(args) == 0 {
		args = []string{"--env", "test"}
	}
	cmd := exec.Command(gwr, append([]string{"render", "--platform", "platform", "--source", "groups", "--now", now, "-o", "out"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		g.t.Fatalf("gwr render: %v\n%s", err, out)
	}
	files := map[string][]byte{}
	out := filepath.Join(dir, "out")
	err := filepath.WalkDir(out, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(out, path)
		files[filepath.ToSlash(rel)], err = os.ReadFile(path)
		return err
	})
	if err != nil {
		g.t.Fatal(err)
	}
	m, _, err := bundle.Decode(files[bundle.ManifestFile])
	if err != nil {
		g.t.Fatal(err)
	}
	delete(files, bundle.ManifestFile)
	if problems := bundle.Check(m, files); len(problems) > 0 {
		g.t.Fatalf("the bundle has problems: %v", problems)
	}
	for path, data := range files {
		if bundle.TypeOf(path) != bundle.TypeData {
			if files[path] = g.local(data); g.tamper != nil {
				files[path] = g.tamper(path, files[path])
			}
		}
	}
	g.load(m, files)
}

var address = regexp.MustCompile(`"address": "([^"]*)"\n(\s*)"port_value": (\d+)`)

// local moves the paths, the hosts and the port of a file to this machine.
func (g *gateway) local(data []byte) []byte {
	ca := authority.file(g.t)
	if g.pod {
		g.open(filepath.Dir(ca))
	}
	text := strings.NewReplacer(
		"/etc/envoy/generated/", g.root+"/etc/envoy/generated/", "/etc/gwr/files/", g.root+"/etc/gwr/files/", "/var/run/gwr/proc/", g.sockets+"/",
		"/etc/ssl/certs/ca-certificates.crt", ca,
	).Replace(string(data))
	if runtime.GOOS != "linux" {
		// Builds for other systems have another engine for Wasm, which Envoy
		// takes if the file names none.
		text = regexp.MustCompile(`(?m)^.*"runtime": "envoy\.wasm\.runtime\.v8"\n`).ReplaceAllString(text, "")
	}
	return address.ReplaceAllFunc([]byte(text), func(found []byte) []byte {
		m := address.FindSubmatch(found)
		if string(m[1]) == g.unresolved && g.unresolved != "" {
			return found
		}
		port := 1 // nobody listens there
		if b := g.backends[string(m[1])+":"+string(m[3])]; b != nil {
			port = b.port
		} else if b := g.backends[string(m[1])]; b != nil && string(m[3]) == b.standard {
			port = b.port
		} else if string(m[1]) == "0.0.0.0" {
			port = g.port
		}
		return fmt.Appendf(nil, "\"address\": \"127.0.0.1\"\n%s\"port_value\": %d", m[2], port)
	})
}

// launch starts Envoy and waits until it serves the files on the disk.
func (g *gateway) launch() {
	g.t.Helper()
	g.boot()
	g.eventually("Envoy confirms the files", func() bool {
		settled, err := g.settle(g.agent.applied)
		if err != nil {
			g.t.Fatal(err)
		}
		return settled
	})
	g.eventually("the listener answers", func() bool {
		c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(g.port))
		if err == nil {
			c.Close()
		}
		return err == nil
	})
}

// kill ends Envoy.
func (g *gateway) kill() {
	_ = g.process.Process.Kill()
	<-g.ended
}

// boot starts Envoy with a bootstrap in the form of spec 011.
func (g *gateway) boot() {
	g.t.Helper()
	content := map[string]any{
		"node":  map[string]any{"id": "main", "cluster": "main-test"},
		"admin": map[string]any{"address": map[string]any{"pipe": map[string]any{"path": g.sockets + "/admin.sock"}}},
		"bootstrap_extensions": []any{map[string]any{"name": "envoy.bootstrap.internal_listener", "typed_config": map[string]any{
			"@type": "type.googleapis.com/envoy.extensions.bootstrap.internal_listener.v3.InternalListener"}}},
		"layered_runtime": map[string]any{"layers": []any{map[string]any{"name": "gwr", "static_layer": map[string]any{"re2.max_program_size.error_level": 1000}}}},
		"dynamic_resources": map[string]any{
			"lds_config": map[string]any{"resource_api_version": "V3", "path_config_source": map[string]any{"path": g.root + apply.Generated + "/lds.yaml"}},
			"cds_config": map[string]any{"resource_api_version": "V3", "path_config_source": map[string]any{"path": g.root + apply.Generated + "/cds.yaml"}},
		},
	}
	if g.dns != 0 {
		content["typed_dns_resolver_config"] = map[string]any{"name": "envoy.network.dns_resolver.cares", "typed_config": map[string]any{
			"@type":                 "type.googleapis.com/envoy.extensions.network.dns_resolver.cares.v3.CaresDnsResolverConfig",
			"query_timeout_seconds": 2, "query_tries": 2,
			"resolvers": []any{map[string]any{"socket_address": map[string]any{"address": "127.0.0.1", "port_value": g.dns}}},
		}}
	}
	bootstrap, err := json.Marshal(content)
	if err != nil {
		g.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(g.dir, "bootstrap.yaml"), bootstrap, 0o644); err != nil {
		g.t.Fatal(err)
	}
	ctx := context.Background()
	if end, ok := g.t.Deadline(); ok { // go test ends no process that a test has started
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, end.Add(-5*time.Second))
		g.t.Cleanup(cancel)
	}
	g.process = exec.CommandContext(ctx, envoy, "-c", g.dir+"/bootstrap.yaml", "--concurrency", "2", "--drain-time-s", strconv.Itoa(cmp.Or(g.drain, 2)), "--file-flush-interval-msec", "20", "--disable-hot-restart")
	if g.pod {
		g.process.SysProcAttr = asUser(envoyUser)
	}
	for name, to := range map[string]*io.Writer{"access.log": &g.process.Stdout, "envoy.log": &g.process.Stderr} {
		f, err := os.Create(filepath.Join(g.dir, name))
		if err != nil {
			g.t.Fatal(err)
		}
		defer f.Close()
		*to = f
	}
	if err := g.process.Start(); err != nil {
		g.t.Fatal(err)
	}
	g.ended = make(chan struct{})
	go func() { _ = g.process.Wait(); close(g.ended) }()
	g.t.Cleanup(func() {
		_ = g.process.Process.Kill()
		<-g.ended
		if g.t.Failed() {
			g.t.Logf("Envoy's log:\n%s", g.excerpt())
		}
	})
}

// excerpt returns what Envoy's own log says about a failure. A Go module that
// panics writes its trace in many pieces, each of them a line.
func (g *gateway) excerpt() string {
	data, _ := os.ReadFile(filepath.Join(g.dir, "envoy.log"))
	var out strings.Builder
	for line := range strings.Lines(string(data)) {
		if _, text, ok := strings.Cut(line, " wasm log: "); ok {
			line = text
		} else if strings.Contains(line, "[info]") {
			continue
		}
		out.WriteString(line)
	}
	text := out.String()
	if len(text) > 6000 {
		text = text[:4000] + "\n[…]\n" + text[len(text)-2000:]
	}
	return text
}

// eventually waits until something holds.
func (g *gateway) eventually(what string, holds func() bool) {
	g.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !holds(); time.Sleep(20 * time.Millisecond) {
		select {
		case <-g.ended:
			g.t.Fatalf("Envoy has ended before: %s", what)
		default:
		}
		if time.Now().After(deadline) {
			g.t.Fatalf("not within 20 seconds: %s", what)
		}
	}
}

// ask returns what the admin interface answers.
func (g *gateway) ask(path string) string {
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(context.Context, string, string) (net.Conn, error) {
		return net.Dial("unix", g.sockets+"/admin.sock")
	}}}
	r, err := client.Get("http://envoy" + path)
	if err != nil {
		return ""
	}
	defer r.Body.Close()
	data, _ := io.ReadAll(r.Body)
	return string(data)
}

// change renders the repository again and lets Envoy take the new files.
func (g *gateway) change() {
	g.t.Helper()
	g.render()
	g.write(now)
}

// access returns the lines that Envoy itself writes for a request.
func (g *gateway) access(requestID string) []map[string]any {
	return lines(filepath.Join(g.dir, "access.log"), "requestId", requestID)
}

// logged returns the lines of the Wasm policies with a correlation ID.
func (g *gateway) logged(id string) []map[string]any {
	return lines(filepath.Join(g.dir, "envoy.log"), "correlationId", id)
}

// lines returns the JSON lines of a file in which a field has a value.
func lines(file, field, value string) []map[string]any {
	data, _ := os.ReadFile(file)
	var out []map[string]any
	for line := range bytes.Lines(data) {
		// Envoy puts its own prefix in front of a line of a Wasm policy.
		at, fields := bytes.IndexByte(line, '{'), map[string]any{}
		if at >= 0 && json.Unmarshal(line[at:], &fields) == nil && fields[field] == value {
			out = append(out, fields)
		}
	}
	return out
}
