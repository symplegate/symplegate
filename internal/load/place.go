package load

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/symplegate/symplegate/internal/finding"
)

// Place returns the directory that path names, if a file there is read from
// a --platform input (spec 014, Where the files go): as an absolute path, and
// as findings write it. It need not exist. The error says why such a file is
// not read, or that the path names no directory. Place reads no file, so its
// answer does not depend on what else is wrong below the inputs.
func Place(inputs []Input, path string) (abs, written string, err error) {
	t := &tree{lists: map[string][]fs.DirEntry{}}
	for i := range inputs {
		in := &inputs[i]
		abs, err := filepath.Abs(in.Path)
		if err != nil {
			return "", "", reason(err)
		}
		info, err := os.Stat(abs)
		if err != nil {
			return "", "", reason(err)
		}
		t.areas = append(t.areas, newArea(in, abs, realPath(abs), info.IsDir()))
	}
	line, err := filepath.Abs(path)
	if err != nil {
		return "", "", reason(err)
	}
	// The directory of an input that lies deepest on the path takes the
	// file. An input that names a file takes no other one.
	isDir := func(a *area) bool { return a.dir }
	var input *area
	var rest []string
	levels := t.match(line, line, new([]string))
	for _, l := range levels {
		if i := slices.IndexFunc(l.areas, isDir); i >= 0 && !l.spelling {
			input, rest = l.areas[i], l.rest
		}
	}
	if input == nil {
		return "", "", errors.New("it lies in no directory that --platform names")
	}
	if !input.in.Platform {
		return "", "", fmt.Errorf("its files belong to %s", input.in.Option())
	}
	if slices.ContainsFunc(levels, func(l level) bool { return l.spelling && slices.Contains(l.areas, input) }) {
		return "", "", fmt.Errorf("it goes through a symbolic link below %s", input.in.Option())
	}
	abs, written = input.abs, input.written
	missing := false
	for _, seg := range rest {
		parent := abs
		abs, written = filepath.Join(abs, seg), finding.Path(written, seg)
		if strings.HasPrefix(seg, ".") {
			return "", "", fmt.Errorf("spg does not read %s, because its name starts with a dot", written)
		}
		if !utf8.ValidString(seg) {
			return "", "", fmt.Errorf("spg cannot read %s, because its name is not UTF-8", written)
		}
		if missing {
			continue
		}
		info, err := os.Lstat(abs)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			missing = true
		case err != nil:
			return "", "", reason(err)
		case info.Mode()&fs.ModeSymlink != 0:
			return "", "", fmt.Errorf("spg does not read %s, because it is a symbolic link", written)
		case !info.IsDir():
			return "", "", fmt.Errorf("%s is not a directory", written)
		case !t.entry(parent, seg):
			return "", "", fmt.Errorf("%s exists in another spelling, such as another letter case", written)
		}
	}
	return abs, written, nil
}
