// Package site_test builds the documentation site with Hugo and checks the
// result (spec 012, Checks). The tests that build need the binary of Hugo in
// $HUGO and are skipped without it: make site-check runs them.
// TestCompleteness reads only the sources and always runs.
//
// SPG_SITE names, as an absolute path, a site directory other than site/ of
// this repository, such as a copy with a mistake that a test must find. The
// copy needs the schemas next to it, as in the repository, because the site
// mounts them from there.
package site_test

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v4"
)

const root = "../.."

var (
	hugo = os.Getenv("HUGO")
	// siteDir is the directory of the site, absolute.
	siteDir = cmp.Or(os.Getenv("SPG_SITE"), root+"/site")
	// dir holds the builds.
	dir string
)

func TestMain(m *testing.M) { os.Exit(run(m)) }

func run(m *testing.M) int {
	var err error
	if siteDir, err = filepath.Abs(siteDir); err != nil {
		panic(err)
	}
	if hugo == "" {
		return m.Run()
	}
	// Hugo runs in the root of the repository, so a relative path in $HUGO,
	// which names a file from test/site, becomes absolute.
	if strings.ContainsRune(hugo, filepath.Separator) {
		if hugo, err = filepath.Abs(hugo); err != nil {
			panic(err)
		}
	}
	if dir, err = os.MkdirTemp("", "spg-site-"); err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	return m.Run()
}

// The builds, made once each: the site as it is published, and the site with
// its drafts.
var (
	published  = sync.OnceValues(func() (string, error) { return build("published", nil) })
	withDrafts = sync.OnceValues(func() (string, error) { return build("drafts", nil, "--buildDrafts") })
)

// built returns the directory of a build. Without Hugo it skips the test.
func built(t *testing.T, b func() (string, error)) string {
	t.Helper()
	if hugo == "" {
		t.Skip("HUGO names no binary: run make site-check")
	}
	out, err := b()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// warning is a line of Hugo's output that reports a problem.
var warning = regexp.MustCompile(`(?m)^(WARN|ERROR)\b`)

// build builds the site into a directory below dir, as make site does, with
// more settings in the environment and more arguments. The build gets no network and an empty cache, so it shows
// that it needs neither. It writes nothing into the site directory. Hugo
// runs in the root of the repository, as for hugoVersion: a version manager
// such as asdf picks the version of Hugo from .tool-versions above the
// working directory.
func build(name string, settings []string, more ...string) (string, error) {
	if err := hugoVersion(); err != nil {
		return "", err
	}
	out, cache := filepath.Join(dir, name, "public"), filepath.Join(dir, name, "cache")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return "", err
	}
	args := slices.Concat([]string{"--source", siteDir, "--destination", out, "--gc", "--minify", "--panicOnWarning", "--noBuildLock"}, more)
	cmd := exec.Command(hugo, args...)
	cmd.Dir = root
	// Settings of the caller, such as HUGO_BASEURL, would change the site.
	// The proxies stop the download of modules. The security policy stops
	// resources.GetRemote, which the theme uses to fetch scripts and icons
	// from a CDN.
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "HUGO_") })
	cmd.Env = append(env, "HUGO_MODULE_PROXY=off", "GOPROXY=off", "HUGO_SECURITY_HTTP_URLS=none",
		"HUGO_CACHEDIR="+cache, "HUGO_RESOURCEDIR="+filepath.Join(dir, name, "resources"))
	cmd.Env = append(cmd.Env, settings...)
	text, err := cmd.CombinedOutput()
	switch {
	case err != nil:
		return "", fmt.Errorf("hugo %s: %v\n%s", strings.Join(args, " "), err, text)
	case warning.Match(text):
		return "", fmt.Errorf("hugo %s warns:\n%s", strings.Join(args, " "), text)
	}
	return out, nil
}

// hugoVersion fails unless $HUGO is the version that .tool-versions names.
func hugoVersion() error {
	tools, err := os.ReadFile(filepath.Join(root, ".tool-versions"))
	if err != nil {
		return err
	}
	var want string
	for line := range strings.Lines(string(tools)) {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "hugo" {
			want = f[1]
		}
	}
	if want == "" {
		return errors.New(".tool-versions names no version of hugo")
	}
	cmd := exec.Command(hugo, "version")
	cmd.Dir = root
	have, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%s version: %v", hugo, err)
	}
	if !strings.HasPrefix(string(have), "hugo v"+want+"-") {
		return fmt.Errorf("need hugo %s from .tool-versions, have: %s", want, bytes.TrimSpace(have))
	}
	return nil
}

// baseURL returns the address of the site from its configuration. Every
// address of the site lies below it.
func baseURL(t *testing.T) *url.URL {
	t.Helper()
	u, err := readBaseURL()
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func readBaseURL() (*url.URL, error) {
	data, err := os.ReadFile(filepath.Join(siteDir, "hugo.yaml"))
	if err != nil {
		return nil, err
	}
	var config struct {
		BaseURL string `yaml:"baseURL"`
	}
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("hugo.yaml: %v", err)
	}
	u, err := url.Parse(config.BaseURL)
	if err != nil || u.Host == "" || !strings.HasSuffix(u.Path, "/") {
		return nil, fmt.Errorf("hugo.yaml: baseURL %q is no address of a directory: %v", config.BaseURL, err)
	}
	return u, nil
}

// readDir returns the files below a directory by their paths.
func readDir(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)], err = os.ReadFile(path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
