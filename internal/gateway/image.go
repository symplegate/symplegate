package gateway

import (
	"strings"

	"github.com/andreaseri/gatewright/internal/model"
)

// Tag returns the tag of an image reference without digest, "" if it has
// none.
func Tag(image string) string {
	name := image[strings.LastIndex(image, "/")+1:]
	_, tag, _ := strings.Cut(name, ":")
	return tag
}

// Repository returns an image reference without digest and without its tag.
func Repository(image string) string { return strings.TrimSuffix(image, ":"+Tag(image)) }

// ReleaseTag reports whether the tag of an image is a release version,
// MAJOR.MINOR.PATCH.
func ReleaseTag(image string) bool { return model.ValidVersion(Tag(image)) }

// Covers reports whether a repository is source or lies below it, by whole
// path segments; a "/" at the end of source does not count (spec 011,
// Sources). The text is compared as it is written.
func Covers(source, repository string) bool {
	rest, ok := strings.CutPrefix(repository, strings.TrimSuffix(source, "/"))
	return ok && (rest == "" || strings.HasPrefix(rest, "/"))
}
