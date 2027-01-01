//go:build unix

package release_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/catalog"
)

// push writes a small image into the registry, with one entry for each
// architecture. Only its manifests count.
func (r *repository) push(reg *registry, path string, architectures ...string) (digest string) {
	r.Helper()
	oras, layout := os.Getenv("ORAS"), filepath.Join(r.TempDir(), "layout")
	var manifests []string
	for _, arch := range architectures {
		config := filepath.Join(filepath.Dir(layout), "config.json")
		if err := os.WriteFile(config, []byte(`{"architecture": "`+arch+`", "os": "linux", "rootfs": {"type": "layers", "diff_ids": []}}`), 0o600); err != nil {
			r.Fatal(err)
		}
		manifests = append(manifests, r.run(oras, "push", "--disable-path-validation", "--oci-layout", layout, "--format", "go-template={{.digest}}",
			"--config", config+":application/vnd.oci.image.config.v1+json", "NOTICE:application/vnd.oci.image.layer.v1.tar"))
	}
	r.run(oras, append([]string{"manifest", "index", "create", "--oci-layout", layout + ":new"}, manifests...)...)
	r.run(oras, "cp", "--from-oci-layout", layout+":new", reg.repository(path))
	return r.run(oras, "resolve", reg.repository(path))
}

// forget deletes the definitions of the catalog that name an image, because the
// registry of the test does not have it.
func (r *repository) forget() {
	r.Helper()
	files, err := filepath.Glob(filepath.Join(r.dir, "catalog/policy-definitions/*/*.yaml"))
	if err != nil || len(files) == 0 {
		r.Fatalf("no definitions, %v", err)
	}
	for _, file := range files {
		if strings.Contains(r.read(file), "digest:") {
			if err := os.Remove(file); err != nil {
				r.Fatal(err)
			}
		}
	}
}

// TestCatalogDigests compares the catalog with the registry (criterion 5).
func TestCatalogDigests(t *testing.T) {
	r, reg := clone(t), newRegistry(t)
	r.forget()
	module := r.push(reg, "policies/spg-client-contract:9.0.0", "amd64")
	service := r.push(reg, "validators/spg-oas-validation:9.0.0", "amd64", "arm64")
	amd64 := r.push(reg, "validators/spg-oas-validation:9.0.1", "amd64")
	arm64 := r.push(reg, "validators/spg-oas-validation:9.0.2", "arm64")

	const wasm, local = "spg-client-contract/9.0.0.yaml", "spg-oas-validation/9.0.0.yaml"
	define := func(file, image, digest string) {
		t.Helper()
		line := "type: wasm, image: '" + catalog.ImagePrefix + "/" + image + "', digest: '" + digest + "'"
		if file == local {
			line = "type: extProc, local: {" + strings.TrimPrefix(line, "type: wasm, ") + "}"
		}
		path := "catalog/policy-definitions/" + file
		if err := os.MkdirAll(filepath.Join(r.dir, filepath.Dir(path)), 0o755); err != nil {
			t.Fatal(err)
		}
		r.write(path, "spec: {implementation: {"+line+"}}\n")
	}
	const moduleImage, serviceImage = "policies/spg-client-contract:9.0.0", "validators/spg-oas-validation:9.0.0"
	for _, tt := range []struct {
		name               string
		wasm, wasmDigest   string
		local, localDigest string
		reasons            []string
	}{
		{"everything is there", moduleImage, module, serviceImage, service, nil},
		{"a module that the registry lacks", "policies/spg-client-contract:9.0.1", module, serviceImage, service, []string{"spg-client-contract@9.0.0: ", "not found"}},
		{"another digest", moduleImage, service, serviceImage, service, []string{"spg-client-contract@9.0.0: ", "has the digest " + module + ", and the definition states " + service}},
		{"a service without arm64", moduleImage, module, "validators/spg-oas-validation:9.0.1", amd64, []string{"spg-oas-validation@9.0.0: ", "lacks linux/arm64"}},
		{"a service without amd64", moduleImage, module, "validators/spg-oas-validation:9.0.2", arm64, []string{"spg-oas-validation@9.0.0: ", "lacks linux/amd64"}},
		{"two problems", moduleImage, service, "validators/nope:1.0.0", service, []string{"spg-client-contract@9.0.0: ", "spg-oas-validation@9.0.0: "}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			define(wasm, tt.wasm, tt.wasmDigest)
			define(local, tt.local, tt.localDigest)
			out, err := r.try("sh", "scripts/catalog-digests.sh", reg.host)
			if (err == nil) != (tt.reasons == nil) {
				t.Errorf("%v\n%s", err, out)
			}
			for _, reason := range tt.reasons {
				if !strings.Contains(out, reason) {
					t.Errorf("the script does not say %q:\n%s", reason, out)
				}
			}
		})
	}
}

