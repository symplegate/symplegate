//go:build unix

package release_test

import (
	"archive/tar"
	"compress/gzip"
	"debug/elf"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// blob is the path of a file in an OCI image layout.
func blob(d digest.Digest) string { return "blobs/sha256/" + d.Encoded() }

// fetch reads a JSON document of an OCI image layout.
func fetch(t *testing.T, layout string, d digest.Digest, into any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(layout, blob(d)))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatal(err)
	}
}

// file is an entry of an archive.
type file struct {
	mode int64
	text string
	date time.Time
}

// unpack reads a tar.gz file and gives the digest of the tar file in it, too.
func unpack(t *testing.T, path string) (map[string]file, digest.Digest) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	files, sum := map[string]file{}, digest.Canonical.Digester()
	all := io.TeeReader(z, sum.Hash())
	for r := tar.NewReader(all); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			if _, err := io.Copy(io.Discard, all); err != nil {
				t.Fatal(err)
			}
			return files, sum.Digest()
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Errorf("%s belongs to somebody: %+v", h.Name, h)
		}
		text, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		files[h.Name] = file{h.Mode, string(text), h.ModTime}
	}
}

// healthy waits until the health check of a container succeeds (spec 016,
// criterion 14).
func healthy(t *testing.T, r *repository, id string) {
	t.Helper()
	var health string
	for range 50 {
		if health = r.run("docker", "inspect", "--format", "{{json .State.Health}}", id); strings.Contains(health, `"Status":"healthy"`) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Errorf("the container is not healthy: %s", health)
}

// TestImages publishes the images of the agent and of both validators
// (criterion 8), and runs them.
func TestImages(t *testing.T) {
	oras := os.Getenv("ORAS")
	r, reg := clone(t), newRegistry(t)
	reg.denials.Store(1) // of the two manifests of the first image, as ghcr.io did for a new package
	arch := r.run("docker", "version", "--format", "{{.Server.Arch}}")
	for _, tt := range []struct {
		tag, name, path, version string
		// notice is a line of THIRD_PARTY_NOTICES.
		notice string
		check  func(t *testing.T, image string)
	}{
		{"v0.1.0", "spg-agent", "spg-agent", "0.1.0", "golang.org/x/crypto/x509roots/fallback v", func(t *testing.T, image string) {
			if got := r.run("docker", "run", "--pull", "never", "--rm", "--read-only", "--network", "none", "--user", "65532", image, "--version"); got != "spg-agent v0.1.0" {
				t.Errorf("the agent prints %q", got)
			}
			// The test of the root certificates, in a file system without any.
			test := filepath.Join(t.TempDir(), "agent.test")
			build := *r
			build.env = []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=" + arch}
			build.run("go", "test", "-c", "-o", test, "./cmd/spg-agent")
			out := r.run("docker", "run", "--pull", "never", "--rm", "--read-only", "--network", "none", "-e", "SPG_NO_CERTIFICATES=1",
				"-v", test+":/agent.test:ro", "--entrypoint", "/agent.test", image, "-test.run=^TestRoots$", "-test.v")
			if !strings.Contains(out, "--- PASS: TestRoots") {
				t.Errorf("TestRoots did not run in the image: %s", out)
			}
		}},
		{"validators/spg-oas-validation/v1.0.0", "spg-oas-validation", "validators/spg-oas-validation", "1.0.0", "github.com/getkin/kin-openapi", func(t *testing.T, image string) {
			id := r.run("docker", "run", "--pull", "never", "-d", "--read-only", "--network", "none", "--user", "65532", "--tmpfs", "/var/run/spg/proc:mode=1777", "--health-interval", "1s",
				"-e", "SPG_PROC_SERVICE=oas", "-e", "SPG_PROC_LISTEN=127.0.0.1:9000", "-e", "SPG_PROC_MEMORY_LIMIT=268435456", image)
			t.Cleanup(func() { r.run("docker", "rm", "-f", id) })
			var out string
			for range 50 {
				if out = r.run("docker", "logs", id); strings.Contains(out, "the service started") {
					break
				}
				time.Sleep(200 * time.Millisecond)
			}
			if !strings.Contains(out, `"version":"1.0.0"`) {
				t.Errorf("the validator logs %s", out)
			}
			healthy(t, r, id)
		}},
		{"validators/spg-wsdl-validation/v1.0.0", "spg-wsdl-validation", "validators/spg-wsdl-validation", "1.0.0", "internal/wsdl/envelope11.xsd", func(t *testing.T, image string) {
			id := r.run("docker", "run", "--pull", "never", "-d", "--read-only", "--network", "none", "--user", "65532", "--tmpfs", "/var/run/spg/proc:mode=1777", "--health-interval", "1s",
				"-e", "SPG_PROC_SERVICE=wsdl", "-e", "SPG_PROC_LISTEN=127.0.0.1:9000", "-e", "SPG_PROC_MEMORY_LIMIT=268435456", image)
			t.Cleanup(func() { r.run("docker", "rm", "-f", id) })
			var out string
			for range 50 {
				if out = r.run("docker", "logs", id); strings.Contains(out, "the service started") {
					break
				}
				time.Sleep(200 * time.Millisecond)
			}
			if !strings.Contains(out, `"version":"1.0.0"`) {
				t.Errorf("the validator logs %s", out)
			}
			healthy(t, r, id)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r.git("tag", tt.tag)
			image, d, err := r.release(tt.tag, reg.host)
			if err != nil {
				t.Fatal(err)
			}
			repository := reg.repository(tt.path)
			if image != repository+":"+tt.version {
				t.Errorf("the image is %s", image)
			}
			layout := filepath.Join(t.TempDir(), "layout")
			r.run(oras, "cp", repository+"@"+d, "--to-oci-layout", layout)

			var index ocispec.Index
			fetch(t, layout, digest.Digest(d), &index)
			names := map[string]string{
				ocispec.AnnotationSource: "https://github.com/symplegate/symplegate", ocispec.AnnotationVersion: tt.version, ocispec.AnnotationRevision: r.git("rev-parse", "HEAD"),
			}
			for k, want := range names {
				if got := index.Annotations[k]; got != want {
					t.Errorf("the index has %s %q, want %q", k, got, want)
				}
			}
			var systems []string
			manifests := map[string]ocispec.Manifest{}
			for _, m := range index.Manifests {
				systems = append(systems, m.Platform.OS+"/"+m.Platform.Architecture)
				var manifest ocispec.Manifest
				fetch(t, layout, m.Digest, &manifest)
				manifests[m.Platform.Architecture] = manifest
				var config ocispec.Image
				fetch(t, layout, manifest.Config.Digest, &config)
				if config.Architecture != m.Platform.Architecture || config.OS != "linux" || !config.Created.Equal(r.committed()) ||
					!reflect.DeepEqual(config.Config.Entrypoint, []string{"/" + tt.name}) || !reflect.DeepEqual(config.Config.Labels, names) {
					t.Errorf("the image for %s has the configuration %+v", m.Platform.Architecture, config)
				}
				// Docker's addition to the configuration of an OCI image.
				var docker struct {
					Config struct{ Healthcheck struct{ Test []string } } `json:"config"`
				}
				fetch(t, layout, manifest.Config.Digest, &docker)
				if got, want := docker.Config.Healthcheck.Test, []string{"CMD", "/" + tt.name, "--probe"}; !slices.Equal(got, want) {
					t.Errorf("the image for %s has the health check %q, want %q", m.Platform.Architecture, got, want)
				}
				if len(manifest.Layers) != 1 {
					t.Fatalf("the image for %s has %d layers", m.Platform.Architecture, len(manifest.Layers))
				}
				files, sum := unpack(t, filepath.Join(layout, blob(manifest.Layers[0].Digest)))
				if !slices.Equal(config.RootFS.DiffIDs, []digest.Digest{sum}) {
					t.Errorf("the image for %s states the layer %v, want %s", m.Platform.Architecture, config.RootFS.DiffIDs, sum)
				}
				binary, err := elf.NewFile(strings.NewReader(files[tt.name].text))
				if err != nil {
					t.Fatal(err)
				}
				if want := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}[m.Platform.Architecture]; binary.Machine != want {
					t.Errorf("the image for %s holds a binary for %s", m.Platform.Architecture, binary.Machine)
				}
				modes := map[string]int64{}
				for name, f := range files {
					modes[name] = f.mode
					if !f.date.Equal(r.committed()) {
						t.Errorf("%s has the date %s", name, f.date)
					}
				}
				if want := map[string]int64{tt.name: 0o755, "licenses/": 0o755, "licenses/LICENSE": 0o644, "licenses/NOTICE": 0o644, "licenses/THIRD_PARTY_NOTICES": 0o644}; !reflect.DeepEqual(modes, want) {
					t.Errorf("the image for %s holds %v, want %v", m.Platform.Architecture, modes, want)
				}
				if tt.name == "spg-agent" { // whoever builds it at the tag gets this file
					agent, build := filepath.Join(t.TempDir(), "agent"), *r
					build.env = []string{"GOOS=linux", "GOARCH=" + m.Platform.Architecture}
					build.run("sh", "scripts/build.sh", agent, "./cmd/spg-agent")
					if r.read(agent) != files[tt.name].text {
						t.Errorf("the agent for %s is not what scripts/build.sh writes", m.Platform.Architecture)
					}
				}
				if got := files["licenses/LICENSE"].text; got != r.read("LICENSE") {
					t.Errorf("the image has another LICENSE")
				}
				if got := files["licenses/THIRD_PARTY_NOTICES"].text; !strings.Contains(got, tt.notice) {
					t.Errorf("THIRD_PARTY_NOTICES lacks %q", tt.notice)
				} else if amd64 := m.Platform.Architecture == "amd64"; strings.Contains(got, "Lucent Technologies") != amd64 {
					t.Errorf("THIRD_PARTY_NOTICES for %s holds the license of Lucent: %v", m.Platform.Architecture, !amd64) // in assembly for amd64 only
				}
			}
			if !reflect.DeepEqual(systems, []string{"linux/amd64", "linux/arm64"}) {
				t.Errorf("the index holds %v", systems)
			}

			// Docker Desktop does not pull from a port of the machine, so the image for
			// this system goes to Docker as a file.
			loaded := "spg-release-test/" + tt.name + ":" + strings.TrimPrefix(reg.host, "localhost:") // of this run only
			manifest := manifests[arch]
			about, err := json.Marshal([]map[string]any{{"RepoTags": []string{loaded}, "Config": blob(manifest.Config.Digest), "Layers": []string{blob(manifest.Layers[0].Digest)}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(layout, "manifest.json"), about, 0o600); err != nil {
				t.Fatal(err)
			}
			archive := filepath.Join(t.TempDir(), "image.tar")
			r.run("tar", "-cf", archive, "-C", layout, "manifest.json", "blobs")
			r.run("docker", "load", "--quiet", "-i", archive)
			t.Cleanup(func() { r.run("docker", "rmi", "--force", loaded) })
			tt.check(t, loaded)
		})
	}
}
