package main

// Tests of gwr bundle. The directories below testdata/render are its input,
// and testdata/bundle holds what it says about them. GWR_UPDATE_GOLDEN=1
// rewrites both files.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/bundle/ocilayout"
)

const (
	bundleRoot   = "../../testdata/bundle"
	testRevision = "3f2c1ab9e0d4"
)

// billingBundle enters a new directory and returns the path of a copy of the
// rendered bundle with slices, credentials, data and removals.
func billingBundle(t *testing.T) string {
	t.Helper()
	from, err := filepath.Abs(renderRoot + "/schedule/billing.out")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	if err := os.CopyFS("d", os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	return "d"
}

func gwrBundle(t *testing.T, args ...string) (int, string) {
	t.Helper()
	return gwrRun(t, "", append([]string{"bundle"}, args...)...)
}

// The same directory and revision give the same layout, whose digests stand in
// digests.txt. A reader that shares no code with gwr finds the files in it.
func TestBundleGolden(t *testing.T) {
	golden, err := filepath.Abs(bundleRoot + "/digests.txt")
	if err != nil {
		t.Fatal(err)
	}
	digest := regexp.MustCompile(`; digest: (sha256:[0-9a-f]{64})\)\n$`)
	var got strings.Builder
	for _, r := range renderRuns(t) {
		want := readDir(t, r.stem+".out")
		if want == nil {
			continue
		}
		manifest := manifestOf(t, want)
		dir := t.TempDir()
		var layouts []map[string][]byte
		var name string
		for _, out := range []string{filepath.Join(dir, "a"), filepath.Join(dir, "b")} {
			exit, text := gwrBundle(t, r.stem+".out", "--revision", testRevision, "-o", out)
			m := digest.FindStringSubmatch(text)
			if exit != exitOK || m == nil || !strings.HasPrefix(text, fmt.Sprintf("0 errors, 0 warnings in %d files (gateway: %s; ", len(want), manifest.Gateway)) {
				t.Fatalf("%s: exit code %d, %s", r.name(), exit, text)
			}
			name = m[1]
			layouts = append(layouts, readDir(t, out))
		}
		if !maps.EqualFunc(layouts[0], layouts[1], bytes.Equal) {
			t.Errorf("%s: two runs give different layouts", r.name())
		}
		fmt.Fprintf(&got, "%s %s\n", r.name(), name)
		files := readLayout(t, layouts[0], manifest, name)
		manifest.Revision = testRevision
		want[bundle.ManifestFile] = manifest.Encode()
		if d := differing(files, want); len(d) > 0 {
			t.Errorf("%s: the layout has other files: %q", r.name(), d)
		}

		// What gwr push and the agent read is the same.
		l, err := ocilayout.Open(filepath.Join(dir, "a"))
		if err != nil {
			t.Fatal(err)
		}
		for _, tag := range []string{"", manifest.Environment} {
			p, err := l.Bundle(tag, bundle.MaxBytes, bundle.MaxFiles)
			if err != nil {
				t.Fatalf("%s: tag %q: %v", r.name(), tag, err)
			}
			read, err := ocilayout.Unpack(p.Layer, bundle.MaxBytes, bundle.MaxFiles)
			if err != nil {
				t.Fatalf("%s: %v", r.name(), err)
			}
			m, problems := bundle.Read(p.Config)
			if len(problems) == 0 {
				problems = bundle.Check(m, read)
			}
			if read[bundle.ManifestFile] = p.Config; p.Digest() != name || len(problems) > 0 || len(differing(read, want)) > 0 {
				t.Errorf("%s: tag %q: digest %s, %v, other files %q", r.name(), tag, p.Digest(), problems, differing(read, want))
			}
		}
	}
	if compareFile(t, golden, []byte(got.String())); t.Failed() {
		t.Logf("this is %s; another release of Go can compress the layer differently", runtime.Version())
	}
}

// readLayout checks a layout by acceptance criterion 5 of spec 005 and returns
// the files of the bundle in it, using nothing but the standard library.
func readLayout(t *testing.T, layout map[string][]byte, m *bundle.Manifest, name string) map[string][]byte {
	t.Helper()
	type descriptor struct {
		MediaType, Digest, ArtifactType string
		Size                            int
		Annotations                     map[string]string
	}
	used := map[string]bool{"oci-layout": true, "index.json": true}
	blob := func(d descriptor, mediaType string) []byte {
		t.Helper()
		path := "blobs/sha256/" + strings.TrimPrefix(d.Digest, "sha256:")
		used[path] = true
		data := layout[path]
		if d.MediaType != mediaType || d.Size != len(data) || d.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256(data)) {
			t.Fatalf("%+v does not fit its content of %d bytes", d, len(data))
		}
		return data
	}
	parse := func(data []byte, v any) {
		t.Helper()
		d := json.NewDecoder(bytes.NewReader(data))
		d.DisallowUnknownFields()
		if err := d.Decode(v); err != nil {
			t.Fatalf("%v in %s", err, data)
		}
	}
	if string(layout["oci-layout"]) != `{"imageLayoutVersion":"1.0.0"}` {
		t.Errorf("oci-layout: %s", layout["oci-layout"])
	}
	const artifact = "application/vnd.gatewright.bundle.v1"
	var index struct {
		SchemaVersion int
		MediaType     string
		Manifests     []descriptor
	}
	parse(layout["index.json"], &index)
	if index.SchemaVersion != 2 || index.MediaType != "application/vnd.oci.image.index.v1+json" || len(index.Manifests) != 1 {
		t.Fatalf("index.json: %s", layout["index.json"])
	}
	entry := index.Manifests[0]
	if entry.Digest != name || entry.ArtifactType != artifact || !maps.Equal(entry.Annotations, map[string]string{"org.opencontainers.image.ref.name": m.Environment}) {
		t.Errorf("the entry of the bundle: %+v", entry)
	}
	var top struct {
		SchemaVersion           int
		MediaType, ArtifactType string
		Config                  descriptor
		Layers                  []descriptor
		Annotations             map[string]string
	}
	parse(blob(entry, "application/vnd.oci.image.manifest.v1+json"), &top)
	about := map[string]string{"org.opencontainers.image.revision": testRevision, "org.gatewright.gateway": m.Gateway, "org.gatewright.environment": m.Environment}
	if m.Bundle != "" {
		about["org.gatewright.bundle"] = m.Bundle
	}
	if top.SchemaVersion != 2 || top.MediaType != entry.MediaType || top.ArtifactType != artifact || len(top.Layers) != 1 || !maps.Equal(top.Annotations, about) {
		t.Fatalf("the manifest: %+v", top)
	}
	files := map[string][]byte{bundle.ManifestFile: blob(top.Config, "application/vnd.gatewright.bundle.config.v1+json")}
	z, err := gzip.NewReader(bytes.NewReader(blob(top.Layers[0], "application/vnd.gatewright.bundle.content.v1.tar+gzip")))
	if err != nil {
		t.Fatal(err)
	}
	if z.Name != "" || !z.ModTime.IsZero() || z.Comment != "" || len(z.Extra) > 0 {
		t.Errorf("the header of gzip: %+v", z.Header)
	}
	r := tar.NewReader(z)
	last := ""
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg || h.Mode != 0o644 || h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" || h.ModTime.Unix() != 0 || h.Name <= last {
			t.Errorf("behind %q: %+v", last, h)
		}
		last = h.Name
		if files[h.Name], err = io.ReadAll(r); err != nil {
			t.Fatal(err)
		}
	}
	for path := range layout {
		if !used[path] {
			t.Errorf("%s belongs to nothing", path)
		}
	}
	return files
}

