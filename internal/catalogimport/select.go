package catalogimport

import (
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/model"
)

// choose returns the definitions that the import adds, sorted as the catalog
// is, for the policies named, or for all if policies is nil. held are the
// versions that the platform holds by name (spec 014, What the import copies).
func (c Catalog) choose(held map[string][]string, policies []string) []Definition {
	var out []Definition
	for i, d := range c {
		if policies != nil && !slices.Contains(policies, d.Name) {
			continue
		}
		// Only the highest version of each major is ever added, and the
		// next definition is a higher version if it has the same name.
		highest := i+1 == len(c) || c[i+1].Name != d.Name
		if !highest && major(c[i+1].Version) == major(d.Version) {
			continue
		}
		// sameMajor is true if the platform holds a version of this major.
		// update is false if one of them is as high as d, and says nothing
		// without sameMajor. above is true if the platform holds no version
		// of this major or a higher one.
		sameMajor, update, above := false, true, true
		for _, v := range held[d.Name] {
			if major(v) == major(d.Version) {
				sameMajor, above = true, false
				update = update && model.CompareVersions(v, d.Version) < 0
			} else if model.CompareVersions(v, d.Version) > 0 {
				above = false
			}
		}
		if sameMajor && update || highest && above {
			out = append(out, d)
		}
	}
	return out
}

// major returns the major version of a valid version.
func major(version string) string {
	m, _, _ := strings.Cut(version, ".")
	return m
}
