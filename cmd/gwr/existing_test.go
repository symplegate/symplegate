package main

// Tests of gwr push --existing. testdata/push/existing.txt holds what each run
// reports and which requests it sends; GWR_UPDATE_GOLDEN=1 rewrites it.

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/bundle/ocilayout"
	"github.com/andreaseri/gatewright/internal/bundle/sign"
	"github.com/andreaseri/gatewright/internal/bundle/sign/signtest"
	"github.com/andreaseri/gatewright/internal/registry"
	"github.com/andreaseri/gatewright/internal/registry/registrytest"
)

const manifestType = "application/vnd.oci.image.manifest.v1+json"

// environment returns an Environment with a signer for each key and the given
// text below verify.
func environment(t *testing.T, name, verify string, signers map[string]signtest.Key) string {
	t.Helper()
	text := "apiVersion: gatewright.org/v1alpha1\nkind: Environment\nmetadata: { name: " + name + " }\nspec:\n  secretStore: { type: file, pathPrefix: /secrets }\n  trust:\n    signers:\n"
	for _, s := range []string{"cosign", "old"} {
		if k, ok := signers[s]; ok {
			text += "      - name: " + s + "\n        publicKey: |\n          " + strings.ReplaceAll(strings.TrimSpace(k.Public(t)), "\n", "\n          ") + "\n"
		}
	}
	return text + "    verify:\n      " + verify + "\n"
}

// existing is a registry with a bundle under its immutable tag, while prod has
// another one, and the platform in prod.yaml, which trusts key.
type existing struct {
	*pusher
	key    signtest.Key
	digest string
	signed int
}

func newExisting(t *testing.T) *existing {
	t.Helper()
	x := &existing{pusher: newPusher(t), key: signtest.NewKey(t)}
	x.registry.Put(pushName, "prod", ocilayout.ManifestType, []byte("{}"))
	x.has(t, "core/prod", pushTag, nil)
	x.trust(t, "bundle: { signers: [cosign] }")
	return x
}

func (x *existing) trust(t *testing.T, verify string) {
	t.Helper()
	write(t, "prod.yaml", environment(t, "prod", verify, map[string]signtest.Key{"cosign": x.key}))
}

// has puts a bundle under a tag.
func (x *existing) has(t *testing.T, from, tag string, change func(*bundle.Manifest)) {
	t.Helper()
	x.put(x.bundle(t, "bundle", from, change), tag)
}

func (x *existing) put(b *ocilayout.Packed, tag string) {
	x.registry.PutBlob(pushName, b.Config)
	x.registry.PutBlob(pushName, b.Layer)
	x.registry.Put(pushName, tag, ocilayout.ManifestType, b.Manifest)
	x.digest = b.Digest()
}

// config puts a bundle there whose manifest is not what gwr writes.
func (x *existing) config(t *testing.T, change func(string) string) {
	t.Helper()
	x.pusher.config(t, change)
	l, err := ocilayout.Open("bundle")
	if err != nil {
		t.Fatal(err)
	}
	b, err := l.Bundle("", bundle.MaxBytes, bundle.MaxFiles)
	if err != nil {
		t.Fatal(err)
	}
	x.put(b, pushTag)
}

// artifact changes the OCI manifest of the bundle, signs it and puts it there.
func (x *existing) artifact(t *testing.T, old, changed string) {
	t.Helper()
	b := x.bundle(t, "bundle", "core/prod", nil)
	text := strings.Replace(string(b.Manifest), old, changed, 1)
	if text == string(b.Manifest) {
		t.Fatalf("no %s in %s", old, text)
	}
	x.registry.Put(pushName, pushTag, ocilayout.ManifestType, []byte(text))
	x.digest = registry.Digest([]byte(text))
	x.sign(t)
}

// attach adds a Sigstore bundle as a signature, newer than those before.
func (x *existing) attach(data string) {
	x.signed++
	x.registry.PutBlob(pushName, []byte(data))
	x.registry.Put(pushName, "", manifestType, []byte(signtest.Manifest(x.digest, data, fmt.Sprintf("2027-06-01T00:00:%02dZ", x.signed))))
}

func (x *existing) sign(t *testing.T) { x.attach(x.key.Sign(t, x.digest)) }