// changeManifest replaces bundle.json by one with a change, in canonical form.
func changeManifest(t *testing.T, dir string, change func(m *bundle.Manifest)) {
	t.Helper()
	name := filepath.Join(dir, bundle.ManifestFile)
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := bundle.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	change(m)
	write(t, name, string(m.Encode()))
}

// changeText replaces a text in a file, which has to be there.
func changeText(t *testing.T, name, old, text string) {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%s does not hold %q", name, old)
	}
	write(t, name, strings.Replace(string(data), old, text, 1))
}

// bundleFindings are the changes whose reports stand in findings.txt.
var bundleFindings = []struct {
	name   string
	change func(t *testing.T)
}{
	{"file-added", func(t *testing.T) { write(t, "d/envoy/rds/x.yaml", "") }},
	{"file-added-elsewhere", func(t *testing.T) { write(t, "d/.DS_Store", ""); write(t, "d/wasm/x.wasm", "") }},
	{"file-changed", func(t *testing.T) { write(t, "d/envoy/cds.yaml", "version_info: x # not canonical\n") }},
	{"file-missing", func(t *testing.T) { remove(t, "d/envoy/cds.yaml") }},
	{"file-renamed", func(t *testing.T) {
		if err := os.Rename("d/schedule/1/envoy/rds/billing.yaml", "d/schedule/1/envoy/rds/Billing.yaml"); err != nil {
			t.Fatal(err)
		}
	}},
	{"line-ends", func(t *testing.T) {
		for path, data := range readDir(t, "d") {
			if path != bundle.ManifestFile {
				write(t, "d/"+path, strings.ReplaceAll(string(data), "\n", "\r\n"))
			}
		}
	}},
	{"link", func(t *testing.T) {
		if err := os.Symlink("envoy/cds.yaml", "d/z"); err != nil {
			t.Skip(err)
		}
		// Nothing else is looked at.
		write(t, "d/envoy/x", "")
		write(t, "d/bundle.json", "")
	}},
	// In the order of the paths, although the missing file is found first.
	{"file-missing-and-added", func(t *testing.T) { remove(t, "d/envoy/cds.yaml"); write(t, "d/a", "") }},
	{"path-in-files", func(t *testing.T) {
		write(t, "d/files/x", "")
		changeManifest(t, "d", func(m *bundle.Manifest) {
			m.Files = append(m.Files, bundle.File{Path: "files/x", Type: "data", SHA256: bundle.Digest(nil)})
		})
	}},
	{"path-outside", func(t *testing.T) {
		changeManifest(t, "d", func(m *bundle.Manifest) {
			m.Files = append(m.Files, bundle.File{Path: "files/../../x", Type: "data", SHA256: bundle.Digest(nil)})
			slices.SortFunc(m.Files, func(a, b bundle.File) int { return strings.Compare(a.Path, b.Path) })
		})
	}},
	{"at-decreases", func(t *testing.T) {
		changeManifest(t, "d", func(m *bundle.Manifest) { m.Schedule[1].At = "2027-07-01T00:00:00Z" })
	}},
	{"removes-nothing", func(t *testing.T) {
		changeManifest(t, "d", func(m *bundle.Manifest) {
			m.Schedule[1].Remove = append(m.Schedule[1].Remove, "envoy/rds/none.yaml")
		})
	}},
	{"removes-lds", func(t *testing.T) {
		changeManifest(t, "d", func(m *bundle.Manifest) { m.Schedule[0].Remove = []string{"envoy/lds.yaml"} })
	}},
	{"no-json", func(t *testing.T) { changeText(t, "d/bundle.json", "}", "") }},
	{"format-version", func(t *testing.T) { changeText(t, "d/bundle.json", `"formatVersion":1`, `"formatVersion":2`) }},
	{"unknown-fields", func(t *testing.T) {
		changeText(t, "d/bundle.json", `"files":[{`, `"future":{},"files":[{"mode":420,`)
	}},
	{"another-type", func(t *testing.T) { changeText(t, "d/bundle.json", `"gateway":"main"`, `"gateway":1`) }},
	{"form", func(t *testing.T) { changeText(t, "d/bundle.json", `"gateway":"main"`, `"gateway": "main"`) }},
	{"line-feed", func(t *testing.T) { changeText(t, "d/bundle.json", `"status"`, "\n\"status\"") }},
	{"revision-set", func(t *testing.T) {
		changeManifest(t, "d", func(m *bundle.Manifest) { m.Revision = testRevision })
	}},
	{"field-and-file", func(t *testing.T) {
		write(t, "d/envoy/cds.yaml", "")
		changeManifest(t, "d", func(m *bundle.Manifest) { m.Gateway = "" })
	}},
	{"fields-everywhere", func(t *testing.T) {
		changeManifest(t, "d", func(m *bundle.Manifest) {
			m.Gateway, m.Services[0].Image, m.Schedule[0].At = "", "", "2027-08-01T12:00:00Z"
			m.Credentials[0].Path, *m.Credentials[1].Version = "", 0
		})
	}},
	{"no-lds", func(t *testing.T) {
		remove(t, "d/envoy/lds.yaml")
		changeManifest(t, "d", func(m *bundle.Manifest) {
			m.Files = slices.DeleteFunc(m.Files, func(f bundle.File) bool { return f.Path == "envoy/lds.yaml" })
		})
	}},
	{"order", func(t *testing.T) {
		changeManifest(t, "d", func(m *bundle.Manifest) { m.Files[0], m.Files[1] = m.Files[1], m.Files[0] })
	}},
	{"name", func(t *testing.T) {
		if err := os.Rename("d/envoy/rds/gwr---ingress.yaml", "d/envoy/rds/Ingress.yaml"); err != nil {
			t.Fatal(err)
		}
		changeManifest(t, "d", func(m *bundle.Manifest) {
			m.Files[3].Path = "envoy/rds/Ingress.yaml"
			slices.SortFunc(m.Files, func(a, b bundle.File) int { return strings.Compare(a.Path, b.Path) })
		})
	}},
	{"name-in-file", func(t *testing.T) { rewrite(t, `"name": "gwr---ingress"`, `"name": "other"`) }},
	{"version-info", func(t *testing.T) { rewrite(t, "\"resources\":\n", "\"version_info\": \"1\"\n\"resources\":\n") }},
	{"not-canonical", func(t *testing.T) { rewrite(t, "\"resources\":\n", "\"resources\": # all of them\n") }},
	{"placeholder", func(t *testing.T) {
		changeManifest(t, "d", func(m *bundle.Manifest) { m.Credentials = m.Credentials[1:] })
	}},
}

