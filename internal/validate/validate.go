// Package validate runs gwr validate: it builds the indexes of a
// configuration, runs the rules over them and returns the findings in
// report order.
package validate

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/andreaseri/gatewright/internal/changed"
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
	// Piped are the -f values in the order given, "-" for standard input,
	// which Stdin holds.
	Piped []string
	Stdin io.Reader
	// Groups are the --group values without a leading "/", nil without
	// --group; Envs are the --env values, nil without --env. Both are split
	// at "," and hold no empty item.
	Groups, Envs []string
	// Changed is the --changed-files value, "-" for standard input, if
	// HasChanged.
	Changed    string
	HasChanged bool
	// Platform is true with --context platform.
	Platform bool
	// Base is the --base directory, "" without --base.
	Base string
	// Now is the validation date, at midnight UTC.
	Now time.Time
}

// Result is what a run found.
type Result struct {
	// Findings are sorted, without duplicates.
	Findings []finding.Finding
	// Files are the paths of the resource files and -f inputs in scope,
	// sorted.
	Files []string
	// Piped are the paths of the -f inputs as findings write them, in the
	// order given.
	Piped []string
	// Environments are the environments checked for at least one unit in
	// scope, sorted; AllEnvironments is true if that is every Environment
	// that the load stage does not leave out (spec 001, Output).
	Environments    []string
	AllEnvironments bool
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
	// everyGateway runs for every Gateway as it is and, merged with its
	// overrides, once per environment and bundle (spec 011, When a rule
	// runs). The rule judges the gateway of its index.
	everyGateway
)

type rule struct {
	on    variants
	check check
}

// rules are the rule groups of specs 001, 002 and 011, added milestone by
// milestone. The references of contracts and platform resources are checked
// once, because neither changes per variant.
var rules = []rule{
	{once, contractReferences},
	{once, platformReferences},
	{everyVariant, groupReferences},
	{everyVariant, labels},
	{once, platformSelectors},
	{everyVariant, groupSelectors},
	{once, platformBindings},
	{everyVariant, groupBindings},
	{everyVariant, groupOwner},
	{everyVariant, clientIDDuplicate},
	{everyVariant, credentialVersion},
	{perEnvironment, credentialVersionStore},
	{everyVariant, apiHostDuplicate},
	{everyVariant, apiRouteDuplicate},
	{everyVariant, apiRoutePath},
	{everyVariant, apiEnvironment},
	{once, lifecycle},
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
	{once, definitionMerge},
	{once, definitionAdapter},
	{once, definitionNeeds},
	{once, definitionFacts},
	{once, reservedPlatformNames},
	{everyVariant, reservedPolicyNames},
	{once, platformEntries},
	{everyVariant, groupEntries},
	{once, platformExemptions},
	{everyVariant, groupExemptions},
	{everyVariant, exemptionScope},
	{once, trustRules},
	{once, environmentServices},
	{once, gatewayOverrides},
	{once, gatewayGroups},
	{everyGateway, gatewayDefinitions},
	{everyGateway, gatewayAgentVersion},
	{everyGateway, gatewayEnvoyVersion},
	{everyGateway, gatewayPort},
	{everyGateway, gatewayServiceUnknown},
	{everyGateway, gatewayEnvoyMemory},
	{everyVariant, gatewayRepositoryDuplicate},
	{everyVariant, scopeUnchecked},
}

// Run validates the configuration. An error means the run could not be done at
// all, which is exit code 2; the checks run in the order of spec 001, Exit
// codes, after those of the command line.
func Run(o Options) (Result, error) {
	if err := load.Check(o.Inputs); err != nil {
		return Result{}, err
	}
	if o.Base != "" {
		if err := load.CheckBase(o.Base); err != nil {
			return Result{}, err
		}
	}
	loaded, err := load.LoadWith(o.Inputs, o.Piped, o.Stdin)
	if err != nil {
		return Result{}, err
	}
	var lines []changed.Line
	if o.HasChanged {
		if lines, err = readChanged(o.Changed, o.Stdin); err != nil {
			return Result{}, err
		}
	}
	if err := checkSelection(o, loaded); err != nil {
		return Result{}, err
	}
	a, err := analyse(o, loaded, withLoads)
	if err != nil {
		return Result{}, err
	}
	s := newScope(o, loaded)
	if o.HasChanged {
		dir, err := workingDirectory()
		if err != nil {
			return Result{}, err
		}
		s.selectChanged(lines, dir, a.built, a.files)
	}
	res := Result{Findings: finding.Sort(append(s.report(a.found), s.resolved(slices.Concat(a.resolved.findings, a.resolved.rendering))...)), Files: s.files(loaded, a.dropped)}
	for _, f := range loaded.Piped {
		res.Piped = append(res.Piped, f.Path)
	}
	res.Environments, res.AllEnvironments = s.checkedEnvironments(a.built)
	return res, nil
}

