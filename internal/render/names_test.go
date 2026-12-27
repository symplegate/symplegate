package render

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
)

func TestResourceName(t *testing.T) {
	seg := func(c string, n int) string { return strings.Repeat(c, n) }
	path := func(last int) string {
		return strings.Join([]string{seg("a", 50), seg("b", 50), seg("c", 50), seg("d", last)}, "/")
	}
	for _, c := range []struct {
		parts []string
		want  string // the end of the name if it has 200 characters
	}{
		{[]string{"billing"}, "billing"},
		{[]string{"upstream", "sales/orders", "orders-v2"}, "upstream---sales--orders---orders-v2"},
		{[]string{path(43)}, strings.ReplaceAll(path(43), "/", "--")},
		{[]string{path(44)}, "-2cbcbc8d191d"},
		{[]string{path(50)}, "-97c50a29d27f"},
		{[]string{"hcm", path(50)}, "-215192368b0f"},
		// The group whose real name is the shortened one of path(50).
		{[]string{resourceName(path(50))}, "-15b0c89eefa5"},
	} {
		got := resourceName(c.parts...)
		if got != c.want && (len(got) != maxName || !strings.HasSuffix(got, c.want)) {
			t.Errorf("resourceName(%q) = %q (%d characters), want %q", c.parts, got, len(got), c.want)
		}
	}
	if n := len(resourceName(path(43))); n != maxName-1 {
		t.Errorf("the longest name that stays has %d characters", n)
	}
}

// Different resources never get the same name, also with segments of 63
// characters, and every name holds only the characters of spec 005.
func TestResourceNamesDiffer(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	segment := func() string {
		n := []int{1, 2, 3, 62, 63}[r.IntN(5)]
		b := []byte(strings.Repeat("a", n))
		for range r.IntN(3) {
			b[r.IntN(n)] = "ab-"[r.IntN(3)]
		}
		if b[0] == '-' || b[n-1] == '-' || strings.Contains(string(b), "--") {
			return "z"
		}
		return string(b)
	}
	valid := regexp.MustCompile(`^[a-z0-9-]+$`)
	seen := map[string]string{ingressName: "the public listener"}
	add := func(what string, parts ...string) {
		name := resourceName(parts...)
		if len(name) > maxName || !valid.MatchString(name) {
			t.Fatalf("name %q of %s", name, what)
		}
		if other, ok := seen[name]; ok && other != what {
			t.Fatalf("%s and %s have the same name %q", what, other, name)
		}
		seen[name] = what
	}
	for range 20000 {
		var path []string
		for range 1 + r.IntN(5) {
			path = append(path, segment())
		}
		group, api := strings.Join(path, "/"), segment()
		add("group "+group, group)
		add("hairpin "+group, hairpin, group)
		add("host "+group+":"+api, group, api)
		add("upstream "+group+":"+api, "upstream", group, api)
	}
}
