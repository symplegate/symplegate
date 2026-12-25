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

// rules are the rule groups of spec 001, added milestone by milestone. The
// references of contracts and platform resources are checked once, because
// neither changes per variant.
var rules = []rule{
	{once, contractReferences},
	{once, platformReferences},
	{everyVariant, groupReferences},
	{everyVariant, groupOwner},
	{everyVariant, clientIDDuplicate},
	{everyVariant, credentialVersion},
	{perEnvironment, credentialVersionStore},
	{everyVariant, apiHostDuplicate},
	{everyVariant, apiRouteDuplicate},
	{everyVariant, apiEnvironment},
	{everyVariant, upstreamTLS},
	{perEnvironment, upstreamTLSStore},
	{everyVariant, contractPlan},
	{everyVariant, planRateLimit},
	{everyVariant, planNoDefinition},
	{once, contractEnvironments},
	{once, contractSuspendedReason},
	{once, contractOverride},
	{once, contractExpiry},
	{once, definitionSchema},
	{once, definitionWhen},
	{once, definitionPhase},
	{once, serviceImageConflict},
	{once, platformEntries},
	{everyVariant, groupEntries},
	{once, platformExemptions},
	{everyVariant, groupExemptions},
	{once, trustRules},
}

// Run validates the configuration. An error means the run could not be done at
// all, which is exit code 2.
func Run(o Options) (Result, error) {
	built, fs, err := index.Build(o.Inputs)
	if err != nil {
		return Result{}, err
	}
	m := indexMasks(built, masks(built))
	masked := func(f finding.Finding) finding.Finding {
		f = mask(f, m)
		if o := f.Other; o != nil {
			other := mask(*o, m)
			f.Other = &other
		}
		return f
	}
	for i := range fs {
		fs[i] = masked(fs[i])
	}
	files, err := collectFiles(built)
	if err != nil {
		return Result{}, err
	}
	fs, dropped := files.dropLoadYAML(fs)
	fs = append(fs, runRules(built.Variants(), append(slices.Clone(rules), files.rules()...), o.Now, masked)...)
	if files.err != nil {
		return Result{}, files.err
	}
	return Result{Findings: finding.Sort(fs), Files: built.Files - dropped}, nil
}

// runRules runs the rules over the variants, the base first, and reports
// each finding once (spec 001, Overrides): as it is if it occurs on the
// base, and otherwise moved to the override value that causes it and with
// the environments it occurs in appended. mask, if not nil, masks the
// credentials in a finding where the rule reported it, before it moves.
func runRules(ixs []*index.Index, rules []rule, now time.Time, mask func(finding.Finding) finding.Finding) []finding.Finding {
	c := collector{mask: mask}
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
	mask  func(finding.Finding) finding.Finding
	order []*seen
	byKey map[seenKey]*seen
	// onBase holds the findings of the base by the key the rule reported,
	// so that a finding of an environment is compared with them before it
	// is moved.
	onBase map[seenKey]*seen
}

type seenKey struct {
	code    finding.Code
	pos     finding.Position
	message string
}

func keyOf(f finding.Finding) seenKey { return seenKey{f.Code, f.Position, f.Message} }

type seen struct {
	finding.Finding
	base bool
	envs []string
}

func (c *collector) add(f finding.Finding, ix *index.Index) {
	if c.byKey == nil {
		c.byKey, c.onBase = map[seenKey]*seen{}, map[seenKey]*seen{}
	}
	if c.mask != nil {
		f = c.mask(f)
	}
	raw := keyOf(f)
	if !ix.Base {
		if s, ok := c.onBase[raw]; ok { // it occurs on group.yaml
			s.addUnits(f)
			return
		}
		f = moved(f, ix)
	}
	k := keyOf(f)
	s, ok := c.byKey[k]
	if !ok {
		s = &seen{Finding: f}
		s.Units, s.Parts, s.Other = nil, nil, nil
		c.byKey[k] = s
		c.order = append(c.order, s)
	}
	s.addUnits(f)
	if ix.Base {
		s.base = true
		c.onBase[raw] = s
	} else if !slices.Contains(s.envs, ix.Env) {
		s.envs = append(s.envs, ix.Env)
	}
}

// addUnits adds the units of a finding and, for one that involves two
// resources, of the other occurrence, because it belongs to both.
func (s *seen) addUnits(f finding.Finding) {
	units := f.Units
	if f.Other != nil {
		units = append(slices.Clone(units), f.Other.Units...)
	}
	for _, u := range units {
		if !slices.Contains(s.Units, u) {
			s.Units = append(s.Units, u)
		}
	}
}

// moved returns where a finding of an environment that does not occur on
// the base points (spec 001, Overrides): a finding outside the overrides of
// the variant moves to the first position of its parts, in sort order,
// that lies in one; a finding that involves two resources points to the
// first occurrence instead of the later one if only that one lies in one.
func moved(f finding.Finding, ix *index.Index) finding.Finding {
	if f.Other != nil {
		if ix.FromOverride(f.Other.Position) && !ix.FromOverride(f.Position) {
			later := f
			later.Other = nil
			first := *f.Other
			first.Other = &later
			return first
		}
		return f
	}
	if ix.FromOverride(f.Position) {
		return f
	}
	var to *finding.Position
	for _, p := range f.Parts {
		if ix.FromOverride(p) && (to == nil || finding.ComparePosition(p, *to) < 0) {
			to = &p
		}
	}
	if to != nil {
		f.Position = *to
	}
	return f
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
		Position: pos(n),
		Message:  fmt.Sprintf(format, args...),
		Units:    units,
	}
}

// warning builds a warning finding at a node.
func warning(code finding.Code, n *source.Node, units []finding.Unit, format string, args ...any) finding.Finding {
	f := at(code, n, units, format, args...)
	f.Severity = finding.Warning
	return f
}

// quote quotes a name for a message.
func quote(s string) string { return fmt.Sprintf("%q", s) }

func pos(n *source.Node) finding.Position {
	return finding.Position{File: n.File, Line: n.Line, Column: n.Column}
}
