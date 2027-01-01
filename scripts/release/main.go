// Command release does what the scripts of a release cannot do in the shell (spec
// 015):
//
//   - release archive <file.tar.gz> <seconds> <name>=<path>... packs files under
//     new names, with the seconds since 1970 as their date. tar and gzip write
//     other bytes on every system.
//   - release section <file.wasm> <name> <path> appends a file to a Wasm module as
//     a custom section, which engines skip.
//   - release notices <package> prints the licenses of the code of others in a
//     binary.
//   - release licenses <package>... fails if a binary links a module under a license
//     that is not allowed.
//   - release json <file.yaml> prints a YAML file as JSON, such as the metadata of a
//     Helm chart, which its config holds.
//   - release images prints a line for each module and image that the catalog of
//     this tree names: the policy, its kind, the image and the digest.
//   - release notes <image of the agent> <digest> prints the notes of a release of
//     spg, with the catalog of this tree.
package main

import (
	"archive/tar"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/symplegate/symplegate/catalog"
	"github.com/symplegate/symplegate/internal/bundle"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) > 3 && args[0] == "archive":
		seconds, err := strconv.ParseInt(args[2], 10, 64)
		if err != nil {
			return err
		}
		f, err := os.Create(args[1])
		if err != nil {
			return err
		}
		defer f.Close()
		if err := archive(f, time.Unix(seconds, 0), args[3:]); err != nil {
			return err
		}
		return f.Close()
	case len(args) == 4 && args[0] == "section":
		content, err := os.ReadFile(args[3])
		if err != nil {
			return err
		}
		f, err := os.OpenFile(args[1], os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err := f.Write(section(args[2], content)); err != nil {
			return err
		}
		return f.Close()
	case len(args) == 2 && args[0] == "notices":
		return notices(os.Stdout, args[1])
	case len(args) > 1 && args[0] == "licenses":
		return checkLicenses(args[1:])
	case len(args) == 2 && args[0] == "json":
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		var content map[string]any
		if err := yaml.Unmarshal(data, &content); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(content)
	case len(args) == 1 && args[0] == "images":
		named, err := artifacts(catalog.Definitions)
		if err != nil {
			return err
		}
		for _, a := range named {
			fmt.Printf("%s@%s %s %s %s\n", a.name, a.version, a.kind, a.image, a.digest)
		}
		return nil
	case len(args) == 3 && args[0] == "notes":
		named, err := artifacts(catalog.Definitions)
		if err != nil {
			return err
		}
		oldest, newer := bundle.Agents()
		return notes(os.Stdout, args[1], args[2], named, oldest, newer)
	}
	return fmt.Errorf("unknown arguments %q", args)
}

// archive writes files, each as <name>=<path>, in the order given. A directory
// of a name comes before the first file in it.
func archive(w io.Writer, date time.Time, files []string) error {
	z := gzip.NewWriter(w)
	t := tar.NewWriter(z)
	seen := map[string]bool{".": true}
	for _, file := range files {
		name, from, ok := strings.Cut(file, "=")
		if !ok {
			return fmt.Errorf("%q is no <name>=<path>", file)
		}
		if dir := path.Dir(name); !seen[dir] {
			seen[dir] = true
			if err := t.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: dir + "/", Mode: 0o755, ModTime: date}); err != nil {
				return err
			}
		}
		content, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		info, err := os.Stat(from)
		if err != nil {
			return err
		}
		mode := int64(0o644)
		if info.Mode()&0o100 != 0 {
			mode = 0o755
		}
		if err := t.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: int64(len(content)), Mode: mode, ModTime: date}); err != nil {
			return err
		}
		if _, err := t.Write(content); err != nil {
			return err
		}
	}
	if err := t.Close(); err != nil {
		return err
	}
	return z.Close()
}

// section is a custom section of the binary format of Wasm: the id 0, the
// length of the rest, the length of the name, the name and the content.
func section(name string, content []byte) []byte {
	rest := binary.AppendUvarint(nil, uint64(len(name)))
	rest = append(append(rest, name...), content...)
	return append(binary.AppendUvarint([]byte{0}, uint64(len(rest))), rest...)
}
