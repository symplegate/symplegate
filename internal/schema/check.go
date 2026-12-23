package schema

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// CodeSchema is the finding of the schema stage.
var CodeSchema = finding.Define("SCHEMA")

// Violation is a SCHEMA finding and the instance location it is about: map
// keys and list indexes, one token each, from the root of the document. The
// decode stage leaves out the part of the resource that contains it.
type Violation struct {
	finding.Finding
	Location []string
}

// Check checks one loaded resource. A wrong apiVersion and an unknown or
// missing kind are reported at that field, or at the start of the document,
// and the document is not checked further; a document the load stage left
// out for another reason is not checked at all. Otherwise the document is
// validated against the schema of its kind, with one finding per problem as
// report counts them. An error means the embedded schemas are broken.
func Check(r *load.Resource) ([]Violation, error) {
	c := checker{root: r.Doc.Root, doc: r.Doc, units: []finding.Unit{r.Unit()}}
	if c.envelope(r) || r.Left {
		return c.out, nil
	}
	ks, err := compiled()
	if err != nil {
		return nil, err
	}
	value, bad := c.root.Plain()
	var ve *jsonschema.ValidationError
	if err := ks.byKind[r.Kind].Validate(value); err != nil && !errors.As(err, &ve) {
		return nil, err
	}
	c.report(ks, value, ve, bad)
	return c.out, nil
}

type checker struct {
	root  *source.Node
	doc   *source.Document
	units []finding.Unit
	out   []Violation
}

// envelope reports a document that is no resource of spec 001, and whether
// it did.
func (c *checker) envelope(r *load.Resource) bool {
	if c.root.Kind != source.Mapping {
		c.addStart(nil, "the document must be a map with apiVersion, kind, metadata and spec")
		return true
	}
	reported := false
	if k, v := c.root.Entry("apiVersion"); k == nil {
		c.addStart([]string{"apiVersion"}, "apiVersion is missing")
		reported = true
	} else if text, _ := v.Text(); text != model.APIVersion {
		c.add([]string{"apiVersion"}, v, "apiVersion: must be %s", model.APIVersion)
		reported = true
	}
	if k, v := c.root.Entry("kind"); k == nil {
		c.addStart([]string{"kind"}, "kind is missing")
		reported = true
	} else if !r.Known {
		var names []string
		for _, k := range model.Kinds() {
			names = append(names, string(k))
		}
		c.add([]string{"kind"}, v, "kind: must be one of %s", strings.Join(names, ", "))
		reported = true
	}
	return reported
}

func (c *checker) add(location []string, n *source.Node, format string, args ...any) {
	c.out = append(c.out, Violation{
		Finding: finding.Finding{
			Code:     CodeSchema,
			Severity: finding.Error,
			Position: finding.Position{File: n.File, Line: n.Line, Column: n.Column},
			Message:  fmt.Sprintf(format, args...),
			Units:    c.units,
		},
		Location: location,
	})
}

// addStart reports at the start of the document.
func (c *checker) addStart(location []string, format string, args ...any) {
	c.add(location, &source.Node{File: c.root.File, Line: c.doc.Line, Column: c.doc.Column}, format, args...)
}