// without answers in the place of the referrers API.
func (x *existing) without(status int, code string) {
	x.answer(func(w http.ResponseWriter, q *http.Request, _ int) bool {
		if !strings.Contains(q.URL.Path, "/referrers/") {
			return false
		}
		registrytest.Fail(w, status, code)
		return true
	})
}

const other = "sha256:00000000000000000000000000000000000000000000000000000000000000aa"

const keyless = `apiVersion: gatewright.org/v1alpha1
kind: Environment
metadata: { name: prod }
spec:
  secretStore: { type: file, pathPrefix: /secrets }
  trust:
    signers:
      - name: github
        keyless: { issuer: https://token.example, subject: ci, trustedRoot: root.json }
    verify:
      bundle: { signers: [github] }
`

const trustedRoot = `{"mediaType":"application/vnd.dev.sigstore.trustedroot+json;version=0.1","certificateAuthorities":[{}]}`

var existingCases = []struct {
	name  string
	setup func(t *testing.T, x *existing)
	args  []string
}{
	// Modes and signatures.
	{"signed", func(t *testing.T, x *existing) { x.sign(t) }, nil},
	{"signed-json", func(t *testing.T, x *existing) { x.sign(t) }, []string{"--format", "json"}},
	{"without-the-referrers-api", func(t *testing.T, x *existing) {
		data := x.key.Sign(t, x.digest)
		m := []byte(signtest.Manifest(x.digest, data, ""))
		x.registry.PutBlob(pushName, []byte(data))
		x.registry.Put(pushName, "", manifestType, m)
		x.registry.Put(pushName, strings.Replace(x.digest, ":", "-", 1), "application/vnd.oci.image.index.v1+json",
			fmt.Appendf(nil, `{"schemaVersion":2,"manifests":[{"mediaType":%q,"digest":%q,"size":%d,"artifactType":%q}]}`, manifestType, registry.Digest(m), len(m), sign.BundleType))
		x.without(http.StatusNotFound, "NOT_FOUND")
	}, nil},
	{"unsigned", func(*testing.T, *existing) {}, nil},
	{"signed-with-another-key", func(t *testing.T, x *existing) { x.attach(signtest.NewKey(t).Sign(t, x.digest)) }, nil},
	{"signature-of-another-bundle", func(t *testing.T, x *existing) { x.attach(x.key.Sign(t, other)) }, nil},
	{"unsigned-junit", func(*testing.T, *existing) {}, []string{"--format", "junit"}},
	{"signed-by-two", func(t *testing.T, x *existing) {
		x.sign(t)
		x.attach(signtest.NewKey(t).Sign(t, x.digest))
	}, nil},
	{"rotation", func(t *testing.T, x *existing) {
		x.sign(t)
		write(t, "prod.yaml", environment(t, "prod", "bundle: { signers: [cosign, old] }", map[string]signtest.Key{"cosign": signtest.NewKey(t), "old": x.key}))
	}, nil},
	{"signer-that-is-not-listed", func(t *testing.T, x *existing) {
		x.sign(t)
		write(t, "prod.yaml", environment(t, "prod", "bundle: { signers: [cosign] }", map[string]signtest.Key{"cosign": signtest.NewKey(t), "old": x.key}))
	}, nil},
	{"warn-signed", func(t *testing.T, x *existing) { x.sign(t); x.trust(t, "bundle: { signers: [cosign], mode: warn }") }, nil},
	{"warn-unsigned", func(t *testing.T, x *existing) { x.trust(t, "bundle: { signers: [cosign], mode: warn }") }, nil},
	{"warn-signed-with-another-key", func(t *testing.T, x *existing) {
		x.attach(signtest.NewKey(t).Sign(t, x.digest))
		x.trust(t, "bundle: { signers: [cosign], mode: warn }")
	}, nil},
	{"warn-signature-of-another-bundle", func(t *testing.T, x *existing) {
		x.attach(x.key.Sign(t, other))
		x.trust(t, "bundle: { signers: [cosign], mode: warn }")
	}, []string{"--format", "json"}},
	{"off", func(t *testing.T, x *existing) { x.trust(t, "bundle: { signers: [cosign], mode: off }") }, nil},
	{"no-class", func(t *testing.T, x *existing) { x.trust(t, "image: { signers: [cosign], mode: off }") }, nil},
	{"no-trust", func(t *testing.T, x *existing) {
		x.has(t, "core/prod", pushTag, func(m *bundle.Manifest) { m.Signature.Required = true })
		text, _, _ := strings.Cut(environment(t, "prod", "", nil), "  trust:\n")
		write(t, "prod.yaml", text)
	}, nil},
	{"keyless", func(t *testing.T, x *existing) {
		x.sign(t)
		write(t, "prod.yaml", keyless)
		write(t, "root.json", trustedRoot)
	}, nil},
	{"keyless-and-a-key", func(t *testing.T, x *existing) {
		x.sign(t)
		write(t, "prod.yaml", strings.NewReplacer("signers: [cosign]", "signers: [github, cosign]",
			"    signers:\n", "    signers:\n      - name: github\n        keyless: { issuer: https://token.example, subject: ci, trustedRoot: root.json }\n").
			Replace(environment(t, "prod", "bundle: { signers: [cosign] }", map[string]signtest.Key{"cosign": x.key})))
		write(t, "root.json", trustedRoot)
	}, nil},
	{"signatures-refused", func(t *testing.T, x *existing) { x.sign(t); x.without(http.StatusMethodNotAllowed, "UNSUPPORTED") }, nil},

	{"warn-signatures-refused", func(t *testing.T, x *existing) {
		x.sign(t)
		x.trust(t, "bundle: { signers: [cosign], mode: warn }")
		x.without(http.StatusMethodNotAllowed, "UNSUPPORTED")
	}, nil},
	{"warn-list-too-long", func(t *testing.T, x *existing) {
		x.trust(t, "bundle: { signers: [cosign], mode: warn }")
		x.registry.Put(pushName, strings.Replace(x.digest, ":", "-", 1), "application/vnd.oci.image.index.v1+json", make([]byte, 4<<20+1))
		x.without(http.StatusNotFound, "NOT_FOUND")
	}, []string{"--format", "junit"}},

	// The Environment.
	{"other-environments", func(t *testing.T, x *existing) {
		remove(t, "prod.yaml")
		write(t, "a.yaml", environment(t, "test", "bundle: { signers: [cosign] }", map[string]signtest.Key{"cosign": x.key})+"---\n"+
			environment(t, "staging", "bundle: { signers: [cosign] }", map[string]signtest.Key{"cosign": x.key}))
	}, nil},
	{"no-environment", func(t *testing.T, _ *existing) {
		remove(t, "prod.yaml")
		write(t, "a.yaml", "apiVersion: gatewright.org/v1alpha1\nkind: Policy\nmetadata: { name: prod }\nspec: { ref: cors }\n")
	}, nil},
	{"name-with-a-space", func(t *testing.T, x *existing) {
		write(t, "prod.yaml", environment(t, `"prod "`, "bundle: { signers: [cosign] }", map[string]signtest.Key{"cosign": x.key}))
	}, nil},
	{"duplicate-key-in-its-file", func(t *testing.T, x *existing) { x.trust(t, "bundle: { signers: [cosign], signers: [cosign] }") }, nil},
	{"unreadable-next-to-a-copy-without-trust", func(t *testing.T, x *existing) {
		x.trust(t, "bundle: { signers: [cosign], signers: [cosign] }")
		text, _, _ := strings.Cut(environment(t, "prod", "", nil), "  trust:\n")
		write(t, "a.yaml", text)
	}, []string{"--platform", "a.yaml"}},
	{"warning-about-another-class", func(t *testing.T, x *existing) {
		x.sign(t)
		x.trust(t, "bundle: { signers: [cosign] }\n      image: { signers: [cosign] }")
	}, nil},
	{"syntax-error-in-its-file", func(t *testing.T, x *existing) { x.trust(t, "bundle: { signers: [cosign] }\n  x: [") }, nil},
	{"misspelt-verify", func(t *testing.T, x *existing) {
		write(t, "prod.yaml", strings.Replace(environment(t, "prod", "bundle: { signers: [cosign] }", map[string]signtest.Key{"cosign": x.key}), "verify:", "verfy:", 1))
	}, nil},
	{"verify-null", func(t *testing.T, x *existing) {
		write(t, "prod.yaml", strings.Replace(environment(t, "prod", "", map[string]signtest.Key{"cosign": x.key}), "verify:", "verify: null", 1))
	}, nil},
	{"class-null", func(t *testing.T, x *existing) { x.trust(t, "bundle: null") }, nil},
	{"no-signers", func(t *testing.T, x *existing) { x.trust(t, "bundle: {}") }, nil},
	{"another-api-version", func(t *testing.T, x *existing) {
		write(t, "prod.yaml", strings.Replace(environment(t, "prod", "bundle: { signers: [cosign] }", map[string]signtest.Key{"cosign": x.key}), "v1alpha1", "v2", 1))
	}, nil},
	{"environment-twice", func(t *testing.T, x *existing) {
		text, _, _ := strings.Cut(environment(t, "prod", "", nil), "  trust:\n")
		write(t, "a.yaml", text)
	}, []string{"--platform", "a.yaml"}},
	{"mistakes-of-others", func(t *testing.T, x *existing) {
		x.sign(t)
		write(t, "platform/a.yaml", "apiVersion: gatewright.org/v1alpha1\nkind: Policy\nmetadata: { name: x }\nspec: { nonsense: 1 }\n---\n"+environment(t, "test", "bundle: {}", nil))
	}, []string{"--platform", "platform", "--source", "nope", "--source", "billing=nope/"}},

	// The bundle.
	{"no-such-tag", func(*testing.T, *existing) {}, []string{"--existing", "prod-000000000000"}},
	{"tag-of-the-environment", func(t *testing.T, x *existing) { x.has(t, "core/prod", "prod", nil) }, []string{"--existing", "prod"}},
	{"tag-of-another-environment", func(t *testing.T, x *existing) {
		x.has(t, "core/prod", pushTag, func(m *bundle.Manifest) { m.Environment = "test" })
	}, nil},
	{"tag-of-another-revision", func(t *testing.T, x *existing) {
		x.has(t, "core/prod", pushTag, func(m *bundle.Manifest) { m.Revision = strings.Repeat("ab", 20) })
	}, nil},
	{"no-bundle", func(_ *testing.T, x *existing) {
		x.registry.Put(pushName, pushTag, manifestType, []byte(signtest.Manifest(other, "x", "")))
	}, nil},
	{"two-layers", func(t *testing.T, x *existing) { x.artifact(t, `"layers":[`, `"layers":[{},`) }, nil},
	{"another-artifact-type", func(t *testing.T, x *existing) { x.artifact(t, ocilayout.BundleType, ocilayout.BundleType+"x") }, nil},
	{"another-config-type", func(t *testing.T, x *existing) { x.artifact(t, ocilayout.ConfigType, ocilayout.ConfigType+"x") }, nil},
	{"an-index", func(t *testing.T, x *existing) {
		x.artifact(t, `"mediaType":"`+ocilayout.ManifestType, `"mediaType":"application/vnd.oci.image.index.v1+json`)
	}, nil},
	{"no-manifest-of-the-bundle", func(t *testing.T, x *existing) {
		b := x.bundle(t, "bundle", "core/prod", func(m *bundle.Manifest) { m.Revision = testRevision + "00" })
		x.registry.Put(pushName, pushTag, ocilayout.ManifestType, b.Manifest)
	}, nil},
	{"partial", func(t *testing.T, x *existing) {
		x.has(t, "core/prod", pushTag, func(m *bundle.Manifest) { m.Partial = true })
	}, nil},
	{"no-revision", func(t *testing.T, x *existing) {
		x.has(t, "core/prod", pushTag, func(m *bundle.Manifest) { m.Partial, m.Revision = true, "" })
	}, nil},
	{"short-revision", func(t *testing.T, x *existing) {
		x.has(t, "core/prod", pushTag, func(m *bundle.Manifest) { m.Revision = "3f2c" })
	}, nil},
	{"environment-like-a-tag", func(t *testing.T, x *existing) {
		x.has(t, "core/prod", pushTag+"-"+testRevision, func(m *bundle.Manifest) { m.Environment = pushTag })
	}, []string{"--existing", pushTag + "-" + testRevision}},
	{"another-format-version", func(t *testing.T, x *existing) {
		x.config(t, func(s string) string { return strings.Replace(s, `"formatVersion":1`, `"formatVersion":2`, 1) })
	}, nil},
	{"of-another-gwr", func(t *testing.T, x *existing) {
		x.config(t, func(s string) string {
			return strings.Replace(strings.Replace(s, `{`, `{ "future": {},`, 1), `"agent":{"minVersion":"0.1.0"}`, `"agent":{"minVersion":"next"}`, 1)
		})
		x.sign(t)
	}, nil},
	{"another-repository", func(t *testing.T, x *existing) {
		x.has(t, "schedule/billing", pushTag, nil)
	}, nil},
}

