package policytest

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/sdk/policylog"
	"github.com/symplegate/symplegate/sdk/policylog/logtest"
)

// build compiles a policy below testdata for Envoy.
func build(t *testing.T, name string, flags ...string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), name+".wasm")
	c := exec.Command("go", append(append([]string{"build", "-o", file}, flags...), "./testdata/"+name)...)
	c.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return file
}

const document = `{"config":{},"context":{"definition":"tested@1.0.0","directions":["request"],"logLevel":"debug"}}`

// TestCountry is the log test of an author, for the file that the test below names.
func TestCountry(t *testing.T) {
	file := os.Getenv("POLICYTEST_FILE")
	if file == "" {
		t.Skip("TestCheckWasm runs it")
	}
	from := func(country string) map[string]string { return map[string]string{"x-country": country} }
	CheckWasm(t, file, []policylog.Result{policylog.Passed, policylog.Rejected}, []logtest.Case{
		{Name: "the country", Headers: from("DE"), Want: policylog.Pass("", nil)},
		{Name: "another country", Headers: from(logtest.Marker), Want: policylog.Reject(403, "country_is_not_on_the_list_of_the_policy", "", nil)},
	})
}

// The log test passes for the file of the policy and says what is wrong with any
// other (spec 019, criterion 19).
func TestCheckWasm(t *testing.T) {
	for name, c := range map[string]struct {
		file string
		want []string // none if the test passes
	}{
		"the policy":     {build(t, "country", "-buildmode=c-shared"), nil},
		"another policy": {build(t, "open", "-buildmode=c-shared"), []string{"another_country/error", "the answer is {0 }, want {403 country_is_not_on_the_list_of_the_policy}"}},
		"a program":      {build(t, "country"), []string{"country.wasm does not start as a Wasm policy: the module has ended: module closed with exit_code(0)", "-buildmode=c-shared"}},
		"no file":        {filepath.Join(t.TempDir(), "none.wasm"), []string{"none.wasm does not start as a Wasm policy: open ", "-buildmode=c-shared"}},
	} {
		t.Run(name, func(t *testing.T) {
			test := exec.Command(os.Args[0], "-test.run=^TestCountry$", "-test.v")
			test.Env = append(os.Environ(), "POLICYTEST_FILE="+c.file)
			out, err := test.CombinedOutput()
			if n := strings.Count(string(out), "a VM of country starts"); c.want == nil && n != 1 {
				t.Errorf("%d VMs for all cases", n)
			}
			if (err == nil) != (c.want == nil) {
				t.Errorf("the test ends with %v\n%s", err, out)
			}
			for _, want := range c.want {
				if !strings.Contains(string(out), want) {
					t.Errorf("the output lacks %q\n%s", want, out)
				}
			}
		})
	}
}

// What the module has left at the host stays as it was, although the module uses
// its memory again. Without a copy, each of the values below is overwritten.
func TestStartWasmKeeps(t *testing.T) {
	h, err := StartWasm(build(t, "country", "-buildmode=c-shared"), []byte(document), policylog.Request{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if !h.Started() || len(h.Declared) != 2 {
		t.Fatalf("started %v, %d properties declared\n%s", h.Started(), len(h.Declared), h.Lines())
	}
	var streams []uint32
	for i := range 200 {
		if err := h.SetProperty([]string{"request", "id"}, fmt.Appendf(nil, "r-%d", i)); err != nil {
			t.Fatal(err)
		}
		country := "FR"
		if i == 0 {
			country = "DE"
		}
		id := h.InitializeHttpContext()
		h.CallOnRequestHeaders(id, [][2]string{{":path", fmt.Sprintf("/%d", i)}, {"x-country", country}}, true)
		streams = append(streams, id)
	}
	lines := map[string][]string{} // the events and clients, by request
	for raw := range strings.Lines(h.Lines()) {
		var line struct{ Event, RequestID, ClientID, Result string }
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("%v\n%s", err, raw)
		}
		lines[line.RequestID] = append(lines[line.RequestID], strings.TrimSpace(line.Event+" "+line.Result+" "+line.ClientID))
	}
	for i, id := range streams {
		want := []string{"policy_step  caller", "policy rejected caller"}
		if i == 0 { // no client before the verdict
			want = []string{"policy_step", "policy passed caller"}
		}
		if got := lines[fmt.Sprintf("r-%d", i)]; !slices.Equal(got, want) {
			t.Fatalf("request %d: the lines %q, want %q", i, got, want)
		}
		sent, left := h.GetSentLocalResponse(id), h.GetCurrentRequestHeaders(id)
		if i == 0 && (sent != nil || len(left) != 2) || i > 0 && (sent == nil || sent.StatusCode != 403 || string(sent.Data) != "country_is_not_on_the_list_of_the_policy" || len(left) != 3) {
			t.Fatalf("request %d: the answer %+v, the headers %q", i, sent, left)
		}
		if got := left[len(left)-1]; got != [2]string{"x-seen", fmt.Sprintf("path /%d", i)} {
			t.Fatalf("request %d: the added header is %q", i, got)
		}
	}
	for name, want := range map[string]string{"client_id": "caller", "plan": "gold", "seen last": "path /199"} {
		if got, err := h.GetProperty(strings.Fields(name)); err != nil || string(got) != want {
			t.Errorf("%s is %q, %v", name, got, err)
		}
	}
}

// A policy that refuses its document runs, and its line says why.
func TestStartWasmRefused(t *testing.T) {
	h, err := StartWasm(build(t, "open", "-buildmode=c-shared"), []byte(`{}`), policylog.Request{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if h.Started() || !strings.Contains(h.Lines(), `"event":"config_failed"`) {
		t.Errorf("started %v\n%s", h.Started(), h.Lines())
	}
}

// A case that ends the module fails with the reason, and the next one gets a new VM.
func TestModuleEnds(t *testing.T) {
	m := &module{file: build(t, "open", "-buildmode=c-shared")}
	defer m.close()
	send := sender(m.start)
	for _, c := range []struct{ header, want string }{{"x-other", ""}, {"x-exit", "the module has ended: module closed with exit_code(0)"}, {"x-other", ""}} {
		log, _, err := send([]byte(document), logtest.Case{Direction: "request", Headers: map[string]string{c.header: "x"}}, policylog.Request{})
		if got := fmt.Sprint(err); err == nil && (c.want != "" || !strings.Contains(string(log), `"result":"passed"`)) || err != nil && (c.want == "" || !strings.HasPrefix(got, c.want)) {
			t.Errorf("%s: %v, want %q\n%s", c.header, err, c.want, log)
		}
	}
}

// A file that cannot be a policy is refused, and so is one that ends while it
// reads its document. Each time the next host starts.
func TestStartWasmFails(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty.wasm")
	if err := os.WriteFile(empty, []byte("\x00asm\x01\x00\x00\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	open := build(t, "open", "-buildmode=c-shared")
	for _, c := range []struct{ file, document, want string }{
		{empty, document, "if an init function calls wasmpolicy.Register"},
		{build(t, "refuses", "-buildmode=c-shared"), document, "its VM context refuses to start"},
		{open, strings.Replace(document, `{}`, `"exit"`, 1), "open.wasm does not read its document to the end: the module has ended: module closed with exit_code(1)"},
		{open, document, ""},
	} {
		h, err := StartWasm(c.file, []byte(c.document), policylog.Request{})
		if err == nil {
			h.Close()
		}
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.file, err, c.want)
		}
	}
}
