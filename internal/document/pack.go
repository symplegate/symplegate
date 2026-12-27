package document

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
)

// Pack returns where a document lies below the files of its group,
// @<digest>/<path>, and the paths of all files below that directory (spec 005,
// Validator data). files holds the content of the document and of every file
// it refers to, directly or indirectly, by their absolute paths with "/".
func Pack(root string, files map[string][]byte) (at string, paths map[string]string) {
	dir := path.Dir(root)
	for name := range files {
		for !strings.HasPrefix(name, below(dir)) && dir != path.Dir(dir) {
			dir = path.Dir(dir)
		}
	}
	paths = map[string]string{}
	for name := range files {
		paths[name] = strings.TrimPrefix(name, below(dir))
	}
	sum := sha256.New()
	for _, name := range slices.SortedFunc(maps.Keys(files), func(a, b string) int { return strings.Compare(paths[a], paths[b]) }) {
		fmt.Fprintf(sum, "%s\x00%x\n", paths[name], sha256.Sum256(files[name]))
	}
	return fmt.Sprintf("@%x", sum.Sum(nil))[:13] + "/" + paths[root], paths
}

// below returns what the names of all files in a directory start with.
func below(dir string) string { return strings.TrimSuffix(dir, "/") + "/" }
