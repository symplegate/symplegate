// Package finding defines what spg reports: a finding with its code,
// severity, position and message, the order of findings, and the registry of
// codes. It imports no other package of spg, so that every stage and every
// later spec can report findings.
package finding

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// Severity of a finding. Errors fail a run, warnings fail it only with
// --strict, info never does.
type Severity int

const (
	Info Severity = iota + 1
	Warning
	Error
)

func (s Severity) String() string {
	switch s {
	case Info:
		return "info"
	case Warning:
		return "warning"
	case Error:
		return "error"
	}
	return fmt.Sprintf("Severity(%d)", int(s))
}

// Code is the stable identifier of a rule, such as CONTRACT_PLAN.
type Code string

// Lower is the one condition under which a code is reported with a lower
// severity than its own (spec 001, The registry of codes).
type Lower struct {
	Severity Severity
	// When states the condition for users, in Markdown, such as "if
	// `trust.verify.bundle.mode` is `warn`".
	When string
}

// rule is what the registry holds of a code.
type rule struct {
	severity Severity
	meaning  string
	lower    *Lower
}

var defined = map[Code]rule{}

// Define registers a code with its severity and its meaning, one sentence
// in Markdown for users, and returns it. lower names at most one condition
// under which the code has a lower severity. A package that reports
// findings defines each of its codes once, in a package-level variable.
// Defining a code twice, without a severity or a meaning, or with a lower
// severity that is not lower or has no condition, panics.
func Define(name string, severity Severity, meaning string, lower ...Lower) Code {
	c := Code(name)
	if _, ok := defined[c]; ok {
		panic(fmt.Sprintf("finding: code %s defined twice", name))
	}
	if severity < Info || severity > Error || meaning == "" {
		panic(fmt.Sprintf("finding: code %s needs a severity and a meaning", name))
	}
	r := rule{severity: severity, meaning: meaning}
	switch {
	case len(lower) > 1:
		panic(fmt.Sprintf("finding: code %s has more than one lower severity", name))
	case len(lower) == 1:
		if lower[0].Severity < Info || lower[0].Severity >= severity || lower[0].When == "" {
			panic(fmt.Sprintf("finding: code %s needs a lower severity and its condition", name))
		}
		r.lower = &lower[0]
	}
	defined[c] = r
	return c
}

// Defined returns every defined code, sorted.
func Defined() []Code {
	return slices.Sorted(maps.Keys(defined))
}

// lookup returns the rule of a defined code and panics for any other: a
// finding with a code that nobody defined is a bug.
func (c Code) lookup() rule {
	r, ok := defined[c]
	if !ok {
		panic(fmt.Sprintf("finding: code %s is not defined", string(c)))
	}
	return r
}

// Severity is the severity of the code. A finding of a code with a Lower
// has the lower severity while the condition of the Lower holds.
func (c Code) Severity() Severity { return c.lookup().severity }

// Meaning says in one sentence what the code means.
func (c Code) Meaning() string { return c.lookup().meaning }

// Lower returns the condition under which the code has a lower severity,
// if it has one.
func (c Code) Lower() (Lower, bool) {
	if l := c.lookup().lower; l != nil {
		return *l, true
	}
	return Lower{}, false
}

// Lowered is the lower severity of a code that has one. It panics for any
// other code, so that no report site invents a severity.
func (c Code) Lowered() Severity {
	l, ok := c.Lower()
	if !ok {
		panic(fmt.Sprintf("finding: code %s has no lower severity", string(c)))
	}
	return l.Severity
}

// Position is where a finding points. File is the path of the file as the
// options state it, with / (spec 001, Findings), or an -f input as given,
// or <stdin>. Line and Column start at 1; a finding about a file as a whole
// is at 1:1.
type Position struct {
	File   string
	Line   int
	Column int
}

// Path is the path of a file as findings write it: the path of an input,
// followed by the path below it, without a leading "./", "." segments and
// doubled "/". ".." stays (spec 001, Findings).
func Path(input, below string) string {
	p := filepath.ToSlash(input)
	if below != "" && below != "." {
		p += "/" + below
	}
	var segs []string
	for _, s := range strings.Split(p, "/") {
		if s != "" && s != "." {
			segs = append(segs, s)
		}
	}
	out := strings.Join(segs, "/")
	if strings.HasPrefix(p, "/") {
		out = "/" + out
	}
	if out == "" {
		return "."
	}
	return out
}

