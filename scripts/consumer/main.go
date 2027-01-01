// Command consumer checks what an author gets from the SDK of this tree. With a
// directory and a version, it also packs the SDK as this version into the directory,
// in the form of a module proxy (spec 019, The consumer check):
//
//	consumer [<directory> <version>]
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/zip"
)

const (
	root = "github.com/andreaseri/gatewright"
	sdk  = root + "/sdk"
	// goLine is the oldest Go with which an author can build a policy (concept,
	// Tool chain). Whoever raises it decides so here.
	goLine = "1.26.0"
)

func main() {
	if len(os.Args) != 1 && len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: consumer [<directory> <version>]")
		os.Exit(2)
	}
	gomod, err := check()
	if err == nil && len(os.Args) == 3 {
		err = pack(os.Args[1], module.Version{Path: sdk, Version: os.Args[2]}, gomod)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "consumer:", err)
		os.Exit(1)
	}
}

// check returns sdk/go.mod, or an error with everything that is wrong in the SDK.
func check() ([]byte, error) {
	ours, err := os.ReadFile("sdk/go.mod")
	if err != nil {
		return nil, err
	}
	theirs := map[string][]byte{}
	for _, name := range []string{"go.mod", "wasm/go.mod"} {
		if theirs[name], err = os.ReadFile(name); err != nil {
			return nil, err
		}
	}
	problems, err := checkModule(ours, theirs)
	if err != nil {
		return nil, err
	}
	if len(problems) == 0 { // with a wrong go.mod, go list fails for reasons that do not help
		problems, err = internalTypes("sdk")
		if err != nil {
			return nil, err
		}
	}
	if len(problems) > 0 {
		return nil, errors.New(strings.Join(problems, "\n"))
	}
	return ours, nil
}

// checkModule returns what is wrong with sdk/go.mod. Only the main module can use a
// replace, so an author would get none of it. The libraries have the versions of the
// other two modules: the policies of this repository are tested with those, and an
// author gets those of sdk/go.mod.
func checkModule(ours []byte, theirs map[string][]byte) ([]string, error) {
	s, err := modfile.Parse("sdk/go.mod", ours, nil)
	if err != nil {
		return nil, err
	}
	var out []string
	problem := func(format string, args ...any) { out = append(out, "sdk/go.mod: "+fmt.Sprintf(format, args...)) }
	if s.Module == nil || s.Module.Mod.Path != sdk {
		problem("the module is not %s", sdk)
	}
	if s.Go == nil || s.Go.Version != goLine {
		problem("the go line is not %s, which every author needs", goLine)
	}
	if s.Toolchain != nil {
		problem("it names the tool chain %s", s.Toolchain.Name)
	}
	for _, p := range s.Replace {
		problem("it replaces %s", p.Old.Path)
	}
	versions := map[string]string{}
	for _, m := range s.Require {
		versions[m.Mod.Path] = m.Mod.Version
		if m.Mod.Path == root || strings.HasPrefix(m.Mod.Path, root+"/") {
			problem("it requires %s", m.Mod.Path)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(theirs)) {
		f, err := modfile.Parse(name, theirs[name], nil)
		if err != nil {
			return nil, err
		}
		for _, m := range f.Require {
			if v, ok := versions[m.Mod.Path]; ok && v != m.Mod.Version {
				problem("%s has the version %s, and %s in %s: run go get %[1]s@%[3]s in sdk/", m.Mod.Path, v, m.Mod.Version, name)
			}
		}
	}
	return out, nil
}

// pack writes the module as go downloads it from a proxy (go.dev/ref/mod, GOPROXY
// protocol).
func pack(proxy string, m module.Version, gomod []byte) error {
	dir := filepath.Join(proxy, filepath.FromSlash(m.Path), "@v")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	info, err := json.Marshal(struct {
		Version string
		Time    time.Time
	}{m.Version, time.Now().UTC()})
	if err != nil {
		return err
	}
	name := filepath.Join(dir, m.Version)
	if err := errors.Join(os.WriteFile(name+".info", info, 0o644), os.WriteFile(name+".mod", gomod, 0o644)); err != nil {
		return err
	}
	f, err := os.Create(name + ".zip")
	if err != nil {
		return err
	}
	return errors.Join(zip.CreateFromDir(f, m, "sdk"), f.Close())
}