func remove(t *testing.T, name string) {
	t.Helper()
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
}

// rewrite replaces a text in a route configuration together with the hash in
// the manifest.
func rewrite(t *testing.T, old, text string) {
	t.Helper()
	const path = "envoy/rds/gwr---ingress.yaml"
	changeText(t, "d/"+path, old, text)
	data, err := os.ReadFile("d/" + path)
	if err != nil {
		t.Fatal(err)
	}
	changeManifest(t, "d", func(m *bundle.Manifest) {
		i := slices.IndexFunc(m.Files, func(f bundle.File) bool { return f.Path == path })
		m.Files[i].SHA256 = bundle.Digest(data)
	})
}

// Every finding has its report in findings.txt, and nothing is written. A case
// that a system cannot run is left out of the comparison.
func TestBundleFindings(t *testing.T) {
	golden, err := filepath.Abs(bundleRoot + "/findings.txt")
	if err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	want := map[string]string{}
	if !updateGolden {
		if want = bundleReports(t); len(want) != len(bundleFindings) {
			t.Errorf("findings.txt has %d cases, want %d", len(want), len(bundleFindings))
		}
	}
	for _, c := range bundleFindings {
		t.Run(c.name, func(t *testing.T) {
			billingBundle(t)
			c.change(t)
			exit, text := gwrBundle(t, "d", "--revision", testRevision, "-o", "out")
			if exit != exitFindings || exists("out") {
				t.Errorf("exit code %d, out exists: %t", exit, exists("out"))
			}
			if !updateGolden && text != want[c.name] {
				t.Errorf("findings.txt differs; run make golden-update and compare. Got:\n%s", text)
			}
			fmt.Fprintf(&got, "== %s\n%s", c.name, text)
		})
	}
	if updateGolden {
		if n := strings.Count(got.String(), "== "); n != len(bundleFindings) {
			t.Fatalf("only %d of %d cases ran", n, len(bundleFindings))
		}
		compareFile(t, golden, []byte(got.String()))
	}
}

