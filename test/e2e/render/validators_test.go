package render_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"

	"github.com/symplegate/symplegate/internal/agent/apply"
	"github.com/symplegate/symplegate/internal/agent/files"
	"github.com/symplegate/symplegate/sdk/extproc"
)

// The validators of spec 010 behind Envoy, at the paths of a pod (plan,
// Testing, End to end). make e2e-validators runs these tests in a container
// of the Envoy image, as root in the group of the pod. Envoy runs as its own
// user and the validators as theirs, in that group, as spg workload render
// writes them (spec 011).

// The users and the group of the pod.
const (
	podGroup  = 101 // Envoy's group in the image, the group of every container
	envoyUser = 101
)

// kinds are the validators by the names that a test gives them, and the
// services of the examples of spec 019.
var kinds = map[string]struct {
	definition, service string
	uid                 int
	limit               int64 // the memory of the container in its definition
	version             string
}{
	"oas":  {"spg-oas-validation", "spg-oas-validation-1-0-0", 10101, 512 << 20, "e2e"},
	"wsdl": {"spg-wsdl-validation", "spg-wsdl-validation-1-0-0", 10102, 1 << 30, "e2e"},

	"json-depth-limit": {"json-depth-limit", "json-depth-limit-1-0-0", 10101, 128 << 20, "1.0.0"},
	"request-tag":      {"request-tag", "request-tag-1-0-0", 10102, 64 << 20, "1.0.0"},
	"word-filter":      {"word-filter", "word-filter-1-0-0", 10103, 128 << 20, "1.0.0"},
}

// needValidators skips a test without the validators, Linux and root.
func needValidators(t *testing.T) {
	t.Helper()
	needEnvoy(t)
	if tools == "" || runtime.GOOS != "linux" || os.Geteuid() != 0 {
		t.Skip("the validators need SPG_VALIDATORS, Linux and root: run make e2e-validators")
	}
}

// asUser runs a process as a user of the pod, in its group.
func asUser(uid int) *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: podGroup}}
}

