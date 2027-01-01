package schema

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/source"
)

// CodeSchema is the finding of the schema stage.
var CodeSchema = finding.Define("SCHEMA", finding.Error, "A resource breaks the JSON Schema of its kind, for example a field is missing, unknown or of the wrong type.")

// CodeDefSchemaInvalid is the finding of a configSchema that is no valid
// JSON Schema of draft 2020-12, refers outside itself or uses an extension
// wrongly (spec 001, Policies and definitions).
var CodeDefSchemaInvalid = finding.Define("DEF_SCHEMA_INVALID", finding.Error, "The `configSchema` of a policy definition is no valid JSON Schema of draft 2020-12, holds an unknown keyword, refers outside itself, or uses an extension wrongly.")

// Violation is a SCHEMA finding and the instance location it is about: map
// keys and list indexes, one token each, from the root of the document. The
// decode stage leaves out the part of the resource that contains it.
type Violation struct {
	finding.Finding
	Location []string
	// missing reports a property that required or dependentRequired lacks.
	missing bool
	// At is the location of the field the finding points to when another
	// field makes the missing one required: the field the if of a then
	// tests, or the field of a dependentRequired. It is nil otherwise.
	At []string
	// name reports a violation of propertyNames, about the name of the key
	// at Location rather than its value.
	name bool
	// Where is the location of the value whose key or value the position is
	// that of: for a missing property the map that lacks it, or At. Key is
	// true if the violation is about that property itself, because it is
	// unknown, ruled out by false or has a name that is not allowed.
	Where []string
	Key   bool
	// Same is the location of the earlier element that one of a list
	// equals, nil for any other violation.
	Same []string
}

// Missing reports whether the violation is about a property that is missing,
// which is the last token of Location.
func (v Violation) Missing() bool { return v.missing }

// owner returns the location a violation belongs to when the errors at or
// below a location are dropped: that of the map that holds the key for a
// violation of propertyNames, since the name of a key is not part of its
// value (spec 001, Credentials).
func (v Violation) owner() []string {
	if v.name {
		return v.Location[:len(v.Location)-1]
	}
	return v.Location
}

// Check checks one loaded resource. A wrong apiVersion and an unknown or
// missing kind are reported at that field, or at the start of the document,
// and the document is not checked further; a document the load stage left
// out for another reason is not checked at all. Otherwise the document is
// validated against the schema of its kind, with one finding per problem as
// report counts them. An error means the embedded schemas are broken.
func Check(r *load.Resource) ([]Violation, error) {
	c := checker{locator: documentLocator(r.Doc), units: []finding.Unit{r.Unit()}, code: CodeSchema}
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
	c.reserved(r, c.root, nil)
	return c.out, nil
}

// reservedText begins every placeholder that spg writes into a bundle.
const reservedText = "${spg:credential:"

// reserved reports every key and every value at or below location that holds
// reservedText, because the agent would replace it with a secret (spec 001,
// Common envelope). It adds nothing to what another finding is about.
func (c *checker) reserved(r *load.Resource, n *source.Node, location []string) {
	covers := func(l []string, value bool) bool {
		return slices.ContainsFunc(c.out, func(v Violation) bool {
			return !v.missing && hasPrefix(l, v.Location) && !(value && v.name)
		})
	}
	switch n.Kind {
	case source.Scalar:
		if strings.Contains(n.Value, reservedText) && !r.BadName(n) {
			c.add(location, n, "%s: must not contain %s, which only spg writes", c.path(location), reservedText)
		}
	case source.Mapping:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			l := child(location, k.Value)
			if strings.Contains(k.Value, reservedText) && !r.BadName(k) && !covers(l, false) {
				c.addTo(location, l, k, "%s: the name must not contain %s, which only spg writes", c.path(location), reservedText)
				c.out[len(c.out)-1].Key = true
				continue
			}
			if !covers(l, true) {
				c.reserved(r, v, l)
			}
		}
	case source.Sequence:
		for i, item := range n.Content {
			if l := child(location, strconv.Itoa(i)); !covers(l, true) {
				c.reserved(r, item, l)
			}
		}
	}
}

