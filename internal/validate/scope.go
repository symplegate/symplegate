package validate

import (
	"slices"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
)

// scope decides which findings a run reports and which files it counts
// (spec 001, Scope and context). The context is always everything the
// inputs name; the rules never see the scope.
type scope struct {
	// all is true without --group and -f: every unit is selected.
	all bool
	// groups are the --group values, without a leading "/".
	groups []string
	// piped holds the units of the piped resources, without their group;
	// pipedGroups the paths of the piped Groups, whose loaded overrides are
	// in scope with them; pipedFiles the -f inputs as written, and the
	// files of the inputs that are the same files, however -f writes them.
	piped       map[unitKey]bool
	pipedGroups map[string]bool
	pipedFiles  map[string]bool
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

func newScope(o Options, loaded *load.Result) *scope {
	s := &scope{
		all:         o.Groups == nil && o.Piped == nil,
		groups:      o.Groups,
		piped:       map[unitKey]bool{},
		pipedGroups: map[string]bool{},
		pipedFiles:  map[string]bool{},
		existing:    loaded.EnvironmentNames(),
	}
	if o.Envs != nil {
		s.envs = map[string]bool{}
		for _, e := range o.Envs {
			s.envs[e] = true
		}
	}
	pipedAbs := map[string]bool{}
	for _, f := range loaded.Piped {
		s.pipedFiles[f.Path] = true
		if f.Abs != "" {
			pipedAbs[f.Abs] = true
		}
	}
	for _, f := range loaded.Files {
		if pipedAbs[f.Abs] {
			s.pipedFiles[f.Path] = true
		}
	}
	for _, r := range loaded.Resources {
		if !r.Piped() {
			continue
		}
		u := r.Unit()
		s.piped[keyOfUnit(u)] = true
		if r.Kind == model.KindGroup && r.HasID {
			s.pipedGroups[u.Key] = true
		}
	}
	return s
}

// in reports whether a unit is in scope. --env takes the GroupOverrides and
// Environments of the other environments out of scope, but not an override
// for an environment that does not exist. --group selects every unit
// grouped within one of its values; -f selects the piped resources, the
// overrides of a piped Group and the -f inputs themselves.
func (s *scope) in(u finding.Unit) bool {
	if u.HasEnv && s.envs != nil && s.existing[u.Env] && !s.envs[u.Env] {
		return false
	}
	if s.all {
		return true
	}
	if u.Grouped && slices.ContainsFunc(s.groups, func(g string) bool { return model.Within(u.Group, g) }) {
		return true
	}
	switch u.Kind {
	case finding.UnitFile:
		// A file in a bound source belongs to the group of the source,
		// which only --group brings into scope (spec 001, -f).
		return !u.Grouped && s.pipedFiles[u.Key]
	case finding.UnitGroup:
		if s.pipedGroups[u.Key] {
			return true
		}
	}
	return s.piped[keyOfUnit(u)]
}

func (s *scope) inAny(units []finding.Unit) bool { return slices.ContainsFunc(units, s.in) }

// report returns the findings in scope, as they are reported. A finding
// that involves two resources points to the one in scope, and to the later
// one, or the one the merge chose, if both are (spec 001, Findings that
// involve two resources). Findings that are the same once a side is chosen
// are one, on the base if one of them is, and otherwise in all their
// environments (spec 001, Overrides).
func (s *scope) report(found []seen) []finding.Finding {
	var order []*seen
	byKey := map[seenKey]*seen{}
	for _, x := range found {
		f, ok := s.side(x.Finding)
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
		for _, e := range x.envs {
			if !slices.Contains(m.envs, e) {
				m.envs = append(m.envs, e)
			}
		}
	}
	out := make([]finding.Finding, 0, len(order))
	for _, m := range order {
		out = append(out, m.suffixed())
	}
	return out
}

// side is the occurrence of a finding in scope, if any, without Other.
func (s *scope) side(f finding.Finding) (finding.Finding, bool) {
	other := f.Other
	f.Other = nil
	switch {
	case s.inAny(f.Units):
		return f, true
	case other != nil && s.inAny(other.Units):
		first := *other
		first.Other = nil
		return first, true
	}
	return finding.Finding{}, false
}

// files counts the resource files and -f inputs in scope (spec 001, Output):
// a file counts if one of its documents that no piped one replaces is in
// scope or, for a file left out by LOAD_YAML, if the file is. A file below
// a directory that is used as a data file does not count. Files written the
// same count once.
func (s *scope) files(loaded *load.Result, dropped map[*load.File]bool) int {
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
	return len(counted)
}