// bundleReports returns the reports of findings.txt by the names of the cases.
func bundleReports(t *testing.T) map[string]string {
	t.Helper()
	data, err := os.ReadFile(bundleRoot + "/findings.txt")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for part := range strings.SplitSeq("\n"+string(data), "\n== ") {
		if name, text, ok := strings.Cut(strings.TrimSuffix(part, "\n"), "\n"); ok {
			out[name] = text + "\n"
		}
	}
	return out
}

// The cases of exit code 2 in the order of spec 005, Command: gwr bundle: with
// two mistakes in a row, the first one is named.
func TestBundleExitCode2(t *testing.T) {
	billingBundle(t)
	write(t, "full/x", "")
	write(t, "file", "")
	write(t, "no-manifest/envoy/cds.yaml", "")
	write(t, "manifest-directory/bundle.json/x", "")
	hash := strings.Repeat("a", 65)
	ok := []string{"--revision", testRevision, "-o", "out"}
	wrong := func(value string) string {
		return fmt.Sprintf("gwr: invalid value %q for --revision: want the hash of a commit, 12 to 64 of the characters 0-9 and a-f", value)
	}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"no directory", []string{"--format", "xml"}, "gwr: bundle needs the directory that gwr render wrote"},
		{"an empty directory", append(ok, ""), "gwr: bundle needs the directory that gwr render wrote"},
		{"two directories", []string{"d", "e", "--format", "xml"}, `gwr: unexpected argument "e"`},
		{"an unknown option", append(ok, "d", "--strict"), "gwr: unknown flag: --strict"},
		{"--format", []string{"d", "--format", "xml", "--revision", ""}, `gwr: invalid value "xml" for --format: want text, json or junit`},
		{"no --revision", []string{"d", "-o", ""}, "gwr: --revision is required: name the commit that was rendered"},
		{"an empty --revision", []string{"d", "--revision=", "-o", ""}, wrong("")},
		{"a short revision", []string{"d", "--revision", "3f2c1ab", "-o", "out"}, wrong("3f2c1ab")},
		{"a revision in upper case", []string{"d", "--revision", "3F2C1AB9E0D4", "-o", "out"}, wrong("3F2C1AB9E0D4")},
		{"a tag as the revision", []string{"d", "--revision", "v1.4.0-release", "-o", "out"}, wrong("v1.4.0-release")},
		{"a long revision", []string{"d", "--revision", hash, "-o", "out"}, wrong(hash)},
		{"a revision with a line feed", []string{"d", "--revision", testRevision + "\n", "-o", "out"}, wrong(testRevision + "\n")},
		{"no -o", []string{"nope", "--revision", testRevision}, "gwr: -o is required: name the directory to write to"},
		{"an empty -o", []string{"nope", "--revision", testRevision, "--output="}, `gwr: invalid value "" for -o: want a directory`},
		{"no such directory", []string{"nope", "--revision", testRevision, "-o", "full"}, "gwr: cannot read nope: no such file or directory"},
		{"a file", append(ok, "file"), "gwr: cannot read file: not a directory"},
		{"no manifest", []string{"no-manifest", "--revision", testRevision, "-o", "full"}, "gwr: cannot read no-manifest: it holds no bundle.json, which gwr render writes last"},
		{"a manifest that is a directory", append(ok, "manifest-directory"), "gwr: cannot read manifest-directory/bundle.json: not a regular file"},
		{"-o is not empty", append(ok, "d", "-o", "full"), "gwr: cannot write -o full: the directory is not empty"},
		{"-o is a file", append(ok, "d", "-o", "file"), "gwr: cannot write -o file: not a directory"},
		{"-o in the directory", append(ok, "./d/", "-o", "d/x"), "gwr: -o d/x lies in ./d/"},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := readDir(t, "d")
			if exit, got := gwrBundle(t, c.args...); exit != exitUsage || got != c.want {
				t.Errorf("exit code %d, got\n%s\nwant\n%s", exit, got, c.want)
			}
			if exists("out") || len(differing(before, readDir(t, "d"))) > 0 {
				t.Error("something was written")
			}
		})
	}
}

