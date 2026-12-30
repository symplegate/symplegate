package bundle

import "golang.org/x/mod/semver"

// Feature is a part of the format that an agent has to understand.
type Feature struct {
	// Name stands in the message of BUNDLE_AGENT_VERSION.
	Name string
	// Since is the first release of the agent that understands it, or the first
	// candidate if an earlier one of this release does not.
	Since string
	// format is the value format of the credentials that use it; every bundle
	// uses a feature without one.
	format string
}

// features has a line for every part of the format (spec 004, Upgrades and
// versions). A line whose part the first release of the agent lacks gets the
// release that brings it, before that agent is released.
var features = []Feature{
	{Name: "formatVersion 1", Since: "0.1.0"}, // with the types of files, schedule, modules and services
	credentialsOf(FormatString, "0.1.0"),
	credentialsOf(FormatHashes, "0.1.0"),
	credentialsOf(FormatCertificate, "0.1.0"),
	credentialsOf(FormatPrivateKey, "0.1.0"),
}

// Agents returns the oldest agent that can read a bundle of this gwr, and the parts
// of the format that need a newer one in the bundles that use them (spec 015, The
// release of gwr).
func Agents() (oldest string, newer []Feature) { return agents(features) }

func agents(all []Feature) (oldest string, newer []Feature) {
	oldest = minAgent(all, &Manifest{}).Since
	for _, f := range all {
		if Compare(first(f.Since), first(oldest)) > 0 {
			newer = append(newer, f)
		}
	}
	return oldest, newer
}

func credentialsOf(format, since string) Feature {
	return Feature{Name: "credentials of the format " + format, Since: since, format: format}
}

// MinAgent returns the feature of a manifest that needs the newest agent, the
// first one if several need the same.
func MinAgent(m *Manifest) Feature { return minAgent(features, m) }

func minAgent(all []Feature, m *Manifest) Feature {
	used := map[string]bool{"": true}
	for _, c := range m.Credentials {
		used[c.Format] = true
	}
	var out Feature
	for _, f := range all {
		if used[f.format] && (out.Name == "" || Compare(first(f.Since), first(out.Since)) > 0) {
			out = f
		}
	}
	return out
}

// Understands reports whether an agent understands what came with a version. The
// candidates of a release understand what the release does (spec 004, Upgrades and
// versions).
func Understands(agent, since string) bool { return Compare(agent, first(since)) >= 0 }

// first returns the oldest version that a version stands for: a release stands for
// its candidates too, and none of them is older than -0.
func first(version string) string {
	if semver.Prerelease("v"+version) != "" {
		return version
	}
	return version + "-0"
}

// Compare compares two versions without v: a pre-release is older than its
// release.
func Compare(a, b string) int { return semver.Compare("v"+a, "v"+b) }

// validVersion reports whether a text has the form MAJOR.MINOR.PATCH, also
// with a pre-release.
func validVersion(s string) bool { return semver.IsValid("v"+s) && semver.Canonical("v"+s) == "v"+s }
