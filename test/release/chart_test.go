//go:build unix

package release_test

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
)

// chartManifest is what the test reads of the manifest of a chart.
type chartManifest struct {
	Config, Layers any
	Annotations    map[string]string
}

// chart fetches the manifest and the config of a chart, and the digest of its
// archive. A name of the archive, which only oras writes, is left out.
func (r *repository) chart(reference string) (m chartManifest, config map[string]any, archive digest.Digest) {
	r.Helper()
	oras := os.Getenv("ORAS")
	var layers struct {
		Layers []struct{ Digest digest.Digest }
	}
	text := []byte(r.run(oras, "manifest", "fetch", reference))
	if err := errors.Join(json.Unmarshal(text, &m), json.Unmarshal(text, &layers)); err != nil || len(layers.Layers) != 1 {
		r.Fatalf("the manifest is %s, %v", text, err)
	}
	delete(m.Layers.([]any)[0].(map[string]any), "annotations")
	if err := json.Unmarshal([]byte(r.run(oras, "manifest", "fetch-config", reference)), &config); err != nil {
		r.Fatal(err)
	}
	return m, config, layers.Layers[0].Digest
}

// TestChart publishes the reference Helm chart (spec 016, criterion 5).
func TestChart(t *testing.T) {
	oras, helm4 := os.Getenv("ORAS"), os.Getenv("HELM4")
	for _, name := range []string{"HELM_CACHE_HOME", "HELM_CONFIG_HOME", "HELM_DATA_HOME"} {
		t.Setenv(name, t.TempDir())
	}
	const dir, tag = "deploy/helm/symplegate", "chart/v0.1.0"
	r, reg := clone(t), newRegistry(t)
	repository := reg.repository("charts/symplegate")
	r.git("tag", tag)
	image, pinned, err := r.release(tag, reg.host)
	if err != nil {
		t.Fatal(err)
	}
	if image != repository+":0.1.0" {
		t.Errorf("the chart is %s", image)
	}
	if got := r.run(oras, "resolve", image); got != pinned {
		t.Errorf("the registry has %s under the tag, and the script prints %s", got, pinned)
	}
	manifest, config, archive := r.chart(image)
	if want := map[string]string{
		"org.opencontainers.image.created":  r.committed().Format(time.RFC3339),
		"org.opencontainers.image.source":   "https://github.com/symplegate/symplegate",
		"org.opencontainers.image.version":  "0.1.0",
		"org.opencontainers.image.revision": r.git("rev-parse", "HEAD"),
	}; !reflect.DeepEqual(manifest.Annotations, want) {
		t.Errorf("the annotations are %v, want %v", manifest.Annotations, want)
	}

	// The archive holds the files of the chart, with the date of the commit.
	file := filepath.Join(t.TempDir(), "symplegate-0.1.0.tgz")
	r.run(oras, "blob", "fetch", repository+"@"+string(archive), "--output", file)
	want := map[string]string{}
	for _, name := range strings.Fields(r.git("ls-files", dir)) {
		want["symplegate"+strings.TrimPrefix(name, dir)] = r.read(name)
	}
	for _, name := range []string{"LICENSE", "NOTICE"} { // copies of those of the repository
		want["symplegate/"+name] = r.read(name)
	}
	got := r.unpack(file)
	if v := got["symplegate/Chart.yaml"]; !strings.Contains(v, "\nversion: 0.1.0\n") {
		t.Errorf("Chart.yaml is\n%s", v)
	}
	delete(got, "symplegate/Chart.yaml") // Helm writes it anew, with the version
	delete(want, "symplegate/Chart.yaml")
	if len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("the archive holds\n%q\nwant\n%q", got, want)
	}

	// helm push writes the same config and the same layer.
	r.run(helm4, "push", file, "oci://"+reg.repository("pushed"), "--plain-http")
	pushed, pushedConfig, _ := r.chart(reg.repository("pushed/symplegate:0.1.0"))
	if !reflect.DeepEqual(manifest.Layers, pushed.Layers) {
		t.Errorf("the layers are %v, and those of helm push %v", manifest.Layers, pushed.Layers)
	}
	if config["version"] != "0.1.0" || !reflect.DeepEqual(config, pushedConfig) {
		t.Errorf("the config is %v, and that of helm push %v", config, pushedConfig)
	}
	if a, b := manifest.Config.(map[string]any)["mediaType"], pushed.Config.(map[string]any)["mediaType"]; a != b {
		t.Errorf("the config has the type %v, and that of helm push %v", a, b)
	}

	for _, helm := range []string{"HELM3", "HELM4"} {
		t.Run(helm, func(t *testing.T) {
			render := func(chart ...string) string {
				out, err := r.output(os.Getenv(helm), append([]string{"template", "gateway", "--kube-version", "1.37.0",
					"-f", "testdata/workload/example/prod.helm-values.yaml"}, chart...)...)
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			want := render(dir)
			if !strings.Contains(want, "kind: Deployment") {
				t.Fatalf("the chart gives\n%s", want)
			}
			if got := render("oci://"+repository, "--version", "0.1.0", "--plain-http"); got != want {
				t.Errorf("by version it gives\n%s\nwant\n%s", got, want)
			}
			if got := render("oci://"+repository+"@"+pinned, "--plain-http"); got != want {
				t.Errorf("by digest it gives\n%s\nwant\n%s", got, want)
			}
		})
	}
	t.Run("again", func(t *testing.T) {
		if err := os.Symlink(helm4, filepath.Join(r.dir, "helm.link")); err != nil {
			t.Fatal(err)
		}
		relative := *r
		relative.env = []string{"HELM4=./helm.link"}
		before := reg.writes.Load()
		if _, again, err := relative.release(tag, reg.host); err != nil || again != pinned {
			t.Errorf("the second run gives %s, %v, and the first %s", again, err, pinned)
		}
		if n := reg.writes.Load() - before; n > 0 {
			t.Errorf("the second run changes the registry with %d requests", n)
		}
	})
	t.Run("another digest under the tag", func(t *testing.T) {
		r.git("tag", "chart/v0.1.1")
		r.run(oras, "tag", image, "0.1.1")
		before := reg.writes.Load()
		if _, d, err := r.release("chart/v0.1.1", reg.host); err == nil || !strings.Contains(err.Error(), "exists with the digest "+pinned) {
			t.Errorf("the script gives %s, %v", d, err)
		}
		if n := reg.writes.Load() - before; n > 0 {
			t.Errorf("it changes the registry with %d requests", n)
		}
	})
	t.Run("a candidate", func(t *testing.T) {
		r.git("tag", "chart/v0.2.0-rc.1")
		image, _, err := r.release("chart/v0.2.0-rc.1", reg.host)
		if err != nil {
			t.Fatal(err)
		}
		if image != repository+":0.2.0-rc.1" {
			t.Errorf("the chart is %s", image)
		}
		if out := r.run(helm4, "show", "chart", "oci://"+repository, "--version", "0.2.0-rc.1", "--plain-http"); !strings.Contains(out, "version: 0.2.0-rc.1") {
			t.Errorf("Chart.yaml is\n%s", out)
		}
	})
	t.Run("Helm 3", func(t *testing.T) {
		old := *r
		old.env = []string{"HELM4=" + os.Getenv("HELM3")}
		if out, err := old.try("sh", "scripts/release-chart.sh", "0.1.0", filepath.Join(t.TempDir(), "layout")); err == nil || !strings.Contains(out, "the chart needs Helm 4") {
			t.Errorf("%v\n%s", err, out)
		}
	})
}

// unpack reads the files of a .tar.gz file, each of which has the date of the
// commit.
func (r *repository) unpack(path string) map[string]string {
	r.Helper()
	f, err := os.Open(path)
	if err != nil {
		r.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		r.Fatal(err)
	}
	files := map[string]string{}
	for archive := tar.NewReader(z); ; {
		h, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return files
		}
		if err != nil {
			r.Fatal(err)
		}
		if !h.ModTime.Equal(r.committed()) {
			r.Errorf("%s has the date %v", h.Name, h.ModTime)
		}
		content, err := io.ReadAll(archive)
		if err != nil {
			r.Fatal(err)
		}
		files[h.Name] = string(content)
	}
}
