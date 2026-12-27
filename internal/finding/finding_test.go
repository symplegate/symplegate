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

var testCode = Define("TEST_DEFINE_TWICE")

func TestDefineTwicePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("defining a code twice did not panic")
		}
	}()
	Define(string(testCode))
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
