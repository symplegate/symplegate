package validate

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/model"
)

// Environments are the Environment resources among inputs.
type Environments struct{ loaded *load.Result }

// LoadEnvironments reads the inputs. An error is exit code 2, as in Run.
func LoadEnvironments(inputs []load.Input) (*Environments, error) {
	if err := load.Check(inputs); err != nil {
		return nil, err
	}
	loaded, err := load.Load(inputs)
	return &Environments{loaded}, err
}

// Get returns an Environment with the findings that spg validate reports for
// it. It is nil if one of them is an error. No other resource counts, so that a
// mistake in one of them does not stop spg push --existing. A file that is left
// out by LOAD_YAML does: it can hold the Environment, and then a copy without
// signers in another file would count. ENV_SERVICE_UNUSED is left out, because
// it depends on the definitions (spec 005).
func (e *Environments) Get(name string) (*model.Environment, []finding.Finding, error) {
	var unread []finding.Finding
	for _, f := range e.loaded.Findings {
		if f.Code == load.CodeLoadYAML {
			unread = append(unread, f)
		}
	}
	if len(unread) > 0 {
		return nil, finding.Sort(unread), nil
	}
	if names := e.loaded.EnvironmentNames(); !names[name] {
		return nil, nil, fmt.Errorf("no Environment %s is among the inputs: %s", name, inputsHold(slices.Sorted(maps.Keys(names))))
	}
	id := model.Identity{Kind: model.KindEnvironment, Name: name}
	unit := finding.Unit{Kind: finding.UnitPlatform, Key: id.String(), Env: name, HasEnv: true}

	loaded := *e.loaded
	loaded.LeftOut = nil
	loaded.Resources = nil
	for _, r := range e.loaded.Resources {
		if r.Known && r.HasID && r.ID == id {
			loaded.Resources = append(loaded.Resources, r)
		}
	}
	// The rules on an Environment depend on no date.
	a, err := analyse(Options{Now: time.Time{}}, &loaded, withoutLoads)
	if err != nil {
		return nil, nil, err
	}
	var found []finding.Finding
	for _, s := range a.found {
		if slices.Contains(s.Units, unit) && s.Code != codeEnvServiceUnused {
			found = append(found, s.Finding)
		}
	}
	found = finding.Sort(found)
	if finding.Count(found).Errors > 0 {
		return nil, found, nil
	}
	env := a.built.Base.Environments[name]
	if env == nil {
		return nil, nil, fmt.Errorf("the Environment %s cannot be read", name) // never one without trust
	}
	return env, found, nil
}

func inputsHold(environments []string) string {
	if len(environments) == 0 {
		return "they hold none"
	}
	for i, name := range environments {
		if !model.ValidName(name) {
			environments[i] = strconv.Quote(name)
		}
	}
	return "they hold the " + listOf("environment", environments)
}
