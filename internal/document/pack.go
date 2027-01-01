package document

import (
	"path"
	"strings"

	"github.com/symplegate/symplegate/internal/bundle"
)

// Pack returns where a document lies below the files of its group,
// @<digest>/<path>, and the content of all files at their paths there (spec
// 005, Validator data). files holds the content of the document and of every
// file it refers to, directly or indirectly, by their absolute paths with
// "/".
func Pack(root string, files map[string][]byte) (at string, packed map[string][]byte) {
	dir := path.Dir(root)
	for name := range files {
		for !strings.HasPrefix(name, below(dir)) && dir != path.Dir(dir) {
			dir = path.Dir(dir)
		}
	}
	within := func(name string) string { return strings.TrimPrefix(name, below(dir)) }
	digests := map[string]string{}
	for name, data := range files {
		digests[within(name)] = bundle.Digest(data)
	}
	to := bundle.DataDir(digests) + "/"
	packed = map[string][]byte{}
	for name, data := range files {
		packed[to+within(name)] = data
	}
	return to + within(root), packed
}

// below returns what the names of all files in a directory start with.
func below(dir string) string { return strings.TrimSuffix(dir, "/") + "/" }
