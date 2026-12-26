package schema

import (
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// The values of properties marked x-type: duration and x-type: cidr (spec
// 002, Durations and networks). The marks restrict a string like pattern
// does, wherever draft 2020-12 applies the subschema that holds them, and
// ignore every other value.

// The names under which a violation is reported, keys of formats. A format of
// a configSchema is not asserted, so one with such a name is never reported.
const (
	formDuration = "x-type duration"
	formCIDR     = "x-type cidr"
)

// valueForms says for each x-type that restricts strings how a violation is
// named and which strings it allows.
var valueForms = map[string]struct {
	form  string
	valid func(string) bool
}{
	"duration": {formDuration, func(s string) bool { _, ok := ParseDuration(s); return ok }},
	"cidr":     {formCIDR, func(s string) bool { _, ok := ParseCIDR(s); return ok }},
}

var durationPattern = regexp.MustCompile(`^[0-9]+(?:ms|s|m|h)$`)

// ParseDuration reads <integer>(ms|s|m|h), false for another form or a
// duration longer than time.Duration can hold.
func ParseDuration(s string) (time.Duration, bool) {
	if !durationPattern.MatchString(s) {
		return 0, false
	}
	d, err := time.ParseDuration(s)
	return d, err == nil
}

// ParseCIDR reads an IPv4 or IPv6 network <address>/<length>, false for
// another form, for an address with a bit set behind the length, which Envoy
// would set to zero without a message, and for an IPv4-mapped IPv6 address,
// which would count as an IPv6 network. netip.ParsePrefix accepts neither
// zones nor leading zeros.
func ParseCIDR(s string) (netip.Prefix, bool) {
	p, err := netip.ParsePrefix(s)
	if err != nil || p != p.Masked() || p.Addr().Is4In6() {
		return netip.Prefix{}, false
	}
	return p, true
}

// valueForm is the assertion of x-type: duration or x-type: cidr in a
// compiled configSchema.
type valueForm string

func (f valueForm) Validate(ctx *jsonschema.ValidatorContext, v any) {
	form := valueForms[string(f)]
	if s, ok := v.(string); ok && !form.valid(s) {
		// The kind of a format, so that a violation is reported like that of
		// any other restriction of the value; describe names the form.
		ctx.AddError(&kind.Format{Got: v, Want: form.form})
	}
}

// badValues calls report for every string in v, a value of the subschemas a
// at loc, that has another form than a mark demands which is found as
// merging finds it: through properties, additionalProperties, items, $ref
// and allOf, and no other keyword (spec 002, Durations and networks).
func (m *mergeView) badValues(a applied, v any, loc []string, report func(loc []string, form string)) {
	if len(a) == 0 {
		return
	}
	switch v := v.(type) {
	case string:
		for _, st := range m.statements(a, "x-type") {
			name, _ := st.value.(string)
			if f, ok := valueForms[name]; ok && !f.valid(v) {
				report(loc, f.form)
				return
			}
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			m.badValues(m.property(a, k), v[k], child(loc, k), report)
		}
	case []any:
		for i, item := range v {
			m.badValues(m.item(a, i), item, child(loc, strconv.Itoa(i)), report)
		}
	}
}
