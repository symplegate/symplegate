// Package imageref reads the names of OCI images and says which sources cover a
// repository (spec 011, Sources). gwr checks a configuration with it and the
// agent a bundle, so it depends on nothing.
package imageref

import (
	"regexp"
	"strconv"
	"strings"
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

// Covers reports whether a repository is source or lies below it, by whole
// path segments; a "/" at the end of source does not count (spec 011,
// Sources). The text is compared as it is written.
func Covers(source, repository string) bool {
	rest, ok := strings.CutPrefix(repository, strings.TrimSuffix(source, "/"))
	return ok && (rest == "" || strings.HasPrefix(rest, "/"))
}

// form is that of Gateway.spec.bundle.repository (spec 011), with a host.
var form = regexp.MustCompile(`^([A-Za-z0-9](?:[-A-Za-z0-9]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[-A-Za-z0-9]*[A-Za-z0-9])?)*)(?::([0-9]+))?/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*$`)

// Valid reports whether a text names a repository with its host. As for Docker
// and cosign, a first segment without a dot or a port is no host.
func Valid(name string) bool {
	m := form.FindStringSubmatch(name)
	if m == nil || m[2] == "" && !strings.Contains(m[1], ".") && m[1] != "localhost" {
		return false
	}
	port, err := strconv.ParseUint(m[2], 10, 16)
	return m[2] == "" || err == nil && port > 0
}

var tag = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)

// ValidTag reports whether a text can be a tag in a registry.
func ValidTag(s string) bool { return tag.MatchString(s) }
