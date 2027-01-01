//go:build unix

package release_test

import (
	"debug/buildinfo"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// archives checks what release-spg.sh has written for the tag v0.1.0 (criterion
// 7).
func archives(t *testing.T, r *repository, out string) {
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	systems := []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"}
	want := []string{"checksums.txt"}
	for _, s := range systems {
		want = append(want, "spg_0.1.0_"+s+".tar.gz")
	}
	if !slices.Equal(names, want) {
		t.Fatalf("the script writes %q, want %q", names, want)
	}
	if got := r.run("sh", "-c", `cd "$1" && sha256sum -c checksums.txt`, "sh", out); strings.Count(got, ": OK") != len(systems) {
		t.Errorf("sha256sum -c says %s", got)
	}

	for _, system := range systems {
		files, _ := unpack(t, filepath.Join(out, "spg_0.1.0_"+system+".tar.gz"))
		modes := map[string]int64{}
		for name, f := range files {
			modes[name] = f.mode
			if !f.date.Equal(r.committed()) {
				t.Errorf("%s in the archive for %s has the date %s", name, system, f.date)
			}
		}
		if want := map[string]int64{"spg": 0o755, "LICENSE": 0o644, "NOTICE": 0o644, "THIRD_PARTY_NOTICES": 0o644}; !reflect.DeepEqual(modes, want) {
			t.Errorf("the archive for %s holds %v, want %v", system, modes, want)
			continue
		}
		for _, name := range []string{"LICENSE", "NOTICE"} {
			if files[name].text != r.read(name) {
				t.Errorf("the archive for %s has another %s", system, name)
			}
		}
		for _, notice := range []string{"Go 1.", "github.com/spf13/pflag v", "github.com/santhosh-tekuri/jsonschema/v6 v"} {
			if !strings.Contains(files["THIRD_PARTY_NOTICES"].text, notice) {
				t.Errorf("the THIRD_PARTY_NOTICES for %s lack %q", system, notice)
			}
		}
		// Assembly for amd64 only is under the license of Lucent.
		if amd64 := strings.HasSuffix(system, "_amd64"); strings.Contains(files["THIRD_PARTY_NOTICES"].text, "Lucent Technologies") != amd64 {
			t.Errorf("the THIRD_PARTY_NOTICES for %s hold the license of Lucent: %v", system, !amd64)
		}
		info, err := buildinfo.Read(strings.NewReader(files["spg"].text))
		if err != nil {
			t.Fatal(err)
		}
		of := map[string]string{}
		for _, s := range info.Settings {
			of[s.Key] = s.Value
		}
		if got := of["GOOS"] + "_" + of["GOARCH"]; got != system || info.Main.Version != "v0.1.0" || of["CGO_ENABLED"] != "0" {
			t.Errorf("the archive for %s holds spg %s for %s, with CGO_ENABLED=%s", system, info.Main.Version, got, of["CGO_ENABLED"])
		}
		if system == runtime.GOOS+"_"+runtime.GOARCH {
			spg := filepath.Join(t.TempDir(), "spg")
			if err := os.WriteFile(spg, []byte(files["spg"].text), 0o755); err != nil {
				t.Fatal(err)
			}
			if got := r.run(spg, "--version"); got != "spg v0.1.0" {
				t.Errorf("spg --version prints %q", got)
			}
		}
	}
}

// TestVersionOfAnotherModule takes a tag that Go does not use as the version of
// the module, because its path does not end in /v2.
func TestVersionOfAnotherModule(t *testing.T) {
	r := clone(t)
	r.git("tag", "v2.0.0")
	if text, err := r.try("sh", "scripts/release-spg.sh", "v2.0.0", t.TempDir()); err == nil || !strings.Contains(text, "the spg built at v2.0.0 calls itself v0.0.0-") {
		t.Errorf("%v\n%s", err, text)
	}
}
