// Package version names the build of gwr in messages.
package version

import (
	"runtime/debug"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// Phrase names this build in a message: "gwr v1.4.0" for a release, "this
// version of gwr" for any other build. The Go tool chain records the
// version, of go install …@v1.4.0 as well as of a build from the tagged
// commit.
func Phrase() string {
	if v, ok := Release(); ok {
		return "gwr v" + v
	}
	return "this version of gwr"
}

// Release returns the version of the tag that this build was made from,
// without the v, false for any other build.
func Release() (string, bool) {
	info, _ := debug.ReadBuildInfo()
	return release(info)
}

// release reads the version of the main module; info is nil if the build
// records nothing. That of a build between two releases, a pseudo-version,
// or from a changed working tree, with +dirty, is no version: it would
// change messages and bundles with every commit.
func release(info *debug.BuildInfo) (string, bool) {
	if info == nil || !semver.IsValid(info.Main.Version) || module.IsPseudoVersion(info.Main.Version) || semver.Build(info.Main.Version) != "" {
		return "", false
	}
	return strings.TrimPrefix(info.Main.Version, "v"), true
}
