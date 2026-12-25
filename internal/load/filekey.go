package load

import "path/filepath"

// realPath returns abs with every link resolved, or abs if that fails. A
// directory identified by its path is identified by this one, so that the
// inventory, which reads the directories through the path of their input,
// and key, which resolves the links of a named path, agree.
func realPath(abs string) string {
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		return r
	}
	return abs
}