// analysis is everything that a run finds, before the scope decides what it
// reports.
type analysis struct {
	built *index.Built
	files *files
	// dropped are the files that are used as data files and so have no
	// LOAD_YAML.
	dropped map[*load.File]bool
	// found are the findings, masked, except those of resolution in route
	// chains and exemptions, which resolved holds.
	found    []seen
	resolved *resolution
	// masked masks a finding as those of the run are.
	masked func(finding.Finding) finding.Finding
}

// loads tells analyse whether it loads the documents of the validators (spec
// 010, The same check in the pipeline). Only gwr validate and gwr render
// report their findings, so the other commands spend no time on the loads
// and fail on no loader.
type loads bool

const (
	withLoads    loads = true
	withoutLoads loads = false
)

// analyse builds the indexes of what was loaded, runs every rule over them
// and resolves every API, for the environments of o, and with withLoads
// loads the documents of the validators.
func analyse(o Options, loaded *load.Result, l loads) (*analysis, error) {
	var envs map[string]bool
	if o.Envs != nil {
		envs = map[string]bool{}
		for _, e := range o.Envs {
			envs[e] = true
		}
	}
	built, fs, err := index.BuildLoaded(loaded, envs)
	if err != nil {
		return nil, err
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
		return nil, err
	}
	fs, dropped := files.dropLoadYAML(fs)
	found := make([]seen, 0, len(fs))
	for _, f := range fs {
		found = append(found, seen{Finding: f, base: true})
	}
	ctx := index.RuleContext{Now: o.Now, Platform: o.Platform}
	found = append(found, collectRules(built.Variants(), append(slices.Clone(rules), files.rules()...), ctx, masked)...)
	resolved := resolveAll(built, files, unreadBindings(loaded, dropped), ctx, masked)
	if files.err != nil {
		return nil, files.err
	}
	if l == withLoads {
		documents, err := loadDocuments(files, resolved.documents.all)
		if err != nil {
			return nil, err
		}
		found = append(found, documents...)
	}
	together := append(exemptionUse(built, resolved, o.Now), apiUnserved(built, dropped)...)
	if !o.Platform {
		together = append(together, bindingNoMatch(built, dropped)...)
	}
	for _, f := range together {
		found = append(found, seen{Finding: masked(f), base: true})
	}
	found = append(found, resolved.limits...)
	return &analysis{built, files, dropped, found, resolved, masked}, nil
}

// readChanged reads the --changed-files input, from stdin for "-" (spec
// 001, Exit codes, step 5): a directory cannot be read, and a FIFO is read
// like a file. The error names the input and the reason the operating
// system gives, or the line whose content is not a path.
func readChanged(v string, stdin io.Reader) ([]changed.Line, error) {
	var data []byte
	var err error
	if v == "-" {
		if stdin != nil {
			data, err = io.ReadAll(stdin)
		}
	} else {
		data, err = os.ReadFile(v)
	}
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return nil, fmt.Errorf("cannot read --changed-files %s: %w", v, err)
	}
	lines, err := changed.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("cannot read --changed-files %s: %w", v, err)
	}
	return lines, nil
}

// checkSelection reports an unknown --group value, then an unknown --env
// value, each the first in the order given (spec 001, Exit codes). The line
// names no value of a resource.
func checkSelection(o Options, loaded *load.Result) error {
	groups := loaded.GroupNames()
	for _, g := range o.Groups {
		if !groups[g] {
			return fmt.Errorf("unknown value %q for --group: no Group of that name is among the inputs", g)
		}
	}
	envs := loaded.EnvironmentNames()
	for _, e := range o.Envs {
		if !envs[e] {
			return fmt.Errorf("unknown value %q for --env: no Environment of that name is among the inputs", e)
		}
	}
	return nil
}

