package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

var schemaFiles = []string{
	"contract.json", "environment.json", "exemption.json", "gateway.json", "gatewayoverride.json", "group.json", "groupoverride.json",
	"labeldefinition.json", "policy.json", "policybinding.json", "policydefinition.json", "ruleset.json",
}

// export runs gwr schema export -o dir and fails the test unless it succeeds
// silently.
func export(t *testing.T, dir string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if exit := run([]string{"schema", "export", "-o", dir}, strings.NewReader(""), &stdout, &stderr); exit != exitOK || stdout.Len()+stderr.Len() > 0 {
		t.Fatalf("schema export: exit %d, stdout %q, stderr %q", exit, stdout.String(), stderr.String())
	}
}

func TestSchemaExportWritesTheFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new", "schemas")
	export(t, dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.Name() != "adapters" {
			names = append(names, e.Name())
		}
	}
	if !slices.Equal(names, schemaFiles) {
		t.Fatalf("files %v, want %v", names, schemaFiles)
	}
	// The same schemas validate uses (spec 001, Command).
	embedded, err := schema.Files()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if got, _ := os.ReadFile(filepath.Join(dir, name)); !bytes.Equal(got, embedded[name]) {
			t.Errorf("%s differs from the schema validate uses", name)
		}
	}

	// Those of the adapters stand in a directory of their own.
	adapters, err := schema.AdapterFiles()
	if err != nil {
		t.Fatal(err)
	}
	entries, err = os.ReadDir(filepath.Join(dir, "adapters"))
	if err != nil || len(entries) != len(adapters) {
		t.Fatalf("%d adapters, %v, want %d", len(entries), err, len(adapters))
	}
	for name, want := range adapters {
		if got, _ := os.ReadFile(filepath.Join(dir, "adapters", name)); !bytes.Equal(got, want) {
			t.Errorf("adapters/%s differs from the schema validate uses", name)
		}
	}

	// Files of these names are overwritten, other files stay.
	other := filepath.Join(dir, "notes.txt")
	group := filepath.Join(dir, "group.json")
	if err := os.WriteFile(other, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile(group)
	if err := os.WriteFile(group, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	export(t, dir)
	if got, _ := os.ReadFile(group); !bytes.Equal(got, want) {
		t.Error("group.json was not overwritten")
	}
	if got, _ := os.ReadFile(other); string(got) != "keep" {
		t.Error("another file was changed")
	}
}

func TestSchemaExportCannotWrite(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	dirs := map[string]string{"below a file": filepath.Join(file, "schemas")}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		readOnly := filepath.Join(t.TempDir(), "read-only")
		if err := os.Mkdir(readOnly, 0o555); err != nil {
			t.Fatal(err)
		}
		dirs["read-only"] = readOnly
	}
	for name, dir := range dirs {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exit := run([]string{"schema", "export", "-o", dir}, strings.NewReader(""), &stdout, &stderr)
			if exit != exitUsage || stdout.Len() > 0 || !strings.HasPrefix(stderr.String(), "gwr: cannot write ") || strings.Count(stderr.String(), "\n") != 1 {
				t.Errorf("exit %d, stdout %q, stderr %q; want exit 2 and one line", exit, stdout.String(), stderr.String())
			}
		})
	}
}

// dirLoader loads the exported files of one directory and nothing else, as
// an editor that reads the schemas from disk.
type dirLoader string