// github stands in for the releases of GitHub. $GH_RELEASES holds a directory for
// each release, under its number, with its files and with .tag, .draft and the
// like. $GH_LOG gets a line for each change, and $GH_FAIL names a call that fails, or what
// happens to a file on the way.
const github = `#!/bin/sh
set -eu
fail() { [ "$1" != "${GH_FAIL:-}" ] || { echo "HTTP 503" >&2; exit 1; }; }
published() { # <tag>
	for at in "$GH_RELEASES"/*; do
		[ "$(cat "$at/.tag")" != "$1" ] || [ -e "$at/.draft" ] || { echo "$at"; return; }
	done
	echo "release not found" >&2
	return 1
}
case $* in
"api --paginate repos/{owner}/{repo}/releases?per_page=100 --jq "*)
	fail list
	for at in "$GH_RELEASES"/*; do
		[ -e "$at" ] || continue
		draft=false
		[ ! -e "$at/.draft" ] || draft=true
		echo "{\"id\": ${at##*/}, \"tag_name\": \"$(cat "$at/.tag")\", \"draft\": $draft}"
	done | jq -s . | jq -r "$5"
	;;
"api -X DELETE repos/{owner}/{repo}/releases/"*)
	echo "delete ${4##*/}" >>"$GH_LOG"
	rm -r "$GH_RELEASES/${4##*/}"
	;;
"api -X PATCH repos/{owner}/{repo}/releases/"*)
	fail publish
	id=${4##*/}
	shift 4
	echo "publish $id $*" >>"$GH_LOG"
	rm "$GH_RELEASES/$id/.draft"
	;;
"api repos/{owner}/{repo}/releases/"*" --jq "*)
	fail files
	state=uploaded
	[ "${GH_FAIL:-}" != starter ] || state=starter
	for file in "$GH_RELEASES/${2##*/}"/*; do
		sum=$(sha256sum <"$file")
		echo "{\"name\": \"${file##*/}\", \"state\": \"$state\", \"digest\": \"sha256:${sum%% *}\"}"
	done | jq -s '{assets: .}' | jq -r "$4"
	;;
"release view "*" --json body --jq .body") at=$(published "$3") && cat "$at/.notes" ;;
"release download "*" --dir "*) at=$(published "$3") && mkdir -p "$5" && cp "$at"/* "$5/" ;;
"release create "*)
	id=$(($(cat "$GH_LOG.last" 2>/dev/null || echo 0) + 1))
	echo "$id" >"$GH_LOG.last"
	echo "create $id" >>"$GH_LOG"
	at=$GH_RELEASES/$id
	mkdir "$at"
	echo "$3" >"$at/.tag"
	shift 3
	while [ $# -gt 0 ]; do
		case $1 in
		--draft) touch "$at/.draft" ;;
		--prerelease) touch "$at/.prerelease" ;;
		--verify-tag) ;;
		--title) echo "$2" >"$at/.title"; shift ;;
		--notes-file) cp "$2" "$at/.notes"; shift ;;
		-*) exit 1 ;;
		*) cp "$1" "$at/"; fail upload ;;
		esac
		shift
	done
	[ "${GH_FAIL:-}" != damage ] || echo x >>"$at/checksums.txt"
	[ "${GH_FAIL:-}" != lose ] || rm "$at/checksums.txt"
	[ -e "$at/.draft" ]
	;;
*) echo "unknown: $*" >&2; exit 1 ;;
esac
`

