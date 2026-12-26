package gateway

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The Envoy that checks the rendered files is one that the renderer supports,
// and the Go types belong to the same minor version (spec 003, plan).
func TestPinnedEnvoy(t *testing.T) {
	find := func(file, pattern string) string {
		t.Helper()
		data, err := os.ReadFile("../../" + file)
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(pattern).FindSubmatch(data)
		if m == nil {
			t.Fatalf("%s names no version", file)
		}
		return string(m[1])
	}
	version, ok := EnvoyVersion(find("scripts/envoy-validate.sh", `(?m)^image='([^'@]+)@sha256:[0-9a-f]{64}'$`))
	if !ok || !SupportedEnvoy(version) {
		t.Errorf("the pinned Envoy %q is not supported", version)
	}
	types := find("go.mod", `(?m)^\s*github\.com/envoyproxy/go-control-plane/envoy v(\S+)`)
	minor := func(v string) string { return v[:strings.LastIndexByte(v, '.')] }
	if minor(version) != minor(types) {
		t.Errorf("Envoy %s is pinned, the types are those of %s", version, types)
	}
}
