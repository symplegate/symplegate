//go:build !darwin

package load

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// storedName returns the name of the last element of path as the file
// system stores it, without listing its directory. Without a way to read
// it, the name is known only where the file system compares letter case:
// if the name with its letter case swapped finds the same entry, it is not
// known, and a segment below a directory that cannot be listed then never
// leads into another input (spec 001, Files, Nested inputs). It does not
// follow a link at the end of path.
func storedName(path string) (string, bool) {
	base := filepath.Base(path)
	info, err := os.Lstat(path)
	if err != nil {
		return "", false
	}
	swapped := strings.Map(func(r rune) rune {
		if unicode.IsUpper(r) {
			return unicode.ToLower(r)
		}
		return unicode.ToUpper(r)
	}, base)
	if swapped == base {
		return base, true
	}
	if other, err := os.Lstat(filepath.Join(filepath.Dir(path), swapped)); err == nil && os.SameFile(info, other) {
		return "", false
	}
	return base, true
}
