package files

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/canonical"
)

var placeholder = regexp.MustCompile(`\$\{gwr:credential:[^}]*\}`)

func TestFinal(t *testing.T) {
	list, text, chain := bundle.Placeholder("sales.app"), bundle.Placeholder("path/1"), bundle.Placeholder("path/2")
	rendered := `"resources":
  - "a": "` + list + `"
    "b": "x"
    "c": "{\"hashes\":\"` + list + `\",\"key\":\"` + text + `\"}"
    "d": "` + chain + `"
    "e": "` + bundle.Placeholder("empty") + `"
`
	value := func(id string) (any, bool) {
		v, ok := map[string]any{"sales.app": []any{"aa", "bb"}, "path/1": "x\"\n", "path/2": "-----BEGIN\n", "empty": []any{}}[id]
		return v, ok
	}
	const want = `"resources":
  - "a":
      - "aa"
      - "bb"
    "b": "x"
    "c": "{\"hashes\":[\"aa\",\"bb\"],\"key\":\"x\\\"\\n\"}"
    "d": "-----BEGIN\n"
    "e": []
`
	got, version, err := Final([]byte(rendered), value)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want+`"version_info": "`+version+"\"\n" || version != "v-"+bundle.Digest([]byte(want))[:16] {
		t.Errorf("got %s", got)
	}
	if err := canonical.Strings(got, func([]string, string, bool) {}); err != nil {
		t.Error(err)
	}
	again, same, err := Final([]byte(rendered), value)
	if err != nil || same != version || string(again) != string(got) {
		t.Errorf("another result for the same input: %s, %v", same, err)
	}
	for _, text := range []string{"resources: []\n", "\"a\": \"" + list + "x\"\n", "\"a\": \"{ \\\"b\\\": \\\"" + list + "\\\"}\"\n"} {
		if got, _, err := Final([]byte(text), value); err == nil {
			t.Errorf("%s: got %s", text, got)
		}
	}
}

// A credential that the agent does not know never becomes null.
func TestFinalUnknown(t *testing.T) {
	one, two := bundle.Placeholder("sales.app"), bundle.Placeholder("path/1")
	for _, text := range []string{"\"a\": \"" + one + "\"\n\"b\": \"" + two + "\"\n", "\"a\": \"[\\\"" + one + "\\\",\\\"" + two + "\\\"]\"\n"} {
		got, version, err := Final([]byte(text), func(string) (any, bool) { return nil, false })
		if got != nil || version != "" || err == nil || err.Error() != `the value of the credential "sales.app" is not known` {
			t.Errorf("got %s, %s, %v", got, version, err)
		}
	}
}

// A file without a placeholder keeps its bytes, and in any other one only the
// placeholders change.
func TestFinalOfRendered(t *testing.T) {
	var paths []string
	for _, pattern := range []string{"envoy/*.yaml", "envoy/*/*.yaml", "schedule/*/envoy/*.yaml", "schedule/*/envoy/*/*.yaml"} {
		found, err := filepath.Glob("../../../testdata/render/*/*.out/" + pattern)
		if err != nil || len(found) == 0 {
			t.Fatal(pattern, err)
		}
		paths = append(paths, found...)
	}
	replaced := 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got, version, err := Final(data, func(string) (any, bool) { return "secret", true })
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		rest, found := strings.CutSuffix(string(got), "\"version_info\": \""+version+"\"\n")
		want := placeholder.ReplaceAllString(string(data), "secret")
		if !found || rest != want {
			t.Errorf("%s: got %s", path, got)
		}
		if want != string(data) {
			replaced++
		}
	}
	if replaced < 10 {
		t.Errorf("only %d files had a placeholder", replaced)
	}
}
