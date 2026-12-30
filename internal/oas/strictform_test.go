package oas

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/oasload"
)

// The list of charsets is closed, and case does not matter, but only for
// ASCII letters (spec 010, Charsets by one list).
func TestCharsetOf(t *testing.T) {
	for name, want := range map[string]charsetKind{
		"utf-8": charsetAny, "UTF-8": charsetAny, "Utf8": charsetAny,
		"us-ascii": charsetASCII, "US-ASCII": charsetASCII, "iso-8859-1": charsetASCII, "Windows-1252": charsetASCII,
		"utf-7": charsetRefused, "utf-16": charsetRefused, "latin1": charsetRefused, "iso-8859-15": charsetRefused,
		"": charsetRefused, " utf-8": charsetRefused, "utf-8 ": charsetRefused,
		"u\u017f-ascii": charsetRefused, // U+017F folds to s under Unicode, not here
		"\u212aoi8-r":   charsetRefused,
	} {
		if got := charsetOf(name); got != want {
			t.Errorf("charsetOf(%q) = %d, want %d", name, got, want)
		}
	}
}

// formFields gives the fields of a form that readForm has accepted, as
// formReader.each reads them, for a test: name=value, joined by &.
func formFields(body []byte) string {
	var out []string
	new(formReader).each(body, func(name, value []byte) bool {
		out = append(out, string(name)+"="+string(value))
		return true
	})
	return strings.Join(out, "&")
}

// The strict reading of a form (spec 010, Forms, Syntax): what Go's
// url.ParseQuery refuses, a control character in a name and invalid UTF-8
// are faults of the reading at the body; empty pieces hold no pair.
func TestReadForm(t *testing.T) {
	for _, c := range []struct {
		body   string
		ascii  bool
		want   string // the fields, or the verdict
		values int64
	}{
		{"a=1&b=2", false, "a=1&b=2", 2},
		{"a=1+2&b%20c=%2B", false, "a=1 2&b c=+", 2},
		{"&a=1&&b=2&", false, "a=1&b=2", 2},
		{"&&&", false, "", 0},
		{"a&=1", false, "a=&=1", 2},
		{"a==1", false, "a==1", 1},
		{"note=line%0D%0Abreak", false, "note=line\r\nbreak", 1},
		{"a=%3B", false, "a=;", 1},
		{"a=caf%C3%A9&b=\xc3\xa9", false, "a=café&b=é", 2},
		// The faults of the reading, in the order of the body.
		{"a=1;b=2", false, "request_invalid body: semicolon", 0},
		{"a;=1", false, "request_invalid body: semicolon", 0},
		{"a;=1&b=%zz", false, "request_invalid body: semicolon", 0},
		{"a=%zz&b;=1", false, "request_invalid body: syntax", 0},
		{"a=%zz", false, "request_invalid body: syntax", 0},
		{"a=%2", false, "request_invalid body: syntax", 0},
		{"a=%", false, "request_invalid body: syntax", 0},
		{"%zz=1", false, "request_invalid body: syntax", 0},
		{"a%01=1", false, "request_invalid body: syntax", 0},
		{"a%7F=1", false, "request_invalid body: syntax", 0},
		{"a%C2%85=1", false, "request_invalid body: syntax", 0}, // U+0085 is a control character
		{"a\t=1", false, "request_invalid body: syntax", 0},
		{"a=%ff%fe", false, "request_invalid body: utf8", 0},
		{"%ff=1", false, "request_invalid body: utf8", 0},
		{"a=\xff", false, "request_invalid body: utf8", 0},
		{"a=%ff&b=%zz", false, "request_invalid body: utf8", 0},
		{"a=%zz&b=%ff", false, "request_invalid body: syntax", 0},
		// A charset that lets the body hold ASCII alone: a byte of 0x80 or
		// more, raw or percent-encoded, is 415 before every other fault.
		{"a=1&b=%7F", true, "a=1&b=\x7f", 2},
		{"a=%C3%A9", true, charset415, 0},
		{"a=%c3%a9", true, charset415, 0},
		{"a=\xc3\xa9", true, charset415, 0},
		{"a=%zz&b=%80", true, charset415, 0},
		{"a=1;&b=%E9", true, charset415, 0},
		{"a=%8", true, "request_invalid body: syntax", 0},
		{"a=%zz", true, "request_invalid body: syntax", 0},
	} {
		values, v := readForm([]byte(c.body), c.ascii, &oasload.FieldsBody{})
		got := describe(t, v)
		if v == nil {
			got = formFields([]byte(c.body))
		}
		if got != c.want || values != c.values {
			t.Errorf("readForm(%q, %v) = %q with %d pairs, want %q with %d", c.body, c.ascii, got, values, c.want, c.values)
		}
	}
}

// More than 10,000 pairs are request_too_complex with the rule pairs (spec
// 010, Forms, Limit), as Go's url.ParseQuery refuses them.
func TestReadFormPairs(t *testing.T) {
	pairs := func(n int) []byte { return []byte(strings.Repeat("a=1&", n-1) + "a=1") }
	if n, v := readForm(pairs(MaxPairs), false, &oasload.FieldsBody{}); v != nil || n != MaxPairs {
		t.Errorf("%d pairs: %d, %s", MaxPairs, n, describe(t, v))
	}
	if _, v := readForm(pairs(MaxPairs+1), false, &oasload.FieldsBody{}); describe(t, v) != "request_too_complex body: pairs" {
		t.Errorf("%d pairs: %s", MaxPairs+1, describe(t, v))
	}
	if _, err := url.ParseQuery(string(pairs(MaxPairs + 1))); err == nil {
		t.Errorf("url.ParseQuery takes %d pairs", MaxPairs+1)
	}
	// Empty pieces hold no pair.
	if n, v := readForm([]byte(strings.Repeat("&", 3*MaxPairs)+"a=1"), false, &oasload.FieldsBody{}); v != nil || n != 1 {
		t.Errorf("empty pieces: %d, %s", n, describe(t, v))
	}
}

// A pair counts once for each item or name in its value of an array or an
// object property, and three times for each token of a deepObject key; a
// deepObject key nests as JSON does (spec 010, Forms, Limit).
func TestReadFormCount(t *testing.T) {
	for _, version := range []string{"3.0", "3.1"} {
		doc := loadDoc(t, []byte(formDocument(version)))
		fb := mustBodies(t, doc).Forms[bodyOf(t, doc, "/form")]
		if fb == nil {
			t.Fatal("no form")
		}
		deep := func(tokens int) string { return "f" + strings.Repeat("[deep]", tokens) + "=1" }
		for body, want := range map[string]int64{
			"qty=1":                   1,
			"ids=1&ids=2":             2,
			"csv=1,2,3":               3,
			"csv=":                    1,
			"ssv=1+2+3+4":             4,
			"psv=1|2":                 2,
			"r=from,1,to,2":           2,
			"r=from,1,to,2,x":         3,
			"r=":                      1,
			"f[a]=1":                  3,
			"f[in][c]=1":              6,
			"f=1":                     1,
			"F[a]=1":                  1, // no key of f: an alias
			"other[a][b]=1":           1,
			"csv[0]=1,2":              1,
			deep(MaxDepth - 1):        3 * (MaxDepth - 1),
			deep(MaxDepth):            -1,
			"qty=1&" + deep(MaxDepth): -1,
		} {
			n, v := readForm([]byte(body), false, fb)
			if want < 0 {
				if describe(t, v) != "request_too_complex body: depth" {
					t.Errorf("%s: %q gave %s, want depth", version, body, describe(t, v))
				}
				continue
			}
			if v != nil || n != want {
				t.Errorf("%s: %q counts %d pairs, %s; want %d", version, body, n, describe(t, v), want)
			}
		}
		// The count is the limit.
		many := "csv=" + strings.Repeat("1,", MaxPairs) + "1"
		if _, v := readForm([]byte(many), false, fb); describe(t, v) != "request_too_complex body: pairs" {
			t.Errorf("%s: %d items: %s", version, MaxPairs+1, describe(t, v))
		}
	}
}

