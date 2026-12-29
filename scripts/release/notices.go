package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// listed is a package as go list prints it.
type listed struct {
	ImportPath, Dir                     string
	Standard                            bool
	Module                              *struct{ Path, Version, Dir string }
	GoFiles, SFiles, HFiles, EmbedFiles []string
}

var (
	licenseFile = regexp.MustCompile(`^(LICEN[CS]E|COPYING|NOTICE|PATENTS)`)
	// granted finds a license in a comment, whose words can stand on several lines.
	granted = regexp.MustCompile(`Permission is hereby granted|Permission to use, copy|Redistribution and use in source`)
	// root is the first line of a schema after its comments.
	root = regexp.MustCompile(`(?m)^<[A-Za-z:]*schema`)
)

// notices writes the licenses and notices of the code of others in one binary
// (spec 013, F-02). The package is written as for scripts/build.sh, and GOOS and
// GOARCH name another system. A license stands in one of four places:
//
//   - a file of Go, or of a module that the binary links
//   - a comment in a source file that the binary links
//   - third_party/notices/<package>.txt, for a package whose module lacks it
//   - the comments of a schema of the W3C (third_party/README.md)
//
// A module without a license file is an error. So is a package of others that
// embeds files and has no third_party/notices/<package>.txt, because a file such
// as a list of certificates can have another license than the code around it.
func notices(w io.Writer, pkg string) error {
	dir, env := ".", []string{"CGO_ENABLED=0"}
	if rest, ok := strings.CutPrefix(pkg, "./wasm/"); ok {
		dir, pkg, env = "wasm", "./"+rest, append(env, "GOOS=wasip1", "GOARCH=wasm")
	}
	golang := func(args ...string) ([]byte, error) {
		c := exec.Command("go", args...)
		c.Dir, c.Env, c.Stderr = dir, append(os.Environ(), env...), os.Stderr
		return c.Output()
	}
	about, err := golang("env", "GOROOT", "GOVERSION")
	if err != nil {
		return err
	}
	goroot, version, _ := strings.Cut(strings.TrimSpace(string(about)), "\n")
	data, err := golang("list", "-deps", "-json=ImportPath,Dir,Standard,Module,GoFiles,SFiles,HFiles,EmbedFiles", pkg)
	if err != nil {
		return err
	}

	const own = "github.com/andreaseri/gatewright"
	// texts holds what stands in files, by its heading, and comments the headings of
	// the files that hold a license in a comment, by the comment.
	texts, comments := map[string]string{}, map[string][]string{}
	add := func(heading, path string) error {
		data, err := os.ReadFile(path)
		texts[heading] = string(data)
		return err
	}
	golangName := "Go " + strings.TrimPrefix(version, "go")
	for _, name := range []string{"LICENSE", "PATENTS"} {
		if err := add(golangName+", "+name, filepath.Join(goroot, name)); err != nil {
			return err
		}
	}
	for d := json.NewDecoder(bytes.NewReader(data)); ; {
		var p listed
		if err := d.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}
		of, top, ours := golangName, goroot, false
		if !p.Standard {
			of, top = p.Module.Path+" "+p.Module.Version, p.Module.Dir
			ours = p.Module.Path == own || strings.HasPrefix(p.Module.Path, own+"/")
		}
		for _, name := range slices.Concat(p.GoFiles, p.SFiles, p.HFiles) {
			path := filepath.Join(p.Dir, name)
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			within, err := filepath.Rel(top, path)
			if err != nil {
				return err
			}
			for _, c := range licenses(string(data)) {
				comments[c] = append(comments[c], of+", "+filepath.ToSlash(within))
			}
		}
		switch {
		case p.Standard:
			continue
		case ours:
			for _, name := range p.EmbedFiles {
				data, err := os.ReadFile(filepath.Join(p.Dir, name))
				if err != nil {
					return err
				}
				if at := root.FindIndex(data); at != nil && bytes.Contains(data[:at[0]], []byte("W3C")) {
					texts[strings.TrimPrefix(p.ImportPath, own+"/")+"/"+name] = string(data[:at[0]])
				}
			}
			continue
		}
		// A directory below the root of the module can hold a license of its own.
		for at := p.Dir; ; at = filepath.Dir(at) {
			entries, err := os.ReadDir(at)
			if err != nil {
				return err
			}
			found := false
			for _, e := range entries {
				if e.IsDir() || !licenseFile.MatchString(e.Name()) {
					continue
				}
				within, err := filepath.Rel(top, filepath.Join(at, e.Name()))
				if err != nil {
					return err
				}
				if err := add(of+", "+filepath.ToSlash(within), filepath.Join(at, e.Name())); err != nil {
					return err
				}
				found = true
			}
			if at == top {
				if !found {
					return fmt.Errorf("%s has no license file", of)
				}
				break
			}
		}
		err := add(of+", "+p.ImportPath, filepath.Join("third_party/notices", filepath.FromSlash(p.ImportPath)+".txt"))
		if errors.Is(err, fs.ErrNotExist) {
			delete(texts, of+", "+p.ImportPath)
			if len(p.EmbedFiles) > 0 {
				return fmt.Errorf("%s embeds %q: write their license into third_party/notices/%[1]s.txt", p.ImportPath, p.EmbedFiles)
			}
		} else if err != nil {
			return err
		}
	}
	for _, text := range slices.Sorted(maps.Keys(comments)) { // a file can hold two licenses
		headings := comments[text]
		slices.Sort(headings)
		texts[strings.Join(slices.Compact(headings), "\n")] += text + "\n"
	}

	var b strings.Builder
	b.WriteString("This binary contains the code of others. Their licenses and notices follow.\n")
	line := strings.Repeat("-", 80)
	for _, heading := range slices.Sorted(maps.Keys(texts)) {
		fmt.Fprintf(&b, "\n%s\n%s\n%s\n\n%s\n", line, heading, line, strings.Trim(texts[heading], "\n"))
	}
	_, err = io.WriteString(w, b.String())
	return err
}

// licenses returns the comments of a source file that hold a license, without the
// signs of a comment.
func licenses(source string) []string {
	var out []string
	var block []string
	end := func() {
		if text := strings.Join(block, "\n"); granted.MatchString(strings.Join(strings.Fields(text), " ")) {
			out = append(out, text+"\n")
		}
		block = nil
	}
	long := false // in a comment that */ ends
	for line := range strings.Lines(source) {
		text := strings.TrimSpace(line)
		switch {
		case long:
			before, _, closed := strings.Cut(line, "*/")
			block = append(block, strings.TrimRight(before, " \t\r\n"))
			if closed {
				long = false
				end()
			}
		case strings.HasPrefix(text, "//"):
			block = append(block, strings.TrimPrefix(strings.TrimPrefix(text, "//"), " "))
		default:
			end()
			if rest, ok := strings.CutPrefix(text, "/*"); ok && !strings.Contains(rest, "*/") {
				long = true
				block = append(block, strings.TrimSpace(rest))
			}
		}
	}
	end()
	return out
}
