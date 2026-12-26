//go:build !unix

package load

import (
	"io/fs"
	"path/filepath"
	"strings"
)

// dirID identifies a directory by its absolute path with every link
// resolved, where the file system offers no file identity.
func dirID(_ fs.FileInfo, abs string) any {
	return realPath(abs)
}

// linkID identifies a symbolic link itself, not its target: by the
// directory that holds it, with links resolved, and its name, in lower case
// for the file systems without file identity, which ignore case.
func linkID(_ fs.FileInfo, abs string) any {
	return "link:" + filepath.Join(realPath(filepath.Dir(abs)), strings.ToLower(filepath.Base(abs)))
}