// Where readForm accepts a form, Go's url.ParseQuery accepts it too, with
// the same names and values in the same order: the check reads the pairs
// that a backend on Go reads. The forms of the tables are seeds too.
func FuzzReadForm(f *testing.F) {
	for _, seed := range []string{
		"a=1&b=2", "a=1+2&b%20c=%2B", "&a&&=1&", "a=%zz", "a=1;b=2", "a%01=1", "a=%ff", "%C3%A9=%E2%82%AC",
		"a[b][0]=1&a[b][1]=x", "a==&==a",
	} {
		f.Add([]byte(seed))
	}
	_, table := tableRequests(f, "forms", oasload.FormType)
	for _, r := range table {
		f.Add(r.Body)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		if _, v := readForm(body, false, &oasload.FieldsBody{}); v != nil {
			return
		}
		var fields [][2]string
		new(formReader).each(body, func(name, value []byte) bool {
			fields = append(fields, [2]string{string(name), string(value)})
			return true
		})
		values, err := url.ParseQuery(string(body))
		if err != nil {
			t.Fatalf("url.ParseQuery refuses %q: %v", body, err)
		}
		got := map[string][]string{}
		for _, f := range fields {
			got[f[0]] = append(got[f[0]], f[1])
		}
		if len(got) != len(values) {
			t.Fatalf("%q: %d names, url.ParseQuery %d", body, len(got), len(values))
		}
		for name, vs := range values {
			if !slices.Equal(got[name], vs) {
				t.Fatalf("%q: %q is %q, url.ParseQuery %q", body, name, got[name], vs)
			}
		}
		// With a charset of ASCII, a form of ASCII alone reads the same.
		if _, av := readForm(body, true, &oasload.FieldsBody{}); av != nil && !strings.ContainsFunc(formFields(body), func(r rune) bool { return r >= 0x80 }) {
			t.Fatalf("%q: ASCII alone gives %s", body, describe(t, av))
		}
	})
}

// formDoc is the document of the form tests, for both versions.
const formDoc = `openapi: "%s.0"
info: { title: t, version: "1" }
paths:
  /form:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema: { $ref: "#/components/schemas/Form" }
            encoding:
              f: { style: deepObject }
              r: { style: form, explode: false }
              csv: { style: form, explode: false }
              ssv: { style: spaceDelimited }
              psv: { style: pipeDelimited }
      responses: { "204": { description: done } }
    put:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema: { type: object, properties: { qty: { type: integer } } }
      responses: { "204": { description: done } }
  /closed:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema: { type: object, additionalProperties: false, properties: { a: { type: integer } } }
      responses: { "204": { description: done } }
  /open:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema:
              type: object
              properties: { a: { type: integer } }
              additionalProperties: { type: boolean }
      responses: { "204": { description: done } }
  /members:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema:
              type: object
              properties: { a: { type: string } }
              oneOf:
                - { properties: { b: { type: integer } }, required: [b] }
                - { properties: { c: { type: integer } }, required: [c] }
      responses: { "204": { description: done } }
%s  /raw:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded: {}
      responses: { "204": { description: done } }
  /method:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema: { type: object, properties: { _method: { type: string, enum: [a, b] } } }
      responses: { "204": { description: done } }
  /any:
    post:
      requestBody:
        content:
          "*/*": { schema: { type: object, required: [a] } }
      responses: { "204": { description: done } }
  /free:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema: { type: object, required: [free], properties: { free: {} } }
      responses: { "204": { description: done } }
  /upload:
    post:
      requestBody:
        content:
          multipart/form-data: { schema: { type: object, properties: { doc: { type: string } } } }
          text/plain: { schema: { type: string } }
      responses: { "204": { description: done } }
  /mixed:
    post:
      requestBody:
        content:
          "application/json, application/x-www-form-urlencoded": { schema: { type: object, properties: { a: { type: integer, maximum: 3 } } } }
      responses: { "204": { description: done } }
components:
  schemas:
    Form:
      type: object
      required: [qty]
      properties:
        qty: { type: integer, maximum: 10 }
        price: { type: number }
        flag: { type: boolean }
        note: { type: string, maxLength: 5 }
        small: { type: integer, format: int32 }
        kind: { enum: [1, 2] }
        free: {}
        ids: { type: array, items: { type: integer }, maxItems: 3 }
        csv: { type: array, items: { type: integer } }
        ssv: { type: array, items: { type: integer } }
        psv: { type: array, items: { type: integer } }
        tags: { type: array, items: { type: string } }
        aVeryLongNameOfAProperty: { type: string }
        f:
          type: object
          additionalProperties: false
          properties:
            a: { type: integer }
            b: { type: string }
            ids: { type: array, items: { type: integer } }
            in: { type: object, properties: { c: { type: integer } }, additionalProperties: { type: integer } }
            deep: {}
            mix: { type: array, items: { type: integer }, properties: { a: { type: integer } } }
        r:
          type: object
          properties: { from: { type: integer }, to: { type: integer } }
          additionalProperties: { type: integer }
`

// formPatterns are the paths of the form document for 3.1, whose schemas
// have patternProperties, which 3.0 lacks.
const formPatterns = `  /patterns:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema:
              type: object
              properties: { a: { type: integer }, five: { const: 5 }, "n-0": {} }
              patternProperties: { "^n-": { type: integer, maximum: 5 }, "^l-": { type: array, items: { type: integer } }, "^a$": { maximum: 3 } }
              additionalProperties: { type: boolean }
      responses: { "204": { description: done } }
  /unevaluated:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema:
              type: object
              properties: { a: { type: integer } }
              unevaluatedProperties: { type: integer, maximum: 5 }
      responses: { "204": { description: done } }
  /named:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema:
              type: object
              properties: { a: { type: integer } }
              patternProperties: { "^n-": { type: integer } }
      responses: { "204": { description: done } }
  /both:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema:
              type: object
              additionalProperties: { type: boolean }
              unevaluatedProperties: { type: integer }
      responses: { "204": { description: done } }
`

// formDocument gives the form document of a version.
func formDocument(version string) string {
	if version == "3.1" {
		return fmt.Sprintf(formDoc, version, formPatterns)
	}
	return fmt.Sprintf(formDoc, version, "")
}

