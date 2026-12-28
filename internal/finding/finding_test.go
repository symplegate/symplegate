package finding

import (
	"slices"
	"testing"
)

func at(file string, line, column int, code Code, message string) Finding {
	return Finding{Code: code, Severity: Error, Position: Position{File: file, Line: line, Column: column}, Message: message}
}

func TestSortOrdersAndDropsDuplicates(t *testing.T) {
	fs := []Finding{
		at("groups/b/group.yaml", 2, 1, "B", "m"),
		at("groups/a-b/group.yaml", 1, 1, "A", "m"),
		at("groups/a/group.yaml", 3, 5, "B", "y"),
		at("groups/a/group.yaml", 3, 5, "B", "x"),
		at("groups/a/group.yaml", 3, 5, "A", "z"),
		at("groups/a/group.yaml", 3, 2, "Z", "z"),
		at("groups/a/group.yaml", 10, 1, "A", "a"),
		at("groups/a/group.yaml", 3, 5, "B", "x"),
		at("<stdin>", 1, 1, "A", "a"),
	}
	got := Sort(fs)
	want := []Finding{
		at("<stdin>", 1, 1, "A", "a"),
		at("groups/a-b/group.yaml", 1, 1, "A", "m"), // '-' sorts before '/' byte by byte
		at("groups/a/group.yaml", 3, 2, "Z", "z"),
		at("groups/a/group.yaml", 3, 5, "A", "z"),
		at("groups/a/group.yaml", 3, 5, "B", "x"),
		at("groups/a/group.yaml", 3, 5, "B", "y"),
		at("groups/a/group.yaml", 10, 1, "A", "a"),
		at("groups/b/group.yaml", 2, 1, "B", "m"),
	}
	if !slices.EqualFunc(got, want, func(a, b Finding) bool { return Compare(a, b) == 0 }) {
		t.Errorf("got\n%v\nwant\n%v", got, want)
	}
}

func TestCount(t *testing.T) {
	fs := []Finding{{Severity: Error}, {Severity: Warning}, {Severity: Warning}, {Severity: Info}}
	if got, want := Count(fs), (Counts{Errors: 1, Warnings: 2, Infos: 1}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestSeverityString(t *testing.T) {
	for s, want := range map[Severity]string{Info: "info", Warning: "warning", Error: "error"} {
		if got := s.String(); got != want {
			t.Errorf("%d: got %q, want %q", s, got, want)
		}
	}
}

var (
	testCode  = Define("TEST_DEFINE_TWICE", Error, "A test code.")
	testLower = Define("TEST_LOWER", Error, "A test code with a lower severity.", Lower{Severity: Warning, When: "if `mode` is `warn`"})
)

// panics reports whether f panics.
func panics(f func()) (did bool) {
	defer func() { did = recover() != nil }()
	f()
	return false
}

func TestDefineTwicePanics(t *testing.T) {
	if !panics(func() { Define(string(testCode), Error, "Again.") }) {
		t.Error("defining a code twice did not panic")
	}
}

// TestDefineNeedsSeverityAndMeaning checks that a code cannot be defined
// without what the page Findings shows (spec 001, The registry of codes).
func TestDefineNeedsSeverityAndMeaning(t *testing.T) {
	for name, define := range map[string]func(){
		"no severity":          func() { Define("TEST_NO_SEVERITY", 0, "A code.") },
		"unknown severity":     func() { Define("TEST_UNKNOWN_SEVERITY", Error+1, "A code.") },
		"no meaning":           func() { Define("TEST_NO_MEANING", Error, "") },
		"two lower severities": func() { Define("TEST_TWO_LOWER", Error, "A code.", Lower{Warning, "if a"}, Lower{Info, "if b"}) },
		"a lower that is not":  func() { Define("TEST_NOT_LOWER", Warning, "A code.", Lower{Warning, "if a"}) },
		"a higher one":         func() { Define("TEST_HIGHER", Warning, "A code.", Lower{Error, "if a"}) },
		"no condition":         func() { Define("TEST_NO_CONDITION", Error, "A code.", Lower{Severity: Warning}) },
		"no lower severity":    func() { Define("TEST_NO_LOWER", Error, "A code.", Lower{When: "if a"}) },
	} {
		if !panics(define) {
			t.Errorf("%s: Define did not panic", name)
		}
	}
	for _, c := range []Code{"TEST_NO_SEVERITY", "TEST_NO_MEANING", "TEST_TWO_LOWER", "TEST_NO_CONDITION"} {
		if _, ok := defined[c]; ok {
			t.Errorf("%s is defined after a panic", c)
		}
	}
}

func TestCodeSeverity(t *testing.T) {
	if got := testCode.Severity(); got != Error {
		t.Errorf("Severity: got %v, want error", got)
	}
	if got := testCode.Meaning(); got != "A test code." {
		t.Errorf("Meaning: got %q", got)
	}
	if _, ok := testCode.Lower(); ok {
		t.Error("a code without a lower severity has one")
	}
	if !panics(func() { testCode.Lowered() }) {
		t.Error("Lowered of a code without a lower severity did not panic")
	}
	if l, ok := testLower.Lower(); !ok || l.Severity != Warning || l.When != "if `mode` is `warn`" {
		t.Errorf("Lower: got %+v, %v", l, ok)
	}
	if got := testLower.Lowered(); got != Warning {
		t.Errorf("Lowered: got %v, want warning", got)
	}
	if got := testLower.Severity(); got != Error {
		t.Errorf("Severity of a code with a lower severity: got %v, want error", got)
	}
	for name, f := range map[string]func(){
		"Severity": func() { Code("TEST_UNDEFINED").Severity() },
		"Meaning":  func() { Code("TEST_UNDEFINED").Meaning() },
		"Lower":    func() { Code("TEST_UNDEFINED").Lower() },
	} {
		if !panics(f) {
			t.Errorf("%s of a code that nobody defined did not panic", name)
		}
	}
}

func TestPath(t *testing.T) {
	tests := []struct{ input, below, want string }{
		{"groups/", "billing/group.yaml", "groups/billing/group.yaml"},
		{"./groups", "billing/group.yaml", "groups/billing/group.yaml"},
		{"groups//sales/./", "orders.yaml", "groups/sales/orders.yaml"},
		{"cfg/../groups", "a.yaml", "cfg/../groups/a.yaml"},
		{"/abs/groups", "a.yaml", "/abs/groups/a.yaml"},
		{"group.yaml", "", "group.yaml"},
		{".", "a.yaml", "a.yaml"},
		{"./", "", "."},
	}
	for _, tt := range tests {
		if got := Path(tt.input, tt.below); got != tt.want {
			t.Errorf("Path(%q, %q) = %q, want %q", tt.input, tt.below, got, tt.want)
		}
	}
}
