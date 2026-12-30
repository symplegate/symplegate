package bundle

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	digest = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	data   = "files/billing/@a36604b231e5/openapi.yaml"
)

// example returns a bundle without a fault. Slice 1 changes the routes, slice
// 2 changes nothing, slice 3 renames their file.
func example() (*Manifest, map[string][]byte) {
	routes := func(name string, ids ...string) []byte {
		return []byte("\"resources\":\n  - \"document\": \"{\\\"config\\\":[\\\"" + strings.Join(ids, "\\\",\\\"") + "\\\"]}\"\n    \"name\": \"" + name + "\"\n")
	}
	files := map[string][]byte{
		"envoy/cds.yaml":                    []byte("\"resources\": []\n"),
		"envoy/lds.yaml":                    []byte("\"resources\": []\n"),
		"envoy/rds/billing.yaml":            routes("billing", Placeholder("sales.app"), Placeholder("path/83f172ab5170")),
		"envoy/sds/billing.yaml":            []byte("\"resources\":\n  - \"name\": \"billing\"\n    \"value\": \"" + Placeholder("path/83f172ab5170") + "\"\n"),
		data:                                []byte("title: " + Placeholder("x") + "\nversion_info: 1\n"),
		"schedule/1/envoy/rds/billing.yaml": routes("billing", "sales.web"),
		"schedule/3/envoy/rds/other.yaml":   routes("other", Placeholder("sales.app")),
	}
	list := func(paths ...string) []File {
		out := []File{}
		for _, p := range paths {
			out = append(out, File{p, TypeOf(p), Digest(files[p])})
		}
		return out
	}
	version := int64(1)
	return &Manifest{
		FormatVersion: 1, Gateway: "main", Environment: "prod", Generator: Generator{Name: "gwr"}, Agent: Agent{"0.1.0"}, Envoy: Envoy{"1.40.2"},
		Status: &Status{Mode: "enforce"}, ReferenceTime: "2027-06-01T00:00:00Z",
		Files: list("envoy/cds.yaml", "envoy/lds.yaml", "envoy/rds/billing.yaml", "envoy/sds/billing.yaml", data),
		Artifacts: []Artifact{
			{TypeWasm, "acme-x", "registry.internal/x:1", digest, ModulePath("acme-x", digest)},
			{TypeWasm, "acme-y", "registry.internal/y", digest, ModulePath("acme-y", digest)},
		},
		Services: []Service{{"acme-tools", "registry.internal/tools", digest}, {"gwr-xsd-validation", "registry.internal/xsd", digest}},
		Credentials: []Credential{
			{ID: "path/83f172ab5170", Path: "shared/key", Format: FormatString, Files: []string{"envoy/rds/billing.yaml", "envoy/sds/billing.yaml"}},
			{ID: "sales.app", Path: "sales/app", Version: &version, Format: FormatHashes, Files: []string{"envoy/rds/billing.yaml", "schedule/3/envoy/rds/other.yaml"}},
		},
		Schedule: []Entry{
			{1, "2027-08-01T00:00:00Z", list("schedule/1/envoy/rds/billing.yaml"), nil},
			{2, "2027-09-01T00:00:00Z", nil, nil},
			{3, "2027-10-01T00:00:00Z", list("schedule/3/envoy/rds/other.yaml"), []string{"envoy/rds/billing.yaml"}},
		},
	}, files
}

