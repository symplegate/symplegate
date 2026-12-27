// Package render_test lets Envoy run what gwr render writes, and sends
// requests to it (spec 003, Acceptance criteria). The tests need the binary of
// Envoy in $ENVOY and are skipped without it: make e2e runs them.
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
	"maps"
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

	"github.com/andreaseri/gatewright/internal/bundle"
)

const (
	root = "../../.."
	// now is the reference date of every run without one in its options.
	now = "2027-06-01"
)

var (
	envoy = os.Getenv("ENVOY")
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
	dir, err := os.MkdirTemp("", "gwr-e2e-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	gwr = filepath.Join(dir, "gwr")
	build(root, nil, "-o", gwr, "./cmd/gwr")
	for name, path := range map[string]string{"gwr-client-contract": "./policies/gwr-client-contract", "acme-probe": "./probe"} {
		file := filepath.Join(dir, name+".wasm")
		build(root+"/wasm", []string{"GOOS=wasip1", "GOARCH=wasm"}, "-buildmode=c-shared", "-o", file, path)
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
}

// gateway is a running Envoy, with the test in the place of the agent.
type gateway struct {
	setup
	t *testing.T
	// dir holds the files as the agent writes them, and sockets those of the
	// services: the path of a socket has at most 104 characters.
	dir, sockets string
	port, admin  int
	manifest     *bundle.Manifest
	files        map[string][]byte // the bundle
	written      map[string]string // the version of each file that Envoy reads
	process      *exec.Cmd
	ended        chan struct{}
}

// needEnvoy skips a test without the binary, before it opens a socket: the
// offline job of CI has not even 127.0.0.1.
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
	g := &gateway{setup: s, t: t, dir: t.TempDir(), port: freePort(t), admin: freePort(t), written: map[string]string{}}
	sockets, err := os.MkdirTemp("", "gwr")
	if err != nil {
		t.Fatal(err)
	}
	g.sockets = sockets
	t.Cleanup(func() { os.RemoveAll(sockets) })
	for name, s := range g.services {
		s.start(t, filepath.Join(sockets, name+".sock"))
	}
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
	g.manifest, g.files = m, files
}

// write puts the files that are in force on a date where Envoy reads them, in
// the stages of spec 004. A running Envoy accepts each of them before the next.
// Files that are no longer in force stay.
func (g *gateway) write(date string) {
	g.t.Helper()
	at, err := time.Parse(time.DateOnly, date)
	if err != nil {
		g.t.Fatal(err)
	}
	for path, data := range g.files {
		if bundle.TypeOf(path) == bundle.TypeData {
			g.replace(path, data)
		}
	}
	for _, a := range g.manifest.Artifacts {
		module, ok := modules[a.Name]
		if !ok {
			g.t.Fatalf("no module for %s", a.Name)
		}
		g.replace("envoy/"+a.Path, module)
	}
	_, effective, err := g.manifest.Effective(at)
	if err != nil {
		g.t.Fatal(err)
	}
	const listeners, clusters, ingress = "envoy/lds.yaml", "envoy/cds.yaml", "envoy/rds/gwr---ingress.yaml"
	next := map[string][]byte{}
	var secrets, routes, losers []string // losers are the route files that lose a host
	for _, target := range slices.Sorted(maps.Keys(effective)) {
		next[target] = g.local(g.fill(g.files[effective[target]]))
		switch kind := bundle.TypeOf(target); {
		case kind == "sds":
			secrets = append(secrets, target)
		case kind != "rds" || target == ingress:
		case slices.ContainsFunc(hosts(g.read(target)), func(h string) bool { return !slices.Contains(hosts(next[target]), h) }):
			losers = append(losers, target)
		default:
			routes = append(routes, target)
		}
	}
	// The clusters that go stay until no route uses them any more.
	last := next[clusters]
	next[clusters] = keepClusters(last, g.read(clusters))
	open := g.step(next, append(secrets, clusters)...)
	g.accepted(open)
	open = nil
	for _, target := range routes {
		known := g.written[target] != ""
		if v := g.step(next, target); known {
			g.accepted(v)
		} else { // Envoy reads the file as soon as a listener names it
			open = append(open, v...)
		}
	}
	g.accepted(append(g.step(next, listeners), open...))
	g.accepted(g.step(next, ingress))
	g.accepted(g.step(next, losers...))
	next[clusters] = last
	g.accepted(g.step(next, clusters))
	maps.DeleteFunc(g.written, func(target, _ string) bool { return effective[target] == "" })
}

// step writes those of the files that change and returns their versions.
func (g *gateway) step(next map[string][]byte, targets ...string) []string {
	g.t.Helper()
	var versions []string
	for _, target := range targets {
		version := bundle.Digest(next[target])[:12]
		if g.written[target] == version {
			continue
		}
		g.replace(target, fmt.Appendf(slices.Clip(next[target]), "\"version_info\": %q\n", version))
		g.written[target] = version
		versions = append(versions, version)
	}
	return versions
}

// read returns a file that Envoy reads now, nil if there is none.
func (g *gateway) read(target string) []byte {
	if g.written[target] == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(g.dir, filepath.FromSlash(target)))
	if err != nil {
		g.t.Fatal(err)
	}
	return data
}