type checker struct {
	locator
	units []finding.Unit
	// code is the code of the findings: SCHEMA for a document, the code of
	// a rule for a configSchema or a config.
	code finding.Code
	// config is the configSchema when the checker checks a value against
	// one, for the field an if tests and the values it may quote.
	config *ConfigSchema
	out    []Violation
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
			Code:     c.code,
			Severity: c.code.Severity(),
			Position: finding.Position{File: n.File, Line: n.Line, Column: n.Column},
			Message:  fmt.Sprintf(format, args...),
			Units:    c.units,
		},
		Location: location,
		Where:    location,
	})
}

// addTo reports as add does, for a member of the value at where.
func (c *checker) addTo(where, location []string, n *source.Node, format string, args ...any) {
	c.add(location, n, format, args...)
	c.out[len(c.out)-1].Where = where
}

// addAt reports a missing field at location at the field at, which makes
// it required: at its value, or at its key if its value is a map.
func (c *checker) addAt(location, at []string, format string, args ...any) {
	c.addTo(at, location, c.field(at), format, args...)
	c.out[len(c.out)-1].At = at
	c.out[len(c.out)-1].missing = true
}

// addStart reports at the start of the document.
func (c *checker) addStart(location []string, format string, args ...any) {
	c.add(location, c.start, format, args...)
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
//   - duplicates in a list are found by spg among the items without an
//     error of their own, each later one once, because the library stops
//     at the first pair.
//
// value is the converted document; top is nil if it is valid.
func (c *checker) report(ks *kindSchemas, value any, top *jsonschema.ValidationError, bad []source.Bad) {
	leaves := collect(top, nil, nil)
	// The library visits patternProperties and dependentSchemas in random
	// order, and only the first of several errors of a value is reported.
	slices.SortStableFunc(leaves, func(a, b *jsonschema.ValidationError) int { return strings.Compare(a.SchemaURL, b.SchemaURL) })
	var badAt, falseAt, outAt, typeAt, errAt [][]string
	extra := map[string]int{} // the number of unknown fields in a map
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
				extra[fmt.Sprintf("%q", loc)] = len(k.Properties)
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
		if k, ok := e.ErrorKind.(*kind.MaxProperties); ok && k.Got-extra[fmt.Sprintf("%q", loc)] <= k.Want {
			continue // only the unknown fields are too many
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
			if clean(i) && source.Equal(items[i], items[j]) {
				later := child(location, strconv.Itoa(j))
				same := child(location, strconv.Itoa(i))
				c.add(later, c.value(later), "%s: the same as %s", c.path(later), c.path(same))
				c.out[len(c.out)-1].Same = same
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

// collect returns the innermost errors below e, in the order of the library.
// A PropertyNames error counts as innermost.
func collect(e, parent *jsonschema.ValidationError, leaves []*jsonschema.ValidationError) []*jsonschema.ValidationError {
	if e == nil {
		return leaves
	}
	_, isNames := e.ErrorKind.(*kind.PropertyNames)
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

func hasPrefix(location, prefix []string) bool {
	return len(location) >= len(prefix) && slices.Equal(location[:len(prefix)], prefix)
}

// leaf reports one innermost error. Messages name fields by path and quote
// no value of the resource, only values of the schema.
func (c *checker) leaf(ks *kindSchemas, e *jsonschema.ValidationError) {
	loc := e.InstanceLocation
	switch k := e.ErrorKind.(type) {
	case *kind.Required:
		if cond, ok := c.thenCondition(ks, e.SchemaURL, loc); ok {
			tested := child(loc, cond.field)
			for _, m := range k.Missing {
				c.addAt(child(loc, m), tested, "%s%s is required with %s", c.prefix(loc), m, cond.phrase())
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
				c.addTo(loc, child(loc, m), at, "%sneeds %s or %s", c.prefix(loc), strings.Join(names, ", "), m)
			}
			return
		}
		for _, m := range k.Missing {
			c.addTo(loc, child(loc, m), at, "%s%s is missing", c.prefix(loc), m)
			c.out[len(c.out)-1].missing = true
		}
	case *kind.DependentRequired:
		for _, m := range k.Missing {
			c.addAt(child(loc, m), child(loc, k.Prop), "%s%s is required with %s", c.prefix(loc), m, k.Prop)
		}
	case *kind.AdditionalProperties:
		names := slices.Clone(k.Properties)
		slices.Sort(names)
		for _, p := range names {
			c.add(child(loc, p), c.key(child(loc, p)), "%s: unknown field", c.path(child(loc, p)))
			c.out[len(c.out)-1].Key = true
		}
	case *kind.FalseSchema:
		c.add(loc, c.key(loc), "%s: %s", c.path(loc), ks.falseReason(e.SchemaURL))
		c.out[len(c.out)-1].Key = true
	case *kind.Not:
		cond, okIf := ks.thenCondition(e.SchemaURL)
		field, okNot := ks.notRequired(e.SchemaURL)
		if !okIf || !okNot {
			c.add(loc, c.field(loc), "%s: %s", c.path(loc), c.describe(e))
			return
		}
		c.addTo(loc, child(loc, field), c.field(loc), "%s%s is not allowed with %s", c.prefix(loc), field, cond.phrase())
	case *kind.PropertyNames:
		form := "does not have the required form"
		cause := e
		for len(cause.Causes) == 1 {
			cause = cause.Causes[0]
		}
		if cause != e && len(cause.Causes) == 0 {
			form = c.describe(cause)
		}
		c.add(child(loc, k.Property), c.key(child(loc, k.Property)), "%s: key %q %s", c.path(loc), k.Property, form)
		c.out[len(c.out)-1].name, c.out[len(c.out)-1].Key = true, true
	default:
		c.add(loc, c.value(loc), "%s: %s", c.path(loc), c.describe(e))
	}
}

// child returns location with token appended, without sharing its array.
func child(location []string, token string) []string {
	return append(slices.Clip(location), token)
}

// locator finds the nodes of a tree by location and names them in
// messages: a document, or a value inside one such as a configSchema.
type locator struct {
	root *source.Node
	// start is where the root itself is reported as a key: the start of a
	// document, or the key of the field whose value is the root.
	start *source.Node
	// base is the path of the root in messages, empty for a document.
	base string
}

func documentLocator(doc *source.Document) locator {
	return locator{root: doc.Root, start: &source.Node{File: doc.Root.File, Line: doc.Line, Column: doc.Column}}
}

// value is the node at location, or the nearest node above it that exists.
func (c *locator) value(location []string) *source.Node {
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
func (c *locator) key(location []string) *source.Node {
	k, v, ok := c.root.At(location)
	switch {
	case !ok:
		return c.value(location)
	case k != nil:
		return k
	case len(location) == 0:
		return c.start
	case v.Kind == source.Mapping && len(v.Content) > 0:
		return v.Content[0]
	}
	return v
}

// entry is where a missing field is reported (spec 001, Findings): the key
// of the entry that lacks it, the first key of a list item, or the start of
// the document for a top-level field.
func (c *locator) entry(location []string) *source.Node {
	return c.key(location)
}

// field is where a finding about a field as a whole is reported (spec 001,
// Findings): the key if its value is a map, as for a missing field, and the
// value otherwise.
func (c *locator) field(location []string) *source.Node {
	if _, v, ok := c.root.At(location); ok && v.Kind == source.Mapping {
		return c.key(location)
	}
	return c.value(location)
}

// prefix is the path of the entry a message is about, followed by ": ", or
// nothing for the document itself.
func (c *locator) prefix(location []string) string {
	if p := c.path(location); p != "" {
		return p + ": "
	}
	return ""
}

// path writes a location as messages name fields: keys joined by ".", list
// indexes in brackets, without the leading spec of a document, after the
// path of the root.
func (c *locator) path(location []string) string {
	if c.base == "" && len(location) == 1 && location[0] == "spec" {
		return "spec"
	}
	var b strings.Builder
	b.WriteString(c.base)
	n := c.root
	for i, token := range location {
		isIndex := n != nil && n.Kind == source.Sequence
		if n != nil {
			_, n, _ = n.At([]string{token})
		}
		switch {
		case c.base == "" && i == 0 && token == "spec":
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