// ComparePosition orders positions by file (byte by byte), line and column.
func ComparePosition(a, b Position) int {
	return cmp.Or(strings.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
}

// UnitKind is the kind of a scope unit.
type UnitKind int

const (
	// UnitGroup is a Group, or a GroupOverride with Env set; Key is the
	// group path, e.g. sales/orders.
	UnitGroup UnitKind = iota + 1
	// UnitContract is a contract; Key is "<client>><api>" as written.
	UnitContract
	// UnitPlatform is a platform resource, an Environment with Env set; Key
	// is its kind and identity.
	UnitPlatform
	// UnitFile is a file as a whole: a file left out by LOAD_YAML, one with
	// a document whose kind or identity cannot be read, an unused data
	// file, or an -f input. Key is the file as written in findings, Piped
	// tells an -f input from a file of the inventory.
	UnitFile
)

// Unit is a part of the configuration that a scope can select. A finding
// belongs to one or more units, e.g. two for findings that involve two
// resources (spec 001, Scope and context).
type Unit struct {
	Kind UnitKind
	Key  string
	// Group is the group that --group selects the unit with, if Grouped:
	// the path of a Group or GroupOverride, the group in the api of a
	// contract or else the group of its bound source, and the group of the
	// bound source that holds a file.
	Group   string
	Grouped bool
	// Env is the environment of a GroupOverride or an Environment, if
	// HasEnv; an environment may be named "", which LOAD_NAME reports.
	Env    string
	HasEnv bool
	// Piped is true for the unit of an -f input as a file. An -f input is a
	// file of its own, also when an input reaches the same file, so -f
	// selects only these file units (spec 001, -f).
	Piped bool
}

// String writes a unit for tests: its kind and key, the group that --group
// selects it by if that is another, and its environment after "@".
func (u Unit) String() string {
	var s string
	switch u.Kind {
	case UnitGroup:
		s = "group "
	case UnitContract:
		s = "contract "
	case UnitPlatform:
		s = "platform "
	case UnitFile:
		s = "file "
	}
	s += u.Key
	if u.Grouped && (u.Kind != UnitGroup || u.Group != u.Key) {
		s += " of " + u.Group
	}
	if u.HasEnv {
		s += " @" + u.Env
	}
	if u.Piped {
		s += " (piped)"
	}
	return s
}

// Finding is one problem found in a configuration.
type Finding struct {
	Code     Code
	Severity Severity
	Position
	Message string
	// Reasons are those of the bindings and exemptions that the message
	// names. The message ends with them once it has its suffixes (spec 002,
	// Reporting, Reasons).
	Reasons []string
	Units   []Unit
	// Parts are the positions of the other nodes of the same resource that
	// take part. A finding that occurs only after merging and whose position
	// lies outside the override moves to the first of them, in sort order,
	// that lies in it (spec 001, Overrides).
	Parts []Position
	// Other is set for a finding that involves two resources: it is the same
	// finding at the first occurrence, naming the later one, with the units
	// of the first; the finding itself is at the later occurrence (spec 001,
	// Findings that involve two resources).
	Other *Finding
}

// WithReasons is the finding with its reasons at the end of its message,
// after ": ", separated by "; " (spec 002, Reporting, Reasons).
func (f Finding) WithReasons() Finding {
	if len(f.Reasons) > 0 {
		f.Message += ": " + strings.Join(f.Reasons, "; ")
		f.Reasons = nil
	}
	return f
}

// Compare orders findings by file (byte by byte), line, column, code and
// message.
func Compare(a, b Finding) int {
	return cmp.Or(
		ComparePosition(a.Position, b.Position),
		strings.Compare(string(a.Code), string(b.Code)),
		strings.Compare(a.Message, b.Message),
	)
}

// Sort sorts findings in report order and drops exact duplicates: findings
// with the same code, file, line, column and message. It reuses the slice.
func Sort(fs []Finding) []Finding {
	slices.SortStableFunc(fs, Compare)
	return slices.CompactFunc(fs, func(a, b Finding) bool { return Compare(a, b) == 0 })
}

// Counts holds the number of findings per severity.
type Counts struct {
	Errors   int
	Warnings int
	Infos    int
}

// Count counts findings by severity.
func Count(fs []Finding) Counts {
	var c Counts
	for _, f := range fs {
		switch f.Severity {
		case Error:
			c.Errors++
		case Warning:
			c.Warnings++
		case Info:
			c.Infos++
		}
	}
	return c
}
