// Package validate runs gwr validate: it builds the indexes of a
// configuration, runs the rules over them and returns the findings in
// report order.
package validate

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/source"
)

// Options configure a run.
type Options struct {
	// Inputs are the --platform options, then the --source options, each in
	// the order given.
	Inputs []load.Input
	// Now is the validation date, at midnight UTC.
	Now time.Time
}

// Result is what a run found.
type Result struct {
	// Findings are sorted, without duplicates.
	Findings []finding.Finding
	// Files counts the resource files and -f inputs in scope.
	Files int
}

// check checks one index and reports its findings.
type check func(*index.Index, *index.RuleContext) []finding.Finding

// variants says on which variants a rule runs (spec 001, Overrides).
type variants int

const (
	// everyVariant runs on the base and once per environment.
	everyVariant variants = iota + 1
	// once runs on the base only, such as the rules on definitions.
	once
	// perEnvironment runs once per environment only, such as the checks
	// that depend on an environment's secret store.
	perEnvironment
)

type rule struct {
	on    variants
	check check
}

// rules are the rule groups of spec 001, added milestone by milestone.
var rules = []rule{
	{everyVariant, contractPlan},
}

// Run validates the configuration. An error means the run could not be done at
// all, which is exit code 2.
func Run(o Options) (Result, error) {
	built, fs, err := index.Build(o.Inputs)
	if err != nil {
		return Result{}, err
	}
	fs = append(fs, runRules(built.Variants(), rules, o.Now)...)
	return Result{Findings: finding.Sort(fs), Files: built.Files}, nil
}

// runRules runs the rules over the variants, the base first, and reports
// each finding once (spec 001, Overrides): as it is if it occurs on the
// base, and otherwise with the environments it occurs in appended.
func runRules(ixs []*index.Index, rules []rule, now time.Time) []finding.Finding {
	var c collector
	for _, ix := range ixs {
		ctx := &index.RuleContext{Now: now, Environment: ix.Env}
		for _, r := range rules {
			if (r.on == once && !ix.Base) || (r.on == perEnvironment && ix.Base) {
				continue
			}
			for _, f := range r.check(ix, ctx) {
				c.add(f, ix)
			}
		}
	}
	return c.findings()
}

// collector merges the findings of several variants. Two findings are the
// same when code, file, line, column and message are equal.
type collector struct {
	order []*seen
	byKey map[seenKey]*seen
}

type seenKey struct {
	code    finding.Code
	pos     finding.Position
	message string
}

type seen struct {
	finding.Finding
	base bool
	envs []string
}

func (c *collector) add(f finding.Finding, ix *index.Index) {
	if c.byKey == nil {
		c.byKey = map[seenKey]*seen{}
	}
	k := seenKey{f.Code, f.Position, f.Message}
	s, ok := c.byKey[k]
	if !ok {
		s = &seen{Finding: f}
		s.Units = slices.Clone(f.Units)
		c.byKey[k] = s
		c.order = append(c.order, s)
	} else {
		for _, u := range f.Units {
			if !slices.Contains(s.Units, u) {
				s.Units = append(s.Units, u)
			}
		}
	}
	if ix.Base {
		s.base = true
	} else if !slices.Contains(s.envs, ix.Env) {
		s.envs = append(s.envs, ix.Env)
	}
}

func (c *collector) findings() []finding.Finding {
	out := make([]finding.Finding, 0, len(c.order))
	for _, s := range c.order {
		f := s.Finding
		if !s.base {
			slices.Sort(s.envs)
			f.Message += " (in " + strings.Join(s.envs, ", ") + ")"
		}
		out = append(out, f)
	}
	return out
}

// at builds an error finding at a node.
func at(code finding.Code, n *source.Node, units []finding.Unit, format string, args ...any) finding.Finding {
	return finding.Finding{
		Code:     code,
		Severity: finding.Error,
		Position: finding.Position{File: n.File, Line: n.Line, Column: n.Column},
		Message:  fmt.Sprintf(format, args...),
		Units:    units,
	}
}