// What cannot be read ends the run, a directory before the files. A link comes
// before a file that cannot be read, and the content of a file that is not
// listed is not read.
func TestBundleUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a file without the right to read")
	}
	deny := func(names ...string) func(t *testing.T) {
		return func(t *testing.T) {
			for _, name := range names {
				info, err := os.Stat(name)
				if err == nil {
					err = os.Chmod(name, 0)
				}
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(name, info.Mode()) })
			}
		}
	}
	link := func(then func(t *testing.T)) func(t *testing.T) {
		return func(t *testing.T) {
			if err := os.Symlink("nowhere", "d/z"); err != nil {
				t.Fatal(err)
			}
			then(t)
		}
	}
	for _, c := range []struct {
		name   string
		change func(t *testing.T)
		exit   int
		want   string
	}{
		{"the directory", deny("d"), exitUsage, "gwr: cannot read d: permission denied"},
		{"the manifest", deny("d/bundle.json"), exitUsage, "gwr: cannot read d/bundle.json: permission denied"},
		{"a directory below it", link(deny("d/envoy/rds", "d/envoy/lds.yaml")), exitUsage, "gwr: cannot read d/envoy/rds: permission denied"},
		{"a file", deny("d/envoy/lds.yaml"), exitUsage, "gwr: cannot read d/envoy/lds.yaml: permission denied"},
		{"a file, and a link", link(deny("d/envoy/lds.yaml")), exitFindings, "d/z:1:1: error BUNDLE_PATH \"z\" is a symbolic link\n1 error, 0 warnings in 13 files\n"},
		{"a file, and a manifest in another form", func(t *testing.T) {
			changeText(t, "d/bundle.json", "{", "{ ")
			deny("d/envoy/lds.yaml")(t)
		}, exitFindings, "d/bundle.json:1:1: error BUNDLE_FORMAT the manifest is not in the form in which gwr writes it\n1 error, 0 warnings in 12 files\n"},
		{"a file that is not listed", func(t *testing.T) {
			write(t, "d/x", "")
			deny("d/x")(t)
		}, exitFindings, "d/x:1:1: error BUNDLE_UNLISTED_FILE \"x\" is not listed\n1 error, 0 warnings in 13 files\n"},
		{"a directory below it, and -o is not empty", func(t *testing.T) {
			write(t, "out/x", "")
			deny("d/envoy/rds")(t)
		}, exitUsage, "gwr: cannot write -o out: the directory is not empty"},
		{"a manifest that is a link", func(t *testing.T) {
			if err := errors.Join(os.Rename("d/bundle.json", "real.json"), os.Symlink("../real.json", "d/bundle.json")); err != nil {
				t.Fatal(err)
			}
		}, exitUsage, "gwr: cannot read d/bundle.json: not a regular file"},
	} {
		t.Run(c.name, func(t *testing.T) {
			billingBundle(t)
			c.change(t)
			if exit, got := gwrBundle(t, "d", "--revision", testRevision, "-o", "out"); exit != c.exit || got != c.want || exists("out/index.json") {
				t.Errorf("exit code %d, got\n%s\nwant\n%s", exit, got, c.want)
			}
		})
	}
}

