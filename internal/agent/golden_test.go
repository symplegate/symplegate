package agent

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/agent/apply"
	"github.com/symplegate/symplegate/internal/agent/source"
	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/bundle/ocilayout"
)

// TestGoldenBundles applies the bundle of every release in every time slice, and
// compares each file with what the agent of that release wrote (spec 004,
// acceptance criterion 25). scripts/golden-bundle.sh makes the files of a new
// release, whose name is then in SPG_NEW_GOLDEN.
func TestGoldenBundles(t *testing.T) {
	releases, err := filepath.Glob("../../testdata/bundles/*")
	if err != nil || len(releases) < 2 {
		t.Fatalf("no bundles: %v", err)
	}
	for _, release := range releases {
		if filepath.Base(release) == "source" {
			continue
		}
		dir, err := filepath.Abs(release)
		if err != nil {
			t.Fatal(err)
		}
		isNew := filepath.Base(dir) == os.Getenv("SPG_NEW_GOLDEN")
		l, err := ocilayout.Open(filepath.Join(dir, "layout"))
		if err != nil {
			t.Fatal(err)
		}
		b, err := l.Bundle("prod", bundle.MaxBytes, bundle.MaxFiles)
		if err != nil {
			t.Fatal(err)
		}
		m, problems := bundle.Read(b.Config)
		if len(problems) > 0 {
			t.Fatal(problems)
		}
		if dirs, err := filepath.Glob(filepath.Join(dir, "slice-*")); !isNew && len(dirs) != len(m.Slices()) {
			t.Errorf("%s has the files of %d slices, and its bundle has %d, %v", filepath.Base(dir), len(dirs), len(m.Slices()), err)
		}
		for slice, from := range m.Slices() {
			name := "slice-" + strconv.Itoa(slice)
			t.Run(filepath.Base(dir)+"/"+name, func(t *testing.T) {
				var got map[string][]byte
				inPod(t, func(p *pod) {
					p.config["bundle"] = map[string]any{"layout": filepath.Join(dir, "layout")}
					p.config["registry"] = map[string]any{"allowedSources": []any{"registry.internal/gateway"}}
					p.config["secretStore"] = map[string]any{"type": "file", "pathPrefix": filepath.Join(dir, "credentials")}
					// The agent looks only whether the sockets of the services are there.
					sockets := p.root + source.Sockets
					if err := os.MkdirAll(sockets, 0o700); err != nil {
						t.Fatal(err)
					}
					for _, s := range m.Services {
						socket(t, filepath.Join(sockets, s.Name+".sock"))
					}
					time.Sleep(time.Until(from))
					p.start()
					p.wait(2 * time.Second)
					p.reported()
					p.ready(true)
					p.envoyStarts()
					p.wait(2 * time.Second)
					p.synced(b.Digest(), slice, true)
					got = map[string][]byte{}
					for _, volume := range []string{apply.Generated, apply.Data} {
						maps.Copy(got, tree(t, p.root, volume))
					}
					delete(got, apply.Generated[1:]+"/bootstrap.yaml") // it comes from the workload
				})
				if t.Failed() {
					return
				}
				if isNew {
					for path, data := range got {
						file := filepath.Join(dir, name, path)
						if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(file, data, 0o644); err != nil {
							t.Fatal(err)
						}
					}
					return
				}
				want := tree(t, filepath.Join(dir, name), "")
				for path := range want {
					if _, ok := got[path]; !ok {
						t.Errorf("the agent does not write %s", path)
					}
				}
				for _, path := range slices.Sorted(maps.Keys(got)) {
					if data, ok := want[path]; !ok || !bytes.Equal(got[path], data) {
						t.Errorf("%s is not as the agent of the release wrote it:\n%s", path, got[path])
					}
				}
			})
		}
	}
}
