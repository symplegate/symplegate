package validate

import (
	"maps"
	"slices"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/source"
)

// scope decides which findings a run reports and which files it counts
// (spec 001, Scope and context). The context is always everything the
// inputs name; the rules never see the scope. A unit is selected for a set
// of environments: --group and -f select for all, --changed-files per row,
// and --env narrows every set.
type scope struct {
	// all is true without --group, -f and --changed-files: every unit is
	// selected.
	all bool
	// subtree selects the units grouped within a group, exact those of the
	// group itself, by group path.
	subtree, exact map[string]envSet
	// contracts, platform and fileUnits select contracts, platform
	// resources and files of the inventory by their units.
	contracts map[string]envSet
	platform  map[unitKey]envSet
	fileUnits map[string]envSet
	// allGroups selects every unit of a group or contract and the file
	// units of bound sources; allPlatform every platform resource.
	allGroups, allPlatform *envSet
	// piped holds the units of the piped resources, without their group, and
	// of the loaded overrides of the piped Gateways;
	// pipedGroups the paths of the piped Groups, whose loaded overrides are
	// in scope with them. The file units of -f inputs are marked Piped.
	piped       map[unitKey]bool
	pipedGroups map[string]bool
	// envs are the environments --env selects, nil without --env; existing
	// holds the name of every Environment that exists.
	envs     map[string]bool
	existing map[string]bool
}

// unitKey is a unit without the group that --group selects it by: a piped
// resource selects the units of its identity, whatever source holds them.
type unitKey struct {
	kind   finding.UnitKind
	key    string
	env    string
	hasEnv bool
}

func keyOfUnit(u finding.Unit) unitKey { return unitKey{u.Kind, u.Key, u.Env, u.HasEnv} }

// envSet is a set of environments.
type envSet struct {
	all   bool
	names map[string]bool
}

func allEnvs() envSet { return envSet{all: true} }

func envsOf(names ...string) envSet {
	e := envSet{names: map[string]bool{}}
	for _, n := range names {
		e.names[n] = true
	}
	return e
}

func (e envSet) has(env string) bool { return e.all || e.names[env] }

func (e *envSet) add(o envSet) {
	if o.all {
		e.all = true
	}
	for n := range o.names {
		if e.names == nil {
			e.names = map[string]bool{}
		}
		e.names[n] = true
	}
}

func addTo[K comparable](m map[K]envSet, k K, e envSet) {
	x := m[k]
	x.add(e)
	m[k] = x
}

func newScope(o Options, loaded *load.Result) *scope {
	s := &scope{
		all:         o.Groups == nil && o.Piped == nil && !o.HasChanged,
		subtree:     map[string]envSet{},
		exact:       map[string]envSet{},
		contracts:   map[string]envSet{},
		platform:    map[unitKey]envSet{},
		fileUnits:   map[string]envSet{},
		piped:       map[unitKey]bool{},
		pipedGroups: map[string]bool{},
		existing:    loaded.EnvironmentNames(),
	}
	if o.Envs != nil {
		s.envs = map[string]bool{}
		for _, e := range o.Envs {
			s.envs[e] = true
		}
	}
	for _, g := range o.Groups {
		addTo(s.subtree, g, allEnvs())
	}
	gateways := map[string]bool{} // the piped ones, whose loaded overrides are in scope with them
	for _, r := range loaded.Resources {
		if r.Piped() && r.Kind == model.KindGateway && r.HasID {
			gateways[r.ID.Name] = true
		}
	}
	for _, r := range loaded.Resources {
		u := r.Unit()
		if r.Kind == model.KindGatewayOverride && r.HasID && gateways[r.ID.Gateway] {
			s.piped[keyOfUnit(u)] = true
		}
		if !r.Piped() {
			continue
		}
		if u.Kind != finding.UnitFile {
			s.piped[keyOfUnit(u)] = true
		}
		if r.Kind == model.KindGroup && r.HasID {
			s.pipedGroups[u.Key] = true
		}
	}
	return s
}