var anyDigest = regexp.MustCompile(`sha256[:-][0-9a-f]{64}`)

// Without a valid signature, no Environment, or another tag than that of the
// bundle, nothing moves (spec 007, acceptance criteria 8 and 17; spec 005,
// criterion 7).
func TestPushExisting(t *testing.T) {
	golden, err := filepath.Abs(pushRoot + "/existing.txt")
	if err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	for _, c := range existingCases {
		t.Run(c.name, func(t *testing.T) {
			x := newExisting(t)
			c.setup(t, x)
			before := x.pusher.has("prod")
			args := append([]string{"--to", pushTo, "--platform", "prod.yaml", "--existing", pushTag}, c.args...)
			if !exists("prod.yaml") {
				args[3] = "a.yaml"
			}
			exit, text := gwrPush(t, args...)
			after := x.pusher.has("prod")
			state := "prod stays"
			switch {
			case after == x.digest && before != after:
				state = "prod moves"
			case after != before:
				t.Errorf("prod is %s", after)
			}
			if exists("push-receipt.json") != (exit == exitOK) || (state == "prod moves") != (exit == exitOK) {
				t.Errorf("exit code %d, but %s, and a receipt is there: %t", exit, state, exists("push-receipt.json"))
			}
			// The keys and the release of Go change the digests.
			fmt.Fprintf(&got, "== %s\n%s\nexit code %d, %s\n", c.name, anyDigest.ReplaceAllString(strings.TrimSuffix(text, "\n"), "<digest>"), exit, state)
			for _, r := range x.registry.Requests() {
				fmt.Fprintf(&got, "  %s\n", anyDigest.ReplaceAllString(strings.Replace(r, pushName+"/", "", 1), "<digest>"))
			}
		})
	}
	compareFile(t, golden, []byte(got.String()))
}