// formCheckers loads the form document in both versions.
func formCheckers(t *testing.T) map[string]*Checker {
	t.Helper()
	out := map[string]*Checker{}
	for _, version := range []string{"3.0", "3.1"} {
		out[version] = checkerOf(t, formDocument(version), "")
	}
	return out
}

// form is a POST of a form body, with the parameters of its Content-Type.
func form(target, body string, params ...string) Request {
	return send("POST", target, strings.Join(append([]string{oasload.FormType}, params...), "; "), body)
}

// A form is read strictly, then as one object against its schema (spec
// 010, Forms, multipart and text).
func TestCheckForm(t *testing.T) {
	deep := func(tokens int) string { return "qty=1&f" + strings.Repeat("[deep]", tokens) + "=1" }
	run(t, formCheckers(t), []checkCase{
		{"a form", form("/form", "qty=2&price=1.5&flag=true&note=abc&small=7&kind=1&free=x"), "pass", "POST /form"},
		{"a + is a space", form("/form", "qty=2&note=a+b"), "pass", ""},
		// Values by the types of the schema, as parameters are read.
		{"maximum", form("/form", "qty=11"), "request_invalid body /qty: maximum", ""},
		{"no integer", form("/form", "qty=abc"), "request_invalid body /qty: type", ""},
		{"a fraction for an integer", form("/form", "qty=1.5"), "request_invalid body /qty: type", ""},
		{"a sign", form("/form", "qty=%2B5"), "pass", ""},
		{"no number", form("/form", "qty=1&price=0x10"), "request_invalid body /price: type", ""},
		{"a number beyond float64", form("/form", "qty=1&price=1e400"), "request_invalid body /price: type", ""},
		{"NaN", form("/form", "qty=1&price=NaN"), "request_invalid body /price: type", ""},
		{"Inf", form("/form", "qty=1&price=-Inf"), "request_invalid body /price: type", ""},
		{"a hexadecimal number", form("/form", "qty=1&price=0x1p4"), "request_invalid body /price: type", ""},
		{"no boolean", form("/form", "qty=1&flag=1"), "request_invalid body /flag: type", ""},
		{"int32", form("/form", "qty=1&small=3000000000"), "request_invalid body /small: format", ""},
		{"an enum without type", form("/form", "qty=1&kind=3"), "request_invalid body /kind: enum", ""},
		{"maxLength", form("/form", "qty=1&note=abcdef"), "request_invalid body /note: maxLength", ""},
		{"a schema without type takes the string", form("/form", "qty=1&free="), "pass", ""},
		{"a schema without type takes the empty string", form("/free", "free="), "pass", "POST /free"},
		// An empty value is absent for a type other than string.
		{"an empty integer", form("/form", "qty="), "request_invalid body /qty: required", ""},
		{"an empty string", form("/form", "qty=1&note="), "pass", ""},
		{"an empty boolean", form("/form", "qty=1&flag="), "pass", ""},
		{"no body", send("POST", "/form", oasload.FormType, ""), "pass", ""},
		{"no pair", form("/form", "&"), "request_invalid body /qty: required", ""},
		// Arrays.
		{"an exploded array", form("/form", "qty=1&ids=1&ids=2"), "pass", ""},
		{"an item", form("/form", "qty=1&ids=1&ids=x"), "request_invalid body /ids/1: type", ""},
		{"maxItems", form("/form", "qty=1&ids=1&ids=2&ids=3&ids=4"), "request_invalid body /ids: maxItems", ""},
		{"an array of one empty value", form("/form", "qty=1&ids="), "pass", ""},
		{"an empty item among others", form("/form", "qty=1&ids=1&ids="), "request_invalid body /ids/1: type", ""},
		{"an empty string item", form("/form", "qty=1&tags=a&tags="), "pass", ""},
		{"explode false", form("/form", "qty=1&csv=1,2,3"), "pass", ""},
		{"explode false, an item", form("/form", "qty=1&csv=1,x"), "request_invalid body /csv/1: type", ""},
		{"explode false, empty", form("/form", "qty=1&csv="), "pass", ""},
		{"explode false, an empty item", form("/form", "qty=1&csv=1,"), "request_invalid body /csv/1: type", ""},
		{"explode false, twice", form("/form", "qty=1&csv=1&csv=2"), "request_invalid body /csv: repeated", ""},
		{"spaceDelimited", form("/form", "qty=1&ssv=1+2%203"), "pass", ""},
		{"spaceDelimited, an item", form("/form", "qty=1&ssv=1,2"), "request_invalid body /ssv/0: type", ""},
		{"pipeDelimited", form("/form", "qty=1&psv=1|2"), "pass", ""},
		// A deepObject.
		{"a deepObject", form("/form", "qty=1&f[a]=1&f[b]=x&f[in][c]=2&f[ids][0]=1&f[ids][1]=2"), "pass", ""},
		{"a deepObject, a value", form("/form", "qty=1&f[a]=x"), "request_invalid body /f/a: type", ""},
		{"a deepObject, nested", form("/form", "qty=1&f[in][c]=x"), "request_invalid body /f/in/c: type", ""},
		{"a deepObject, an item", form("/form", "qty=1&f[ids][0]=1&f[ids][1]=x"), "request_invalid body /f/ids/1: type", ""},
		{"a deepObject, an undeclared key", form("/form", "qty=1&f[zzz]=1"), "request_invalid body /f: additionalProperties", ""},
		{"a deepObject, a key twice", form("/form", "qty=1&f[a]=1&f[a]=2"), "request_invalid body /f: repeated", ""},
		{"a deepObject, text after a key", form("/form", "qty=1&f[a]x=1"), "request_invalid body /f: style", ""},
		{"a deepObject, text and a bracket after a key", form("/form", "qty=1&f[a]x]=1"), "request_invalid body /f: style", ""},
		{"a deepObject, another key", form("/form", "qty=1&f[in][z]=1"), "pass", ""},
		{"a deepObject, another key, a value", form("/form", "qty=1&f[in][z]=x"), "request_invalid body /f/in: additionalProperties", ""},
		{"a deepObject, an array and an object", form("/form", "qty=1&f[mix][0]=1&f[mix][a]=1"), "request_invalid body /f: style", ""},
		{"a deepObject, an object and an array", form("/form", "qty=1&f[mix][a]=1&f[mix][0]=1"), "request_invalid body /f: style", ""},
		{"a deepObject, a huge index", form("/form", "qty=1&f[ids][0]=1&f[ids][99999999999999999999]=1"), "request_invalid body /f: style", ""},
		{"a deepObject, an open bracket", form("/form", "qty=1&f[a=1"), "request_invalid body /f: style", ""},
		{"a deepObject, a control character", form("/form", "qty=1&f[deep][%01]=1"), "request_invalid body: syntax", ""},
		{"a deepObject, a gap", form("/form", "qty=1&f[ids][1]=1"), "request_invalid body /f: style", ""},
		{"a deepObject, an index with a leading 0", form("/form", "qty=1&f[ids][0]=1&f[ids][01]=1"), "request_invalid body /f: style", ""},
		{"a deepObject, a name for an index", form("/form", "qty=1&f[ids][x]=1"), "request_invalid body /f: style", ""},
		{"a deepObject, a key that begins another", form("/form", "qty=1&f[in]=1&f[in][c]=2"), "request_invalid body /f: style", ""},
		{"a deepObject, a key that another begins", form("/form", "qty=1&f[in][c]=2&f[in]=1"), "request_invalid body /f: style", ""},
		{"a deepObject, the name next to keys", form("/form", "qty=1&f=x&f[a]=1"), "request_invalid body /f: style", ""},
		{"a deepObject, the name alone", form("/form", "qty=1&f=x"), "request_invalid body /f: type", ""},
		{"a deepObject, an array of one empty value", form("/form", "qty=1&f[ids][0]="), "pass", ""},
		{"a deepObject, an empty item", form("/form", "qty=1&f[ids][0]=1&f[ids][1]="), "request_invalid body /f/ids/1: type", ""},
		{"a deepObject, an empty value", form("/form", "qty=1&f[a]="), "pass", ""},
		{"a deepObject, deep", form("/form", deep(MaxDepth-1)), "pass", ""},
		{"a deepObject, too deep", form("/form", deep(MaxDepth)), "request_too_complex body: depth", ""},
		{"a deepObject, a name in another case", form("/form", "qty=1&f[in][C]=1"), "request_invalid body /f/in: nameCase", ""},
		// An object with style form and explode false.
		{"an object", form("/form", "qty=1&r=from,1,to,2"), "pass", ""},
		{"an object, a value", form("/form", "qty=1&r=from,x"), "request_invalid body /r/from: type", ""},
		{"an object, an odd number", form("/form", "qty=1&r=from,1,to"), "request_invalid body /r: style", ""},
		{"an object, a name twice", form("/form", "qty=1&r=from,1,from,2"), "request_invalid body /r: repeated", ""},
		{"an object, a control character", form("/form", "qty=1&r=%01,1"), "request_invalid body /r: style", ""},
		{"an object, twice", form("/form", "qty=1&r=from,1&r=to,2"), "request_invalid body /r: repeated", ""},
		{"an object, empty", form("/form", "qty=1&r="), "pass", ""},
		{"an object, another name", form("/form", "qty=1&r=from,1,other,2"), "pass", ""},
		{"an object, another name, a value", form("/form", "qty=1&r=other,x"), "request_invalid body /r: additionalProperties", ""},
		// The rules of the names.
		{"a name twice", form("/form", "qty=2&qty=99"), "request_invalid body /qty: repeated", ""},
		{"an alias", form("/form", "QTY=99"), "request_invalid body /qty: alias", ""},
		{"an alias next to the name", form("/form", "QTY=99&qty=2"), "request_invalid body /qty: repeated", ""},
		{"the name next to an alias", form("/form", "qty=2&QTY=99"), "request_invalid body /qty: repeated", ""},
		{"an alias with brackets", form("/form", "qty=1&note[]=abc"), "request_invalid body /note: alias", ""},
		{"an alias with an index", form("/form", "qty=1&note[0]=abc"), "request_invalid body /note: alias", ""},
		{"an alias with a key", form("/form", "qty=1&note[$ne]=abc"), "request_invalid body /note: alias", ""},
		{"an alias with a key next to the name", form("/form", "qty=2&qty[a]=999"), "request_invalid body /qty: repeated", ""},
		{"an alias with a key and a rest next to the name", form("/form", "qty=2&qty[a]x=999"), "request_invalid body /qty: repeated", ""},
		{"an alias with a dot", form("/form", "qty=1&tAgs=a"), "request_invalid body /tags: alias", ""},
		{"an alias of a long name", form("/form", "qty=1&AVERYLONGNAMEOFAPROPERTY=a"), "request_invalid body /aVeryLongNameOfAProperty: alias", ""},
		{"an alias of a deepObject", form("/form", "qty=1&F[a]=1"), "request_invalid body /f: alias", ""},
		{"an alias of a deepObject next to it", form("/form", "qty=1&f[a]=1&F[b]=1"), "request_invalid body /f: repeated", ""},
		{"no key of a deepObject", form("/form", "qty=1&f]=1"), "pass", ""},
		{"a method override", form("/form", "qty=1&_method=DELETE"), "request_invalid body /_method: methodOverride", ""},
		{"a method override in another spelling", form("/form", "qty=1&_METHOD=delete"), "request_invalid body /_method: methodOverride", ""},
		{"a method override with brackets", form("/form", "qty=1&_method[]=PUT"), "request_invalid body /_method: methodOverride", ""},
		{"no method override", form("/form", "qty=1&_method=post&_method=+"), "pass", ""},
		{"a method override in a PUT", send("PUT", "/form", oasload.FormType, "qty=1&_method=DELETE"), "pass", "PUT /form"},
		{"a declared _method", form("/method", "_method=a"), "pass", ""},
		{"a declared _method in another spelling", form("/method", "_METHOD=DELETE"), "request_invalid body /_method: alias", ""},
		{"an undeclared name", form("/form", "qty=1&role=admin&role=user"), "pass", ""},
		// The charset of the body by the list.
		{"utf-8", form("/form", "qty=1&note=caf%C3%A9", "charset=UTF-8"), "pass", ""},
		{"no charset", form("/form", "qty=1&note=caf%C3%A9"), "pass", ""},
		{"utf-7", form("/form", "qty=1", "charset=utf-7"), charset415, ""},
		{"us-ascii", form("/form", "qty=1&note=abc", "charset=us-ascii"), "pass", ""},
		{"us-ascii beyond ASCII", form("/form", "qty=1&note=%C3%A9", "charset=us-ascii"), charset415, ""},
		{"iso-8859-1 beyond ASCII", form("/form", "qty=1&note=%E9", "charset=ISO-8859-1"), charset415, ""},
		{"windows-1252, ASCII", form("/form", "qty=1&note=%7E", "charset=windows-1252"), "pass", ""},
		{"an encoded charset", form("/form", "qty=1&note=caf%C3%A9", "charset=utf-16", "charset*=utf-8''utf-8"), "media_type_unsupported header Content-Type: encodedParameter", ""},
		{"another encoded parameter", form("/form", "qty=1", "x*=y"), "media_type_unsupported header Content-Type: encodedParameter", ""},
		{"an escape in a quoted charset", form("/form", "qty=1", `charset="utf\-8"`), "media_type_unsupported header Content-Type: quotedPair", ""},
		{"a charset twice", form("/form", "qty=1", "charset=utf-8", "charset=utf-8"), "media_type_unsupported header Content-Type: repeatedParameter", ""},
		{"a parameter that is no token", form("/form", "qty=1", "x=a b"), CodeMediaType, ""},
		{"no UTF-8", form("/form", "qty=1&note=%ff%fe"), "request_invalid body: utf8", ""},
		// A field _charset_ by the same list, before every other name.
		{"_charset_", form("/form", "qty=1&_charset_=UTF-8&note=caf%C3%A9"), "pass", ""},
		{"_charset_ outside the list", form("/form", "qty=1&qty=2&_charset_=utf-7"), "request_invalid body: charset", ""},
		{"_charset_ us-ascii", form("/form", "_charset_=us-ascii&qty=1&note=%C3%A9"), "request_invalid body /note: charset", ""},
		{"_charset_ iso-8859-1, an undeclared name", form("/form", "_charset_=iso-8859-1&qty=1&caf%C3%A9=1"), "request_invalid body: charset", ""},
		{"_charset_ iso-8859-1, ASCII", form("/form", "qty=1&note=abc&_charset_=iso-8859-1"), "pass", ""},
		{"_charset_ comes first", form("/form", "qty=1&note=%C3%A9&_charset_=us-ascii"), "request_invalid body /note: charset", ""},
		// The order: the reading, the names in the order of the body, the
		// values, the schema.
		{"the reading first", form("/form", "qty=1&qty=2&a=%zz"), "request_invalid body: syntax", ""},
		{"a 415 before the reading", form("/form", "a=%zz&note=%E9", "charset=us-ascii"), charset415, ""},
		{"the names in their order", form("/form", "qty=1&QTY=2&_method=PUT"), "request_invalid body /qty: repeated", ""},
		{"the names in their order, the other way", form("/form", "_method=PUT&qty=1&QTY=2"), "request_invalid body /_method: methodOverride", ""},
		{"the names before the values", form("/form", "f[a]x=1&qty=1&qty=2"), "request_invalid body /qty: repeated", ""},
		{"the values before the schema", form("/form", "qty=99&r=from"), "request_invalid body /r: style", ""},
		{"the values in the order of the body", form("/form", "qty=1&r=from&f[ids][1]=1"), "request_invalid body /r: style", ""},
		{"the values in the order of the body, the other way", form("/form", "qty=1&f[ids][1]=1&r=from"), "request_invalid body /f: style", ""},
		// A form whose schema decides on the other names.
		{"additionalProperties: false", form("/closed", "a=1&role=admin"), "request_invalid body: additionalProperties", "POST /closed"},
		{"additionalProperties", form("/open", "a=1&other=true"), "pass", "POST /open"},
		{"additionalProperties, a value", form("/open", "other=1"), "request_invalid body: additionalProperties", ""},
		{"additionalProperties, a name twice", form("/open", "other=true&other=false"), "request_invalid body: repeated", ""},
		{"additionalProperties, an empty value", form("/open", "a=1&other="), "pass", ""},
		{"a member of a oneOf", form("/members", "c=x"), "request_invalid body: oneOf", "POST /members"},
		{"a member of a oneOf, its type", form("/members", "c=1"), "pass", ""},
		{"two members of a oneOf", form("/members", "b=1&c=1"), "request_invalid body: oneOf", ""},
		{"a member of a oneOf, a name twice", form("/members", "b=1&b=2"), "request_invalid body /b: repeated", ""},
		// A key without a schema: the reading and the rules without a
		// property.
		{"no schema", form("/raw", "a=1&a=2&A=3"), "pass", "POST /raw"},
		{"no schema, the reading", form("/raw", "a=%zz"), "request_invalid body: syntax", ""},
		{"no schema, a method override", form("/raw", "_method=DELETE"), "request_invalid body /_method: methodOverride", ""},
		{"no schema, _charset_", form("/raw", "_charset_=utf-16"), "request_invalid body: charset", ""},
		{"no schema, utf-7", form("/raw", "a=1", "charset=utf-7"), charset415, ""},
		// A wildcard checks only JSON; a key that names the form type
		// checks a form too.
		{"a wildcard", form("/any", "b=1;c"), "pass", "POST /any"},
		{"a key of two types", form("/mixed", "a=4"), "request_invalid body /a: maximum", "POST /mixed"},
		{"a key of two types, JSON", post("/mixed", `{"a":4}`), "request_invalid body /a: maximum", ""},
		// A query name that names a property of the form (spec 010,
		// Undeclared parameters and headers).
		{"a query name", form("/form?qty=99", "qty=1"), "request_invalid body /qty: alias", ""},
		{"a query name in another spelling", form("/form?QTY=99", "qty=1"), "request_invalid body /qty: alias", ""},
		{"a query name of no property", form("/form?quantity=99", "qty=1"), "pass", ""},
		{"a query name of a multipart body", send("POST", "/upload?doc=1", "", ""), "request_invalid body /doc: alias", "POST /upload"},
		{"a query name of a deepObject", form("/form?F[a]=1", "qty=1"), "request_invalid body /f: alias", ""},
	})
}

