// Package resolve computes which policies apply to which API (spec 002). It
// knows neither the scope nor how a finding is reported; internal/validate
// does.
package resolve

import (
	"regexp"
	"strings"

	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/selector"
)

var versionSuffix = regexp.MustCompile(`^.+-(v(?:0|[1-9][0-9]*))$`)

// Version returns the value of the label gatewright.org/version of an API:
// the suffix -v<number> of its name without the hyphen, or v1.
func Version(api string) string {
	if m := versionSuffix.FindStringSubmatch(api); m != nil {
		return m[1]
	}
	return "v1"
}

// Labels returns the effective labels of an API of a group: its own ones,
// without those that have the prefix of the built-in labels
// (LABEL_RESERVED), and the built-in ones.
func Labels(group string, a *model.API) map[string]string {
	out := map[string]string{}
	if a.Labels.Set() {
		for k, v := range a.Labels.V {
			if !strings.HasPrefix(k, selector.Prefix) {
				out[k] = v.V
			}
		}
	}
	out[selector.Group] = group
	out[selector.API] = a.Name
	out[selector.Version] = Version(a.Name)
	return out
}
