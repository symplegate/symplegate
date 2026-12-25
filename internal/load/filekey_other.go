//go:build !unix

package load

import "io/fs"

// dirID identifies a directory by its absolute path with every link
// resolved, where the file system offers no file identity.
func dirID(_ fs.FileInfo, abs string) any {
	return realPath(abs)
}