// catalog puts the definitions of the catalog in the place of those of the
// tests: both validators, and the size limit and the SOAP fault with the
// capabilities that the catalog gives them.
func catalog(t *testing.T, r repository) repository {
	t.Helper()
	for _, name := range []string{"spg-oas-validation", "spg-wsdl-validation", "spg-size-limit", "spg-soap-fault"} {
		data, err := os.ReadFile(filepath.Join(root, "catalog/policy-definitions", name, "1.0.0.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		r["platform/definitions/"+name+".yaml"] = string(data)
	}
	return r
}

// startValidators starts a gateway at the paths of a pod: the agent writes
// to /etc/envoy/generated and /etc/spg/files, and the validators of the setup
// listen on /var/run/spg/proc. They start after the first write of the agent,
// once Envoy has confirmed it, so that written can change what they find,
// and how they start: their working directory, or a cgroup. Until Envoy
// confirms, the agent writes again every file that differs. The tests run
// one after the other, so each makes these directories again.
func startValidators(t *testing.T, s setup) *gateway {
	t.Helper()
	needValidators(t)
	for dir, mode := range map[string]fs.FileMode{apply.Generated: files.DirMode, strings.TrimSuffix(extproc.FilesDir, "/"): 0o755, extproc.SocketDir: 0o770} {
		remake(t, dir, mode)
	}
	if s.debug {
		s.repo.edit(t, "platform/main.yaml", "  apis: { selector: {} }\n",
			"  apis: { selector: {} }\n  logging: { policies: { spg-oas-validation: debug, spg-wsdl-validation: debug } }\n")
	}
	g := &gateway{setup: s, t: t, dir: t.TempDir(), sockets: extproc.SocketDir, port: freePort(t), pod: true, procs: map[string]*validator{}}
	g.open(g.dir)
	for name, s := range g.services {
		socket := filepath.Join(g.sockets, name+".sock")
		s.start(t, socket)
		// The stand-in runs in the test, as root: Envoy reaches it as
		// another user.
		if err := os.Chmod(socket, 0o666); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range g.validators {
		g.procs[kind] = g.newValidator(kind)
	}
	g.newAgent()
	g.render()
	g.write(now)
	g.launch()
	if g.written != nil {
		g.written(g)
	}
	for _, kind := range g.validators {
		g.procs[kind].start()
	}
	for _, kind := range g.validators {
		g.procs[kind].ready()
	}
	return g
}

// remake removes a directory of the pod and makes it again, empty, for the
// group of the pod.
func remake(t *testing.T, dir string, mode fs.FileMode) {
	t.Helper()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(dir, 0, podGroup); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
}

// open lets the users of the pod read a directory of the test and pass the
// one above it: t.TempDir makes both for root alone.
func (g *gateway) open(dir string) {
	g.t.Helper()
	for _, d := range []string{dir, filepath.Dir(dir)} {
		if err := os.Chmod(d, 0o755); err != nil {
			g.t.Fatal(err)
		}
	}
}

// validator is one of the real services, as the pod runs it.
type validator struct {
	g                   *gateway
	kind, service, file string
	uid                 int
	limit               int64
	// port serves /ready, /healthz and /metrics.
	port int
	// log and errors are the files of its output and its errors.
	log, errors string
	// dir is its working directory, that of the test if empty.
	dir string
	// env are variables besides those of the pod.
	env []string
	// prepare changes the command before each start, such as to start it in
	// a cgroup.
	prepare func(*exec.Cmd)
	cmd     *exec.Cmd
	ended   chan struct{}
	starts  int
}

// newValidator returns a validator of a kind, oas or wsdl, that has not
// started yet.
func (g *gateway) newValidator(kind string) *validator {
	g.t.Helper()
	k, ok := kinds[kind]
	if !ok {
		g.t.Fatalf("no validator %q", kind)
	}
	v := &validator{
		g: g, kind: kind, service: k.service, file: filepath.Join(tools, k.definition), uid: k.uid, limit: k.limit, port: freePort(g.t),
		log: filepath.Join(g.dir, k.service+".log"), errors: filepath.Join(g.dir, k.service+".err"),
	}
	g.t.Cleanup(func() {
		v.kill()
		if g.t.Failed() {
			g.t.Logf("%s, output:\n%s\nerrors:\n%s", v.service, tail(v.log), tail(v.errors))
		}
	})
	return v
}

// validator returns the validator of a kind.
func (g *gateway) validator(kind string) *validator {
	g.t.Helper()
	v := g.procs[kind]
	if v == nil {
		g.t.Fatalf("the gateway has no validator %s", kind)
	}
	return v
}

// start starts the service with the variables of the pod. Its output and
// errors go on in the same files.
func (v *validator) start() {
	t := v.g.t
	t.Helper()
	cmd := exec.Command(v.file)
	cmd.Env = []string{"SPG_PROC_SERVICE=" + v.service, "SPG_PROC_MEMORY_LIMIT=" + strconv.FormatInt(v.limit, 10), "SPG_PROC_LISTEN=127.0.0.1:" + strconv.Itoa(v.port)}
	cmd.Env = append(cmd.Env, v.env...)
	cmd.Dir, cmd.SysProcAttr = v.dir, asUser(v.uid)
	out, errs := appendTo(t, v.log), appendTo(t, v.errors)
	defer out.Close() // the process has its own copies
	defer errs.Close()
	cmd.Stdout, cmd.Stderr = out, errs
	if v.prepare != nil {
		v.prepare(cmd)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("%s: %v", v.service, err)
	}
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	v.cmd, v.ended = cmd, ended
	v.starts++
}

// appendTo opens a file to append to it.
func appendTo(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// ready waits until /ready answers 200 and the service has written a line
// started for each of its starts.
func (v *validator) ready() {
	t := v.g.t
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		select {
		case <-v.ended:
			t.Fatalf("%s has ended before it was ready:\n%s", v.service, tail(v.errors))
		default:
		}
		if v.get("/ready") == http.StatusOK && len(v.started()) >= v.starts {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s is not ready within 20 seconds", v.service)
		}
	}
}

// started returns the lines started of its version.
func (v *validator) started() []map[string]any {
	var out []map[string]any
	for _, l := range v.lines("event", "started") {
		if data, _ := l["data"].(map[string]any); data["version"] == kinds[v.kind].version {
			out = append(out, l)
		}
	}
	return out
}

// kill ends the service with SIGKILL, stop with SIGTERM; both wait for its
// end.
func (v *validator) kill() { v.signal(syscall.SIGKILL) }
func (v *validator) stop() { v.signal(syscall.SIGTERM) }

func (v *validator) signal(s syscall.Signal) {
	if v.cmd == nil {
		return
	}
	select {
	case <-v.ended:
		return
	default:
	}
	_ = v.cmd.Process.Signal(s)
	<-v.ended
}

// socket is the path of the service's socket.
func (v *validator) socket() string { return filepath.Join(extproc.SocketDir, v.service+".sock") }

// get returns the status of an endpoint, 0 if it does not answer.
func (v *validator) get(path string) int {
	client := http.Client{Timeout: 5 * time.Second}
	r, err := client.Get("http://127.0.0.1:" + strconv.Itoa(v.port) + path)
	if err != nil {
		return 0
	}
	r.Body.Close()
	return r.StatusCode
}

// lines returns the JSON lines of the service in which a field has a value.
func (v *validator) lines(field, value string) []map[string]any { return lines(v.log, field, value) }

// metrics returns the text of /metrics.
func (v *validator) metrics() string {
	t := v.g.t
	t.Helper()
	client := http.Client{Timeout: 5 * time.Second}
	r, err := client.Get("http://127.0.0.1:" + strconv.Itoa(v.port) + "/metrics")
	if err != nil {
		t.Fatalf("%s: %v", v.service, err)
	}
	defer r.Body.Close()
	var b bytes.Buffer
	if _, err := b.ReadFrom(r.Body); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// metric returns the sum of a metric over the series that carry all the
// labels given, 0 if there is none.
func (v *validator) metric(name string, labels map[string]string) float64 {
	t := v.g.t
	t.Helper()
	parser := expfmt.NewTextParser(model.UTF8Validation)
	families, err := parser.TextToMetricFamilies(strings.NewReader(v.metrics()))
	if err != nil {
		t.Fatalf("%s: %v", v.service, err)
	}
	sum := 0.0
	for _, m := range families[name].GetMetric() {
		have := map[string]string{}
		for _, l := range m.GetLabel() {
			have[l.GetName()] = l.GetValue()
		}
		matches := true
		for k, want := range labels {
			matches = matches && have[k] == want
		}
		if matches {
			sum += m.GetCounter().GetValue() + m.GetGauge().GetValue() + m.GetUntyped().GetValue()
		}
	}
	return sum
}

// dropped returns how many lines the service has dropped.
func (v *validator) dropped() float64 { return v.metric("spg_proc_log_dropped_total", nil) }

// tail returns the last lines of a file, about 4000 bytes.
func tail(path string) string {
	data, _ := os.ReadFile(path)
	if len(data) > 4000 {
		data = data[len(data)-4000:]
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
	}
	return string(data)
}

// socketOf checks that a socket of the pod lies at a path with mode 0660,
// owned by a user and the group of the pod.
func socketOf(t *testing.T, path string, uid int) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := info.Sys().(*syscall.Stat_t)
	if info.Mode().Type() != fs.ModeSocket || info.Mode().Perm() != 0o660 || st == nil || int(st.Uid) != uid || st.Gid != podGroup {
		t.Errorf("%s: %v, owned by %v", path, info.Mode(), st)
	}
}

// envoyUsers returns the lines Uid and Gid of /proc/<pid>/status of Envoy.
func (g *gateway) envoyUsers() (uid, gid string) {
	g.t.Helper()
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", g.process.Process.Pid))
	if err != nil {
		g.t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if v, ok := strings.CutPrefix(line, "Uid:"); ok {
			uid = strings.Join(strings.Fields(v), " ")
		}
		if v, ok := strings.CutPrefix(line, "Gid:"); ok {
			gid = strings.Join(strings.Fields(v), " ")
		}
	}
	return uid, gid
}

// TestValidatorHarness shows that the harness works before the tests of the
// criteria build on it. Both validators start at the paths of the pod, at the
// level debug, and their sockets belong to their users and the group of the
// pod. Envoy runs as
// its own user in that group (spec 010, Contract with the pod; spec 011). A
// refusal leaves the backend untouched. A valid OpenAPI request passes with
// Content-Length, chunked and after 100 Continue, a SOAP message and an MTOM
// message pass, each byte by byte, and so do requests from several clients.
func TestValidatorHarness(t *testing.T) {
	needValidators(t)
	invoices, shipments := serve(t, nil), serve(t, nil)
	repo := catalog(t, platform(t)).group("billing", `  apis:
    invoices:
      openapi: files/invoices.yaml
      host: invoices.example.com
      upstream: http://invoices.internal
      policies: [ { ref: spg-oas-validation@1 } ]
    shipments:
      wsdl: files/shipments.wsdl
      wsdlVersion: 1.0.0
      host: shipments.example.com
      upstream: http://shipments.internal
      policies: [ { ref: spg-wsdl-validation@1 } ]
    uploads:
      wsdl: files/uploads.wsdl
      wsdlVersion: 1.0.0
      host: uploads.example.com
      upstream: http://shipments.internal
      policies: [ { ref: spg-wsdl-validation@1 } ]
`)
	for path, from := range map[string]string{
		"invoices.yaml":  "internal/oas/testdata/check/invoices-3.0.yaml",
		"shipments.wsdl": "internal/wsdl/testdata/check/shipments/svc.wsdl",
		"uploads.wsdl":   "internal/wsdl/testdata/check/mtom/svc.wsdl",
	} {
		data, err := os.ReadFile(filepath.Join(root, from))
		if err != nil {
			t.Fatal(err)
		}
		repo["groups/billing/files/"+path] = string(data)
	}
	g := startValidators(t, setup{repo: repo, validators: []string{"oas", "wsdl"}, debug: true,
		backends: map[string]*backend{"invoices.internal": invoices, "shipments.internal": shipments}})

	asJSON := [][2]string{{"content-type", "application/json"}}
	refused := g.send(request{method: "POST", path: "/v1/invoices", headers: asJSON, body: []byte(`{"customer":"ACME","amount":{"value":12.5}}`)})
	refused.expect(t, "a missing currency", 400, "request_invalid")
	invoices.untouched(t, refused.id)
	// At the level debug, the steps come before the verdict.
	if l := g.validator("oas").lines("correlationId", refused.id); len(l) < 2 || l[0]["event"] != "policy_step" || l[len(l)-1]["result"] != "rejected" || l[len(l)-1]["code"] != "request_invalid" {
		t.Errorf("the lines of the refusal: %v", l)
	}
	if n := invoices.connections(); n != 0 {
		t.Errorf("the backend has %d connections after a refusal", n)
	}
	invoice := request{method: "POST", path: "/v1/invoices", headers: asJSON, body: []byte(`{"customer":"ACME","amount":{"value":12.5,"currency":"EUR"}}`)}
	invoices.reached(t, "a valid invoice", invoice, g.send(invoice))
	chunked := invoice
	chunked.chunked = true
	invoices.reached(t, "a valid invoice in chunks", chunked, g.send(chunked))
	waits := invoice
	waits.expect100 = true
	r := g.send(waits)
	invoices.reached(t, "a valid invoice after 100 Continue", waits, r)
	if !r.continued {
		t.Error("no 100 Continue")
	}

	message := request{method: "POST", host: "shipments.example.com", path: "/shop",
		headers: [][2]string{{"content-type", "text/xml; charset=utf-8"}, {"soapaction", `"urn:shop/getShipment"`}},
		body: []byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:t="urn:shop"><s:Body>` +
			`<t:getShipment priority="1"><t:id>A1</t:id><t:carrier>DHL</t:carrier><t:weight>1.5</t:weight></t:getShipment></s:Body></s:Envelope>`)}
	shipments.reached(t, "a valid SOAP message", message, g.send(message))
	upload := request{method: "POST", host: "uploads.example.com", path: "/up"}
	upload.headers, upload.body = mtom(12, `<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:t="urn:up" xmlns:xop="http://www.w3.org/2004/08/xop/include">`+
		`<s:Body><t:upload><t:name>a</t:name><t:data><xop:Include href="cid:p1@x"/></t:data></t:upload></s:Body></s:Envelope>`, "urn:up/upload", []byte("\x00\xff\r\n--\r\n\x7f\x80"))
	shipments.reached(t, "an MTOM message", upload, g.send(upload))

	// Clients at once, and clients that the test stops once 40 requests have
	// passed.
	answers := make([]response, 8)
	parallel(len(answers), func(i int) { answers[i], _ = g.try(invoice) })
	stop := g.traffic(4, func(client, n int) request {
		if (client+n)%2 == 0 {
			return message
		}
		return invoice
	})
	g.eventually("40 requests reach the backends", func() bool {
		invoices.mu.Lock()
		shipments.mu.Lock()
		defer invoices.mu.Unlock()
		defer shipments.mu.Unlock()
		return len(invoices.seen)+len(shipments.seen) >= 5+8+40
	})
	for _, e := range stop() {
		answers = append(answers, e.got)
	}
	for _, a := range answers {
		a.expect(t, "a request of several clients", 200, "")
	}

	for _, kind := range []string{"oas", "wsdl"} {
		v := g.validator(kind)
		socketOf(t, v.socket(), v.uid)
		if v.dropped() != 0 {
			t.Errorf("%s dropped lines", v.service)
		}
	}
	if uid, gid := g.envoyUsers(); uid != "101 101 101 101" || gid != "101 101 101 101" {
		t.Errorf("Envoy runs as Uid %s, Gid %s", uid, gid)
	}
	v := g.validator("wsdl")
	v.stop()
	if code := v.cmd.ProcessState.ExitCode(); code != 0 {
		t.Errorf("%s ended with %d after SIGTERM", v.service, code)
	}
}

// The helpers of the tests of the acceptance criteria.

// repoFile returns a file of the repository by its path from the root.
func repoFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// versioned gives a document of the tables of internal/oas a semantic
// version, which spg render demands (spec 009); the version is no part of
// a check.
func versioned(t *testing.T, document string) string {
	t.Helper()
	if strings.Count(document, `version: "1" }`) != 1 {
		t.Fatal("the document has no info.version \"1\"")
	}
	return strings.Replace(document, `version: "1" }`, `version: 1.0.0 }`, 1)
}

// onDisk returns the paths at which the agent has written a file of a
// group, below the @<digest> directory of each pack that holds it.
func (g *gateway) onDisk(group, name string) []string {
	g.t.Helper()
	var found []string
	err := filepath.WalkDir(filepath.Join(extproc.FilesDir, group), func(path string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() && filepath.Base(path) == name {
			found = append(found, path)
		}
		return err
	})
	if err != nil || len(found) == 0 {
		g.t.Fatalf("%s of %s is not on the disk: %v", name, group, err)
	}
	return found
}

// subtest runs f as a subtest on the gateway: the helpers of the gateway and
// of its validators report to the subtest while it runs. The subtests of a
// test run one after the other.
func (g *gateway) subtest(name string, f func(t *testing.T)) {
	parent := g.t
	parent.Run(name, func(t *testing.T) {
		g.t = t
		defer func() { g.t = parent }()
		f(t)
	})
}

// detail returns the detail of an answer in the uniform error format.
func (r response) detail() string {
	var e struct{ Detail string }
	_ = json.Unmarshal(r.body, &e)
	return e.Detail
}

// refused fails a test unless an answer is a refusal of the gateway in the
// uniform error format with a status, a code and a detail, "" for none.
func (r response) refused(t *testing.T, what string, status int, code, detail string) {
	t.Helper()
	r.expect(t, what, status, code)
	if r.detail() != detail || r.header.Get("content-type") != "application/problem+json" {
		t.Errorf("%s: %v, want the detail %q", what, r, detail)
	}
}

// reached fails a test unless a request passed and reached a backend once,
// with the bytes of its body and the Content-Length it was sent with, none
// if it was sent in chunks or without a body.
func (b *backend) reached(t *testing.T, what string, r request, got response) {
	t.Helper()
	got.expect(t, what, 200, "")
	calls := b.got(got.id)
	length := ""
	if !r.chunked && (len(r.body) > 0 || r.method == "POST") {
		length = strconv.Itoa(len(r.body))
	}
	switch {
	case len(calls) != 1:
		t.Errorf("%s reached the backend %d times", what, len(calls))
	case !bytes.Equal(calls[0].body, r.body) || calls[0].header.Get("content-length") != length:
		t.Errorf("%s reached the backend with %d bytes and the length %q, want %d and %q", what, len(calls[0].body), calls[0].header.Get("content-length"), len(r.body), length)
	}
}

// verdicts returns the lines with the verdicts of a validator by their
// correlation IDs. It waits until each ID has one, and then until no more
// lines come: the service writes them through a buffer.
func (v *validator) verdicts(ids ...string) map[string][]map[string]any {
	t := v.g.t
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		got := v.read()
		missing := slices.IndexFunc(ids, func(id string) bool { return len(got[id]) == 0 })
		if missing < 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s has written no line for %s within 20 seconds", v.service, ids[missing])
		}
	}
	v.quiet()
	return v.read()
}

// read returns the lines with the verdicts of a validator by their
// correlation IDs.
func (v *validator) read() map[string][]map[string]any {
	out := map[string][]map[string]any{}
	for _, l := range lines(v.log, "event", "policy") {
		id, _ := l["correlationId"].(string)
		out[id] = append(out[id], l)
	}
	return out
}

// verdict returns the one line with the verdict of a request, and fails the
// test if there is another number of them.
func (v *validator) verdict(id string) map[string]any {
	t := v.g.t
	t.Helper()
	got := v.verdicts(id)[id]
	if len(got) != 1 {
		t.Errorf("%s has written %d lines for %s: %v", v.service, len(got), id, got)
		return map[string]any{}
	}
	return got[0]
}

// quiet waits until the output of the service has not grown for 200 ms.
func (v *validator) quiet() {
	size := int64(-1)
	for since := time.Now(); time.Since(since) < 200*time.Millisecond; time.Sleep(20 * time.Millisecond) {
		if info, err := os.Stat(v.log); err == nil && info.Size() != size {
			size, since = info.Size(), time.Now()
		}
	}
}

// field returns a field of a line as text, a field of its data after
// "data.".
func field(l map[string]any, name string) string {
	if rest, ok := strings.CutPrefix(name, "data."); ok {
		data, _ := l["data"].(map[string]any)
		l, name = data, rest
	}
	switch value := l[name].(type) {
	case string:
		return value
	case nil:
		return ""
	default:
		return fmt.Sprint(value)
	}
}

// fields returns fields of a line joined by blanks, as the tests compare
// them.
func fields(l map[string]any, names ...string) string {
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = field(l, name)
	}
	return strings.Join(out, " ")
}

// counted returns the count of spg_proc_requests_total of a mode, a result
// and a code, the last one only if it is not "*".
func (v *validator) counted(mode, result, code string) float64 {
	labels := map[string]string{"mode": mode, "result": result}
	if code != "*" {
		labels["code"] = code
	}
	return v.metric("spg_proc_requests_total", labels)
}

// padded returns a JSON text padded with blanks to a size.
func padded(text string, size int) []byte {
	out := bytes.Repeat([]byte(" "), size)
	copy(out, text)
	return out
}

// soapEnvelope is a SOAP envelope of a version, 11 or 12, with namespace
// declarations, header blocks and the content of Body, as in the tests of
// spg-wsdl-validation.
func soapEnvelope(version int, decls, header, body string) string {
	ns := "http://schemas.xmlsoap.org/soap/envelope/"
	if version == 12 {
		ns = "http://www.w3.org/2003/05/soap-envelope"
	}
	if header != "" {
		header = "<s:Header>" + header + "</s:Header>"
	}
	return `<s:Envelope xmlns:s="` + ns + `"` + decls + `>` + header + `<s:Body>` + body + `</s:Body></s:Envelope>`
}

// soapType is the media type of a SOAP version.
func soapType(version int) string {
	if version == 12 {
		return "application/soap+xml; charset=utf-8"
	}
	return "text/xml; charset=utf-8"
}

// noneDropped fails a test if a validator that runs has dropped lines.
func (g *gateway) noneDropped() {
	g.t.Helper()
	for _, v := range g.procs {
		select {
		case <-v.ended:
			continue
		default:
		}
		if n := v.dropped(); n != 0 {
			g.t.Errorf("%s dropped %v lines", v.service, n)
		}
	}
}