var domain = regexp.MustCompile(`(?m)^      - "domains":\n((?: {10}- ".*"\n)+)`)

// hosts returns the lines with the domains of a route file.
func hosts(routes []byte) []string {
	var out []string
	for _, m := range domain.FindAllSubmatch(routes, -1) {
		out = append(out, strings.Fields(string(m[1]))...)
	}
	return out
}

var name = regexp.MustCompile(`(?m)^    "name": .*$`)

// keepClusters adds the clusters of the current file whose name the next one
// lacks.
func keepClusters(next, current []byte) []byte {
	if current == nil {
		return next
	}
	const start = "  - \"@type\""
	out := slices.Clip(next)
	text, _, _ := strings.Cut(string(current), "\"version_info\": ")
	for _, cluster := range strings.Split(text, "\n"+start)[1:] {
		if !bytes.Contains(next, append(name.Find([]byte(cluster)), '\n')) {
			out = append(out, start+strings.TrimSuffix(cluster, "\n")+"\n"...)
		}
	}
	return out
}

// replace writes a file and renames it, as the agent does: Envoy reads a file
// again when it gets another one under its name.
func (g *gateway) replace(path string, data []byte) {
	g.t.Helper()
	path = filepath.Join(g.dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		g.t.Fatal(err)
	}
	if err := os.WriteFile(path+".new", data, 0o644); err != nil {
		g.t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		g.t.Fatal(err)
	}
}

// reserved finds the strings with a placeholder. They hold only ASCII, so
// their form in YAML is that in JSON.
var reserved = regexp.MustCompile(`"(?:\\.|[^"\\])*\$\{gwr:credential:(?:\\.|[^"\\])*"`)

// fill puts the credentials into a file.
func (g *gateway) fill(data []byte) []byte {
	g.t.Helper()
	formats, paths := map[string]string{}, map[string]string{}
	for _, c := range g.manifest.Credentials {
		formats[c.ID], paths[c.ID] = c.Format, c.Path
	}
	return reserved.ReplaceAllFunc(data, func(found []byte) []byte {
		var text string
		if err := json.Unmarshal(found, &text); err != nil {
			g.t.Fatal(err)
		}
		value, ok := bundle.Replace(text, func(id string) any {
			values, known := g.credentials[id]
			pair, isPair := g.pairs[paths[id]]
			switch {
			case isPair && formats[id] == bundle.FormatCertificate:
				return pair[0]
			case isPair && formats[id] == bundle.FormatPrivateKey:
				return pair[1]
			case !known:
				g.t.Fatalf("the test has no credential %s", id)
			case formats[id] == bundle.FormatHashes:
				hashes := []string{}
				for _, v := range values {
					hashes = append(hashes, bundle.Digest([]byte(v)))
				}
				return hashes
			}
			return values[0]
		})
		if !ok {
			g.t.Fatalf("no placeholder: %s", found)
		}
		out, err := json.Marshal(value)
		if err != nil {
			g.t.Fatal(err)
		}
		return out
	})
}

