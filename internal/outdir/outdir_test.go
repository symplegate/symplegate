package outdir

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// tree makes files, directories (with "/" at the end) and links (name>target)
// in a new working directory.
func tree(t *testing.T, names ...string) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, name := range names {
		link, target, isLink := strings.Cut(name, ">")
		must(t, os.MkdirAll(filepath.Dir(link), 0o755))
		switch {
		case isLink:
			must(t, os.Symlink(target, link))
		case strings.HasSuffix(name, "/"):
			must(t, os.MkdirAll(name, 0o755))
		default:
			must(t, os.WriteFile(name, []byte("old"), 0o644))
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// all lists what the working directory holds.
func all(t *testing.T) []string {
	t.Helper()
	var out []string
	must(t, filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if path != "." {
			out = append(out, path)
		}
		return err
	}))
	return out
}

func text(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestCheck(t *testing.T) {
	tree(t, "empty/", "full/.keep", "file", "real/sub/", "link>real/sub", "dangling>nowhere")
	before := all(t)
	for path, want := range map[string]struct{ err, file string }{
		"new":             {"", "new/x"},
		"a/b/c":           {"", "a/b/c/x"},
		"empty":           {"", "empty/x"},
		"./empty/":        {"", "empty/x"},
		"link":            {"", "real/sub/x"},
		"missing/../out":  {"", "out/x"},
		"link/../out":     {"", "out/x"},
		"full":            {"cannot write -o full: the directory is not empty", ""},
		".":               {"cannot write -o .: the directory is not empty", ""},
		"missing/../full": {"cannot write -o missing/../full: the directory is not empty", ""},
		"file":            {"cannot write -o file: not a directory", ""},
		"file/x":          {"cannot write -o file/x: not a directory", ""},
		"dangling":        {"cannot write -o dangling: the target of the link does not exist", ""},
		"dangling/x":      {"cannot write -o dangling/x: the target of the link does not exist", ""},
		"dangling/a/b":    {"cannot write -o dangling/a/b: the target of the link does not exist", ""},
	} {
		d, err := Check("-o", path)
		if text(err) != want.err || (d == nil) != (want.err != "") {
			t.Errorf("%s: %v, want %q", path, err, want.err)
			continue
		}
		if !slices.Equal(all(t), before) {
			t.Fatalf("%s: Check changed the directory: %q", path, all(t))
		}
		if d == nil {
			continue
		}
		if err := d.Write("x", nil); err != nil {
			t.Errorf("%s: %v", path, err)
		}
		if _, err := os.Stat(want.file); err != nil {
			t.Errorf("%s: %v", path, err)
		}
		d.Undo()
		if !slices.Equal(all(t), before) {
			t.Fatalf("%s: Undo leaves %q, want %q", path, all(t), before)
		}
	}
}

func TestWithin(t *testing.T) {
	tree(t, "platform/x/", "link>platform", "\u00f6/")
	here, err := os.Getwd()
	must(t, err)
	for _, tt := range []struct {
		path, dir string
		want      bool
	}{
		{"platform", "platform", true},
		{"platform/out/a", "platform", true},
		{"link/out", "platform", true},
		{"platform/new/check", "link/new", true},
		{"platform/out", "link", true},
		{"Platform/out", "platform", true},
		{"Out", "out", true},
		{"out/check", "out", true},
		{"out/../check", "out", false},
		{"platform", ".", true},
		{"../" + filepath.Base(here) + "/platform/n", "platform", true},
		{here + "/platform/n", "platform", true},
		{"out", "platform", false},
		{"platform2", "platform", false},
		{".", "platform", false},
	} {
		if got := Within(tt.path, tt.dir); got != tt.want {
			t.Errorf("Within(%q, %q) = %t", tt.path, tt.dir, got)
		}
	}
	// A file system that takes both forms of a letter for the same name.
	if _, err := os.Stat("o\u0308"); err == nil && !Within("o\u0308/a", "\u00f6") {
		t.Error("two names of one directory are not the same")
	}
}

// What a run wrote is removed after an error, and nothing else.
func TestUndo(t *testing.T) {
	tree(t, "before/")
	for _, path := range []string{"o/p", "before"} {
		d, err := Check("-o", path)
		must(t, err)
		must(t, d.Write("envoy/lds.yaml", []byte("x")))
		must(t, os.WriteFile(path+"/envoy/cds.yaml", []byte("of somebody else"), 0o644))
		if got, want := text(d.Write("envoy/cds.yaml", nil)), "cannot write "+path+"/envoy/cds.yaml: file exists"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		d.Undo()
		if data, err := os.ReadFile(path + "/envoy/cds.yaml"); string(data) != "of somebody else" {
			t.Errorf("%s: the file of somebody else is gone: %q, %v", path, data, err)
		}
		if _, err := os.Stat(path + "/envoy/lds.yaml"); err == nil {
			t.Errorf("%s: the file of the run is still there", path)
		}
		must(t, os.Remove(path+"/envoy/cds.yaml"))
		d.Undo() // has nothing left to remove
		must(t, os.Remove(path+"/envoy"))
	}
	if got, want := all(t), []string{"before", "o", "o/p"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Two runs at once can need the same new directory above their own.
func TestWriteSiblings(t *testing.T) {
	tree(t)
	for range 1000 {
		var wg sync.WaitGroup
		var errs [2]error
		for i, path := range []string{"out/0", "out/1"} {
			d := &Dir{path: path}
			wg.Go(func() { errs[i] = d.Write("envoy/cds.yaml", nil) })
		}
		wg.Wait()
		must(t, errors.Join(errs[:]...))
		must(t, os.RemoveAll("out"))
	}
}

func TestWriteDenied(t *testing.T) {
	if os.Getuid() <= 0 {
		t.Skip("no permission is missing")
	}
	tree(t)
	d, err := Check("-o", "o/p")
	must(t, err)
	must(t, d.Write("envoy/lds.yaml", nil))
	must(t, os.Chmod("o/p/envoy", 0o555))
	for _, name := range []string{"envoy/cds.yaml", "envoy/rds/a.yaml"} {
		if got, want := text(d.Write(name, nil)), "cannot write o/p/"+name+": permission denied"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	must(t, os.Chmod("o/p/envoy", 0o755))
	d.Undo()
	if got := all(t); len(got) > 0 {
		t.Errorf("%q is left", got)
	}
}

func TestWriteModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no modes")
	}
	tree(t)
	must(t, os.Mkdir("umask", 0o777))
	must(t, os.WriteFile("umask/file", nil, 0o666))
	d, err := Check("-o", "out")
	must(t, err)
	must(t, d.Write("envoy/lds.yaml", []byte("text")))
	mode := func(path string) fs.FileMode {
		i, err := os.Stat(path)
		must(t, err)
		return i.Mode().Perm()
	}
	if want := mode("umask") & 0o755; mode("out") != want || mode("out/envoy") != want {
		t.Errorf("directories have %v and %v, want %v", mode("out"), mode("out/envoy"), want)
	}
	if want := mode("umask/file") & 0o644; mode("out/envoy/lds.yaml") != want {
		t.Errorf("the file has %v, want %v", mode("out/envoy/lds.yaml"), want)
	}
	if data, _ := os.ReadFile("out/envoy/lds.yaml"); string(data) != "text" {
		t.Errorf("the file holds %q", data)
	}
}

// Existing adds to a directory that holds files, replaces none of them, and
// Undo leaves them. Its errors have the name of the directory, not its path.
func TestExisting(t *testing.T) {
	tree(t, "dir/a/old", "dir/b>a")
	before := all(t)
	d := Existing("./dir/", "name")
	must(t, d.Write("a/new", []byte("new")))
	must(t, d.Write("c/d/new", []byte("new")))
	for name, want := range map[string]string{
		"a/old":   "cannot write name/a/old: file exists",
		"a/new":   "cannot write name/a/new: file exists",
		"a/old/x": "cannot write name/a/old/x: not a directory",
	} {
		if err := text(d.Write(name, []byte("x"))); err != want {
			t.Errorf("Write(%q): %q, want %q", name, err, want)
		}
	}
	if data, err := os.ReadFile("dir/a/old"); err != nil || string(data) != "old" {
		t.Errorf("dir/a/old holds %q, %v", data, err)
	}
	d.Undo()
	if after := all(t); !slices.Equal(after, before) {
		t.Errorf("after Undo %q, want %q", after, before)
	}

	// A directory that does not exist yet is created, and removed again.
	d = Existing("dir/x/y", "name")
	must(t, d.Write("new", []byte("new")))
	d.Undo()
	if after := all(t); !slices.Equal(after, before) {
		t.Errorf("after Undo %q, want %q", after, before)
	}
}
