package schema

// These tests pin the behaviour of github.com/santhosh-tekuri/jsonschema/v6
// that the schema stage of spec 001 relies on. A failure after a library
// update means the schema stage, or a sentence of
// specs/001-resource-model/spec.md, has to be revisited.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

func parse(t *testing.T, s string) any {
	t.Helper()
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(s))
	if err != nil {
		t.Fatalf("parse %s: %v", s, err)
	}
	return v
}

func compile(t *testing.T, c *jsonschema.Compiler, docs map[string]string, root string) (*jsonschema.Schema, error) {
	t.Helper()
	for name, doc := range docs {
		if err := c.AddResource(base+name, parse(t, doc)); err != nil {
			t.Fatalf("add %s: %v", name, err)
		}
	}
	return c.Compile(base + root)
}

// leaf is an innermost error with its kind and location.
type leaf struct {
	kind     string
	location string
}

func leaves(err error) []leaf {
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return nil
	}
	var out []leaf
	var walk func(*jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			out = append(out, leaf{kind: fmt.Sprintf("%T", e.ErrorKind), location: "/" + strings.Join(e.InstanceLocation, "/")})
			return
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	slices.SortFunc(out, func(a, b leaf) int { return strings.Compare(a.location+a.kind, b.location+b.kind) })
	return out
}