// collectRules runs the rules over the variants, the base first, and
// collects each finding once (spec 001, Overrides): as it is if it occurs
// on the base, and otherwise moved to the override value that causes it,
// with the environments it occurs in. mask, if not nil, masks the
// credentials in a finding where the rule reported it, before it moves. A
// finding that involves two resources keeps the first occurrence as Other,
// for the scope to choose between them; the scope appends the environments
// once it has chosen, because two findings can become the same only then.
func collectRules(ixs []*index.Index, rules []rule, base index.RuleContext, mask func(finding.Finding) finding.Finding) []seen {
	c := collector{mask: mask}
	for _, ix := range ixs {
		ctx := base
		ctx.Environment = ix.Env
		for _, r := range rules {
			if (r.on == once && !ix.Base) || (r.on == perEnvironment && ix.Base) {
				continue
			}
			on := []*index.Index{ix}
			if r.on == everyGateway {
				on = nil
				for _, g := range ix.GatewayVariants {
					if !g.Unsure {
						on = append(on, ix.ForGateway(g))
					}
				}
			}
			for _, ix := range on {
				for _, f := range r.check(ix, &ctx) {
					c.add(f, ix)
				}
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

// seen is a finding with the variants it occurs in: the base, or only the
// environments in envs. For a finding about a gateway, bundles holds the
// bundles it occurs for in an environment, if these are not all of them.
// For a finding of a document load, loadedBy holds the APIs whose route
// chains load the document.
type seen struct {
	finding.Finding
	base     bool
	envs     []string
	bundles  map[string][]string
	loadedBy []loadingAPI
}

// occurs adds an environment, for some bundles of of or, with none, for
// every one.
func (s *seen) occurs(env string, bundles []string, of int) {
	some, before := s.bundles[env], slices.Contains(s.envs, env)
	if !before {
		s.envs = append(s.envs, env)
	}
	if before && some == nil {
		return // already for every bundle
	}
	for _, b := range bundles {
		if !slices.Contains(some, b) {
			some = append(some, b)
		}
	}
	if len(bundles) == 0 || len(some) == of {
		delete(s.bundles, env)
		return
	}
	if s.bundles == nil {
		s.bundles = map[string][]string{}
	}
	s.bundles[env] = some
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
		f = withOverrideUnits(moved(f, ix), ix)
	}
	k := keyOf(f)
	s, ok := c.byKey[k]
	if !ok {
		s = &seen{Finding: f}
		s.Units, s.Parts, s.Other = nil, nil, nil
		if f.Other != nil {
			first := *f.Other
			first.Units, first.Other = nil, nil
			s.Other = &first
		}
		c.byKey[k] = s
		c.order = append(c.order, s)
	}
	s.addUnits(f)
	if ix.Base {
		s.base = true
		c.onBase[raw] = s
		return
	}
	var bundles []string
	of := 0
	if g := ix.Gateway; g != nil && g.HasBundle {
		bundles, of = []string{g.BundleName}, g.Of
	}
	s.occurs(ix.Env, bundles, of)
}

// addUnits adds the units of a finding and, for one that involves two
// resources, those of the other occurrence to it.
func (s *seen) addUnits(f finding.Finding) {
	s.Units = union(s.Units, f.Units)
	if f.Other != nil && s.Other != nil {
		s.Other.Units = union(s.Other.Units, f.Other.Units)
	}
}

func union(units, more []finding.Unit) []finding.Unit {
	for _, u := range more {
		if !slices.Contains(units, u) {
			units = append(units, u)
		}
	}
	return units
}

// withOverrideUnits adds to a finding of an environment, and to its other
// occurrence, the unit of the override its position lies in: the finding
// points to that override, so it belongs to it as well (spec 001, Scope and
// context, -f).
func withOverrideUnits(f finding.Finding, ix *index.Index) finding.Finding {
	if u, ok := ix.OverrideUnit(f.Position); ok {
		f.Units = union(slices.Clone(f.Units), []finding.Unit{u})
	}
	if f.Other != nil {
		if u, ok := ix.OverrideUnit(f.Other.Position); ok {
			o := *f.Other
			o.Units = union(slices.Clone(o.Units), []finding.Unit{u})
			f.Other = &o
		}
	}
	return f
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

func (c *collector) findings() []seen {
	out := make([]seen, 0, len(c.order))
	for _, s := range c.order {
		x := *s
		if s.Other != nil {
			first := *s.Other
			x.Other = &first
		}
		x.envs, x.bundles = slices.Clone(s.envs), maps.Clone(s.bundles)
		out = append(out, x)
	}
	return out
}

// where lists the environments, each with the bundles if they are only some.
func (s seen) where() string {
	envs := slices.Clone(s.envs)
	slices.Sort(envs)
	for i, env := range envs {
		if some := slices.Clone(s.bundles[env]); some != nil {
			slices.Sort(some)
			envs[i] = env + "/" + strings.Join(some, ", "+env+"/")
		}
	}
	return strings.Join(envs, ", ")
}

// suffixed is a finding as it is reported: one that does not occur on the
// base ends with the environments it occurs in, each with the bundles if it
// occurs only for some.
func (s seen) suffixed() finding.Finding {
	f := s.Finding
	if !s.base {
		f.Message += " (in " + s.where() + ")"
	}
	return f.WithReasons()
}

// at builds a finding at a node, with the severity of its code.
func at(code finding.Code, n *source.Node, units []finding.Unit, format string, args ...any) finding.Finding {
	return finding.Finding{
		Code:     code,
		Severity: code.Severity(),
		Position: pos(n),
		Message:  fmt.Sprintf(format, args...),
		Units:    units,
	}
}

// quote quotes a name for a message.
func quote(s string) string { return fmt.Sprintf("%q", s) }

func pos(n *source.Node) finding.Position {
	return finding.Position{File: n.File, Line: n.Line, Column: n.Column}
}