// The command line comes before the inputs, these before the receipt, the
// credentials and the registry, and nothing is sent.
func TestPushExistingExitCode2(t *testing.T) {
	x := newExisting(t)
	x.sign(t)
	docker := t.TempDir()
	write(t, filepath.Join(docker, "config.json"), `{"auths":{"registry.test":{"auth":"eA=="}}}`)
	t.Setenv("DOCKER_CONFIG", docker)
	write(t, "push-receipt.json/x", "")
	x.registry.Requests()
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"a layout", []string{"bundle", "--existing", pushTag, "--format", "xml"}, "gwr: unexpected argument: --existing takes the bundle from the registry that --to names"},
		{"--format", []string{"--existing", "", "--format", "xml"}, `gwr: invalid value "xml" for --format: want text, json or junit`},
		{"no --to", []string{"--existing", "", "--platform", ""}, "gwr: --to is required: name the repository"},
		{"an empty --platform", []string{"--existing", "", "--to", pushTo, "--platform", "", "--source", ""}, `gwr: invalid value "" for --platform: want a path`},
		{"an invalid --source", []string{"--existing", "", "--to", pushTo, "--platform", "nope", "--source", "=x"}, `gwr: invalid value "=x" for --source: "" is not a group path`},
		{"an empty tag", []string{"--existing", "", "--to", pushTo, "--hold"}, "gwr: invalid value for --existing: want a tag"},
		{"a digest", []string{"--existing", other, "--to", pushTo, "--hold"}, "gwr: invalid value for --existing: want a tag"},
		{"--hold", []string{"--existing", pushTag, "--to", pushTo, "--hold"}, "gwr: --hold is given with --existing"},
		{"--platform alone", []string{"bundle", "--to", pushTo, "--platform", "prod.yaml", "--source", "x"}, "gwr: --platform is given without --existing"},
		{"--source alone", []string{"bundle", "--to", pushTo, "--source", "x"}, "gwr: --source is given without --existing"},
		{"no --platform", []string{"--existing", pushTag, "--to", pushTo}, "gwr: --platform is required"},
		{"--source is no --platform", []string{"--existing", pushTag, "--to", pushTo, "--source", "x"}, "gwr: --platform is required"},
		{"the same platform twice", []string{"--existing", pushTag, "--to", pushTo, "--platform", "prod.yaml", "--platform", "./prod.yaml"}, "gwr: --platform prod.yaml and --platform ./prod.yaml name the same path"},
		{"no value for --platform", []string{"--existing", pushTag, "--to", pushTo, "--platform", "--to=https://ci:s3cret@registry.internal/a"}, "gwr: cannot read --platform ***@registry.internal/a: no such file or directory"},
		{"no such platform", []string{"--existing", pushTag, "--to", pushTo, "--platform", "prod.yaml", "--platform", "nope"}, "gwr: cannot read --platform nope: no such file or directory"},
		{"a directory for the receipt", []string{"--existing", pushTag, "--to", pushTo, "--platform", "prod.yaml"}, "gwr: cannot write push-receipt.json: it is a directory"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if exit, got := gwrPush(t, c.args...); exit != exitUsage || got != c.want {
				t.Errorf("exit code %d, got\n%s\nwant\n%s", exit, got, c.want)
			}
		})
	}
	remove(t, "push-receipt.json/x")
	remove(t, "push-receipt.json")
	want := "gwr: cannot read " + filepath.Join(docker, "config.json") + ": the entry for registry.test has no valid auth"
	if exit, got := gwrPush(t, "--existing", pushTag, "--to", pushTo, "--platform", "prod.yaml"); exit != exitUsage || got != want {
		t.Errorf("exit code %d, got\n%s\nwant\n%s", exit, got, want)
	}
	if sent := x.registry.Requests(); len(sent) > 0 {
		t.Errorf("requests %q", sent)
	}
}