// Modes, empty directories, a link to the directory and the way in which its
// path is written do not change the digest. A path in a finding is written
// like every other.
func TestBundleSameDirectory(t *testing.T) {
	billingBundle(t)
	_, want := gwrBundle(t, "d", "--revision", testRevision, "-o", "a/b/c")
	if err := os.MkdirAll("d/envoy/ecds/x", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Chmod("d/envoy/cds.yaml", 0o600), os.Chmod("d/envoy/lds.yaml", 0o755)); err != nil {
		t.Fatal(err)
	}
	if exit, got := gwrBundle(t, ".//d/", "--revision", testRevision, "-o", "changed"); exit != exitOK || got != want {
		t.Errorf("exit code %d, got %s, want %s", exit, got, want)
	}
	if err := os.Symlink("d", "link"); err != nil {
		t.Skip(err)
	}
	if exit, got := gwrBundle(t, "link", "--revision", testRevision, "-o", "linked"); exit != exitOK || got != want {
		t.Errorf("exit code %d, got %s, want %s", exit, got, want)
	}
	write(t, "d/x", "")
	want = "link/x:1:1: error BUNDLE_UNLISTED_FILE \"x\" is not listed\n1 error, 0 warnings in 13 files\n"
	if exit, got := gwrBundle(t, ".//link/./", "--revision", testRevision, "-o", "out"); exit != exitFindings || got != want {
		t.Errorf("exit code %d, got %s, want %s", exit, got, want)
	}
}

// Behind a link, ".." is that of the text, as in the -o with which gwr render
// wrote the directory.
func TestBundleDots(t *testing.T) {
	billingBundle(t)
	_, want := gwrBundle(t, "d", "--revision", testRevision, "-o", "a")
	if exit, got := gwrBundle(t, "missing/../d", "--revision", testRevision, "-o", "b"); exit != exitOK || got != want {
		t.Errorf("exit code %d, got %s, want %s", exit, got, want)
	}
	if err := errors.Join(os.MkdirAll("e/sub", 0o755), os.CopyFS("e/d", os.DirFS("d"))); err != nil {
		t.Fatal(err)
	}
	changeManifest(t, "e/d", func(m *bundle.Manifest) { m.Gateway = "other" })
	if err := os.Symlink("e/sub", "link"); err != nil {
		t.Skip(err)
	}
	if exit, got := gwrBundle(t, "link/../d", "--revision", testRevision, "-o", "c"); exit != exitOK || got != want {
		t.Errorf("exit code %d, got %s, want %s", exit, got, want)
	}
	if exit, got := gwrBundle(t, "link/../d", "--revision", testRevision, "-o", "d/x"); exit != exitUsage || got != "gwr: -o d/x lies in link/../d" {
		t.Errorf("exit code %d, got %s", exit, got)
	}
	l, err := ocilayout.Open("link/../c")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Bundle("prod", bundle.MaxBytes, bundle.MaxFiles); err != nil {
		t.Error(err)
	}
}

