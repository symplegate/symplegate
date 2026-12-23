package load

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSource(t *testing.T) {
	tests := []struct {
		value string
		want  Input
	}{
		{value: "groups/", want: Input{Value: "groups/", Path: "groups/"}},
		{value: "sales=groups/sales/", want: Input{Value: "sales=groups/sales/", Path: "groups/sales/", Group: "sales"}},
		{value: "/sales/orders=groups/sales/orders", want: Input{Value: "/sales/orders=groups/sales/orders", Path: "groups/sales/orders", Group: "sales/orders"}},
		{value: "billing=group.yaml", want: Input{Value: "billing=group.yaml", Path: "group.yaml", Group: "billing"}},
		{value: "billing=a=b", want: Input{Value: "billing=a=b", Path: "a=b", Group: "billing"}},
		{value: "dir/x=y", want: Input{Value: "dir/x=y", Path: "y", Group: "dir/x"}}, // a value with = is always bound
	}
	for _, tt := range tests {
		got, err := ParseSource(tt.value)
		if err != nil || got != tt.want {
			t.Errorf("%q: got %+v, %v; want %+v", tt.value, got, err, tt.want)
		}
	}
	for _, value := range []string{"", "=groups/", "Sales=groups/", "sales//orders=groups/", "sales=", "teams/x.y=z"} {
		if got, err := ParseSource(value); err == nil {
			t.Errorf("%q: got %+v, want an error", value, got)
		}
	}
}

func TestOptionIsWrittenAsGiven(t *testing.T) {
	in, err := ParseSource("/sales=groups/sales")
	if err != nil {
		t.Fatal(err)
	}
	if got := in.Option(); got != "--source /sales=groups/sales" {
		t.Errorf("got %q", got)
	}
}

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"platform", "groups"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"group.yaml", "locked.yaml"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("a: 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(dir, "locked.yaml"), 0o000); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("platform", filepath.Join(dir, "plink")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	platform := func(p string) Input { return Input{Value: p, Path: p, Platform: true} }
	source := func(v string) Input {
		in, err := ParseSource(v)
		if err != nil {
			t.Fatal(err)
		}
		return in
	}

	ok := [][]Input{
		{platform(filepath.Join(dir, "platform"))},
		{platform("platform"), source("groups")},
		{platform("platform/"), source("billing=group.yaml")},
		{platform("platform"), source("a=groups/../groups"), source("group.yaml")},
		{platform("plink")},
	}
	for _, inputs := range ok {
		if err := Check(inputs); err != nil {
			t.Errorf("%+v: %v", inputs, err)
		}
	}

	type row struct {
		name   string
		inputs []Input
		err    string
	}
	bad := []row{
		{name: "no input", inputs: nil, err: "--platform is required"},
		{name: "no platform", inputs: []Input{source("groups")}, err: "--platform is required"},
		{name: "no platform and a missing source", inputs: []Input{source("missing")}, err: "--platform is required"},
		{name: "missing", inputs: []Input{platform("missing")}, err: "cannot read --platform missing: no such file or directory"},
		{name: "missing bound source", inputs: []Input{platform("platform"), source("/sales=missing")}, err: "cannot read --source /sales=missing: no such file or directory"},
		{name: "same path", inputs: []Input{platform("platform"), source("./platform/")}, err: "--platform platform and --source ./platform/ name the same path"},
		{name: "same path absolute", inputs: []Input{platform("platform"), source("a=groups"), source("b=" + dir + "/groups")}, err: "--source a=groups and --source b=" + dir + "/groups name the same path"},
		{name: "same path through a link", inputs: []Input{platform("platform"), source("plink")}, err: "--platform platform and --source plink name the same path"},
	}
	if os.Geteuid() != 0 { // root reads any file
		bad = append(bad, row{name: "unreadable file", inputs: []Input{platform("platform"), source("billing=locked.yaml")}, err: "cannot read --source billing=locked.yaml: permission denied"})
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			err := Check(tt.inputs)
			if err == nil || err.Error() != tt.err {
				t.Errorf("got %v, want %q", err, tt.err)
			}
		})
	}
}

// On a file system that ignores case, two spellings of one directory are
// the same path.
func TestCheckLetterCase(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "platform"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "PLATFORM")); err != nil {
		t.Skip("the file system distinguishes letter case")
	}
	t.Chdir(dir)
	err := Check([]Input{{Value: "platform", Path: "platform", Platform: true}, {Value: "PLATFORM", Path: "PLATFORM"}})
	if err == nil || !strings.Contains(err.Error(), "name the same path") {
		t.Errorf("got %v, want the same path", err)
	}
}
