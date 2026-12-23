//go:build !unix

package load

import "io/fs"

// dirID identifies a directory by its absolute path where the file system
// offers no file identity.
func dirID(_ fs.FileInfo, abs string) any {
	return abs
}