// Names count as the directory lists them.
func TestBundleNames(t *testing.T) {
	billingBundle(t)
	if err := os.Mkdir("d/x\xff", 0o755); err == nil { // macOS refuses it
		if exit, got := gwrBundle(t, "d", "--revision", testRevision, "-o", "a"); exit != exitOK {
			t.Errorf("an empty directory with a name that is not UTF-8: exit code %d, %s", exit, got)
		}
		write(t, "d/x\xff/f", "")
		if exit, got := gwrBundle(t, "d", "--revision", testRevision, "-o", "b"); exit != exitFindings || !strings.Contains(got, `BUNDLE_UNLISTED_FILE "x\xff/f" is not listed`) {
			t.Errorf("a file in it: exit code %d, %s", exit, got)
		}
	}
	if err := os.Rename("d/bundle.json", "d/Bundle.JSON"); err != nil {
		t.Fatal(err)
	}
	if exit, got := gwrBundle(t, "d", "--revision", testRevision, "-o", "c"); exit != exitUsage || got != "gwr: cannot read d: it holds no bundle.json, which gwr render writes last" {
		t.Errorf("Bundle.JSON: exit code %d, %s", exit, got)
	}
}

// The revision is any hash of 12 to 64 characters, and the manifest keeps it.
// Another one gives another digest.
func TestBundleRevision(t *testing.T) {
	billingBundle(t)
	seen := map[string]bool{}
	for i, revision := range []string{testRevision, testRevision + "aaaa", strings.Repeat("0", 40), strings.Repeat("f", 64)} {
		out := fmt.Sprint("out", i)
		exit, got := gwrBundle(t, "d", "--revision", revision, "-o", out)
		if exit != exitOK || !strings.Contains(got, "; revision: "+revision+"; digest: ") || seen[got[len(got)-66:]] {
			t.Errorf("exit code %d, %s", exit, got)
		}
		seen[got[len(got)-66:]] = true
		l, err := ocilayout.Open(out)
		if err != nil {
			t.Fatal(err)
		}
		p, err := l.Bundle("prod", bundle.MaxBytes, bundle.MaxFiles)
		if err != nil {
			t.Fatal(err)
		}
		if m, problems := bundle.Read(p.Config); len(problems) > 0 || m.Revision != revision {
			t.Errorf("%v, revision %q, want %q", problems, m.Revision, revision)
		}
	}
}

func TestBundleReports(t *testing.T) {
	billingBundle(t)
	args := []string{"d", "--revision", testRevision, "--format"}
	_, text := gwrBundle(t, append(args, "text", "-o", "a")...)
	digest := text[strings.Index(text, "sha256:") : len(text)-2]
	if exit, got := gwrBundle(t, append(args, "json", "-o", "b")...); exit != exitOK || got != fmt.Sprintf(`{
  "findings": [],
  "summary": {
    "errors": 0,
    "warnings": 0,
    "files": 12
  },
  "digest": %q
}
`, digest) {
		t.Errorf("exit code %d, %s", exit, got)
	}
	if exit, got := gwrBundle(t, append(args, "junit", "-o", "c")...); exit != exitOK || !strings.Contains(got, `<testsuite name="gwr bundle" tests="12" failures="0">`) || !strings.Contains(got, `<testcase name="d/schedule/3/envoy/rds/billing---40.yaml" classname="gwr bundle"/>`) || strings.Contains(got, digest) {
		t.Errorf("exit code %d, %s", exit, got)
	}
	changeManifest(t, "d", func(m *bundle.Manifest) { m.Partial, m.Bundle = true, "" })
	if exit, got := gwrBundle(t, append(args, "text", "-o", "d2")...); exit != exitOK || !strings.HasPrefix(got, "0 errors, 0 warnings in 12 files (gateway: main; environment: prod; partial; revision: "+testRevision+"; digest: sha256:") {
		t.Errorf("exit code %d, %s", exit, got)
	}
	write(t, "d/x", "")
	if exit, got := gwrBundle(t, append(args, "json", "-o", "e")...); exit != exitFindings || strings.Contains(got, "digest") || !strings.Contains(got, `"code": "BUNDLE_UNLISTED_FILE"`) || !strings.Contains(got, `"files": 13`) {
		t.Errorf("exit code %d, %s", exit, got)
	}
	if exit, got := gwrBundle(t, append(args, "junit", "-o", "f")...); exit != exitFindings || !strings.Contains(got, `tests="13" failures="1"`) {
		t.Errorf("exit code %d, %s", exit, got)
	}
}