// The names that patternProperties and unevaluatedProperties of 3.1 cover
// are read by their schemas.
func TestCheckFormPatterns(t *testing.T) {
	c := checkerOf(t, formDocument("3.1"), "")
	for _, x := range []struct {
		r    Request
		want string
	}{
		{form("/patterns", "n-a=5&l-a=1&l-a=2&other=true"), "pass"},
		{form("/patterns", "n-a=6"), "request_invalid body: patternProperties"},
		{form("/patterns", "n-a=1&n-a=2"), "request_invalid body: repeated"},
		{form("/patterns", "l-a=1&l-a=x"), "request_invalid body: patternProperties"},
		{form("/patterns", "other=1"), "request_invalid body: additionalProperties"},
		{form("/patterns", "a=4"), "request_invalid body /a: maximum"},
		{form("/patterns", "l-a="), "pass"},
		{form("/patterns", "five=5"), "pass"},
		{form("/patterns", "n-0=1"), "pass"},
		{form("/patterns", "n-0=6"), "request_invalid body /n-0: maximum"},
		{form("/both", "z=true"), "pass"},
		{form("/both", "z=1"), "request_invalid body: additionalProperties"},
		{form("/unevaluated", "a=1&z=5"), "pass"},
		{form("/unevaluated", "z=6"), "request_invalid body: unevaluatedProperties"},
		{form("/unevaluated", "z=x"), "request_invalid body: unevaluatedProperties"},
		{form("/unevaluated", "z=1&z=2"), "request_invalid body: repeated"},
	} {
		if _, got := outcome(t, c, x.r); got != x.want {
			t.Errorf("%s: %s, want %s", x.r.Body, got, x.want)
		}
	}
	for _, x := range []struct {
		r    Request
		want string
	}{
		{form("/patterns", "n-1=2"), "pass"},
		{form("/unevaluated", "z=1"), "pass"},
		{form("/named", "a=1&n-1=2"), "pass"},
		{form("/named", "a=1&n-1=2&z=1"), "request_invalid body: undeclaredField"},
	} {
		if _, got := outcome(t, c.With(Options{RejectUndeclaredField: true}), x.r); got != x.want {
			t.Errorf("rules.undeclaredField: reject, %s: %s, want %s", x.r.Body, got, x.want)
		}
	}
}