// TestPublish publishes a candidate and a release with a stand-in for GitHub,
// repeats a run, and uses the candidate as a platform does (criterion 9, without
// the network).
func TestPublish(t *testing.T) {
	r, reg := clone(t), newRegistry(t)
	bin, releases := t.TempDir(), t.TempDir()
	log := filepath.Join(bin, "log")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(bin, "gh"), github)
	env := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "GH_RELEASES=" + releases, "GH_LOG=" + log}
	r.env = env

	// The catalog of the release names one module.
	r.forget()
	const example = "testdata/render/example/repo/platform/policy-definitions/spg-client-contract/1.3.0.yaml"
	module, moduleDigest := reg.repository("policies/spg-client-contract:1.3.0"), r.push(reg, "policies/spg-client-contract:1.3.0", "amd64")
	if err := os.MkdirAll(filepath.Join(r.dir, "catalog/policy-definitions/spg-client-contract"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.write("catalog/policy-definitions/spg-client-contract/1.3.0.yaml", strings.NewReplacer(
		"registry.internal/gateway/policies/spg-client-contract:1.3.0", module,
		"sha256:4b1e0000000000000000000000000000000000000000000000000000000000aa", moduleDigest).Replace(r.read(example)))
	r.git("add", "-A")
	r.git("commit", "--quiet", "-m", "x")

	const tag = "v0.1.0-rc.1"
	r.git("tag", tag)
	files := filepath.Join(t.TempDir(), "files")
	r.run("sh", "scripts/release-spg.sh", tag, files)
	image, digest, err := r.release(tag, reg.host)
	if err != nil {
		t.Fatal(err)
	}
	// publish runs the script and compares what it changes.
	publish := func(what, tag, changes, reason string) {
		t.Helper()
		os.Remove(log)
		out, err := r.try("sh", "scripts/release-publish.sh", tag, files, image, digest)
		data, _ := os.ReadFile(log)
		if got := strings.ReplaceAll(strings.TrimSpace(string(data)), "\n", ", "); got != changes || (err == nil) != (reason == "") || !strings.Contains(out, reason) {
			t.Errorf("%s: %v, it changes %q, want %q\n%s", what, err, got, changes, out)
		}
	}
	is := func(name string, want bool) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(releases, name)); (err == nil) != want {
			t.Errorf("%s exists: %v", name, err == nil)
		}
	}

	r.env = append(env, "GH_FAIL=list")
	publish("GitHub does not answer", tag, "", "HTTP 503")
	r.env = append(env, "GH_FAIL=upload")
	publish("a file that cannot be uploaded", tag, "create 1", "HTTP 503")
	is("1/.draft", true)
	r.env = append(env, "GH_FAIL=publish")
	publish("a draft that cannot be published", tag, "delete 1, create 2", "HTTP 503")
	is("2/.draft", true)
	for i, tt := range []struct{ what, fail, reason string }{
		{"a file that arrives damaged", "damage", "does not hold the files of this build"},
		{"a file that is lost", "lose", "does not hold the files of this build"},
		{"an upload that has not ended", "starter", "does not hold the files of this build"},
		{"GitHub does not name the files", "files", "HTTP 503"},
	} {
		r.env = append(env, "GH_FAIL="+tt.fail)
		publish(tt.what, tag, fmt.Sprintf("delete %d, create %d", 2+i, 3+i), tt.reason)
		is(fmt.Sprintf("%d/.draft", 3+i), true)
	}
	r.env = env
	publish("after six runs that failed", tag, "delete 6, create 7, publish 7 -F draft=false --jq .html_url", "")
	is("7/.prerelease", true)
	if got, want := strings.TrimSpace(r.read(filepath.Join(releases, "7/.title"))), "spg "+tag; got != want {
		t.Errorf("the title is %q, want %q", got, want)
	}
	notes := r.read(filepath.Join(releases, "7/.notes"))
	for _, artifact := range []string{image + "@" + digest, module + "@" + moduleDigest} {
		if !strings.Contains(notes, "`"+artifact+"`") {
			t.Errorf("the notes lack %s:\n%s", artifact, notes)
		}
	}
	publish("a second run", tag, "", "")
	archive := filepath.Join(releases, "7", "spg_0.1.0-rc.1_linux_amd64.tar.gz")
	if err := os.Rename(archive, archive+".old"); err != nil {
		t.Fatal(err)
	}
	publish("a release with another archive", tag, "", "published with other archives")
	if err := os.Rename(archive+".old", archive); err != nil {
		t.Fatal(err)
	}
	r.git("tag", "v0.1.0")
	publish("a release", "v0.1.0", "create 8, publish 8 -F draft=false -f make_latest=legacy --jq .html_url", "")
	is("8/.prerelease", false)

	verify := func(what, tag, reason string) {
		t.Helper()
		if out, err := r.try("sh", "scripts/release-verify.sh", tag); (err == nil) != (reason == "") || !strings.Contains(out, reason) {
			t.Errorf("%s: %v, want %q\n%s", what, err, reason, out)
		}
	}
	verify("the job after a candidate", tag, "")
	for _, d := range []string{digest, moduleDigest} {
		write(filepath.Join(releases, "7/.notes"), strings.Replace(notes, d, "sha256:"+strings.Repeat("0", 64), 1))
		verify("notes with an artifact that the registry lacks", tag, "not found")
	}
	write(filepath.Join(releases, "7/.notes"), notes)
	write(filepath.Join(releases, "7/checksums.txt"), strings.Repeat("0", 64)+"  spg_0.1.0-rc.1_linux_amd64.tar.gz\n")
	verify("a checksum of another archive", tag, "FAILED")

	// Archives with another spg, and checksums that fit them.
	other := filepath.Join(releases, "9")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(other, ".tag"), "v0.2.0-rc.1\n")
	write(filepath.Join(other, ".notes"), notes)
	archive = "spg_0.2.0-rc.1_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	for _, tt := range []struct{ what, version, fails, reason string }{
		{"an spg that works", "v0.2.0-rc.1", "nothing", ""},
		{"an spg of another version", "v0.2.0", "nothing", "spg --version prints spg v0.2.0"},
		{"a catalog that cannot be imported", "v0.2.0-rc.1", "catalog", "catalog fails"},
		{"a catalog that is not valid", "v0.2.0-rc.1", "validate", "validate fails"},
	} {
		write(filepath.Join(bin, "spg"), "#!/bin/sh\ncase $1 in\n--version) echo spg "+tt.version+" ;;\n"+tt.fails+") echo $1 fails; exit 1 ;;\nesac\n")
		r.run("tar", "-czf", filepath.Join(other, archive), "-C", bin, "spg")
		r.run("sh", "-c", `cd "$1" && sha256sum "$2" >checksums.txt`, "sh", other, archive)
		verify(tt.what, "v0.2.0-rc.1", tt.reason)
	}

	write(filepath.Join(files, "checksums.txt"), "other\n")
	publish("other archives under the tag", tag, "", "published with other archives")
	r.git("commit", "--quiet", "--allow-empty", "-m", "x")
	publish("in another tree", tag, "", "this is not the tree of")
}