// A manifest longer than any program reads is refused.
func TestBundleLongManifest(t *testing.T) {
	billingBundle(t)
	changeManifest(t, "d", func(m *bundle.Manifest) { m.Services[0].Image += strings.Repeat("x", bundle.MaxManifest) })
	want := "d/bundle.json:1:1: error BUNDLE_FORMAT the manifest has more than 16 MiB\n1 error, 0 warnings in 12 files\n"
	if exit, got := gwrBundle(t, "d", "--revision", testRevision, "-o", "out"); exit != exitFindings || got != want {
		t.Errorf("exit code %d, got %.300s", exit, got)
	}

	// The revision counts as well.
	length := bundle.MaxManifest - len(`"revision":"",`) - len(testRevision)
	changeManifest(t, "d", func(m *bundle.Manifest) {
		m.Services[0].Image = strings.Repeat("x", len(m.Services[0].Image)-(len(m.Encode())-length))
	})
	if exit, got := gwrBundle(t, "d", "--revision", testRevision, "-o", "at-the-limit"); exit != exitOK {
		t.Errorf("exit code %d, got %.300s", exit, got)
	}
	l, err := ocilayout.Open("at-the-limit")
	if err != nil {
		t.Fatal(err)
	}
	if p, err := l.Bundle("", bundle.MaxBytes, bundle.MaxFiles); err != nil || len(p.Config) != bundle.MaxManifest {
		t.Error(err)
	}
	changeManifest(t, "d", func(m *bundle.Manifest) { m.Services[0].Image += "x" })
	want = "d/bundle.json:1:1: error BUNDLE_FORMAT the manifest with its revision has more than 16 MiB\n1 error, 0 warnings in 12 files\n"
	if exit, got := gwrBundle(t, "d", "--revision", testRevision, "-o", "out"); exit != exitFindings || got != want || exists("out") {
		t.Errorf("exit code %d, got %.300s", exit, got)
	}
}

// If the layout or the report cannot be written, nothing is left.
func TestBundleLeavesNothing(t *testing.T) {
	billingBundle(t)
	args := []string{"bundle", "d", "--revision", testRevision, "-o", "x/y"}
	var stderr bytes.Buffer
	if exit := run(args, strings.NewReader(""), fullWriter{}, &stderr); exit != exitUsage || stderr.String() != "gwr: no space\n" || exists("x") {
		t.Errorf("exit code %d, %q, x exists: %t", exit, stderr.String(), exists("x"))
	}
	write(t, "d/x", "")
	stderr.Reset()
	if exit := run(args, strings.NewReader(""), fullWriter{}, &stderr); exit != exitUsage || stderr.String() != "gwr: no space\n" {
		t.Errorf("with a finding: exit code %d, %q", exit, stderr.String())
	}
	remove(t, "d/x")
	stderr.Reset()
	if runtime.GOOS == "windows" {
		return // no signal ends a process there, and no mode denies writing
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
	cmd := exec.Command(binary)
	cmd.Env = append(os.Environ(), "GWR_TEST_ARGS="+strings.Join(args, "\n"))
	stderr.Reset()
	cmd.Stdout, cmd.Stderr = writer, &stderr
	err = cmd.Run()
	writer.Close()
	if cmd.ProcessState.ExitCode() != exitUsage || !strings.HasPrefix(stderr.String(), "gwr: write ") || strings.Count(stderr.String(), "\n") != 1 || exists("x") {
		t.Errorf("%v, stderr %q, x exists: %t", err, stderr.String(), exists("x"))
	}
	if os.Geteuid() == 0 {
		return
	}
	if err := os.Mkdir("ro", 0o555); err != nil {
		t.Fatal(err)
	}
	if exit, got := gwrBundle(t, "d", "--revision", testRevision, "-o", "ro/x"); exit != exitUsage || got != "gwr: cannot write ro/x/oci-layout: permission denied" {
		t.Errorf("exit code %d, got %s", exit, got)
	}
}
