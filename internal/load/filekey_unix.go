//go:build unix

package load

import (
	"io/fs"
	"syscall"
)

// dirID identifies a directory whatever path reaches it, so that a file that
// two inputs reach through a link or another letter case is read once.
func dirID(info fs.FileInfo, abs string) any {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return [2]uint64{uint64(st.Dev), st.Ino}
	}
	return realPath(abs)
}

// linkID identifies a symbolic link itself, not its target, from the
// information that Lstat gives.
func linkID(info fs.FileInfo, abs string) any {
	return dirID(info, abs)
}
