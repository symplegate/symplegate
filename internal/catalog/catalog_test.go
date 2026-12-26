package catalog

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The list holds exactly the names of the table "Standard policies" in the
// concept (spec 002, Reserved names).
func TestNamesAreThoseOfTheConcept(t *testing.T) {
	data, err := os.ReadFile("../../docs/concept.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(data), "**Standard policies.**")
	if !ok {
		t.Fatal(`the concept has no "**Standard policies.**"`)
	}
	_, table, ok := strings.Cut(rest, "| --- | --- | --- |\n")
	if !ok {
		t.Fatal("no table after it")
	}
	var want []string
	for _, line := range strings.Split(table, "\n") {
		if !strings.HasPrefix(line, "|") {
			break
		}
		cell := strings.Split(line, "|")[1]
		for _, m := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(cell, -1) {
			want = append(want, m[1])
		}
	}
	if len(want) == 0 {
		t.Fatal("the table names no policy")
	}
	if !slices.Equal(names, want) {
		t.Errorf("names\n%q\nwant those of the concept\n%q", names, want)
	}
}

func TestReserved(t *testing.T) {
	for name, want := range map[string][2]bool{
		"gwr-jwt":     {true, true},
		"gwr-geo":     {true, false},
		"gwr-":        {true, false},
		"gwr":         {false, false},
		"gwrx":        {false, false},
		"GWR-jwt":     {false, false},
		"jwt":         {false, false},
		"my-gwr-jwt":  {false, false},
		"gwr-jwt-own": {true, false},
	} {
		if got := [2]bool{Reserved(name), Standard(name)}; got != want {
			t.Errorf("%q: reserved, standard = %v, want %v", name, got, want)
		}
	}
	for _, name := range names {
		if !Reserved(name) {
			t.Errorf("standard policy %q lacks the prefix", name)
		}
	}
}