func (d dirLoader) Load(url string) (any, error) {
	name, ok := strings.CutPrefix(url, "file://")
	if !ok || filepath.Dir(name) != string(d) {
		return nil, fmt.Errorf("refusing to load %s", url)
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return jsonschema.UnmarshalJSON(f)
}

// Acceptance criterion 11: the exported schemas accept every valid test
// resource and reject every SCHEMA test case, except those for an unknown or
// missing kind, for a value that cannot be represented in JSON and for text
// that only gwr writes.
func TestExportedSchemasAgreeWithTheGoldenCases(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	export(t, dir)
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	c.UseLoader(dirLoader(dir))
	schemas := map[string]*jsonschema.Schema{}
	for _, name := range schemaFiles {
		s, err := c.Compile("file://" + filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("compile %s from disk: %v", name, err)
		}
		schemas[name] = s
	}

	accepted, rejected := 0, 0
	for _, gc := range goldenCases(t) {
		found := schemaFindings(t, gc)
		check := func(rel string, data []byte) {
			docs, problems := source.Parse(rel, data)
			if len(problems) > 0 || len(docs) == 0 {
				return // LOAD_YAML: never checked against a schema
			}
			first := docs[0].Root
			if (first.Kind != source.Mapping || first.Get("apiVersion") == nil) && len(found[rel]) == 0 && rel != "<stdin>" {
				return // a data file, as the loader decides by the first document
			}
			for i, doc := range docs {
				end := 1 << 30
				if i+1 < len(docs) {
					end = docs[i+1].Line
				}
				var msgs []string
				leftOut := false
				for _, f := range found[rel] {
					if f.Line >= doc.Line && f.Line < end {
						leftOut = leftOut || f.Source
						msgs = append(msgs, f.Message)
					}
				}
				if leftOut {
					continue // SOURCE_KIND, SOURCE_GROUP: never checked against a schema
				}
				var kind string
				if doc.Root.Kind == source.Mapping {
					kind, _ = doc.Root.Get("kind").Text()
				}
				s := schemas[strings.ToLower(kind)+".json"]
				if s == nil || slices.ContainsFunc(msgs, func(m string) bool {
					return strings.HasPrefix(m, "kind") || strings.HasPrefix(m, "the document must be a map") || strings.Contains(m, "cannot be represented in JSON")
				}) {
					if len(msgs) == 0 {
						t.Errorf("%s: %s:%d has no kind gwr knows, but no SCHEMA finding", gc.name, rel, doc.Line)
					}
					continue // the exceptions of criterion 11
				}
				if len(msgs) > 0 && !slices.ContainsFunc(msgs, func(m string) bool { return !strings.HasSuffix(m, "which only gwr writes") }) {
					continue // another of the exceptions
				}
				value, _ := doc.Root.Plain()
				err := s.Validate(value)
				switch {
				case len(msgs) == 0 && err != nil:
					t.Errorf("%s: %s:%d is valid for gwr, but the exported schema rejects it", gc.name, rel, doc.Line)
				case len(msgs) > 0 && err == nil:
					t.Errorf("%s: %s:%d has SCHEMA findings %q, but the exported schema accepts it", gc.name, rel, doc.Line, msgs)
				case err == nil:
					accepted++
				default:
					rejected++
				}
			}
		}
		root := gc.workDir()
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !(strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml")) {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			check(filepath.ToSlash(rel), data)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, piped, _ := unscoped(gc.args(t)); slices.Contains(piped, "-") {
			stdin, _ := gc.optional(t, "stdin")
			check("<stdin>", []byte(stdin))
		}
	}
	if accepted == 0 || rejected == 0 {
		t.Errorf("checked %d valid and %d invalid documents, want some of each", accepted, rejected)
	}
}

// Without format assertion the exported schemas check the form of a date
// but not the calendar (spec 001, Command).
func TestExportedDatesWithoutFormatAssertion(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	export(t, dir)
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(dirLoader(dir))
	s, err := c.Compile("file://" + filepath.Join(dir, "contract.json"))
	if err != nil {
		t.Fatal(err)
	}
	for date, valid := range map[string]bool{"2027-06-30": true, "2027-02-30": true, "2027-4-1": false, "tomorrow": false, "2027-06-30T00:00:00Z": false} {
		doc := map[string]any{"apiVersion": "gatewright.org/v1alpha1", "kind": "Contract", "spec": map[string]any{"client": "a:b", "api": "c:d", "plan": "p", "expires": date}}
		if err := s.Validate(doc); (err == nil) != valid {
			t.Errorf("expires %q: valid %t, want %t", date, err == nil, valid)
		}
	}
}

type schemaFinding struct {
	Line    int
	Message string
	// Source is set for a SOURCE_KIND or SOURCE_GROUP.
	Source bool
}

// schemaFindings returns the SCHEMA, SOURCE_KIND and SOURCE_GROUP findings of a
// golden case by file. A
// case that limits the scope runs twice: without --group, --env and -f, for
// the files of its repository, and with only its -f inputs, for those, whose
// findings are all in scope then; standard input is "<stdin>".
func schemaFindings(t *testing.T, gc goldenCase) map[string][]schemaFinding {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(gc.dir, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	rest, piped, scoped := unscoped(gc.args(t))
	if !scoped {
		return schemaFindingsOf(t, data)
	}
	t.Chdir(gc.workDir())
	runWith := func(extra []string, stdin string) []byte {
		args := append([]string{"validate"}, defaultInputs(t, gc.workDir(), extra)...)
		args = append(append(args, "--format", "json", "--now", goldenNow), extra...)
		var stdout, stderr bytes.Buffer
		if exit := run(args, strings.NewReader(stdin), &stdout, &stderr); exit == exitUsage {
			t.Fatalf("%s %q: %s", gc.name, extra, stderr.String())
		}
		return stdout.Bytes()
	}
	out := schemaFindingsOf(t, runWith(rest, ""))
	if len(piped) == 0 {
		return out
	}
	extra := slices.Clone(rest)
	for _, p := range piped {
		extra = append(extra, "-f", p)
	}
	stdin, _ := gc.optional(t, "stdin")
	inPiped := schemaFindingsOf(t, runWith(extra, stdin))
	for _, p := range piped {
		key := "<stdin>"
		if p != "-" {
			key = path.Clean(filepath.ToSlash(p))
		}
		out[key] = nil
		for file, fs := range inPiped {
			if file == key || path.Clean(file) == key {
				out[key] = append(out[key], fs...)
			}
		}
	}
	return out
}

// schemaFindingsOf returns the SCHEMA findings of a JSON report by file.
func schemaFindingsOf(t *testing.T, data []byte) map[string][]schemaFinding {
	t.Helper()
	var report struct {
		Findings []struct {
			Code    string `json:"code"`
			File    string `json:"file"`
			Line    int    `json:"line"`
			Message string `json:"message"`
		} `json:"findings"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	out := map[string][]schemaFinding{}
	for _, f := range report.Findings {
		if source := strings.HasPrefix(f.Code, "SOURCE_"); source || f.Code == "SCHEMA" {
			out[f.File] = append(out[f.File], schemaFinding{f.Line, f.Message, source})
		}
	}
	return out
}

// unscoped drops the options that limit the scope, with their values, and
// returns the rest, the -f values, and whether there were any such options.
func unscoped(args []string) (rest, piped []string, scoped bool) {
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		switch name {
		case "--group", "--env", "-f", "--file", "--changed-files":
			scoped = true
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
			if name == "-f" || name == "--file" {
				piped = append(piped, value)
			}
			continue
		}
		rest = append(rest, args[i])
	}
	return rest, piped, scoped
}

// markers are values that must never appear in any output: one for free
// text, one that is an HTTP method.
var markers = []string{"zx81q", "MKCALENDAR"}

// leakBase is a valid configuration the leak documents refer to.
var leakBase = map[string]string{
	"platform/prod.yaml":           "kind: Environment\nmetadata: {name: prod}\nspec:\n  secretStore: {type: env}\n",
	"platform/gwr-rate-limit.yaml": "kind: PolicyDefinition\nmetadata: {name: gwr-rate-limit, version: 1.0.0}\nspec:\n  interface:\n    category: traffic\n    directions: [request]\n    capabilities: [can-reject]\n    configSchema:\n      type: object\n      required: [requests, per]\n      properties:\n        requests: {type: integer, minimum: 1, x-merge: min}\n        per: {type: string, enum: [1s, 1m, 1h]}\n  implementation: {type: envoy, filter: envoy.filters.http.local_ratelimit}\n",
	"groups/a.yaml":                "kind: Group\nmetadata: {name: a}\nspec:\n  owner: a@example.com\n  clients:\n    c: {}\n  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n      plans:\n        p: {rateLimit: {requests: 10, per: 1s}}\n",
}

// The schema stage writes its own messages: no value of a resource reaches
// a finding, whatever the error kind (spec 001, Messages and secrets). Each
// document is valid apart from one defect, fails in one kind of error, and
// holds a marker in the value it is about or next to it; no marker is in a
// name, a reference, a version or a date, which messages may quote.
func TestSchemaFindingsNeverQuoteValues(t *testing.T) {
	const m, method = "zx81q", "MKCALENDAR"
	const def = "  interface: {category: traffic, directions: [request], capabilities: [], configSchema: {}}\n"
	docs := []struct {
		kind, file, doc string
		want            []string // line:column message of the SCHEMA findings
	}{
		{"type", "groups/n1.yaml", "kind: Group\nmetadata: {name: n1}\nspec:\n  owner: [" + m + "-owner]\n", []string{"5:10 owner: must be a string"}},
		{"enum", "platform/n2.yaml", "kind: Environment\nmetadata: {name: n2}\nspec:\n  secretStore: {type: " + m + "-type}\n", []string{"5:23 secretStore.type: must be one of vault, file, env"}},
		{"const", "platform/n3.yaml", "kind: Environment\nmetadata: {name: n3}\nspec:\n  secretStore: {type: vault, address: https://v, pathPrefix: p, auth: {method: " + m + "-method, role: r}}\n", []string{"5:80 secretStore.auth.method: must be kubernetes"}},
		{"format and pattern", "groups/n4.yaml", "kind: Contract\nspec: {client: a:c, api: a:x, plan: p, reason: " + m + "-reason, expires: " + m + "-date}\n", []string{"3:71 expires: must be a date in the form YYYY-MM-DD that exists in the calendar"}},
		{"pattern", "groups/n5.yaml", "kind: Group\nmetadata: {name: n5}\nspec:\n  owner: a@example.com\n  apis:\n    x: {host: " + m + "_host, upstream: https://x.internal}\n", []string{"7:15 apis.x.host: must be a lower-case DNS name without port, at most 253 characters"}},
		{"min items", "platform/n6.yaml", "kind: PolicyDefinition\nmetadata: {name: n6, version: 1.0.0}\nspec:\n  interface: {category: traffic, directions: [], capabilities: [], configSchema: {description: " + m + "-text}}\n  implementation: {type: envoy, filter: " + m + "-filter}\n", []string{"5:46 interface.directions: must not be empty"}},
		{"min properties", "platform/n7.yaml", "kind: Ruleset\nmetadata: {name: n7}\nspec: {description: " + m + "-text, selector: {}, enforce: all, rules: {}}\n", []string{"4:68 rules: must not be empty"}},
		{"minimum", "platform/n8.yaml", "kind: PolicyDefinition\nmetadata: {name: n8, version: 1.0.0}\nspec:\n" + def + "  implementation: {type: extProc, service: s, timeout: 1s, onFailure: deny, local: {image: registry.internal/" + m + ":1.0.0, digest: sha256:" + strings.Repeat("a", 64) + ", resources: {cpu: -1}}}\n", []string{"6:221 implementation.local.resources.cpu: must be greater than 0"}},
		{"unique items", "groups/n9.yaml", "kind: Group\nmetadata: {name: n9}\nspec:\n  owner: a@example.com\n  apis:\n    x:\n      host: n9.example.com\n      upstream: https://x.internal\n      routes:\n        - {path: /a, methods: [" + method + ", " + method + "]}\n", []string{"11:44 apis.x.routes[0].methods[1]: the same as apis.x.routes[0].methods[0]"}},
		{"required", "platform/n10.yaml", "kind: Environment\nmetadata: {name: n10}\nspec:\n  secretStore: {type: vault, pathPrefix: " + m + "-prefix}\n", []string{"5:23 secretStore: address is required with this type", "5:23 secretStore: auth is required with this type"}},
		{"dependent required", "platform/n11.yaml", "kind: Exemption\nmetadata: {name: n11}\nspec: {ref: gwr-rate-limit, reason: " + m + "-reason, scope: {api: a:x}, expires: 2027-09-30}\n", []string{"4:13 spec: mode is required with ref"}},
		{"additional properties", "groups/n12.yaml", "kind: Group\nmetadata: {name: n12}\nspec:\n  owner: a@example.com\n  color: " + m + "-color\n", []string{"6:3 color: unknown field"}},
		{"false schema", "platform/n13.yaml", "kind: PolicyDefinition\nmetadata: {name: n13, version: 1.0.0}\nspec:\n" + def + "  implementation: {type: envoy, filter: f, timeout: " + m + "}\n", []string{"6:44 implementation.timeout: not allowed with this type"}},
		{"not", "platform/n14.yaml", "kind: Exemption\nmetadata: {name: n14}\nspec: {rule: a/b, reason: " + m + "-reason, scope: {api: a:x, client: a:c}, expires: 2027-09-30}\n", []string{"4:41 scope: api is not allowed with client"}},
		{"property names", "groups/n15.yaml", "kind: Group\nmetadata: {name: n15}\nspec:\n  owner: a@example.com\n  apis:\n    x: {host: n15.example.com, upstream: https://x.internal, description: " + m + "-text, labels: {Bad_Key: b}}\n", []string{"7:96 apis.x.labels: key \"Bad_Key\" must be a name of lower-case letters, digits and hyphens, at most 63 characters, optionally with the prefix gatewright.org/"}},
		{"required in a chain", "platform/n16.yaml", "kind: Ruleset\nmetadata: {name: n16}\nspec: {description: d, selector: {}, enforce: all, rules: {r: {message: " + m + "-text}}}\n", []string{"4:60 rules.r: needs check, openapi or builtin"}},
	}
	dir := t.TempDir()
	write := func(rel, doc string) {
		file := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("apiVersion: gatewright.org/v1alpha1\n"+doc), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for rel, doc := range leakBase {
		write(rel, doc)
	}
	for _, d := range docs {
		write(d.file, d.doc)
	}
	args := []string{"validate", "--platform", filepath.Join(dir, "platform"), "--source", filepath.Join(dir, "groups"), "--now", goldenNow, "--format"}
	for _, format := range []string{"text", "json", "junit"} {
		var stdout, stderr bytes.Buffer
		exit := run(append(args, format), strings.NewReader(""), &stdout, &stderr)
		if exit != exitFindings {
			t.Fatalf("%s: exit %d, want %d; stderr %q", format, exit, exitFindings, stderr.String())
		}
		for _, marker := range markers {
			if out := stdout.String() + stderr.String(); strings.Contains(out, marker) {
				t.Errorf("%s output contains a value of a resource:\n%s", format, out)
			}
		}
		if format != "json" {
			continue
		}
		var report struct {
			Findings []struct {
				Code, File, Message string
				Line, Column        int
			} `json:"findings"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
			t.Fatal(err)
		}
		got := map[string][]string{}
		for _, f := range report.Findings {
			if f.Code == "SCHEMA" {
				rel, _ := filepath.Rel(dir, f.File)
				got[filepath.ToSlash(rel)] = append(got[filepath.ToSlash(rel)], fmt.Sprintf("%d:%d %s", f.Line, f.Column, f.Message))
			}
		}
		for rel := range leakBase {
			if len(got[rel]) > 0 {
				t.Errorf("the base file %s has SCHEMA findings %q", rel, got[rel])
			}
		}
		for _, d := range docs {
			if !slices.Equal(got[d.file], d.want) {
				t.Errorf("%s (%s): SCHEMA findings\n\t%s\nwant\n\t%s", d.kind, d.file, strings.Join(got[d.file], "\n\t"), strings.Join(d.want, "\n\t"))
			}
		}
	}
}
