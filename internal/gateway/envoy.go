package gateway

import (
	"strings"

	"github.com/andreaseri/gatewright/internal/imageref"
	"github.com/andreaseri/gatewright/internal/model"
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

// ReleaseTag reports whether the tag of an image is a release version,
// MAJOR.MINOR.PATCH.
func ReleaseTag(image string) bool { return model.ValidVersion(imageref.Tag(image)) }
