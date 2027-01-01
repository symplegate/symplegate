package imageref

import (
	"strings"
	"testing"
)

func TestCovers(t *testing.T) {
	for _, tt := range []struct {
		source, repository string
		want               bool
	}{
		{"r.io/a", "r.io/a", true}, {"r.io/a", "r.io/a/b", true}, {"r.io/a/", "r.io/a", true}, {"r.io/a/", "r.io/a/b", true}, {"r.io", "r.io/a", true}, {"r.io:5000/", "r.io:5000/a", true},
		{"r.io/a", "r.io/ab", false}, {"r.io/a/b", "r.io/a", false}, {"r.io", "r.io:5000/a", false}, {"r.io/A", "r.io/a", false},
	} {
		if got := Covers(tt.source, tt.repository); got != tt.want {
			t.Errorf("Covers(%q, %q) = %t", tt.source, tt.repository, got)
		}
	}
}

func TestRepository(t *testing.T) {
	for image, want := range map[string]string{
		"r.io:5000/a/b:1.0.0": "r.io:5000/a/b", "r.io:5000/a/b": "r.io:5000/a/b", "r.io/a:1": "r.io/a", "a:1": "a", "a": "a",
	} {
		if got := Repository(image); got != want {
			t.Errorf("Repository(%q) = %q, want %q", image, got, want)
		}
	}
}

func TestValid(t *testing.T) {
	for name, want := range map[string]bool{
		"registry.internal/a": true, "registry.internal/symplegate/bundles/main": true, "REGISTRY:5000/a": true, "localhost/a": true,
		"127.0.0.1:1/a": true, "a.b:65535/x__y/z.a-b--c": true,
		"": false, "a": false, "bundles/main": false, "localhost": false, "registry.internal": false, "registry.internal/": false, "/a": false,
		"a.b:0/a": false, "a.b:65536/a": false, "a.b:99999999999999999999/a": false, "a.b:/a": false, "a.b:x/a": false,
		"registry.internal/A": false, "registry.internal/a/": false, "registry.internal/a//b": false, "registry.internal/a_": false, "registry.internal/a...b": false,
		"registry.internal/a:tag": false, "registry.internal/a@sha256:00": false, "https://registry.internal/a": false, "user@registry.internal/a": false,
		"registry.internal/a\n": false, "registry.internal/a?b": false, "registry..internal/a": false, "-a.b/a": false, "[::1]:5000/a": false,
	} {
		if got := Valid(name); got != want {
			t.Errorf("%q: %t, want %t", name, got, want)
		}
	}
}

func TestValidTag(t *testing.T) {
	long := strings.Repeat("a", 128)
	for tag, want := range map[string]bool{"prod": true, "_A-1.b": true, long: true, "": false, long + "a": false, "a/b": false, "-a": false, ".a": false, "a\n": false, "a:b": false} {
		if got := ValidTag(tag); got != want {
			t.Errorf("%q: %t, want %t", tag, got, want)
		}
	}
}