// report writes the findings of one validation (spec 001, Common envelope):
// one per innermost error, per missing required field, per unknown field and
// per value that JSON cannot represent, except that
//   - a field that is not allowed where it stands, by a false schema, by a
//     not in a then or as an unknown field, is one finding at its key, and
//     nothing at or below it is reported;
//   - the errors at or below a value that JSON cannot represent are about
//     the placeholder that stands in for it, and are left out;
//   - a value of the wrong type is one finding, and nothing below it is
//     reported;
//   - a value is one finding, however many constraints of its own form it
//     fails;
//   - duplicates in a list are found by gwr among the items without an
//     error of their own, each later one once, because the library stops
//     at the first pair.
//
// value is the converted document; top is nil if it is valid.
func (c *checker) report(ks *kindSchemas, value any, top *jsonschema.ValidationError, bad []source.Bad) {
	leaves := collect(top, nil, nil)
	var badAt, falseAt, outAt, typeAt, errAt [][]string
	for _, b := range bad {
		badAt = append(badAt, b.Location)
	}
	for _, e := range leaves {
		loc := e.InstanceLocation
		if _, ok := e.ErrorKind.(*kind.UniqueItems); !ok {
			errAt = append(errAt, loc)
		}
		switch k := e.ErrorKind.(type) {
		case *kind.FalseSchema:
			falseAt = append(falseAt, loc)
		case *kind.AdditionalProperties:
			if !atOrBelow(loc, badAt) {
				for _, p := range k.Properties {
					outAt = append(outAt, child(loc, p))
				}
			}
		case *kind.Not:
			field, okNot := ks.notRequired(e.SchemaURL)
			if _, okIf := ks.thenCondition(e.SchemaURL); okIf && okNot {
				outAt = append(outAt, child(loc, field))
			}
		case *kind.Type:
			if !atOrBelow(loc, badAt) {
				typeAt = append(typeAt, loc)
			}
		}
	}
	once := map[string]bool{}
	for _, e := range leaves {
		loc := e.InstanceLocation
		_, isFalse := e.ErrorKind.(*kind.FalseSchema)
		_, isType := e.ErrorKind.(*kind.Type)
		switch {
		case isFalse && (below(loc, falseAt) || atOrBelow(loc, outAt)):
			continue
		case !isFalse && (atOrBelow(loc, badAt) || atOrBelow(loc, falseAt) || atOrBelow(loc, outAt)):
			continue
		case below(loc, typeAt), !isType && !isFalse && atOrBelow(loc, typeAt):
			continue
		}
		_, isUnique := e.ErrorKind.(*kind.UniqueItems)
		if isFalse || isUnique || !aboutMembers(e.ErrorKind) {
			at := fmt.Sprintf("%t %t %q", isFalse, isUnique, loc)
			if once[at] {
				continue
			}
			once[at] = true
		}
		if isUnique {
			c.duplicates(loc, value, append(errAt, badAt...))
			continue
		}
		c.leaf(ks, e)
	}
	for _, b := range bad {
		if atOrBelow(b.Location, falseAt) || atOrBelow(b.Location, outAt) || below(b.Location, typeAt) {
			continue
		}
		c.add(b.Location, b.Node, "%s: the value cannot be represented in JSON", c.path(b.Location))
	}
}

// duplicates reports every item of the list at location that equals an
// earlier one, both without an error of their own (at or below one of
// errAt), at the later item.
func (c *checker) duplicates(location []string, value any, errAt [][]string) {
	items, _ := valueAt(value, location).([]any)
	clean := func(i int) bool {
		item := child(location, strconv.Itoa(i))
		return !slices.ContainsFunc(errAt, func(l []string) bool { return hasPrefix(l, item) })
	}
	for j := range items {
		if !clean(j) {
			continue
		}
		for i := range j {
			if clean(i) && jsonEqual(items[i], items[j]) {
				later := child(location, strconv.Itoa(j))
				c.add(later, c.value(later), "%s: the same as %s", c.path(later), c.path(child(location, strconv.Itoa(i))))
				break
			}
		}
	}
}

// valueAt returns the part of a converted value at location, or nil.
func valueAt(v any, location []string) any {
	for _, token := range location {
		switch x := v.(type) {
		case map[string]any:
			v = x[token]
		case []any:
			i, err := strconv.Atoi(token)
			if err != nil || i < 0 || i >= len(x) {
				return nil
			}
			v = x[i]
		default:
			return nil
		}
	}
	return v
}

