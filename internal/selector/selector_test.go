package selector

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/model"
)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		key, text string
		want      Expression
	}{
		{"team", "payments", Expression{In, []string{"payments"}}},
		{"team", " payments ", Expression{In, []string{"payments"}}},
		{"team", "In [payments]", Expression{In, []string{"payments"}}},
		{"team", "In[a,b]", Expression{In, []string{"a", "b"}}},
		{"team", " In  [ a , b ] ", Expression{In, []string{"a", "b"}}},
		{"team", "NotIn [a, a]", Expression{NotIn, []string{"a", "a"}}},
		{"team", "Exists", Expression{Op: Exists}},
		{"team", "exists", Expression{In, []string{"exists"}}}, // operators are written exactly as in the table
		{"team", " DoesNotExist ", Expression{Op: DoesNotExist}},
		{Group, "sales/orders", Expression{In, []string{"sales/orders"}}},
		{Group, "/sales", Expression{In, []string{"sales"}}},
		{Group, "Under [sales, /billing/a]", Expression{Under, []string{"sales", "billing/a"}}},
		{Group, "NotIn [sales/orders]", Expression{NotIn, []string{"sales/orders"}}},
		{Group, "Exists", Expression{Op: Exists}},
		{API, "invoices-v2", Expression{In, []string{"invoices-v2"}}},
		{Version, "NotIn [v1]", Expression{NotIn, []string{"v1"}}},
	} {
		if got, ok := Parse(c.key, c.text); !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q: %v, %t, want %v", c.key, c.text, got, ok, c.want)
		}
	}
	for _, c := range [][2]string{
		{"team", ""}, {"team", " "}, {"team", "Payments"}, {"team", "a b"}, {"team", "a,b"}, {"team", "'a'"}, {"team", `"a"`},
		{"team", "in [a]"}, {"team", "notin [a]"}, {"team", "IN [a]"}, {"team", "Not In [a]"}, {"team", "Exist"},
		{"team", "In"}, {"team", "In a"}, {"team", "In []"}, {"team", "In [ ]"}, {"team", "In [a,]"}, {"team", "In [,a]"}, {"team", "In [a,,b]"},
		{"team", "In [a"}, {"team", "In a]"}, {"team", "In [a] b"}, {"team", "In [a]]"}, {"team", "In [[a]"}, {"team", "[a]"}, {"team", "In (a)"},
		{"team", "In [A]"}, {"team", "In [a b]"}, {"team", `In ["a"]`}, {"team", "Exists [a]"}, {"team", "Exists []"}, {"team", "DoesNotExist [a]"},
		{"team", "In\t[a]"}, {"team", "a\n"}, {"team", "In [a]\n"}, {"team", "In [a,\tb]"}, {"team", "In\u00a0[a]"},
		{"team", "a/b"}, {"team", "In [a/b]"}, {"team", "/a"}, {"team", "Under [a]"}, {API, "Under [a]"}, {Version, "Under [v1]"},
		{"team", strings.Repeat("a", 64)},
		{Group, "/"}, {Group, "Under [/]"}, {Group, "Under [sales/]"}, {Group, "Under [Sales]"}, {Group, "Under [//sales]"}, {Group, "Under sales"}, {Group, "Under"}, {Group, "Under []"}, {Group, "sales//a"},
	} {
		if got, ok := Parse(c[0], c[1]); ok {
			t.Errorf("%s: %q: %v, want an error", c[0], c[1], got)
		}
	}
}

// TestMatches covers the table of expressions and criterion 8 of spec 002.
func TestMatches(t *testing.T) {
	const missing = "-"
	for _, c := range []struct {
		key, text string
		yes, no   []string
	}{
		{"team", "payments", []string{"payments"}, []string{"payment", missing}},
		{"team", "In [payments]", []string{"payments"}, []string{"payment", missing}},
		{"exposure", "In [external, partner]", []string{"external", "partner"}, []string{"internal", missing}},
		{"exposure", "NotIn [internal]", []string{"partner", missing}, []string{"internal"}},
		{"exposure", "NotIn [internal, partner]", []string{"external", missing}, []string{"internal", "partner"}},
		{"pci", "Exists", []string{"true"}, []string{missing}},
		{"pci", "DoesNotExist", []string{missing}, []string{"true"}},
		{Group, "Under [sales]", []string{"sales", "sales/orders", "sales/orders/eu"}, []string{"salesforce", "billing", "billing/sales", missing}},
		{Group, "Under [sales/orders, billing]", []string{"sales/orders", "sales/orders/eu", "billing", "billing/a"}, []string{"sales", "sales/orders-eu"}},
		{Group, "sales", []string{"sales"}, []string{"sales/orders"}},
		{Group, "NotIn [sales]", []string{"sales/orders", "billing"}, []string{"sales"}},
	} {
		e, ok := Parse(c.key, c.text)
		if !ok {
			t.Fatalf("%q: no expression", c.text)
		}
		for _, v := range slices.Concat(c.yes, c.no) {
			if got, want := e.Matches(v, v != missing), slices.Contains(c.yes, v); got != want {
				t.Errorf("%q: %q: %t, want %t", c.text, v, got, want)
			}
		}
	}
}

// FuzzParse checks that every expression is read alike with more spaces,
// that it holds only values that a label can have, and that In and NotIn
// divide the labels between them.
func FuzzParse(f *testing.F) {
	for _, text := range []string{"a", "In [a, b]", "NotIn[a]", "Exists", "DoesNotExist", "Under [a/b]", "In [", "]", "In []", " ", "/a", "In [a]\n"} {
		f.Add(text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		for _, key := range []string{"team", Group} {
			e, ok := Parse(key, text)
			if !ok {
				if e.Op != 0 || e.Matches("a", true) || e.Matches("", false) {
					t.Errorf("%q: no expression, but %v", text, e)
				}
				continue
			}
			spaced := strings.NewReplacer("[", " [ ", "]", " ] ", ",", " , ").Replace(" " + text + " ")
			if again, ok := Parse(key, spaced); !ok || !reflect.DeepEqual(again, e) {
				t.Errorf("%q: %v, with spaces %v, %t", text, e, again, ok)
			}
			if hasList := e.Op == In || e.Op == NotIn || e.Op == Under; hasList != (len(e.Values) > 0) {
				t.Errorf("%q: %v", text, e)
			}
			for _, v := range e.Values {
				if _, path := model.ParseGroupPath(v); key == Group && !path || key != Group && !model.ValidName(v) {
					t.Errorf("%q: value %q", text, v)
				}
			}
			if e.Op == Under && key != Group {
				t.Errorf("%q: Under for %s", text, key)
			}
			if e.Op == In {
				not := Expression{NotIn, e.Values}
				for _, v := range append([]string{"zz"}, e.Values...) {
					if e.Matches(v, true) == not.Matches(v, true) || e.Matches(v, false) == not.Matches(v, false) {
						t.Errorf("%q: In and NotIn agree on %q", text, v)
					}
				}
			}
		}
	})
}