// The switches of rules for a form (spec 010, rules): each turns off only
// its own rule.
func TestCheckFormOptions(t *testing.T) {
	cs := formCheckers(t)
	for _, c := range []struct {
		name string
		o    Options
		r    Request
		want string
	}{
		{"rules.alias: allow", Options{AllowAlias: true}, form("/form", "qty=1&NOTE=abcdefgh"), "pass"},
		{"rules.alias: allow, next to the name", Options{AllowAlias: true}, form("/form", "QTY=99&qty=2"), "request_invalid body /qty: repeated"},
		{"rules.repeated: allow, an alias next to the name", Options{AllowRepeated: true}, form("/form", "QTY=99&qty=2"), "request_invalid body /qty: alias"},
		{"both, an alias next to the name", Options{AllowAlias: true, AllowRepeated: true}, form("/form", "QTY=99&qty=2"), "pass"},
		{"rules.repeated: allow", Options{AllowRepeated: true}, form("/form", "qty=2&qty=3"), "pass"},
		{"rules.repeated: allow, the last value", Options{AllowRepeated: true}, form("/form", "qty=2&qty=99"), "request_invalid body /qty: maximum"},
		{"rules.repeated: allow, the first value", Options{AllowRepeated: true}, form("/form", "qty=99&qty=2"), "request_invalid body /qty: maximum"},
		{"rules.repeated: allow, a value between", Options{AllowRepeated: true}, form("/form", "qty=2&qty=99&qty=3"), "request_invalid body /qty: maximum"},
		{"rules.repeated: allow, each with the last of the other", Options{AllowRepeated: true}, form("/form", "qty=1&note=a&qty=2&note=abcdef&qty=3"), "request_invalid body /note: maxLength"},
		{"rules.repeated: allow, explode false", Options{AllowRepeated: true}, form("/form", "qty=1&csv=1&csv=x"), "request_invalid body /csv/0: type"},
		{"rules.repeated: allow, a key of a deepObject", Options{AllowRepeated: true}, form("/form", "qty=1&f[a]=1&f[a]=x"), "request_invalid body /f/a: type"},
		{"rules.repeated: allow, a key of a deepObject, both valid", Options{AllowRepeated: true}, form("/form", "qty=1&f[a]=1&f[a]=2"), "pass"},
		{"rules.repeated: allow, an object twice", Options{AllowRepeated: true}, form("/form", "qty=1&r=from,1&r=to,x"), "request_invalid body /r/to: type"},
		{"rules.repeated: allow, a name twice in an object", Options{AllowRepeated: true}, form("/form", "qty=1&r=from,1,from,x"), "request_invalid body /r/from: type"},
		{"rules.repeated: allow, a name twice in an object, both valid", Options{AllowRepeated: true}, form("/form", "qty=1&r=from,1,to,2,from,3"), "pass"},
		{"rules.repeated: allow, an undeclared name", Options{AllowRepeated: true}, form("/form", "qty=1&role=admin&role=user"), "pass"},
		{"rules.repeated: allow, a name of additionalProperties", Options{AllowRepeated: true}, form("/open", "a=1&x=true&x=1"), "request_invalid body: additionalProperties"},
		{"rules.repeated: allow, a name sent once keeps its value", Options{AllowRepeated: true}, form("/form", "qty=1&f[a]=1&qty=2&f[b]=x&f[a]=y"), "request_invalid body /f/a: type"},
		{"rules.repeated: allow, the rules of a later value", Options{AllowRepeated: true}, form("/form", "qty=1&qty=2&_method=DELETE"), "request_invalid body /_method: methodOverride"},
		{"rules.charset: allow, _charset_", Options{AllowCharset: true}, form("/form", "qty=1&_charset_=iso-8859-1"), "pass"},
		{"rules.charset: allow, the body", Options{AllowCharset: true}, form("/form", "qty=1&note=caf%C3%A9", "charset=iso-8859-1"), "pass"},
		{"rules.charset: allow, no UTF-8", Options{AllowCharset: true}, form("/form", "qty=1&note=%E9", "charset=iso-8859-1"), "request_invalid body: utf8"},
		{"rules.charset: allow, the parameters stay strict", Options{AllowCharset: true}, form("/form", "qty=1", "charset*=utf-8''utf-7"), "media_type_unsupported header Content-Type: encodedParameter"},
		{"rules.charset: allow, another charset", Options{AllowCharset: true}, form("/form", "qty=1", "charset=utf-7"), "pass"},
		{"rules.alias: allow, a query name", Options{AllowAlias: true}, form("/form?qty=99", "qty=1"), "pass"},
		{"rules.methodOverride: allow", Options{AllowMethodOverride: true}, form("/form", "qty=1&_method=DELETE"), "pass"},
		{"rules.undeclaredField: reject", Options{RejectUndeclaredField: true}, form("/form", "qty=1&role=admin"), "request_invalid body: undeclaredField"},
		{"rules.undeclaredField: reject, declared", Options{RejectUndeclaredField: true}, form("/form", "qty=1&f[a]=1&r=from,1"), "pass"},
		{"rules.undeclaredField: reject, before the schema", Options{RejectUndeclaredField: true}, form("/form", "qty=99&role=admin"), "request_invalid body: undeclaredField"},
		{"rules.undeclaredField: reject, an alias first", Options{RejectUndeclaredField: true}, form("/form", "QTY=1"), "request_invalid body /qty: alias"},
		{"rules.undeclaredField: reject, an alias allowed", Options{RejectUndeclaredField: true, AllowAlias: true}, form("/form", "QTY=1"), "request_invalid body: undeclaredField"},
		{"rules.undeclaredField: reject, _charset_", Options{RejectUndeclaredField: true}, form("/form", "qty=1&_charset_=utf-8"), "request_invalid body: undeclaredField"},
		{"rules.undeclaredField: reject, _method", Options{RejectUndeclaredField: true, AllowMethodOverride: true}, form("/form", "qty=1&_method=PUT"), "request_invalid body: undeclaredField"},
		{"rules.undeclaredField: reject, a member of a oneOf", Options{RejectUndeclaredField: true}, form("/members", "c=1"), "pass"},
		{"rules.undeclaredField: reject, other", Options{RejectUndeclaredField: true}, form("/members", "c=1&d=1"), "request_invalid body: undeclaredField"},
		{"rules.undeclaredField: reject, additionalProperties decides", Options{RejectUndeclaredField: true}, form("/open", "other=true"), "pass"},
		{"rules.undeclaredField: reject, no schema", Options{RejectUndeclaredField: true}, form("/raw", "other=1"), "pass"},
		{"rules.undeclaredField: allow", Options{}, form("/members", "c=1&d=1"), "pass"},
	} {
		for _, version := range []string{"3.0", "3.1"} {
			if _, got := outcome(t, cs[version].With(c.o), c.r); got != c.want {
				t.Errorf("%s (%s): %s, want %s", c.name, version, got, c.want)
			}
		}
	}
}