// unitEnvs returns the environments a unit is selected for, false if it is
// not in scope. --env takes the overrides and Environments of the other
// environments out of scope, and so does a selection for some environments
// only, but not an override for an environment that does not exist.
func (s *scope) unitEnvs(u finding.Unit) (envSet, bool) {
	other := u.HasEnv && s.existing[u.Env]
	if other && s.envs != nil && !s.envs[u.Env] {
		return envSet{}, false
	}
	if s.all {
		return allEnvs(), true
	}
	var out envSet
	ok := false
	add := func(e envSet) {
		if other && !e.has(u.Env) {
			return
		}
		out.add(e)
		ok = true
	}
	if u.Grouped {
		for g, e := range s.subtree {
			if model.Within(u.Group, g) {
				add(e)
			}
		}
		if e, found := s.exact[u.Group]; found {
			add(e)
		}
		if s.allGroups != nil && u.Kind == finding.UnitFile {
			add(*s.allGroups)
		}
	}
	switch u.Kind {
	case finding.UnitFile:
		// -f selects the -f inputs, never a file of the inventory, also
		// not the same file as an input reaches it (spec 001, -f).
		if u.Piped {
			add(allEnvs())
		} else if e, found := s.fileUnits[u.Key]; found {
			add(e)
		}
		return out, ok
	case finding.UnitGroup:
		if s.pipedGroups[u.Key] {
			add(allEnvs())
		}
		if s.allGroups != nil {
			add(*s.allGroups)
		}
	case finding.UnitContract:
		if e, found := s.contracts[u.Key]; found {
			add(e)
		}
		if s.allGroups != nil {
			add(*s.allGroups)
		}
	case finding.UnitPlatform:
		if e, found := s.platform[keyOfUnit(u)]; found {
			add(e)
		}
		if s.allPlatform != nil {
			add(*s.allPlatform)
		}
	}
	if s.piped[keyOfUnit(u)] {
		add(allEnvs())
	}
	return out, ok
}

// in reports whether a unit is in scope.
func (s *scope) in(u finding.Unit) bool {
	_, ok := s.unitEnvs(u)
	return ok
}

func (s *scope) inAny(units []finding.Unit) bool { return slices.ContainsFunc(units, s.in) }

// inEnv reports whether one of the units is selected for env.
func (s *scope) inEnv(units []finding.Unit, env string) bool {
	return slices.ContainsFunc(units, func(u finding.Unit) bool {
		e, ok := s.unitEnvs(u)
		return ok && e.has(env)
	})
}

// report returns the findings in scope, as they are reported. A finding
// that involves two resources points to the one in scope, and to the later
// one, or the one the merge chose, if both are (spec 001, Findings that
// involve two resources). Findings that are the same once a side is chosen
// are one, on the base if one of them is, and otherwise in all their
// environments that count (spec 001, Overrides).
func (s *scope) report(found []seen) []finding.Finding {
	var order []*seen
	byKey := map[seenKey]*seen{}
	for _, x := range found {
		f, envs, ok := s.place(x)
		if !ok {
			continue
		}
		k := keyOf(f)
		m, ok := byKey[k]
		if !ok {
			m = &seen{Finding: f}
			byKey[k] = m
			order = append(order, m)
		}
		m.base = m.base || x.base
		for _, e := range envs {
			m.occurs(e, x.bundles[e], 0)
		}
	}
	out := make([]finding.Finding, 0, len(order))
	for _, m := range order {
		out = append(out, m.suffixed())
	}
	return out
}