// The kind schemas refer to each other with relative $ref, without $id, and
// resolve against the URL given to AddResource.
func TestJSONSchemaRelativeRefBetweenResources(t *testing.T) {
	s, err := compile(t, newCompiler(), map[string]string{
		"group.json":  `{"type":"object","properties":{"policies":{"type":"object","additionalProperties":{"$ref":"policy.json#/properties/spec"}}}}`,
		"policy.json": `{"type":"object","properties":{"spec":{"type":"object","properties":{"ref":{"type":"string"}}}}}`,
	}, "group.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	got := leaves(s.Validate(map[string]any{"policies": map[string]any{"audit": map[string]any{"ref": 5}}}))
	want := []leaf{{kind: "*kind.Type", location: "/policies/audit/ref"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// The default loader reads local files, so a $ref in a user's configSchema
// could read any file. With the refusing loader the same $ref fails.
func TestJSONSchemaLoaders(t *testing.T) {
	target := filepath.Join(t.TempDir(), "other.json")
	if err := os.WriteFile(target, []byte(`{"type":"string"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	doc := fmt.Sprintf(`{"$ref":%q}`, "file://"+filepath.ToSlash(target))

	defaultCompiler := jsonschema.NewCompiler()
	defaultCompiler.DefaultDraft(jsonschema.Draft2020)
	if _, err := compile(t, defaultCompiler, map[string]string{"def.json": doc}, "def.json"); err != nil {
		t.Errorf("default loader: %v, want the local file to be read", err)
	}

	_, err := compile(t, newCompiler(), map[string]string{"def.json": doc}, "def.json")
	var le *jsonschema.LoadURLError
	// LoadURLError does not unwrap, so its cause is checked directly.
	if !errors.As(err, &le) || !errors.Is(le.Err, errRefused) {
		t.Errorf("refusing loader: error %T (%v), want *jsonschema.LoadURLError caused by the refusing loader", err, err)
	}
}

// URLs below json-schema.org are served from the embedded metaschemas without
// asking the loader, so gwr itself rejects a $ref that leaves a configSchema.
func TestJSONSchemaMetaschemaURLsBypassTheLoader(t *testing.T) {
	if _, err := compile(t, newCompiler(), map[string]string{
		"r.json": `{"$ref":"https://json-schema.org/draft/2020-12/schema"}`,
	}, "r.json"); err != nil {
		t.Errorf("compile: %v, want the metaschema to be found without the loader", err)
	}
}

// A required field added by then is reported at the object, and SchemaURL
// names the then, so gwr can point to the field that the if tests.
func TestJSONSchemaFailedThen(t *testing.T) {
	s, err := compile(t, newCompiler(), map[string]string{
		"s.json": `{"type":"object","properties":{"secretStore":{"type":"object","if":{"properties":{"type":{"const":"vault"}}},"then":{"required":["address"]}}}}`,
	}, "s.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	var ve *jsonschema.ValidationError
	if !errors.As(s.Validate(map[string]any{"secretStore": map[string]any{"type": "vault"}}), &ve) {
		t.Fatal("no validation error")
	}
	e := ve.Causes[0]
	if _, ok := e.ErrorKind.(*kind.Required); !ok || !slices.Equal(e.InstanceLocation, []string{"secretStore"}) || !strings.HasSuffix(e.SchemaURL, "/properties/secretStore/then") {
		t.Errorf("got %T at %q from %s, want Required at [secretStore] from .../then", e.ErrorKind, e.InstanceLocation, e.SchemaURL)
	}
}

// Required and AdditionalProperties are reported at the object that is
// incomplete or has the unknown key, not at the key itself.
func TestJSONSchemaErrorLocations(t *testing.T) {
	s, err := compile(t, newCompiler(), map[string]string{
		"k.json": `{"type":"object","additionalProperties":false,"properties":{"spec":{"type":"object","required":["owner"],"additionalProperties":false,"properties":{"owner":{"type":"string"},"n":{"type":"integer","minimum":1}}}}}`,
	}, "k.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	got := leaves(s.Validate(map[string]any{"spec": map[string]any{"n": 0, "extra": true}, "other": 1}))
	want := []leaf{
		{kind: "*kind.AdditionalProperties", location: "/"},
		{kind: "*kind.AdditionalProperties", location: "/spec"},
		{kind: "*kind.Required", location: "/spec"},
		{kind: "*kind.Minimum", location: "/spec/n"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// One Required error lists every missing name and one AdditionalProperties
// error every unknown key, so gwr splits them into one finding each.
func TestJSONSchemaErrorsListSeveralNames(t *testing.T) {
	s, err := compile(t, newCompiler(), map[string]string{
		"k.json": `{"type":"object","required":["a","b"],"additionalProperties":false,"properties":{"a":{},"b":{}}}`,
	}, "k.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	var ve *jsonschema.ValidationError
	if !errors.As(s.Validate(map[string]any{"x": 1, "y": 2}), &ve) {
		t.Fatal("no validation error")
	}
	for _, c := range ve.Causes {
		switch k := c.ErrorKind.(type) {
		case *kind.Required:
			if !slices.Equal(k.Missing, []string{"a", "b"}) {
				t.Errorf("Required.Missing = %v, want [a b]", k.Missing)
			}
		case *kind.AdditionalProperties:
			names := slices.Sorted(slices.Values(k.Properties))
			if !slices.Equal(names, []string{"x", "y"}) {
				t.Errorf("AdditionalProperties.Properties = %v, want x and y", k.Properties)
			}
		default:
			t.Errorf("unexpected error kind %T", c.ErrorKind)
		}
	}
}

// The causes of a PropertyNames error are located relative to the key, not
// in the instance, so gwr places the finding at the key itself.
func TestJSONSchemaPropertyNamesCauseLocation(t *testing.T) {
	s, err := compile(t, newCompiler(), map[string]string{
		"k.json": `{"type":"object","properties":{"m":{"type":"object","propertyNames":{"pattern":"^[a-z]+$"}}}}`,
	}, "k.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	var ve *jsonschema.ValidationError
	if !errors.As(s.Validate(map[string]any{"m": map[string]any{"Bad": 1}}), &ve) {
		t.Fatal("no validation error")
	}
	pn := ve.Causes[0]
	k, ok := pn.ErrorKind.(*kind.PropertyNames)
	if !ok || k.Property != "Bad" || !slices.Equal(pn.InstanceLocation, []string{"m"}) {
		t.Fatalf("got %T %+v at %q, want PropertyNames for Bad at [m]", pn.ErrorKind, pn.ErrorKind, pn.InstanceLocation)
	}
	if cause := pn.Causes[0]; len(cause.InstanceLocation) != 0 {
		t.Errorf("cause location %q, want the empty location", cause.InstanceLocation)
	}
}

// The location of a PropertyNames error is the validator's own slice, not a
// copy: validating later properties overwrites its tokens, while its length
// stays right. Check rebuilds it from the parent error (namesLocation). If
// this test fails, the library copies it now and namesLocation can go.
func TestJSONSchemaPropertyNamesLocationIsShared(t *testing.T) {
	s, err := compile(t, newCompiler(), map[string]string{
		"k.json": `{"type":"object","properties":{
			"a":{"type":"object","properties":{"m":{"type":"object","propertyNames":{"pattern":"^[a-z]+$"}}}},
			"b":{"type":"string"}}}`,
	}, "k.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	var ve *jsonschema.ValidationError
	found := false
	for range 20 { // map order decides whether b is validated after a
		if !errors.As(s.Validate(map[string]any{"a": map[string]any{"m": map[string]any{"Bad": 1}}, "b": "x"}), &ve) {
			t.Fatal("no validation error")
		}
		var pn *jsonschema.ValidationError
		for e := ve; e != nil; {
			if _, ok := e.ErrorKind.(*kind.PropertyNames); ok {
				pn = e
				break
			}
			if len(e.Causes) == 0 {
				break
			}
			e = e.Causes[0]
		}
		if pn == nil || len(pn.InstanceLocation) != 2 {
			t.Fatalf("got %+v, want a PropertyNames error with two tokens", pn)
		}
		if !slices.Equal(pn.InstanceLocation, []string{"a", "m"}) {
			found = true
			break
		}
	}
	if !found {
		t.Error("the location was never overwritten: the library may copy it now")
	}
}

// A failed type, const, enum or format ends the checks of that value, so it
// gives one error; pattern and maxLength are checked together and give two.
func TestJSONSchemaOneErrorPerValue(t *testing.T) {
	c := newCompiler()
	c.AssertFormat()
	s, err := compile(t, c, map[string]string{
		"v.json": `{"type":"object","properties":{
			"t":{"type":"string","enum":["a"],"pattern":"^a$"},
			"e":{"enum":["a"],"pattern":"^a$"},
			"c":{"const":"a","pattern":"^a$"},
			"f":{"type":"string","format":"date","pattern":"^a$"},
			"p":{"type":"string","pattern":"^a$","maxLength":1}}}`,
	}, "v.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	count := func(e *jsonschema.ValidationError) int {
		n := 0
		var walk func(*jsonschema.ValidationError)
		walk = func(e *jsonschema.ValidationError) {
			if len(e.Causes) == 0 {
				n++
			}
			for _, c := range e.Causes {
				walk(c)
			}
		}
		walk(e)
		return n
	}
	for field, want := range map[string]struct {
		value any
		n     int
	}{"t": {5, 1}, "e": {"b", 1}, "c": {"b", 1}, "f": {"2027-02-30", 1}, "p": {"bb", 2}} {
		var ve *jsonschema.ValidationError
		if !errors.As(s.Validate(map[string]any{field: want.value}), &ve) {
			t.Fatalf("%s: no validation error", field)
		}
		if got := count(ve); got != want.n {
			t.Errorf("%s: %d errors, want %d", field, got, want.n)
		}
	}
}

// The library's messages contain instance values, so gwr builds its own.
func TestJSONSchemaMessagesContainInstanceValues(t *testing.T) {
	s, err := compile(t, newCompiler(), map[string]string{"p.json": `{"type":"string","pattern":"^a$"}`}, "p.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	var ve *jsonschema.ValidationError
	if !errors.As(s.Validate("marker-value"), &ve) {
		t.Fatal("no validation error")
	}
	printer := message.NewPrinter(language.English)
	texts := map[string]string{
		"Error()":                     ve.Error(),
		"BasicOutput()":               fmt.Sprint(ve.BasicOutput()),
		"ErrorKind.LocalizedString()": ve.Causes[0].ErrorKind.LocalizedString(printer),
	}
	for name, text := range texts {
		if !strings.Contains(text, "marker-value") {
			t.Errorf("%s = %q, want it to contain the instance value", name, text)
		}
	}
}

// Unknown keywords such as x-merge never fail compilation on their own.
func TestJSONSchemaUnknownKeywordsCompile(t *testing.T) {
	_, err := compile(t, newCompiler(), map[string]string{
		"d.json": `{"type":"object","properties":{"a":{"type":"string","x-merge":"anything","x-type":"credential","x-from":"api.openapi"}}}`,
	}, "d.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
}

type extension struct{ values map[string]any }

func (extension) Validate(*jsonschema.ValidatorContext, any) {}

// vocabulary carries x-merge and x-type into the compiled schema. With
// withMetaData its schema also refers to the three vocabularies of the full
// 2020-12 metaschema that an active vocabulary otherwise drops.
func vocabulary(t *testing.T, withMetaData bool) *jsonschema.Vocabulary {
	t.Helper()
	keywords := `"properties":{"x-merge":{"enum":["intersect","min","max","override"]},"x-type":{"enum":["credential","file","duration","cidr"]}}`
	doc := "{" + keywords + "}"
	if withMetaData {
		doc = `{"allOf":[{"$ref":"https://json-schema.org/draft/2020-12/meta/meta-data"},{"$ref":"https://json-schema.org/draft/2020-12/meta/format-annotation"},{"$ref":"https://json-schema.org/draft/2020-12/meta/content"}],` + keywords + "}"
	}
	c := newCompiler()
	url := "https://gwr.invalid/meta/extensions"
	if err := c.AddResource(url, parse(t, doc)); err != nil {
		t.Fatalf("add vocabulary schema: %v", err)
	}
	s, err := c.Compile(url)
	if err != nil {
		t.Fatalf("compile vocabulary schema: %v", err)
	}
	return &jsonschema.Vocabulary{
		URL:    url,
		Schema: s,
		Compile: func(_ *jsonschema.CompilerContext, obj map[string]any) (jsonschema.SchemaExt, error) {
			values := map[string]any{}
			for _, k := range []string{"x-merge", "x-type", "x-from"} {
				if v, ok := obj[k]; ok {
					values[k] = v
				}
			}
			if len(values) == 0 {
				return nil, nil
			}
			return extension{values}, nil
		},
	}
}

func compilerWithVocabulary(t *testing.T, withMetaData bool) *jsonschema.Compiler {
	c := newCompiler()
	c.RegisterVocabulary(vocabulary(t, withMetaData))
	c.AssertVocabs()
	return c
}

func TestJSONSchemaVocabularyCarriesExtensions(t *testing.T) {
	s, err := compile(t, compilerWithVocabulary(t, true), map[string]string{
		"d.json": `{"type":"object","properties":{"secret":{"type":"object","x-type":"credential"}}}`,
	}, "d.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	exts := s.Properties["secret"].Extensions
	if len(exts) != 1 || exts[0].(extension).values["x-type"] != "credential" {
		t.Errorf("extensions %v, want x-type credential", exts)
	}
	// A literal where the credential object belongs still fails validation,
	// and the extension is reachable regardless.
	if err := s.Validate(map[string]any{"secret": "literal"}); err == nil {
		t.Error("literal string passed validation")
	}
}

func TestJSONSchemaVocabularyChecksExtensionValues(t *testing.T) {
	_, err := compile(t, compilerWithVocabulary(t, true), map[string]string{
		"d.json": `{"type":"object","properties":{"a":{"type":"string","x-merge":"bogus"}}}`,
	}, "d.json")
	var sve *jsonschema.SchemaValidationError
	if !errors.As(err, &sve) {
		t.Fatalf("error %T (%v), want *jsonschema.SchemaValidationError", err, err)
	}
	want := []leaf{{kind: "*kind.Enum", location: "/properties/a/x-merge"}}
	if got := leaves(sve.Err); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// An active vocabulary narrows the metaschema check; its schema has to refer
// to the meta-data, format-annotation and content vocabularies to keep
// DEF_SCHEMA_INVALID as strict as the full metaschema.
func TestJSONSchemaVocabularyNarrowsMetaschema(t *testing.T) {
	for _, doc := range []string{`{"description":5}`, `{"format":7}`, `{"contentMediaType":5}`} {
		if _, err := compile(t, newCompiler(), map[string]string{"d.json": doc}, "d.json"); err == nil {
			t.Errorf("%s without vocabulary: compiled, want an error", doc)
		}
		if _, err := compile(t, compilerWithVocabulary(t, false), map[string]string{"d.json": doc}, "d.json"); err != nil {
			t.Errorf("%s with bare vocabulary: %v, want the narrowed check to accept it", doc, err)
		}
		if _, err := compile(t, compilerWithVocabulary(t, true), map[string]string{"d.json": doc}, "d.json"); err == nil {
			t.Errorf("%s with vocabulary and meta-data: compiled, want an error", doc)
		}
	}
}

// A $schema of another draft is accepted silently, so gwr checks $schema
// before compiling.
func TestJSONSchemaOtherDraftIsAccepted(t *testing.T) {
	if _, err := compile(t, newCompiler(), map[string]string{
		"d.json": `{"$schema":"http://json-schema.org/draft-07/schema#","type":"object"}`,
	}, "d.json"); err != nil {
		t.Errorf("compile: %v, want no error", err)
	}
}

// format is an annotation unless assertion is switched on.
func TestJSONSchemaFormatIsNotAsserted(t *testing.T) {
	s, err := compile(t, newCompiler(), map[string]string{"f.json": `{"type":"string","format":"email"}`}, "f.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if err := s.Validate("not an address"); err != nil {
		t.Errorf("validate: %v, want no error", err)
	}
}

// The converter passes Go numbers as the YAML library decodes them.
func TestJSONSchemaAcceptsGoNumbers(t *testing.T) {
	s, err := compile(t, newCompiler(), map[string]string{"n.json": `{"type":"integer","minimum":1}`}, "n.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	for _, v := range []any{1, int64(2), uint64(3), float64(4)} {
		if err := s.Validate(v); err != nil {
			t.Errorf("%T(%v): %v", v, v, err)
		}
	}
}

// "Without required" prunes the error tree: Required and DependentRequired
// are leaves of their own, and a failed anyOf keeps one cause per branch.
func TestJSONSchemaErrorTreeForPruning(t *testing.T) {
	s, err := compile(t, newCompiler(), map[string]string{
		"c.json": `{"type":"object","properties":{"o":{"anyOf":[{"required":["x"]},{"properties":{"y":{"type":"integer"}}}]},"d":{"dependentRequired":{"a":["b"]}}}}`,
	}, "c.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	var ve *jsonschema.ValidationError
	if !errors.As(s.Validate(map[string]any{"o": map[string]any{"y": "s"}, "d": map[string]any{"a": 1}}), &ve) {
		t.Fatal("no validation error")
	}
	var anyOf *jsonschema.ValidationError
	var walk func(*jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if _, ok := e.ErrorKind.(*kind.AnyOf); ok {
			anyOf = e
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	if anyOf == nil || len(anyOf.Causes) != 2 {
		t.Fatalf("anyOf error %v, want two causes", anyOf)
	}
	if _, ok := anyOf.Causes[0].ErrorKind.(*kind.Required); !ok {
		t.Errorf("first branch cause %T, want *kind.Required", anyOf.Causes[0].ErrorKind)
	}
	want := []leaf{
		{kind: "*kind.DependentRequired", location: "/d"},
		{kind: "*kind.Required", location: "/o"},
		{kind: "*kind.Type", location: "/o/y"},
	}
	if got := leaves(ve); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// The wrapper kinds that pruning walks through: a $ref is a Reference, allOf
// an AllOf and a failed oneOf a OneOf with one cause per branch.
func TestJSONSchemaWrapperKinds(t *testing.T) {
	s, err := compile(t, newCompiler(), map[string]string{
		"c.json": `{"allOf":[{"properties":{"n":{"type":"integer"}}}],"oneOf":[{"required":["a"]},{"required":["b"]}],"properties":{"r":{"$ref":"#/$defs/s"}},"$defs":{"s":{"type":"string"}}}`,
	}, "c.json")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	var ve *jsonschema.ValidationError
	if !errors.As(s.Validate(map[string]any{"n": "x", "r": 5}), &ve) {
		t.Fatal("no validation error")
	}
	got := map[string]int{}
	for _, c := range ve.Causes {
		got[fmt.Sprintf("%T", c.ErrorKind)] = len(c.Causes)
		if o, ok := c.ErrorKind.(*kind.OneOf); ok && len(o.Subschemas) != 0 {
			t.Errorf("OneOf.Subschemas = %v, want none matched", o.Subschemas)
		}
	}
	want := map[string]int{"*kind.Reference": 1, "*kind.AllOf": 1, "*kind.OneOf": 2}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("wrapper kinds and cause counts %v, want %v", got, want)
	}
}