// Cost reads a form and counts its pairs as readForm counts them, and
// reserves 256 bytes for each, a name and a value of 128 bytes, and 3 for
// each byte of the body; a key without a schema reserves nothing beyond
// the reading.
func TestCheckFormCost(t *testing.T) {
	for version, c := range formCheckers(t) {
		for _, x := range []struct {
			r     Request
			pairs int64
			want  string
		}{
			{form("/form", "qty=1&csv=1,2,3&f[in][c]=1"), 1 + 3 + 6, "pass"},
			{form("/form", "qty=1&qty=2"), 2, "pass"}, // the names are Check's
			{form("/form", "qty=%zz"), 0, "request_invalid body: syntax"},
			{form("/form", "qty=%E9", "charset=us-ascii"), 0, charset415},
			{form("/form", "qty=1", "charset=utf-7"), 0, charset415},
			{form("/raw", "a=1&b=2"), 0, "pass"},
			{form("/raw", "a=%zz"), 0, "request_invalid body: syntax"},
			{form("/any", "a=1"), 0, "pass"},
		} {
			want := Reserve{}
			if x.pairs > 0 {
				want = Reserve{x.pairs, 256*x.pairs + 3*int64(len(x.r.Body))}
			}
			_, got, v := c.Cost(&x.r)
			if got != want || describe(t, v) != x.want {
				t.Errorf("%s: Cost(%s %s) = %+v, %s; want %+v, %s", version, x.r.Path, x.r.Body, got, describe(t, v), want, x.want)
			}
		}
	}
}

