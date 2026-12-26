package model

import "testing"

func TestParseDefinitionRef(t *testing.T) {
	for _, c := range []struct {
		in   string
		want DefinitionRef
		ok   bool
	}{
		{"jwt", DefinitionRef{Name: "jwt", Form: FormName}, true},
		{"jwt@1", DefinitionRef{Name: "jwt", Form: FormMajor, Version: "1"}, true},
		{"jwt@0", DefinitionRef{Name: "jwt", Form: FormMajor, Version: "0"}, true},
		{"jwt@1.2.3", DefinitionRef{Name: "jwt", Form: FormExact, Version: "1.2.3"}, true},
		{"billing:jwt@1", DefinitionRef{Prefixed: true, Name: "jwt", Form: FormMajor, Version: "1"}, true},
		{"sales/orders:jwt", DefinitionRef{Prefixed: true, Name: "jwt", Form: FormName}, true},
		{"jwt@01", DefinitionRef{}, false},
		{"jwt@1.2", DefinitionRef{}, false},
		{"jwt@1.02.3", DefinitionRef{}, false},
		{"jwt@", DefinitionRef{}, false},
		{"Jwt@1", DefinitionRef{}, false},
		{"/billing:jwt", DefinitionRef{}, false},
		{"billing/:jwt", DefinitionRef{}, false},
		{":jwt", DefinitionRef{}, false},
		{"a:b:jwt", DefinitionRef{}, false},
		{"", DefinitionRef{}, false},
	} {
		got, ok := ParseDefinitionRef(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("ParseDefinitionRef(%q) = %+v, %t, want %+v, %t", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestDefinitionRefMatches(t *testing.T) {
	for _, c := range []struct {
		ref, version string
		want         bool
	}{
		{"jwt", "1.0.0", true},
		{"jwt", "1.0", true},
		{"jwt@1", "1.4.2", true},
		{"jwt@1", "10.0.0", false},
		{"jwt@1", "2.0.0", false},
		{"jwt@1", "1.0", false},
		{"jwt@1.4.2", "1.4.2", true},
		{"jwt@1.4.2", "1.4.3", false},
		{"jwt@0", "0.3.1", true},
		{"jwt@0", "1.0.0", false},
	} {
		r, ok := ParseDefinitionRef(c.ref)
		if !ok {
			t.Fatalf("%q does not parse", c.ref)
		}
		if got := r.Matches(c.version); got != c.want {
			t.Errorf("%q matches %q = %t, want %t", c.ref, c.version, got, c.want)
		}
	}
}

func TestParentGroup(t *testing.T) {
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"sales/orders/eu", "sales/orders", true},
		{"sales/orders", "sales", true},
		{"sales", "", false},
	} {
		if got, ok := ParentGroup(c.in); got != c.want || ok != c.ok {
			t.Errorf("ParentGroup(%q) = %q, %t", c.in, got, ok)
		}
	}
}

func TestRefName(t *testing.T) {
	for ref, want := range map[string]string{
		"jwt": "jwt", "jwt@1": "jwt", "billing:jwt@1": "jwt", "sales/orders:jwt": "jwt", "a:b:jwt@1": "jwt",
		"jwt@1:0": "jwt", "billing:jwt@1:0": "jwt", "jwt@": "jwt", "@1": "", "": "",
	} {
		if got := RefName(ref); got != want {
			t.Errorf("RefName(%q) = %q, want %q", ref, got, want)
		}
	}
}
