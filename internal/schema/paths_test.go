package schema

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/bundle"
)

// The schema and the bundle have the same rule for the path of a credential, and
// the directory of a file store is one with a / in front (spec 001, Environment).
func TestCredentialPaths(t *testing.T) {
	paths := []string{strings.Repeat("a", 1024), strings.Repeat("a", 1025), "a/" + strings.Repeat("b/", 511), "...", "a/.../b", "a\n", "\na", "\u00fc", "a\u00a0b", "\U0001f600"}
	short := []string{""}
	for range 4 {
		var longer []string
		for _, s := range short {
			for _, c := range `a./\ ~` {
				longer = append(longer, s+string(c))
			}
		}
		paths = append(paths, longer...)
		short = longer
	}
	var group, environments strings.Builder
	group.WriteString(envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  clients:\n")
	for i, p := range paths {
		fmt.Fprintf(&group, "    c%d: {credential: {path: %s}}\n", i, strconv.Quote(p))
	}
	got := strings.Join(checkDoc(t, group.String()), "\n") + "\n"
	for i, p := range paths {
		if refused := strings.Contains(got, fmt.Sprintf(" clients.c%d.credential.path: must be segments joined by /", i)); refused == bundle.ValidCredentialPath(p) {
			t.Errorf("the schema refuses %q: %t, and so does not the bundle", p, refused)
		}
	}
	// Every document has the same number of lines.
	for i, p := range paths {
		fmt.Fprintf(&environments, "---\n%skind: Environment\nmetadata: {name: e%d}\nspec:\n  secretStore: {type: file, pathPrefix: %s}\n", envelope, i, strconv.Quote("/"+p))
	}
	every := strings.Count(environments.String(), "\n") / len(paths)
	refused := map[int]bool{}
	for _, v := range checkDoc(t, environments.String()) {
		at, text, _ := strings.Cut(v, " ")
		line, _, _ := strings.Cut(at, ":")
		n, err := strconv.Atoi(line)
		if err != nil || !strings.HasPrefix(text, "secretStore.pathPrefix: must be an absolute path") {
			t.Fatal(v)
		}
		refused[n/every-1] = true
	}
	for i, p := range paths {
		if refused[i] == bundle.ValidCredentialPath(p) {
			t.Errorf("the schema refuses the directory %q: %t", "/"+p, refused[i])
		}
	}
}