// The names of a form spend the work bound of its body on the keys of
// patternProperties: one unit for each match and the steps of each, so
// that many names against many patterns end with request_too_complex.
func TestCheckFormWork(t *testing.T) {
	floor, perValue := bodyWorkFloor, bodyWorkPerValue
	defer func() { bodyWorkFloor, bodyWorkPerValue = floor, perValue }()
	bodyWorkFloor, bodyWorkPerValue = 100, 0
	c := checkerOf(t, formDocument("3.1"), "")
	var names []string
	for i := range 200 {
		names = append(names, fmt.Sprintf("x%d=1", i))
	}
	if _, got := outcome(t, c, form("/patterns", strings.Join(names, "&"))); got != "request_too_complex body: schemas" {
		t.Errorf("200 names: %s", got)
	}
	if _, got := outcome(t, c, form("/patterns", strings.Join(names[:2], "&"))); got != "request_invalid body: additionalProperties" {
		t.Errorf("2 names: %s", got)
	}
	// 200 names that meet a pattern after two steps each take 250 units:
	// one for each match and 50 for the steps. The bound ends the names
	// before z, which would be undeclared.
	bodyWorkFloor = 150
	var matched []string
	for i := range 200 {
		matched = append(matched, fmt.Sprintf("n-%d=1", i))
	}
	reject := c.With(Options{RejectUndeclaredField: true})
	if _, got := outcome(t, reject, form("/named", "a=1&"+strings.Join(matched, "&")+"&z=1")); got != "request_too_complex body: schemas" {
		t.Errorf("200 names that meet a pattern: %s", got)
	}
	if _, got := outcome(t, reject, form("/named", "a=1&"+strings.Join(matched[:20], "&")+"&z=1")); got != "request_invalid body: undeclaredField" {
		t.Errorf("20 names that meet a pattern: %s", got)
	}
}

// The keys of a deepObject and the names of an object with style form and
// explode false walk the schemas of their places on the work bound, each
// schema once per key (spec 010, Arrays and objects). Each check runs
// within the hang guard and must give its verdict exactly, and it may take
// at most as long as the million items of TestCheckSchemasTime in the same
// run, measured as there (bestRatio). Before, 3,333 keys
// against an allOf of 2,000 members took 3.4 to 3.7 s and held 105 MB, 40
// times the reserve; against 4,000 members the time limit ended them after
// 13.5 s, and without it they were refused after 14 s. The keys now hold
// no more than the reserve beyond what the check of one key against these
// schemas holds, about 1.4 MB, which grows with the schemas and not with
// the body.
func TestCheckFormKeyWork(t *testing.T) {
	// Members that declare another name cost the check of the schemas
	// little, so that only the walk spends the bound.
	var members, naming []string
	for i := range 2000 {
		members = append(members, fmt.Sprintf("{ additionalProperties: { minimum: %d } }", -i))
		naming = append(naming, fmt.Sprintf("{ properties: { k: { minimum: %d } } }", -i))
	}
	all := "{ type: object, allOf: [ " + strings.Join(members, ", ") + " ] }"
	declared := "{ type: object, allOf: [ " + strings.Join(naming, ", ") + " ] }"
	var keys, others, names []string
	for i := range 3333 {
		keys = append(keys, fmt.Sprintf("f[k%d]=1", i))
		others = append(others, fmt.Sprintf("d[x%d]=1", i))
	}
	for i := range 4999 {
		names = append(names, fmt.Sprintf("k%d,1", i))
	}
	for _, version := range []string{"3.0.3", "3.1.0"} {
		// Under the race detector, only the hang guard counts.
		ref, most := &reference{last: span{wall: hangGuard}}, math.Inf(1)
		if !raceEnabled {
			ref, most = millionItems(t, version), 1
		}
		c := checkerOf(t, `openapi: `+version+`
info: { title: t, version: "1" }
paths:
  /f:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema: { type: object, properties: { f: `+all+`, g: `+all+`, d: `+declared+`, h: { type: object, allOf: [ { additionalProperties: { type: integer, minimum: 0 } }, { additionalProperties: { maximum: 9 } } ] } } }
            encoding: { f: { style: deepObject }, g: { style: form, explode: false }, d: { style: deepObject }, h: { style: deepObject } }
      responses: { "204": { description: done } }
`, "")
		for _, x := range []struct {
			name, body, want string
			many             bool // the reserve holds what the keys hold
		}{
			{"3,333 keys against 2,000 members", strings.Join(keys, "&"), "request_too_complex body: schemas", true},
			{"4,999 names against 2,000 members", "g=" + strings.Join(names, ","), "request_too_complex body: schemas", true},
			{"3,333 keys against 2,000 members that declare another name", strings.Join(others, "&"), "request_too_complex body: schemas", true},
			{"a key against 2,000 members", "f[a]=1", "pass", false},
			{"a key against 2,000 members that declare another name", "d[x]=1", "pass", false},
			{"keys against two members", "h[a]=5&h[b]=7", "pass", false},
			{"keys against two members, a value", "h[a]=5&h[b]=10", "request_invalid body /h: additionalProperties", false},
			{"keys against two members, a type", "h[a]=x", "request_invalid body /h: additionalProperties", false},
		} {
			r := form("/f", x.body)
			got, ratio := bestRatio(t, c, r, ref, most)
			t.Logf("%s, %s: %s, %.2f times the reference", version, x.name, got, ratio)
			if got != x.want {
				t.Errorf("%s, %s: %s, want %s", version, x.name, got, x.want)
			}
			if ratio > most {
				t.Errorf("%s, %s: %.2f times the reference, want at most %v", version, x.name, ratio, most)
			}
			if raceEnabled || !x.many {
				continue
			}
			_, cost, _ := c.Cost(&r)
			peak, base := lowestPeak(c, r), lowestPeak(c, form("/f", "f[a]=1"))
			t.Logf("%s, %s: peak %.2f MB, %.2f MB for one key, reserved %.2f MB", version, x.name, float64(peak)/1e6, float64(base)/1e6, float64(cost.Bytes)/1e6)
			if int64(peak)-int64(base) > cost.Bytes {
				t.Errorf("%s, %s needed %.2f MB at its peak, %.2f MB for one key; it reserves %.2f MB", version, x.name, float64(peak)/1e6, float64(base)/1e6, float64(cost.Bytes)/1e6)
			}
		}
	}
}

// lowestPeak gives the lowest peak of three checks of r, as
// TestCheckFormMemory takes it.
func lowestPeak(c *Checker, r Request) uint64 {
	var peak uint64
	for try := range 3 {
		p, _ := heapPeak(func() { _, _, _ = c.Check(context.Background(), &r) })
		if try == 0 || p < peak {
			peak = p
		}
	}
	return peak
}

