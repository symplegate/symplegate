package load

import (
	"os"
	"path/filepath"
	"testing"
)

// resolveRepo loads a repository with the platform, a directory input
// groups/, a nested directory input for the group sales/orders and a file
// input for the group billing next to a second one for the group audit.
func resolveRepo(t *testing.T) *Result {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"platform/environments/prod.yaml":  env,
		"platform/files/root.json":         "{}",
		"groups/sales/group.yaml":          "apiVersion: gatewright.org/v1alpha1\nkind: Group\nmetadata:\n  name: sales\n",
		"groups/sales/specs/quotes.yaml":   "openapi: 3.1.0\n",
		"groups/sales/specs/Upper.yaml":    "openapi: 3.1.0\n",
		"groups/sales/orders/group.yaml":   "apiVersion: gatewright.org/v1alpha1\nkind: Group\nmetadata:\n  name: sales/orders\n",
		"groups/sales/orders/x.json":       "{}",
		"teams/billing.yaml":               billing,
		"teams/audit.yaml":                 "apiVersion: gatewright.org/v1alpha1\nkind: Group\nmetadata:\n  name: audit\n",
		"teams/shared.json":                "{}",
		"teams/sub/next.json":              "{}",
		"groups/sales/specs/real/a.json":   "{}",
		"groups/sales/specs/dir/.keep":     "",
		"groups/sales/specs/plain.txt":     "",
		"groups/sales/specs/.hidden/a.txt": "",
		"groups/sales/specs/a\nb.yaml":     "openapi: 3.1.0\n",
	})
	if err := os.Symlink("real", filepath.Join(dir, "groups/sales/specs/link")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	var inputs []Input
	platform, _ := ParsePlatform("platform/")
	inputs = append(inputs, platform)
	for _, v := range []string{"groups/", "sales/orders=groups/sales/orders/", "billing=teams/billing.yaml", "audit=teams/audit.yaml"} {
		in, err := ParseSource(v)
		if err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, in)
	}
	r, err := Load(inputs)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestResolve(t *testing.T) {
	r := resolveRepo(t)
	sales := r.File("groups/sales/group.yaml")
	billing := r.File("teams/billing.yaml")
	audit := r.File("teams/audit.yaml")
	for _, f := range []*File{sales, billing, audit} {
		if f == nil {
			t.Fatal("a group file is missing from the inventory")
		}
	}
	tests := []struct {
		name    string
		from    *File
		value   string
		want    Problem
		written string
		used    string // the file of the inventory it uses, "" for none
		extra   string // Case, Link or the owners' options
	}{
		{name: "regular file", from: sales, value: "specs/quotes.yaml", want: PathOK, written: "groups/sales/specs/quotes.yaml", used: "groups/sales/specs/quotes.yaml"},
		{name: "dot segments resolved first", from: sales, value: "specs/link/../quotes.yaml", want: PathOK, written: "groups/sales/specs/quotes.yaml", used: "groups/sales/specs/quotes.yaml"},
		{name: "%, # and ? are characters", from: sales, value: "specs/quotes.yaml#x", want: PathNotFound, written: "groups/sales/specs/quotes.yaml#x"},
		{name: "empty", from: sales, value: "", want: PathNoFile},
		{name: "dot", from: sales, value: ".", want: PathNoFile, written: "groups/sales"},
		{name: "trailing slash uses nothing", from: sales, value: "specs/quotes.yaml/", want: PathNoFile, written: "groups/sales/specs/quotes.yaml"},
		{name: "absolute", from: sales, value: "/etc/hosts", want: PathAbsolute, written: "/etc/hosts"},
		{name: "URL", from: sales, value: "https://example.com/a.yaml", want: PathURL},
		{name: "scheme without slashes is a name", from: sales, value: "specs/c:x", want: PathNotFound, written: "groups/sales/specs/c:x"},
		{name: "backslash", from: sales, value: `specs\quotes.yaml`, want: PathBackslash},
		{name: "outside uses its file", from: sales, value: "../../platform/files/root.json", want: PathOutside, written: "platform/files/root.json", used: "platform/files/root.json"},
		{name: "dot name", from: sales, value: "specs/.hidden/a.txt", want: PathDotName, written: "groups/sales/specs/.hidden/a.txt"},
		{name: "control character", from: sales, value: "specs/a\nb.yaml", want: PathControl, written: "groups/sales/specs/a\nb.yaml", used: "groups/sales/specs/a\nb.yaml"},
		{name: "control character in a directory", from: sales, value: "x\ty/c.yaml", want: PathControl, written: "groups/sales/x\ty/c.yaml"},
		{name: "control character of two bytes", from: sales, value: "specs/a\u0085b.yaml", want: PathControl, written: "groups/sales/specs/a\u0085b.yaml"},
		{name: "control character that a dot segment removes", from: sales, value: "x\ty/../specs/quotes.yaml", want: PathOK, written: "groups/sales/specs/quotes.yaml", used: "groups/sales/specs/quotes.yaml"},
		{name: "not UTF-8", from: sales, value: "specs/e\xff.yaml", want: PathControl, written: "groups/sales/specs/e\xff.yaml"},
		{name: "characters that cannot be printed", from: sales, value: "specs/a\u2028b.yaml", want: PathNotFound, written: "groups/sales/specs/a\u2028b.yaml"},
		{name: "link", from: sales, value: "specs/link/a.json", want: PathLink, written: "groups/sales/specs/link/a.json", used: "groups/sales/specs/real/a.json", extra: "groups/sales/specs/link"},
		{name: "nested input", from: sales, value: "orders/x.json", want: PathOwner, written: "groups/sales/orders/x.json", used: "groups/sales/orders/x.json", extra: "--source sales/orders=groups/sales/orders/"},
		{name: "letter case of a file", from: sales, value: "specs/upper.yaml", want: PathNotFound, written: "groups/sales/specs/upper.yaml", extra: "Upper.yaml"},
		{name: "letter case of a directory", from: sales, value: "Specs/quotes.yaml", want: PathNotFound, written: "groups/sales/Specs/quotes.yaml", extra: "specs"},
		{name: "below a file", from: sales, value: "specs/plain.txt/a", want: PathNotFound, written: "groups/sales/specs/plain.txt/a"},
		{name: "directory", from: sales, value: "specs/dir", want: PathDirectory, written: "groups/sales/specs/dir"},
		{name: "next to a file input", from: billing, value: "sub/next.json", want: PathOK, written: "teams/sub/next.json"},
		{name: "file inputs share their directory", from: audit, value: "shared.json", want: PathOK, written: "teams/shared.json"},
		{name: "another file input's file", from: billing, value: "audit.yaml", want: PathOwner, written: "teams/audit.yaml", used: "teams/audit.yaml", extra: "--source audit=teams/audit.yaml"},
		{name: "outside a file input", from: billing, value: "../groups/sales/specs/quotes.yaml", want: PathOutside, written: "groups/sales/specs/quotes.yaml", used: "groups/sales/specs/quotes.yaml"},
		// A text that ends in "/", "." or ".." names no file, so it uses
		// none, also with a location problem.
		{name: "outside with a trailing slash uses nothing", from: sales, value: "../../platform/files/root.json/", want: PathOutside, written: "platform/files/root.json"},
		{name: "link with a trailing slash uses nothing", from: sales, value: "specs/link/a.json/", want: PathLink, written: "groups/sales/specs/link/a.json", extra: "groups/sales/specs/link"},
		{name: "nested input with a trailing slash uses nothing", from: sales, value: "orders/x.json/", want: PathOwner, written: "groups/sales/orders/x.json", extra: "--source sales/orders=groups/sales/orders/"},
		{name: "absolute with a trailing slash uses nothing", from: sales, value: "/etc/hosts/", want: PathAbsolute, written: "/etc/hosts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := r.Resolve(tt.from.Origin(), tt.value)
			if err != nil {
				t.Fatal(err)
			}
			if res.Problem != tt.want || res.Written != tt.written {
				t.Errorf("problem %d, written %q; want %d, %q", res.Problem, res.Written, tt.want, tt.written)
			}
			used := ""
			if res.File != nil {
				used = res.File.Path
			}
			if used != tt.used {
				t.Errorf("uses %q, want %q", used, tt.used)
			}
			extra := res.Case + res.Link
			for _, in := range res.Owners {
				extra += in.Option()
			}
			if extra != tt.extra {
				t.Errorf("case, link or owners %q, want %q", extra, tt.extra)
			}
		})
	}
}