// jsonEqual compares two converted values as JSON Schema does: numbers by
// value, whether int64, float64 or json.Number.
func jsonEqual(a, b any) bool {
	if x, ok := exactNumber(a); ok {
		y, ok := exactNumber(b)
		return ok && x.Cmp(y) == 0
	}
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			if w, ok := y[k]; !ok || !jsonEqual(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !jsonEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return a == b
}

// exactNumber returns the exact value of a converted number.
func exactNumber(v any) (*big.Rat, bool) {
	switch n := v.(type) {
	case int64:
		return new(big.Rat).SetInt64(n), true
	case float64:
		return new(big.Rat).SetFloat64(n), true
	case json.Number:
		return new(big.Rat).SetString(string(n))
	}
	return nil, false
}

// collect returns the innermost errors below e, in the order of the library.
// A PropertyNames error counts as innermost, and its location is repaired.
func collect(e, parent *jsonschema.ValidationError, leaves []*jsonschema.ValidationError) []*jsonschema.ValidationError {
	if e == nil {
		return leaves
	}
	_, isNames := e.ErrorKind.(*kind.PropertyNames)
	if isNames && parent != nil {
		e.InstanceLocation = namesLocation(e, parent)
	}
	if len(e.Causes) == 0 || isNames {
		return append(leaves, e)
	}
	for _, cause := range e.Causes {
		leaves = collect(cause, e, leaves)
	}
	return leaves
}

// aboutMembers reports whether an error kind is about the fields or items
// of a value rather than about the value itself.
func aboutMembers(k jsonschema.ErrorKind) bool {
	switch k.(type) {
	case *kind.Required, *kind.DependentRequired, *kind.AdditionalProperties, *kind.PropertyNames, *kind.UniqueItems, *kind.Not:
		return true
	}
	return false
}

// atOrBelow reports whether location is one of the locations or below one.
func atOrBelow(location []string, locations [][]string) bool {
	return slices.ContainsFunc(locations, func(l []string) bool { return hasPrefix(location, l) })
}

// below reports whether location is strictly below one of the locations.
func below(location []string, locations [][]string) bool {
	return slices.ContainsFunc(locations, func(l []string) bool { return len(location) > len(l) && hasPrefix(location, l) })
}

// namesLocation returns the location of a PropertyNames error. The library
// does not copy it, so later steps of the validation overwrite its tokens;
// its length stays right. It is rebuilt from the location of the parent
// error, which is copied, and the properties between the two schemas.
func namesLocation(e, parent *jsonschema.ValidationError) []string {
	loc := slices.Clone(parent.InstanceLocation)
	extra := len(e.InstanceLocation) - len(loc)
	if extra <= 0 {
		return loc
	}
	_, fragment, _ := split(e.SchemaURL)
	var names []string
	for rest := strings.TrimSuffix(fragment, "/propertyNames"); ; {
		i := strings.LastIndex(rest, "/properties/")
		if i < 0 {
			break
		}
		names = append([]string{rest[i+len("/properties/"):]}, names...)
		rest = rest[:i]
	}
	if len(names) < extra {
		return loc
	}
	for _, n := range names[len(names)-extra:] {
		loc = append(loc, strings.ReplaceAll(strings.ReplaceAll(n, "~1", "/"), "~0", "~"))
	}
	return loc
}

func hasPrefix(location, prefix []string) bool {
	return len(location) >= len(prefix) && slices.Equal(location[:len(prefix)], prefix)
}

// leaf reports one innermost error. Messages name fields by path and quote
// no value of the resource, only values of the schema.
func (c *checker) leaf(ks *kindSchemas, e *jsonschema.ValidationError) {
	loc := e.InstanceLocation
	switch k := e.ErrorKind.(type) {
	case *kind.Required:
		if cond, ok := ks.thenCondition(e.SchemaURL); ok {
			at := c.field(child(loc, cond.field))
			for _, m := range k.Missing {
				c.add(child(loc, m), at, "%s%s is required with %s", c.prefix(loc), m, cond.phrase())
			}
			return
		}
		at := c.entry(loc)
		if chain, ok := ks.elseConditions(e.SchemaURL); ok {
			for _, m := range k.Missing {
				var names []string
				for _, cond := range chain {
					names = append(names, cond.field)
				}
				c.add(child(loc, m), at, "%sneeds %s or %s", c.prefix(loc), strings.Join(names, ", "), m)
			}
			return
		}
		for _, m := range k.Missing {
			c.add(child(loc, m), at, "%s%s is missing", c.prefix(loc), m)
		}
	case *kind.DependentRequired:
		at := c.field(child(loc, k.Prop))
		for _, m := range k.Missing {
			c.add(child(loc, m), at, "%s%s is required with %s", c.prefix(loc), m, k.Prop)
		}
	case *kind.AdditionalProperties:
		names := slices.Clone(k.Properties)
		slices.Sort(names)
		for _, p := range names {
			c.add(child(loc, p), c.key(child(loc, p)), "%s: unknown field", c.path(child(loc, p)))
		}
	case *kind.FalseSchema:
		c.add(loc, c.key(loc), "%s: %s", c.path(loc), ks.falseReason(e.SchemaURL))
	case *kind.Not:
		cond, okIf := ks.thenCondition(e.SchemaURL)
		field, okNot := ks.notRequired(e.SchemaURL)
		if !okIf || !okNot {
			c.add(loc, c.field(loc), "%s: %s", c.path(loc), describe(e.ErrorKind, e.SchemaURL))
			return
		}
		c.add(child(loc, field), c.field(loc), "%s%s is not allowed with %s", c.prefix(loc), field, cond.phrase())
	case *kind.PropertyNames:
		form := "does not have the required form"
		cause := e
		for len(cause.Causes) == 1 {
			cause = cause.Causes[0]
		}
		if cause != e && len(cause.Causes) == 0 {
			form = describe(cause.ErrorKind, cause.SchemaURL)
		}
		c.add(child(loc, k.Property), c.key(child(loc, k.Property)), "%s: key %q %s", c.path(loc), k.Property, form)
	default:
		c.add(loc, c.value(loc), "%s: %s", c.path(loc), describe(e.ErrorKind, e.SchemaURL))
	}
}

// child returns location with token appended, without sharing its array.
func child(location []string, token string) []string {
	return append(slices.Clip(location), token)
}

// value is the node at location, or the nearest node above it that exists.
func (c *checker) value(location []string) *source.Node {
	for l := location; ; l = l[:len(l)-1] {
		if _, v, ok := c.root.At(l); ok {
			return v
		}
		if len(l) == 0 {
			return c.root
		}
	}
}

// key is the key node of the entry at location; for a list item its first
// key, or the item itself if it is no map with keys.
func (c *checker) key(location []string) *source.Node {
	k, v, ok := c.root.At(location)
	switch {
	case !ok:
		return c.value(location)
	case k != nil:
		return k
	case len(location) == 0:
		return &source.Node{File: c.root.File, Line: c.doc.Line, Column: c.doc.Column}
	case v.Kind == source.Mapping && len(v.Content) > 0:
		return v.Content[0]
	}
	return v
}

// entry is where a missing field is reported (spec 001, Findings): the key
// of the entry that lacks it, the first key of a list item, or the start of
// the document for a top-level field.
func (c *checker) entry(location []string) *source.Node {
	return c.key(location)
}

// field is where a finding about a field as a whole is reported (spec 001,
// Findings): the key if its value is a map, as for a missing field, and the
// value otherwise.
func (c *checker) field(location []string) *source.Node {
	if _, v, ok := c.root.At(location); ok && v.Kind == source.Mapping {
		return c.key(location)
	}
	return c.value(location)
}

// prefix is the path of the entry a message is about, followed by ": ", or
// nothing for the document itself.
func (c *checker) prefix(location []string) string {
	if len(location) == 0 {
		return ""
	}
	return c.path(location) + ": "
}

// path writes a location as messages name fields: keys joined by ".", list
// indexes in brackets, without the leading spec.
func (c *checker) path(location []string) string {
	if len(location) == 1 && location[0] == "spec" {
		return "spec"
	}
	var b strings.Builder
	n := c.root
	for i, token := range location {
		isIndex := n != nil && n.Kind == source.Sequence
		if n != nil {
			_, n, _ = n.At([]string{token})
		}
		switch {
		case i == 0 && token == "spec":
			continue
		case isIndex:
			fmt.Fprintf(&b, "[%s]", token)
		default:
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			b.WriteString(token)
		}
	}
	return b.String()
}
