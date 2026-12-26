// Package version names the build of gwr in messages.
package version

import (
	"runtime/debug"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// Phrase names this build in a message: "gwr v1.4.0" for a release, "this
// version of gwr" for any other build. The Go tool chain records the
// version, of go install …@v1.4.0 as well as of a build from the tagged
// commit.
func Phrase() string {
	info, _ := debug.ReadBuildInfo()
	return phrase(info)
}

// phrase reads the version of the main module; info is nil if the build
// records nothing. That of a build between two releases, a pseudo-version,
// or from a changed working tree, with +dirty, is no version: it would
// change the messages with every commit.
func phrase(info *debug.BuildInfo) string {
	if info == nil || !semver.IsValid(info.Main.Version) || module.IsPseudoVersion(info.Main.Version) || semver.Build(info.Main.Version) != "" {
		return "this version of gwr"
	}
	return "gwr " + info.Main.Version
}
