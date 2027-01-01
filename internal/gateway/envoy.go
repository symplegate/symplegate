package gateway

import (
	"strings"

	"golang.org/x/mod/semver"

	"github.com/symplegate/symplegate/internal/imageref"
	"github.com/symplegate/symplegate/internal/model"
)

// MinimumEnvoy is the oldest Envoy version that the renderer supports (spec
// 003, Envoy version).
const MinimumEnvoy = "1.40.0"

// EnvoyVersion returns the version in the tag of an Envoy image, without the
// "v" in front of it, false if the tag has another form.
func EnvoyVersion(image string) (string, bool) {
	v, ok := strings.CutPrefix(imageref.Tag(image), "v")
	return v, ok && model.ValidVersion(v)
}

// SupportedEnvoy reports whether the renderer supports an Envoy version.
func SupportedEnvoy(version string) bool {
	return model.CompareVersions(version, MinimumEnvoy) >= 0
}

// ReleaseTag reports whether the tag of an image is the version of a release,
// MAJOR.MINOR.PATCH, or of a candidate, with a pre-release part.
func ReleaseTag(image string) bool {
	v := "v" + imageref.Tag(image)
	return semver.IsValid(v) && semver.Canonical(v) == v
}