// The memory that the check of a form of 10,000 pairs needs, for the
// shapes that cost most per pair, and for a long name or value. Spec 010
// reserves 256 bytes per pair, a name and a value of 128 bytes each, plus
// 3 per byte of the body. As for JSON (TestBodiesMemory), each form is
// measured in a test process of its own, and its peak must stay a tenth
// below the reserve or within peakNoise (measureRows). Run with -v to see the numbers.
func TestCheckFormMemory(t *testing.T) {
	// pairs gives a form of n pairs: first, then n-1 others.
	pairs := func(first string, n int, pair func(i int) string) func() string {
		return func() string {
			var b strings.Builder
			b.WriteString(first)
			for i := range n - 1 {
				b.WriteString("&" + pair(i))
			}
			return b.String()
		}
	}
	long := func(format string) func() string {
		return func() string { return fmt.Sprintf(format, strings.Repeat("a", 8<<20)) }
	}
	// every names all fields after the first by declared names that
	// may come once, so that under rules.repeated: allow each repeats.
	every := func(i int) string { return []string{"qty", "note", "small", "kind", "free"}[i%5] + "=1" }
	shapes := []struct {
		name, path string
		body       func() string
		want       string
		options    Options
	}{
		{"names no schema covers", "/form", pairs("qty=1", MaxPairs, func(i int) string { return fmt.Sprintf("x%d=1", i) }), "pass", Options{}},
		{"names of additionalProperties", "/open", pairs("a=1", MaxPairs, func(i int) string { return fmt.Sprintf("x%d=1", i) }), "request_invalid body: additionalProperties", Options{}},
		{"names of patterns", "/patterns", pairs("a=1", MaxPairs, func(i int) string { return fmt.Sprintf("n-%d=1", i) }), "pass", Options{}},
		{"names twice", "/form", pairs("qty=1", MaxPairs, func(i int) string { return fmt.Sprintf("x%d=1", i%10) }), "pass", Options{}},
		{"items", "/form", pairs("qty=1", 2, func(int) string { return "csv=" + strings.Repeat("1,", MaxPairs-2) + "1" }), "pass", Options{}},
		{"exploded items", "/form", pairs("qty=1", MaxPairs, func(int) string { return "tags=a" }), "pass", Options{}},
		{"deepObject keys", "/form", pairs("qty=1", MaxPairs/6, func(i int) string { return fmt.Sprintf("f[deep][%d]=1", i) }), "pass", Options{}},
		{"deepObject objects", "/form", pairs("qty=1", MaxPairs/9, func(i int) string { return fmt.Sprintf("f[deep][x%d][a]=1", i) }), "pass", Options{}},
		{"a long value", "/form", long("qty=1&note2=%s"), "pass", Options{}},
		{"a long escaped value", "/form", long("qty=1&note2=%%41%s"), "pass", Options{}},
		{"a long value of a property", "/form", long("qty=1&note=%s"), "request_invalid body /note: maxLength", Options{}},
		{"a long name", "/form", long("qty=1&%s=1"), "pass", Options{}},
		{"a long escaped name", "/form", long("qty=1&+%s=1"), "pass", Options{}},
		{"a long name of indexes", "/form", func() string { return "qty=1&qty" + strings.Repeat("[]", 4<<20) + "=1" }, "request_invalid body /qty: repeated", Options{}},
		{"names that all repeat, each checked", "/form", pairs("qty=1", MaxPairs, every), "request_too_complex body: schemas", Options{AllowRepeated: true}},
		{"names that all repeat, few values", "/form", pairs("qty=1", 50, every), "pass", Options{AllowRepeated: true}},
		// Under rules.repeated: allow, a name sent once keeps its value
		// in every check, so a long value is copied once and the reserve
		// covers one object at a time.
		{"a name twice next to a long escaped value", "/form", long("qty=1&qty=2&aVeryLongNameOfAProperty=%%41%s"), "pass", Options{AllowRepeated: true}},
		{"a name 20 times next to a long escaped value", "/form", long(strings.Repeat("qty=1&", 20) + "aVeryLongNameOfAProperty=%%41%s"), "pass", Options{AllowRepeated: true}},
		{"a name 20 times next to a long escaped value no schema covers", "/form", long(strings.Repeat("qty=1&", 20) + "note2=%%41%s"), "pass", Options{AllowRepeated: true}},
		{"a long escaped value twice", "/form", func() string {
			a := strings.Repeat("a", 4<<20)
			return "qty=1&aVeryLongNameOfAProperty=%41" + a + "&aVeryLongNameOfAProperty=%41" + a
		}, "pass", Options{AllowRepeated: true}},
		{"a name 4,999 times in an object value", "/form", func() string { return "qty=1&r=" + strings.Repeat("from,1,", 4998) + "from,1" }, "request_too_complex body: schemas", Options{AllowRepeated: true}},
	}
	var rows []memoryRow
	for _, shape := range shapes {
		rows = append(rows, memoryRow{name: shape.name, want: shape.want, build: func(t *testing.T) memoryCheck {
			c := checkerOf(t, formDocument("3.1"), "").With(shape.options)
			r := form(shape.path, shape.body())
			_, cost, v := c.Cost(&r)
			if v != nil {
				t.Fatalf("%s: Cost: %s", shape.name, describe(t, v))
			}
			return memoryCheck{
				values: 2 * cost.Values, bytes: int64(len(r.Body)), reserve: cost.Bytes,
				check: func() (string, error) {
					_, v, err := c.Check(context.Background(), &r)
					return describe(t, v), err
				},
			}
		}})
	}
	if measureChild(t, rows) {
		return
	}
	if testing.Short() || raceEnabled {
		t.Skip("measures memory")
	}
	// A long name or value is copied once into the object, and once more
	// into a buffer if it holds an escape: the check neither folds nor
	// converts it again. Allocation does not depend on the collector.
	measureRows(t, "TestCheckFormMemory", rows, func(t *testing.T, row memoryRow, r memoryResult) {
		if copies, ok := longCopies[row.name]; ok && float64(r.allocated) > (copies+0.1)*float64(r.bytes) {
			t.Errorf("%s allocated %.2f bytes per byte; it may copy the body %v times", row.name, float64(r.allocated)/float64(r.bytes), copies)
		}
		// Each check of an object value reads its split items and makes
		// maps for its distinct names only: before, the row allocated
		// 19,000 bytes per byte of the body.
		if row.name == "a name 4,999 times in an object value" && r.allocated > 100*r.bytes {
			t.Errorf("%s allocated %.2f bytes per byte; it may allocate 100", row.name, float64(r.allocated)/float64(r.bytes))
		}
	})
}

// longCopies are the copies of a long name or value that the check of
// TestCheckFormMemory may make.
var longCopies = map[string]float64{
	"a long value": 1, "a long escaped value": 2, "a long value of a property": 1,
	"a long name": 1, "a long escaped name": 2, "a long name of indexes": 1,
	"a name twice next to a long escaped value": 2, "a name 20 times next to a long escaped value": 2,
	"a name 20 times next to a long escaped value no schema covers": 2, "a long escaped value twice": 2,
}