// place returns the occurrence of a finding in scope, without Other, and
// for one that occurs only in environments those it counts in: each in
// which one of its units, of either side, is selected. It points to the
// side the finding chose if that one counts in one of them, and otherwise
// to the other (spec 001, Scope and context, Environments per unit).
func (s *scope) place(x seen) (finding.Finding, []string, bool) {
	f := x.Finding
	other := f.Other
	f.Other = nil
	var first *finding.Finding
	if other != nil {
		o := *other
		o.Other = nil
		first = &o
	}
	if x.base {
		switch {
		case s.inAny(f.Units):
			return f, nil, true
		case first != nil && s.inAny(first.Units):
			return *first, nil, true
		}
		return finding.Finding{}, nil, false
	}
	var counted []string
	for _, e := range x.envs {
		if s.inEnv(f.Units, e) || first != nil && s.inEnv(first.Units, e) {
			counted = append(counted, e)
		}
	}
	switch {
	case len(counted) == 0:
		return finding.Finding{}, nil, false
	case first == nil || slices.ContainsFunc(counted, func(e string) bool { return s.inEnv(f.Units, e) }):
		return f, counted, true
	}
	return *first, counted, true
}

// files returns the resource files and -f inputs in scope, sorted (spec
// 001, Output): a file counts if one of its documents that no piped one
// replaces is in scope or, for a file left out by LOAD_YAML, if the file
// is. A file below a directory that is used as a data file does not count.
// Files written the same count once.
func (s *scope) files(loaded *load.Result, dropped map[*load.File]bool) []string {
	byFile := map[*load.File][]*load.Resource{}
	for _, r := range loaded.Resources {
		byFile[r.File] = append(byFile[r.File], r)
	}
	counted := map[string]bool{}
	for _, f := range append(slices.Clone(loaded.Files), loaded.Piped...) {
		if !f.Resource && !f.Unparsable || dropped[f] {
			continue
		}
		in := f.Unparsable && s.in(f.Unit())
		for _, r := range byFile[f] {
			in = in || !r.Replaced && s.in(r.Unit())
		}
		if in {
			counted[f.Path] = true
		}
	}
	return slices.Sorted(maps.Keys(counted))
}

// checkedEnvironments returns the environments checked for at least one
// unit in scope, sorted, and whether that is every Environment that the
// load stage does not leave out (spec 001, Output): a resource that findings
// of an environment can point to is checked for each environment that is
// merged, a GroupOverride for its own, a GatewayOverride for its own or, if
// it names none, for each that is merged, a PolicyBinding and an Exemption from
// a policy for those that they name, and every other resource once, for no
// environment.
func (s *scope) checkedEnvironments(b *index.Built) ([]string, bool) {
	merged := map[string]bool{}
	for _, ix := range b.Environments {
		merged[ix.Env] = true
	}
	checked := map[string]bool{}
	for _, r := range b.Loaded.Resources {
		if r.Left || r.Replaced || !r.Known || !r.HasID {
			continue
		}
		e, ok := s.unitEnvs(r.Unit())
		if !ok {
			continue
		}
		in := func(string) bool { return true }
		switch r.Kind {
		case model.KindPolicyBinding, model.KindExemption:
			spec := r.Doc.Root.Get("spec")
			if r.Kind == model.KindExemption && (spec.Get("ref") == nil || spec.Get("rule") != nil) {
				continue
			}
			if list := spec.Get("environments"); list != nil && list.Kind == source.Sequence {
				in = func(env string) bool {
					return slices.ContainsFunc(list.Content, func(n *source.Node) bool { return n.Value == env })
				}
			}
			fallthrough
		case model.KindGroup, model.KindContract, model.KindPolicyDefinition, model.KindPolicy, model.KindGateway:
			for env := range merged {
				if e.has(env) && in(env) {
					checked[env] = true
				}
			}
		case model.KindGroupOverride, model.KindGatewayOverride:
			for env := range merged {
				if e.has(env) && (env == r.ID.Environment || r.Kind == model.KindGatewayOverride && !r.ID.HasEnvironment) {
					checked[env] = true
				}
			}
		}
	}
	all := len(checked) > 0 && len(checked) == len(b.Base.Environments)
	return slices.Sorted(maps.Keys(checked)), all
}
