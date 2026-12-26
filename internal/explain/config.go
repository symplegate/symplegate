package explain

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/source"
)

// config is a merged config, or an effective rate limit, as it is printed:
// without the values of credentials, and with every path from the working
// directory (spec 002, Resolved model).
type config struct {
	*resolve.Value
	know Knowledge
	// secrets are the locations of the credentials that some version of the
	// definition marks.
	secrets map[string]bool
	// entries are the sources of an instance, nil for a rate limit.
	entries []*resolve.Entry
}

func newConfig(know Knowledge, definition string, v *resolve.Value, entries []*resolve.Entry) *config {
	c := &config{Value: v, know: know, secrets: map[string]bool{}, entries: entries}
	for _, loc := range know.Credentials(definition, plain(v)) {
		c.secrets[locationKey(loc)] = true
	}
	return c
}

func locationKey(loc []string) string { return fmt.Sprintf("%q", loc) }

func below(loc []string, token string) []string { return append(slices.Clip(loc), token) }

// plain returns a merged value as encoding/json reads it.
func plain(v *resolve.Value) any {
	switch v.Node.Resolved().Kind {
	case source.Mapping:
		out := make(map[string]any, len(v.Props))
		for name, p := range v.Props {
			out[name] = plain(p)
		}
		return out
	case source.Sequence:
		out := make([]any, len(v.Items))
		for i, x := range v.Items {
			out[i] = plain(x)
		}
		return out
	}
	out, _ := v.Node.Plain()
	return out
}

// secret reports whether a value is a credential, which is one value
// whatever it contains.
func (c *config) secret(v *resolve.Value, loc []string) bool {
	return v.Credential() || slices.ContainsFunc(v.Nodes(), c.know.Credential) || c.secrets[locationKey(loc)]
}

// print returns the whole config for the JSON output.
func (c *config) print() any { return c.printed(c.Value, nil) }

func (c *config) printed(v *resolve.Value, loc []string) any {
	if c.secret(v, loc) && !empty(v, loc) {
		return reference(v)
	}
	switch v.Node.Resolved().Kind {
	case source.Mapping:
		out := make(map[string]any, len(v.Props))
		for name, p := range v.Props {
			out[name] = c.printed(p, below(loc, name))
		}
		return out
	case source.Sequence:
		out := make([]any, len(v.Items))
		for i, x := range v.Items {
			out[i] = c.printed(x, below(loc, strconv.Itoa(i)))
		}
		return out
	}
	if v.File != "" {
		return c.know.Path(v.Node)
	}
	if n, ok := v.Node.Number(); ok {
		return json.Number(decimal(n))
	}
	out, _ := v.Node.Plain()
	return out
}

// empty reports whether a value is the config itself without any property,
// which hides nothing.
func empty(v *resolve.Value, loc []string) bool { return len(loc) == 0 && len(v.Props) == 0 }

// reference is what is printed of a credential: { credential: <path> } as it
// is, and nothing of any other value.
func reference(v *resolve.Value) any {
	if p := v.Props["credential"]; p != nil && len(v.Props) == 1 {
		if path, ok := p.Node.Text(); ok {
			return map[string]any{"credential": path}
		}
	}
	return "<credential>"
}

// decimal writes a number with all its digits, without an exponent and
// without zeros at the end.
func decimal(n *big.Rat) string {
	digits, _ := n.FloatPrec() // exact, as every number in YAML is a decimal fraction
	return n.FloatString(digits)
}

// sources returns, in the shape of the config, where its values come from:
// the index of the entry, the field of the API, or default.
func (c *config) sources() any { return c.sourcesOf(c.Value, nil) }

func (c *config) sourcesOf(v *resolve.Value, loc []string) any {
	if secret := c.secret(v, loc); (secret || !v.Merged() && len(loc) > 0) && !empty(v, loc) {
		return c.source(v, loc)
	}
	out := make(map[string]any, len(v.Props))
	for name, p := range v.Props {
		out[name] = c.sourcesOf(p, below(loc, name))
	}
	return out
}

func (c *config) source(v *resolve.Value, loc []string) any {
	if e := setBy(v, loc); e != nil {
		return slices.Index(c.entries, e)
	}
	if f := fromAPI(v); f != nil {
		return f.Field()
	}
	return "default"
}

// setBy returns the entry that last changed anything at or below a place, nil
// if none did. The config itself always exists, so config: {} sets nothing.
func setBy(v *resolve.Value, loc []string) *resolve.Entry {
	if len(loc) == 0 && v.Entry != nil && !sets(v.Entry, loc) {
		return nil
	}
	return v.Entry
}

// sets reports whether an entry has a value at a place; its config needs a
// property for that.
func sets(e *resolve.Entry, loc []string) bool {
	s := e.Settings()
	if s.Node == nil {
		return false
	}
	_, n, ok := s.Node.Resolved().At(loc)
	return ok && (len(loc) > 0 || len(n.Content) > 0)
}

// fromAPI returns the value that x-from takes from a field of the API at or
// below a value, nil if there is none. An API has only one of the two fields.
func fromAPI(v *resolve.Value) *resolve.Value {
	if v.Origin == resolve.FromAPI {
		return v
	}
	for _, p := range v.Props {
		if f := fromAPI(p); f != nil {
			return f
		}
	}
	return nil
}

// field is a value that x-from takes from a field of the API.
type field struct {
	property
	*resolve.Value
}

// fields returns the values from fields of the API, sorted by path. A
// credential that no entry set is one of them if a value below it is.
func (c *config) fields() []field {
	var out []field
	var walk func(v *resolve.Value, loc []string)
	walk = func(v *resolve.Value, loc []string) {
		if c.secret(v, loc) || v.Origin == resolve.FromAPI {
			if f := fromAPI(v); f != nil && setBy(v, loc) == nil {
				out = append(out, field{loc, f})
			}
			return
		}
		for name, p := range v.Props {
			walk(p, below(loc, name))
		}
	}
	walk(c.Value, nil)
	slices.SortFunc(out, func(a, b field) int { return a.compare(b.property) })
	return out
}

// property is the location of a value in a config.
type property []string

// path names the property in the text output.
func (p property) path() string {
	if len(p) == 0 {
		return "config"
	}
	return strings.Join(p, ".")
}

// compare orders properties by their paths. Two can have the same one,
// because a key can hold a dot.
func (p property) compare(o property) int {
	return cmp.Or(cmp.Compare(p.path(), o.path()), slices.Compare(p, o))
}

// change is a property that a lower level changed.
type change struct {
	property
	// first is the entry that set the property first; replaced is true if a
	// lower level may set any value, and false if it can only narrow it.
	first    *resolve.Entry
	replaced bool
}

// changes returns the properties that a lower level changed, sorted by path.
func (c *config) changes() []change {
	var out []change
	var walk func(v *resolve.Value, loc []string)
	walk = func(v *resolve.Value, loc []string) {
		secret := c.secret(v, loc)
		if !secret && (v.Merged() || len(loc) == 0) {
			for name, p := range v.Props {
				walk(p, below(loc, name))
			}
			return
		}
		last := setBy(v, loc)
		if last == nil {
			return
		}
		first := c.entries[slices.IndexFunc(c.entries, func(e *resolve.Entry) bool { return sets(e, loc) })]
		if last.Below(first) {
			out = append(out, change{loc, first, secret || v.Mode == "override"})
		}
	}
	walk(c.Value, nil)
	slices.SortFunc(out, func(a, b change) int { return a.compare(b.property) })
	return out
}