func TestCheck(t *testing.T) {
	// set replaces a file together with its hash.
	set := func(m *Manifest, files map[string][]byte, path, content string) {
		files[path] = []byte(content)
		for i := range m.Files {
			if m.Files[i].Path == path {
				m.Files[i].SHA256 = Digest(files[path])
			}
		}
	}
	// rename moves the file at an index of the list.
	rename := func(m *Manifest, files map[string][]byte, i int, path string) {
		files[path] = files[m.Files[i].Path]
		delete(files, m.Files[i].Path)
		m.Files[i].Path = path
	}
	type change func(m *Manifest, files map[string][]byte)
	field := func(f func(m *Manifest)) change { return func(m *Manifest, _ map[string][]byte) { f(m) } }
	content := func(path, text string) change {
		return func(m *Manifest, files map[string][]byte) { set(m, files, path, text) }
	}
	renamed := func(i int, path string) change {
		return func(m *Manifest, files map[string][]byte) { rename(m, files, i, path) }
	}
	for _, test := range []struct {
		name   string
		change change
		want   []string // a part of every "<kind>: <text>"
	}{
		{"as rendered", field(func(*Manifest) {}), nil},
		{"without what can be missing", field(func(m *Manifest) { m.Status, m.Schedule[1].Files, m.Schedule[1].Remove = nil, []File{}, []string{} }), nil},
		{"several files of a document", func(m *Manifest, files map[string][]byte) {
			other := File{Type: TypeData, SHA256: Digest([]byte("a: 1\n"))}
			dir := "files/billing/" + DataDir(map[string]string{"common.yaml": other.SHA256, "openapi.yaml": m.Files[4].SHA256})
			rename(m, files, 4, dir+"/openapi.yaml")
			other.Path = dir + "/common.yaml"
			files[other.Path] = []byte("a: 1\n")
			m.Files = slices.Insert(m.Files, 4, other)
		}, nil},

		{"formatVersion", field(func(m *Manifest) { m.FormatVersion = 2 }), []string{"format: formatVersion is missing or invalid"}},
		{"gateway", field(func(m *Manifest) { m.Gateway = "" }), []string{"format: gateway is"}},
		{"bundle", field(func(m *Manifest) { m.Bundle = "a/b" }), []string{"format: bundle is"}},
		{"environment", field(func(m *Manifest) { m.Environment = "Prod" }), []string{"format: environment is"}},
		{"generator", field(func(m *Manifest) { m.Generator.Name = "" }), []string{"format: generator.name is"}},
		{"generator version", field(func(m *Manifest) { m.Generator.Version = "v1 x" }), []string{"format: generator.version is"}},
		{"generator version of a release", field(func(m *Manifest) { m.Generator.Version = "0.2.0-rc.1" }), nil},
		{"agent", field(func(m *Manifest) { m.Agent.MinVersion = "0.1" }), []string{"format: agent.minVersion is"}},
		{"envoy", field(func(m *Manifest) { m.Envoy.Version = "v1.40.2" }), []string{"format: envoy.version is"}},
		{"status", field(func(m *Manifest) { m.Status.Mode = "off" }), []string{"format: status.mode is"}},
		{"signer without a name", field(func(m *Manifest) { m.Status.Signers = []Signer{{"", "k"}} }), []string{"format: status.signers is"}},
		{"signer without a key", field(func(m *Manifest) { m.Status.Signers = []Signer{{"a", ""}} }), []string{"format: status.signers is"}},
		{"signer twice", field(func(m *Manifest) { m.Status.Signers = []Signer{{"a", "k"}, {"a", "l"}} }), []string{"format: status.signers is"}},
		{"two signers with one key", field(func(m *Manifest) { m.Status.Signers = []Signer{{"a", "k"}, {"b", "k"}} }), nil},
		{"reference time with another offset", field(func(m *Manifest) { m.ReferenceTime = "2027-06-01T02:00:00+02:00" }), []string{"format: referenceTime is"}},
		{"reference time at noon", field(func(m *Manifest) { m.ReferenceTime = "2027-06-01T12:00:00Z" }), []string{"format: referenceTime is"}},

		{"file added", content("envoy/rds/x.yaml", "\"resources\":\n  - \"name\": \"x\"\n"), []string{`unlisted file: "envoy/rds/x.yaml" is not listed`}},
		{"file with any name added", content("envoy/../../x", "{}\n"), []string{`unlisted file: "envoy/../../x" is not listed`}},
		{"file changed", func(_ *Manifest, files map[string][]byte) { files["envoy/cds.yaml"] = []byte("{}\n") }, []string{`digest: files: "envoy/cds.yaml" has another content`}},
		{"file missing", func(_ *Manifest, files map[string][]byte) { delete(files, "envoy/cds.yaml") }, []string{`digest: files: "envoy/cds.yaml" does not exist`}},
		{"file outside", renamed(3, "envoy/../../x.yaml"), []string{`format: files: "envoy/../../x.yaml" is not in order`, `path: files: "envoy/../../x.yaml" is no path`}},
		{"another file below envoy/", renamed(2, "envoy/m.yaml"), []string{`name: files: "envoy/m.yaml" is no path`}},
		{"file elsewhere", renamed(4, "logs/a.yaml"), []string{`path: files: "logs/a.yaml" is no path`}},
		{"upper case in a name", renamed(2, "envoy/rds/Billing.yaml"), []string{`name: files: "envoy/rds/Billing.yaml" is no path`}},
		{"control character", renamed(4, "files/billing/@73129ce64f94/a\u0085b.yaml"), []string{`path: files: "files/billing/@73129ce64f94/a\u0085b.yaml" is no path`, `digest: files: "files/billing/@73129ce64f94" has files of another digest`}},
		{"wrong type", field(func(m *Manifest) { m.Files[1].Type = "cds" }), []string{`format: files: "envoy/lds.yaml" has another type than "lds"`}},
		{"files out of order", field(func(m *Manifest) { m.Files[0], m.Files[1] = m.Files[1], m.Files[0] }), []string{`format: files: "envoy/cds.yaml" is not in order`}},
		{"file twice", field(func(m *Manifest) { m.Files = slices.Insert(m.Files, 1, m.Files[0]) }), []string{`format: files: "envoy/cds.yaml" is not in order`}},
		{"file of the schedule in files", field(func(m *Manifest) { m.Files = append(m.Files, m.Schedule[0].Files...) }), []string{`path: files: "schedule/1/envoy/rds/billing.yaml" does not belong there`}},
		{"data file in the schedule", func(m *Manifest, files map[string][]byte) {
			path := "schedule/1/" + data
			files[path] = nil
			m.Schedule[0].Files = append(m.Schedule[0].Files, File{path, TypeData, Digest(nil)})
		}, []string{`schedule: schedule: slice 1: "schedule/1/` + data + `" is no path`}},
		{"data changed below its old path", content(data, "something else\n"), []string{`digest: files: "files/billing/@a36604b231e5" has files of another digest`}},
		{"data file added below an old path", func(m *Manifest, files map[string][]byte) {
			files[data+".x"] = nil
			m.Files = append(m.Files, File{data + ".x", TypeData, Digest(nil)})
		}, []string{`digest: files: "files/billing/@a36604b231e5" has files of another digest`}},
		{"file that is a directory", func(m *Manifest, files map[string][]byte) {
			files[data+".x"], files[data+"/x"] = nil, nil
			m.Files = append(m.Files, File{data + ".x", TypeData, Digest(nil)}, File{data + "/x", TypeData, Digest(nil)})
		}, []string{`digest: files: "files/billing/@a36604b231e5" has files of another digest`, `path: "` + data + `" is a file and a directory`}},

		{"entry left out", func(m *Manifest, files map[string][]byte) {
			m.Schedule = m.Schedule[1:]
			delete(files, "schedule/1/envoy/rds/billing.yaml")
		}, []string{"schedule: schedule: slice 2 is not in order", "schedule: schedule: slice 3 is not in order"}},
		{"file of another slice", field(func(m *Manifest) { m.Schedule[1].Files = m.Schedule[0].Files }), []string{`schedule: schedule: slice 2: "schedule/1/envoy/rds/billing.yaml" does not belong there`}},
		{"at decreases", field(func(m *Manifest) { m.Schedule[1].At = "2027-07-01T00:00:00Z" }), []string{"schedule: schedule: slice 2 is not in order"}},
		{"at is the reference date", field(func(m *Manifest) { m.Schedule[0].At = m.ReferenceTime }), []string{"schedule: schedule: slice 1 is not in order"}},
		{"at is no midnight", field(func(m *Manifest) { m.Schedule[0].At = "2027-08-01T00:00:01Z" }), []string{"format: schedule: slice 1: at is missing or invalid"}},
		{"at after one that is no date", field(func(m *Manifest) { m.Schedule[1].At, m.Schedule[2].At = "x", m.Schedule[0].At }), []string{"format: schedule: slice 2: at is missing or invalid", "schedule: schedule: slice 3 is not in order"}},
		{"at is no date", field(func(m *Manifest) { m.Schedule[0].At = "x" }), []string{"format: schedule: slice 1: at is missing or invalid"}},
		{"removes what is not there", field(func(m *Manifest) { m.Schedule[1].Remove = []string{"envoy/rds/other.yaml"} }), []string{`schedule: schedule: slice 2 removes "envoy/rds/other.yaml", which the slice before does not have`}},
		{"removes data", field(func(m *Manifest) { m.Schedule[1].Remove = []string{data} }), []string{`schedule: schedule: slice 2 removes "` + data + `"`}},
		{"removes what an earlier slice brings", field(func(m *Manifest) {
			m.Schedule = append(m.Schedule, Entry{4, "2027-11-01T00:00:00Z", nil, []string{"envoy/rds/other.yaml"}})
		}), nil},
		{"removals out of order", field(func(m *Manifest) { m.Schedule[2].Remove = []string{"envoy/sds/billing.yaml", "envoy/rds/billing.yaml"} }), []string{`format: schedule: slice 3: remove: "envoy/rds/billing.yaml" is not in order`}},
		{"removes again", field(func(m *Manifest) { m.Schedule[1].Remove = m.Schedule[2].Remove }), []string{`schedule: schedule: slice 3 removes "envoy/rds/billing.yaml", which`}},
		{"removes twice", field(func(m *Manifest) { m.Schedule[2].Remove = append(m.Schedule[2].Remove, m.Schedule[2].Remove...) }), []string{`format: schedule: slice 3: remove: "envoy/rds/billing.yaml" is not in order`}},
		{"writes and removes", field(func(m *Manifest) { m.Schedule[0].Remove = m.Schedule[2].Remove; m.Schedule[2].Remove = nil }), []string{`schedule: schedule: slice 1 writes and removes "envoy/rds/billing.yaml"`}},

		{"module outside wasm/", field(func(m *Manifest) { m.Artifacts[0].Path = "../../etc/x" }), []string{`format: artifacts: "../../etc/x" has an invalid value`}},
		{"module with a path as its name", field(func(m *Manifest) { m.Artifacts[0].Name, m.Artifacts[0].Path = "../x", ModulePath("../x", digest) }), []string{`format: artifacts: "wasm/../x-111`}},
		{"module without a digest", field(func(m *Manifest) { m.Artifacts[0].Digest, m.Artifacts[0].Path = "", ModulePath("acme-x", "") }), []string{`format: artifacts: "wasm/acme-x-.wasm" has`}},
		{"module of another type", field(func(m *Manifest) { m.Artifacts[0].Type = "" }), []string{`format: artifacts: "wasm/acme-x-111`}},
		{"module without an image", field(func(m *Manifest) { m.Artifacts[0].Image = "" }), []string{`format: artifacts: "wasm/acme-x-111`}},
		{"module with a path as its digest", field(func(m *Manifest) {
			m.Artifacts = []Artifact{{TypeWasm, "x", "r/x:1", "sha256:/../../../etc/cron.d/x", ModulePath("x", "sha256:/../../../etc/cron.d/x")}}
		}), []string{"format: artifacts: "}},
		{"modules out of order", field(func(m *Manifest) { slices.Reverse(m.Artifacts) }), []string{"is not in order"}},
		{"services out of order", field(func(m *Manifest) { slices.Reverse(m.Services) }), []string{`format: services: "acme-tools" is not in order`}},
		{"credentials out of order", field(func(m *Manifest) { slices.Reverse(m.Credentials) }), []string{`format: credentials: "path/83f172ab5170" is not in order`}},
		{"module twice", field(func(m *Manifest) { m.Artifacts[1] = m.Artifacts[0] }), []string{"is not in order"}},
		{"service twice", field(func(m *Manifest) { m.Services[1] = m.Services[0] }), []string{`format: services: "acme-tools" is not in order`}},
		{"service with a path as its name", field(func(m *Manifest) { m.Services[0].Name = "../x" }), []string{`format: services: "../x" has an invalid value`}},
		{"service without an image", field(func(m *Manifest) { m.Services[0].Image = "" }), []string{`format: services: "acme-tools" has`}},
		{"service without a digest", field(func(m *Manifest) { m.Services[0].Digest = "" }), []string{`format: services: "acme-tools" has`}},

		{"credential not listed", field(func(m *Manifest) { m.Credentials = m.Credentials[:1] }), []string{`format: credentials: ["sales.app"] is missing, which "envoy/rds/billing.yaml" holds`}},
		{"credential nowhere", field(func(m *Manifest) {
			m.Credentials = append(m.Credentials, Credential{ID: "x", Path: "x", Format: FormatString})
		}), []string{`format: credentials: "x" does not list the files that hold it`}},
		{"credential twice", field(func(m *Manifest) { m.Credentials = append(m.Credentials, m.Credentials[1]) }), []string{`format: credentials: "sales.app" is not in order`}},
		{"credential with a file too few", field(func(m *Manifest) { m.Credentials[0].Files = m.Credentials[0].Files[:1] }), []string{`format: credentials: "path/83f172ab5170" does not list`}},
		{"credential with a data file", field(func(m *Manifest) { m.Credentials[0].Files = append(m.Credentials[0].Files, data) }), []string{`format: credentials: "path/83f172ab5170" does not list`}},
		{"files of a credential out of order", field(func(m *Manifest) { slices.Reverse(m.Credentials[0].Files) }), []string{`format: credentials: "path/83f172ab5170" does not list`}},
		{"unknown value format", field(func(m *Manifest) { m.Credentials[0].Format = "plain" }), []string{`format: credentials: "path/83f172ab5170" has an invalid value`}},
		{"no value format", field(func(m *Manifest) { m.Credentials[0].Format = "" }), []string{`format: credentials: "path/83f172ab5170" has an invalid value`}},
		{"credential without a path", field(func(m *Manifest) { m.Credentials[0].Path = "" }), []string{`format: credentials: "path/83f172ab5170" has an invalid value`}},
		{"credential outside the prefix", field(func(m *Manifest) { m.Credentials[0].Path = "../x" }), []string{`format: credentials: "path/83f172ab5170" has an invalid value`}},
		{"credential with a path that is not one text", field(func(m *Manifest) { m.Credentials[0].Path = "a//b" }), []string{`format: credentials: "path/83f172ab5170" has an invalid value`}},
		{"credential with a path that Vault refuses", field(func(m *Manifest) { m.Credentials[0].Path = "a\u00a0b" }), []string{`format: credentials: "path/83f172ab5170" has an invalid value`}},
		{"credential with a long path", field(func(m *Manifest) { m.Credentials[0].Path = strings.Repeat("a", 1025) }), []string{`format: credentials: "path/83f172ab5170" has an invalid value`}},
		{"credential of version 0", field(func(m *Manifest) { *m.Credentials[1].Version = 0 }), []string{`format: credentials: "sales.app" has an invalid value`}},

		{"placeholder in a longer text", content("envoy/cds.yaml", "\"a\": \"b "+Placeholder("x")+"\"\n"), []string{`format: "envoy/cds.yaml" has a placeholder that is no whole value`}},
		{"text that looks like a placeholder", content("envoy/cds.yaml", "\"a\": \""+Placeholder("Not an id")+"\"\n"), []string{`format: "envoy/cds.yaml" has a placeholder that is no whole value`}},
		{"placeholder as a key", content("envoy/cds.yaml", "\""+Placeholder("sales.app")+"\": 1\n\"a\": {}\n"), []string{`format: "envoy/cds.yaml" has a placeholder that is no whole value`, `"sales.app" does not list`}},
		{"placeholder in a longer text of a document", content("envoy/cds.yaml", "\"a\": \"[\\\"b "+Placeholder("x")+"\\\"]\"\n"), []string{`format: "envoy/cds.yaml" has a placeholder that is no whole value`}},
		{"placeholder as a key of a document", content("envoy/cds.yaml", "\"a\": \"{\\\""+Placeholder("x")+"\\\":1}\"\n"), []string{`format: "envoy/cds.yaml" has a placeholder that is no whole value`}},
		{"placeholder twice in a document", content("envoy/cds.yaml", "\"a\": \"{\\\"b\\\":\\\""+Placeholder("sales.app")+"\\\",\\\"b\\\":[]}\"\n"), []string{`format: "envoy/cds.yaml" has a placeholder that is no whole value`}},
		{"placeholder in a joined line", content("envoy/cds.yaml", "\"resources\":\n  - \"name\": 1\n      \""+Placeholder("sales.app")+"\"\n"), []string{`format: "envoy/cds.yaml": line 3 is not canonical YAML`}},
		{"versionInfo", content("envoy/cds.yaml", "\"resources\": []\n\"versionInfo\": \"1\"\n"), []string{`name: "envoy/cds.yaml" has version_info`}},
		{"version_info in an indented document", content("envoy/cds.yaml", "  \"resources\": []\n  \"version_info\": \"1\"\n"), []string{`format: "envoy/cds.yaml": line 1 is not canonical YAML`}},
		{"name of a resource", content("envoy/cds.yaml", "\"resources\":\n  - \"name\": \"Not_a.name\"\n  - \"name\": \"b\"\n  - \"name\": \"\"\n"), []string{`name: "envoy/cds.yaml" has names with other characters than a-z, 0-9 and -: ["Not_a.name" ""]`}},
		{"name of a virtual host", content("envoy/rds/billing.yaml", "\"resources\":\n  - \"name\": \"billing\"\n    \"virtual_hosts\":\n      - \"name\": \"a.b\"\n        \"routes\":\n          - \"name\": \"c.d\"\n"),
			[]string{`name: "envoy/rds/billing.yaml" has names with other characters than a-z, 0-9 and -: ["a.b"]`, `"path/83f172ab5170" does not list`, `"sales.app" does not list`}},
		{"stat_prefix", content("envoy/lds.yaml", "\"resources\":\n  - \"filters\":\n      - \"stat_prefix\": \"a.b\"\n    \"name\": \"a\"\n"), []string{`name: "envoy/lds.yaml" has names with other characters than a-z, 0-9 and -: ["a.b"]`}},
		{"secret with the name of another file", content("envoy/sds/billing.yaml", "\"resources\":\n  - \"name\": \"sales\"\n    \"value\": \""+Placeholder("path/83f172ab5170")+"\"\n"), []string{`name: "envoy/sds/billing.yaml" holds the resources ["sales"], not only "billing"`}},
		{"two secrets in a file", content("envoy/sds/billing.yaml", "\"resources\":\n  - \"name\": \"billing\"\n    \"value\": \""+Placeholder("path/83f172ab5170")+"\"\n  - \"name\": \"sales\"\n"), []string{`name: "envoy/sds/billing.yaml" holds the resources ["billing" "sales"], not only "billing"`}},
		{"version_info", content("envoy/cds.yaml", "\"resources\": []\n\"version_info\": \"1\"\n"), []string{`name: "envoy/cds.yaml" has version_info`}},
		{"version_info further inside", content("envoy/cds.yaml", "\"resources\":\n  - \"version_info\": \"1\"\n"), nil},
		{"version_info as a value", content("envoy/cds.yaml", "\"version_info\"\n"), nil},
		{"no canonical YAML", content("envoy/cds.yaml", "resources: []\n"), []string{`format: "envoy/cds.yaml": line 1 is not canonical YAML`}},

		{"without lds.yaml", func(m *Manifest, files map[string][]byte) {
			delete(files, "envoy/lds.yaml")
			m.Files = slices.Delete(m.Files, 1, 2)
		}, []string{`format: files: "envoy/lds.yaml" is missing`}},
		{"without cds.yaml, which a slice adds", func(m *Manifest, files map[string][]byte) {
			files["schedule/2/envoy/cds.yaml"] = files["envoy/cds.yaml"]
			delete(files, "envoy/cds.yaml")
			m.Files = m.Files[1:]
			m.Schedule[1].Files = []File{{"schedule/2/envoy/cds.yaml", "cds", Digest(files["schedule/2/envoy/cds.yaml"])}}
		}, []string{`format: files: "envoy/cds.yaml" is missing`}},
		{"a slice without lds.yaml", field(func(m *Manifest) { m.Schedule[1].Remove = []string{"envoy/lds.yaml"} }), []string{`schedule: schedule: slice 2 removes "envoy/lds.yaml", which every slice has`}},
		{"several problems", func(m *Manifest, files map[string][]byte) {
			files["envoy/cds.yaml"], files["x"] = nil, nil
			m.Gateway = ""
			m.Credentials = nil // is looked at only if nothing else is wrong
		}, []string{"format: gateway is", `digest: files: "envoy/cds.yaml" has another content`, `unlisted file: "x" is not listed`}},
	} {
		m, files := example()
		test.change(m, files)
		var got []string
		for _, p := range Check(m, files) {
			got = append(got, p.Kind+": "+p.Text)
		}
		if !slices.EqualFunc(got, test.want, strings.Contains) {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
		if first, n := First(m, files); n != len(got) || n > 0 && first.Kind+": "+first.Text != got[0] || n == 0 && first != (Problem{}) {
			t.Errorf("%s: the first of %d is %+v", test.name, n, first)
		}
	}
}

// The path of a problem is that of the file, or "" if the manifest is wrong.
func TestCheckPath(t *testing.T) {
	m, files := example()
	delete(files, "envoy/lds.yaml")
	files["envoy/cds.yaml"], files["x"] = nil, nil
	var got []string
	for _, p := range Check(m, files) {
		got = append(got, p.Kind+" "+p.Path)
	}
	if want := []string{"digest envoy/cds.yaml", "digest ", "unlisted file x"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRead(t *testing.T) {
	m, _ := example()
	good := string(m.Encode())
	longest := strings.Replace(good, `"gateway":"main"`, `"gateway":"main`+strings.Repeat("a", MaxManifest-len(good))+`"`, 1)
	for _, c := range []struct{ name, text, want string }{
		{"as written", good, ""},
		{"of 16 MiB", longest, ""},
		{"of 16 MiB and a byte", longest + " ", "the manifest has more than 16 MiB"},
		{"no JSON", good[1:], "no valid JSON"},
		{"another version", strings.Replace(good, `"formatVersion":1`, `"formatVersion":2,"x":1`, 1), "formatVersion must be 1"},
		{"unknown fields", strings.Replace(good, `"files":[{`, `"b":1,"files":[{"a":1,`, 1), "unknown fields: b, files.a"},
		{"another form", good + "\n", "the manifest is not in the form in which gwr writes it"},
		{"a key twice", strings.Replace(good, `"gateway":"main"`, `"gateway":"x","gateway":"main"`, 1), "gateway stands twice"},
	} {
		m, problems := Read([]byte(c.text))
		got := ""
		for _, p := range problems {
			got += p.Text
			if p.Kind != KindFormat || p.Path != "" {
				t.Errorf("%s: %+v", c.name, p)
			}
		}
		if got != c.want || len(problems) > 1 {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
		if c.want == "" && (m == nil || string(m.Encode()) != c.text) {
			t.Errorf("%s: it does not read back", c.name)
		}
	}
}

func TestValidRevision(t *testing.T) {
	for s, want := range map[string]bool{
		strings.Repeat("a", 11): false, strings.Repeat("a", 12): true, strings.Repeat("0", 40): true, strings.Repeat("9", 64): true, strings.Repeat("a", 65): false,
		"": false, "3f2c1ab9e0dG": false, "3F2C1AB9E0D4": false, "3f2c1ab9e0d4\n": false, " 3f2c1ab9e0d4": false, "3f2c1ab9e0d4-dirty": false,
	} {
		if ValidRevision(s) != want {
			t.Errorf("%q: got %t", s, !want)
		}
	}
}

// The text of the problems does not grow with the bundle.
func TestCheckLength(t *testing.T) {
	m, files := example()
	ids := []string{}
	for i := range 1000 {
		ids = append(ids, Placeholder(fmt.Sprintf("client-%04d", i)))
	}
	path := "envoy/rds/" + strings.Repeat("a", 20000) + ".yaml"
	files[path] = []byte("\"resources\":\n  - \"document\": \"[\\\"" + strings.Join(ids, "\\\",\\\"") + "\\\"]\"\n    \"name\": \"" + strings.Repeat("a", 20000) + "\"\n")
	m.Files = slices.Insert(m.Files, 2, File{path, "rds", Digest(files[path])})
	problems, length := Check(m, files), 0
	for _, p := range problems {
		length += len(p.Text)
	}
	if len(problems) != 1 || !strings.Contains(problems[0].Text, `"client-0009"] and 990 more is missing`) || length > 1000 {
		t.Errorf("%d problems with %d bytes", len(problems), length)
	}
}

func TestCheckManyNames(t *testing.T) {
	names := strings.Repeat("  - \"name\": \"A\"\n", 11) + "  - \"name\": \"" + strings.Repeat("B", 1000) + "\"\n"
	list := strings.TrimSuffix(strings.Repeat(`"A" `, 10), " ")
	for _, c := range []struct{ rows, want string }{
		{names, "[" + list + "] and 2 more"},
		{"  - \"name\": \"" + strings.Repeat("B", 1000) + "\"\n", `["` + strings.Repeat("B", 200) + `..."]`},
	} {
		m, files := example()
		const path = "envoy/rds/a.yaml"
		files[path] = []byte("\"resources\":\n" + c.rows)
		m.Files = slices.Insert(m.Files, 2, File{path, "rds", Digest(files[path])})
		want := []Problem{
			{KindName, path, `"envoy/rds/a.yaml" has names with other characters than a-z, 0-9 and -: ` + c.want},
			{KindName, path, `"envoy/rds/a.yaml" holds the resources ` + c.want + `, not only "a"`},
		}
		if got := Check(m, files); !slices.Equal(got, want) {
			t.Errorf("got %q", got)
		}
	}
}

func TestTypeOf(t *testing.T) {
	for path, want := range map[string]string{
		"envoy/lds.yaml": "lds", "envoy/cds.yaml": "cds", "envoy/rds/a---40.yaml": "rds", "envoy/ecds/a.yaml": "ecds", "envoy/sds/a.yaml": "sds",
		"schedule/1/envoy/cds.yaml": "cds", "schedule/12/envoy/sds/a.yaml": "sds",
		"files/sales/@73129ce64f94/ü.yaml": "data", "files/sales/orders/@73129ce64f94/a b/@x/c": "data",

		"envoy/rds.yaml": "", "envoy/lds/a.yaml": "", "envoy/rds/A.yaml": "", "envoy/rds/a.json": "", "envoy/rds/a/b.yaml": "", "envoy/x.yaml": "", "envoy/rds/.yaml": "",
		"envoy//lds.yaml": "", "/envoy/lds.yaml": "", "envoy/./lds.yaml": "", "envoy/../lds.yaml": "", "envoy/lds.yaml/": "", "envoy/lds.yaml\n": "", "": "", "bundle.json": "",
		"schedule/01/envoy/cds.yaml": "", "schedule/0/envoy/cds.yaml": "", "schedule/1/files/sales/@73129ce64f94/a": "", "schedule/1/schedule/2/envoy/cds.yaml": "", "schedule/1/lds.yaml": "",
		"files/sales/x.yaml": "", "files/@73129ce64f94/a": "", "files/sales/@73129ce64f94": "", "files/sales/@73129ce64f9/a": "", "files/A b/@73129ce64f94/a": "",
		"files/sales/@73129ce64f94/a\nb": "", "files/sales/@73129ce64f94/a\u0085": "", "files/sales/@73129ce64f94/a\\b": "", "files/sales/@73129ce64f94/\xff": "", "files/sales/@73129ce64f94/../a": "", "files/sales/@73129ce64f94//b": "", "files/sales/@73129ce64f94/./b": "",
	} {
		if got := TypeOf(path); got != want {
			t.Errorf("%q: %q, want %q", path, got, want)
		}
	}
}

func TestEffective(t *testing.T) {
	m, _ := example()
	base := map[string]string{"envoy/cds.yaml": "envoy/cds.yaml", "envoy/lds.yaml": "envoy/lds.yaml", "envoy/sds/billing.yaml": "envoy/sds/billing.yaml"}
	for _, test := range []struct {
		at     string
		slice  int
		target string
		path   string
	}{
		{"2020-01-01T00:00:00Z", 0, "envoy/rds/billing.yaml", "envoy/rds/billing.yaml"},
		{"2027-07-31T23:59:59.999999999Z", 0, "envoy/rds/billing.yaml", "envoy/rds/billing.yaml"},
		{"2027-08-01T02:00:00+02:00", 1, "envoy/rds/billing.yaml", "schedule/1/envoy/rds/billing.yaml"},
		{"2027-09-01T00:00:00Z", 2, "envoy/rds/billing.yaml", "schedule/1/envoy/rds/billing.yaml"},
		{"2030-01-01T00:00:00Z", 3, "envoy/rds/other.yaml", "schedule/3/envoy/rds/other.yaml"},
	} {
		at, err := time.Parse(time.RFC3339, test.at)
		if err != nil {
			t.Fatal(err)
		}
		want := maps.Clone(base)
		want[test.target] = test.path
		if slice, files, err := m.Effective(at); err != nil || slice != test.slice || !maps.Equal(files, want) {
			t.Errorf("%s: slice %d, %v, %v", test.at, slice, files, err)
		}
	}
	m.Schedule[0].At = "soon"
	if _, _, err := m.Effective(time.Time{}); err == nil {
		t.Error("an invalid instant is no error")
	}
}

func TestPrefix(t *testing.T) {
	if Prefix(0) != "" || Prefix(12) != "schedule/12/" {
		t.Errorf("%q, %q", Prefix(0), Prefix(12))
	}
}

func TestDiff(t *testing.T) {
	a, b := map[string][]byte{"a": nil, "b": []byte("1"), "c": []byte("1")}, map[string][]byte{"b": []byte("1"), "c": []byte("2"), "d": {}}
	if changed, removed := Diff(a, b); !slices.Equal(changed, []string{"c", "d"}) || !slices.Equal(removed, []string{"a"}) {
		t.Errorf("changed %v, removed %v", changed, removed)
	}
	if changed, removed := Diff(a, a); changed == nil || removed == nil || len(changed)+len(removed) > 0 {
		t.Errorf("without a change: %#v, %#v", changed, removed)
	}
}

func TestPlaceholders(t *testing.T) {
	a, b := Placeholder("a.b"), Placeholder("path/0")
	for value, want := range map[string]struct {
		ids      []string
		good     bool
		replaced any
	}{
		"text": {nil, true, "text"},
		a:      {[]string{"a.b"}, true, []any{"a.b"}},
		`{"x":"` + a + `","y":["` + b + `",1.50]}`: {[]string{"a.b", "path/0"}, true, `{"x":["a.b"],"y":[["path/0"],1.50]}`},
		`{"x":"ü"}`: {nil, true, `{"x":"ü"}`},
		// Nobody reads the text behind an escape as a placeholder.
		`{"h":"\u0024{gwr:credential:a.b}"}`:                    {nil, true, `{"h":"\u0024{gwr:credential:a.b}"}`},
		`{"h":"` + a + `","x":"\u0024{gwr:credential:path/0}"}`: {nil, false, nil},
		`{"h":"` + a + `","h":[]}`:                              {nil, false, nil},
		`{"y":1,"x":"` + a + `"}`:                               {nil, false, nil},
		`{ "h":"` + a + `"}`:                                    {nil, false, nil},
		"a " + a:                                                {nil, false, nil},
		a + a:                                                   {nil, false, nil},
		`{"x":"a ` + a + `"}`:                                   {nil, false, `{"x":"a ` + a + `"}`},
		`{"` + a + `":1,"x":"` + b + `"}`:                       {[]string{"path/0"}, false, `{"` + a + `":1,"x":["path/0"]}`},
		Placeholder(""):                                         {nil, false, nil},
		Placeholder("A"):                                        {nil, false, nil},
	} {
		if ids, good := Placeholders(value); !slices.Equal(ids, want.ids) || good != want.good {
			t.Errorf("%s: %v, %v", value, ids, good)
		}
		got, good := Replace(value, func(id string) any { return []any{id} })
		if list, ok := got.([]any); ok {
			if l, ok := want.replaced.([]any); !ok || !slices.Equal(l, list) {
				t.Errorf("%s: replaced by %v, want %v", value, got, want.replaced)
			}
		} else if got != want.replaced {
			t.Errorf("%s: replaced by %v, want %v", value, got, want.replaced)
		}
		if good != (want.good && want.replaced != nil) {
			t.Errorf("%s: Replace returns %v", value, good)
		}
	}
}

// constants returns the constants with a text that files of the package state.
func constants(t *testing.T, files ...string) map[string]string {
	out := map[string]string{}
	for _, name := range files {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if spec, ok := n.(*ast.ValueSpec); ok && len(spec.Values) == 1 {
				if v, ok := spec.Values[0].(*ast.BasicLit); ok && v.Kind == token.STRING {
					out[spec.Names[0].Name], _ = strconv.Unquote(v.Value)
				}
			}
			return true
		})
	}
	return out
}

func TestAgents(t *testing.T) {
	newest := credentialsOf("x", "0.10.0")
	oldest, newer := agents([]Feature{credentialsOf("string", "0.5.0"), newest, {Name: "formatVersion 1", Since: "0.1.0"}, {Name: "formatVersion 2", Since: "0.9.0"}, credentialsOf("y", "0.9.0")})
	if oldest != "0.9.0" || !slices.Equal(newer, []Feature{newest}) {
		t.Errorf("%s, %+v", oldest, newer)
	}
	// Some candidates of 0.9.0 lack x, so it needs a newer agent than the release.
	newest = credentialsOf("x", "0.9.0-rc.2")
	oldest, newer = agents([]Feature{{Name: "formatVersion 1", Since: "0.9.0"}, newest, credentialsOf("y", "0.8.0-rc.2")})
	if oldest != "0.9.0" || !slices.Equal(newer, []Feature{newest}) {
		t.Errorf("%s, %+v", oldest, newer)
	}
	if oldest, _ := Agents(); !validVersion(oldest) {
		t.Errorf("%q is no version", oldest)
	}
}

func TestUnderstands(t *testing.T) {
	for _, tt := range []struct {
		agent, since string
		want         bool
	}{
		{"0.4.0", "0.4.0", true}, {"0.10.0", "0.9.0", true}, {"0.9.0", "0.10.0", false}, {"0.3.9", "0.4.0", false},
		// A release stands for its candidates too, whatever they are called.
		{"0.4.0-rc.1", "0.4.0", true}, {"0.4.0-alpha", "0.4.0", true}, {"0.4.0-0", "0.4.0", true}, {"0.4.0-rc.1", "0.3.9", true},
		{"0.4.0-rc.1", "0.4.1", false}, {"0.4.0-rc.1", "0.5.0", false},
		// A candidate stands for itself and what follows.
		{"0.4.0-rc.2", "0.4.0-rc.2", true}, {"0.4.0-rc.10", "0.4.0-rc.2", true}, {"0.4.0", "0.4.0-rc.2", true}, {"0.5.0-rc.1", "0.4.0-rc.2", true},
		{"0.4.0-rc.1", "0.4.0-rc.2", false}, {"0.3.9", "0.4.0-rc.2", false},
	} {
		if got := Understands(tt.agent, tt.since); got != tt.want {
			t.Errorf("an agent %s and a feature since %s: %t", tt.agent, tt.since, got)
		}
	}
}

func TestMinAgent(t *testing.T) {
	all := []Feature{{Name: "formatVersion 1", Since: "0.1.0"}, credentialsOf("string", "0.9.0"), credentialsOf("x", "0.10.0"), credentialsOf("y", "0.10.0"), credentialsOf("z", "0.10.0-rc.1")}
	for formats, want := range map[string]string{
		"": "formatVersion 1 0.1.0", "unknown": "formatVersion 1 0.1.0", "string": "credentials of the format string 0.9.0",
		"string x": "credentials of the format x 0.10.0", "y x": "credentials of the format x 0.10.0", "z string": "credentials of the format z 0.10.0-rc.1", "z y": "credentials of the format z 0.10.0-rc.1", "y z": "credentials of the format z 0.10.0-rc.1",
	} {
		m := &Manifest{}
		for _, f := range strings.Fields(formats) {
			m.Credentials = append(m.Credentials, Credential{Format: f})
		}
		if f := minAgent(all, m); f.Name+" "+f.Since != want {
			t.Errorf("%q: %+v, want %s", formats, f, want)
		}
	}
	// formatVersion 1 stands for modules and for the types of files.
	formats := 0
	for name, v := range constants(t, "manifest.go", "check.go") {
		switch {
		case strings.HasPrefix(name, "Format") && name != "FormatVersion":
			formats++
			if !knownFormat(v) {
				t.Errorf("%s: the format %s has no line", name, v)
			}
		case strings.HasPrefix(name, "Type") && name != "TypeWasm" && name != "TypeData":
			t.Errorf("%s: the type %s has no line", name, v)
		}
	}
	if formats != 4 {
		t.Errorf("%d formats, want 4", formats)
	}
	for _, f := range features {
		if !validVersion(f.Since) {
			t.Errorf("%s: %q is no version", f.Name, f.Since)
		}
	}
	if f := MinAgent(&Manifest{}); f.Name != "formatVersion 1" {
		t.Errorf("%+v", f)
	}
	for _, v := range [][2]string{{"0.4.0-rc.1", "0.4.0"}, {"0.9.0", "0.10.0"}} {
		if Compare(v[0], v[1]) >= 0 || Compare(v[1], v[0]) <= 0 || Compare(v[0], v[0]) != 0 {
			t.Errorf("%s and %s", v[0], v[1])
		}
	}
}