// The tag is asked for once. What it names after that does not matter: gwr
// checks and moves the bundle that it read.
func TestPushExistingOnce(t *testing.T) {
	x := newExisting(t)
	x.sign(t)
	digest, swapped := x.digest, false
	x.answer(func(w http.ResponseWriter, q *http.Request, _ int) bool {
		if q.Method != http.MethodGet || !strings.HasSuffix(q.URL.Path, "/manifests/"+pushTag) {
			return false
		}
		if swapped {
			t.Error("a second request for the tag")
		}
		x.registry.ServeHTTP(w, q)
		swapped = true
		x.has(t, "core/prod", pushTag, func(m *bundle.Manifest) { m.Gateway = "other" })
		return true
	})
	if exit, got := gwrPush(t, "--existing", pushTag, "--to", pushTo, "--platform", "prod.yaml"); exit != exitOK || !strings.Contains(got, digest) || x.pusher.has("prod") != digest {
		t.Errorf("exit code %d, got %s, prod is %s", exit, got, x.pusher.has("prod"))
	}
	data, err := os.ReadFile("push-receipt.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{`"digest": "` + digest + `"`, `"repository": "` + pushTo + `"`, `"gateway": "main"`, `"environment": "prod"`, `"revision": "` + testRevision + `"`} {
		if !strings.Contains(string(data), line) {
			t.Errorf("the receipt lacks %s:\n%s", line, data)
		}
	}
}