var address = regexp.MustCompile(`"address": "([^"]*)"\n(\s*)"port_value": (\d+)`)

// local moves the paths, the hosts and the port of a file to this machine.
func (g *gateway) local(data []byte) []byte {
	text := strings.NewReplacer(
		"/etc/envoy/generated/", g.dir+"/envoy/", "/etc/gwr/files/", g.dir+"/files/", "/var/run/gwr/proc/", g.sockets+"/",
		"/etc/ssl/certs/ca-certificates.crt", authority.file(g.t),
	).Replace(string(data))
	if runtime.GOOS != "linux" {
		// Builds for other systems have another engine for Wasm, which Envoy
		// takes if the file names none.
		text = regexp.MustCompile(`(?m)^.*"runtime": "envoy\.wasm\.runtime\.v8"\n`).ReplaceAllString(text, "")
	}
	return address.ReplaceAllFunc([]byte(text), func(found []byte) []byte {
		m := address.FindSubmatch(found)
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

// launch starts Envoy with a bootstrap in the form of spec 011.
func (g *gateway) launch() {
	g.t.Helper()
	bootstrap, err := json.Marshal(map[string]any{
		"node":  map[string]any{"id": "main", "cluster": "main-test"},
		"admin": map[string]any{"address": map[string]any{"socket_address": map[string]any{"address": "127.0.0.1", "port_value": g.admin}}},
		"bootstrap_extensions": []any{map[string]any{"name": "envoy.bootstrap.internal_listener", "typed_config": map[string]any{
			"@type": "type.googleapis.com/envoy.extensions.bootstrap.internal_listener.v3.InternalListener"}}},
		"layered_runtime": map[string]any{"layers": []any{map[string]any{"name": "gwr", "static_layer": map[string]any{"re2.max_program_size.error_level": 1000}}}},
		"dynamic_resources": map[string]any{
			"lds_config": map[string]any{"resource_api_version": "V3", "path_config_source": map[string]any{"path": g.dir + "/envoy/lds.yaml"}},
			"cds_config": map[string]any{"resource_api_version": "V3", "path_config_source": map[string]any{"path": g.dir + "/envoy/cds.yaml"}},
		},
	})
	if err != nil {
		g.t.Fatal(err)
	}
	g.replace("bootstrap.yaml", bootstrap)
	ctx := context.Background()
	if end, ok := g.t.Deadline(); ok { // go test ends no process that a test has started
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, end.Add(-5*time.Second))
		g.t.Cleanup(cancel)
	}
	g.process = exec.CommandContext(ctx, envoy, "-c", g.dir+"/bootstrap.yaml", "--concurrency", "2", "--drain-time-s", strconv.Itoa(cmp.Or(g.drain, 2)), "--file-flush-interval-msec", "20", "--disable-hot-restart")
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
	g.accepted(slices.Collect(maps.Values(g.written)))
	g.eventually("the listener answers", func() bool {
		c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(g.port))
		if err == nil {
			c.Close()
		}
		return err == nil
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

// accepted waits until Envoy uses the files with these versions. Before Envoy
// runs, there is nothing to wait for.
func (g *gateway) accepted(versions []string) {
	g.t.Helper()
	if g.process == nil || len(versions) == 0 {
		return
	}
	g.eventually("Envoy accepts the files", func() bool {
		stats := g.ask("/stats?filter=version_text%7Cwarming")
		return strings.Contains(stats, "cluster_manager.warming_clusters: 0") && strings.Contains(stats, "listener_manager.total_listeners_warming: 0") &&
			!slices.ContainsFunc(versions, func(v string) bool { return !strings.Contains(stats, v) })
	})
}

// ask returns what the admin interface answers.
func (g *gateway) ask(path string) string {
	r, err := http.Get("http://127.0.0.1:" + strconv.Itoa(g.admin) + path)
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