// Wherever a run ends, the next one completes it.
func TestPushExistingAborted(t *testing.T) {
	x := newExisting(t)
	x.sign(t)
	before := x.pusher.has("prod")
	args := []string{"--existing", pushTag, "--to", pushTo, "--platform", "prod.yaml"}
	want := map[int]string{2: "the signatures of " + pushTag + " cannot be read: ", 3: "the signatures of " + pushTag + " cannot be read: ", 4: "the signatures of " + pushTag + " cannot be read: ", 5: "prod may point to the bundle already: "}
	for n := range 6 {
		x.answer(func(_ http.ResponseWriter, _ *http.Request, i int) bool {
			if i > n {
				abort()
			}
			return false
		})
		line := "gwr: cannot push to " + pushTo + ": " + want[n] + "the registry closed the connection"
		if exit, got := gwrPush(t, args...); exit != exitUsage || got != line || x.pusher.has("prod") != before || exists("push-receipt.json") {
			t.Errorf("after %d requests: exit code %d, got %s, want %s", n, exit, got, line)
		}
	}
	x.serve(x.registry)
	if exit, got := gwrPush(t, args...); exit != exitOK || x.pusher.has("prod") != x.digest {
		t.Errorf("exit code %d, got %s", exit, got)
	}
	x.registry.Requests()
	if exit, _ := gwrPush(t, args...); exit != exitOK || !slices.Contains(x.registry.Requests(), "PUT "+pushName+"/manifests/prod") {
		t.Errorf("exit code %d, or prod is not set again", exit)
	}
}
