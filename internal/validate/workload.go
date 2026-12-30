package validate

import (
	"fmt"
	"maps"
	"slices"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
	"github.com/andreaseri/gatewright/internal/workload"
)

// The codes that only gwr workload render reports (spec 011, Findings).
var (
	codeWorkloadSecretStore = finding.Define("WORKLOAD_SECRET_STORE", finding.Error, "The agent cannot use the secret store of the environment. In a pod, `env` does not work and `file` needs `kubernetes.credentialsVolume` in the gateway. With Docker Compose, `vault` does not work and `file` needs `compose.credentialsDirectory`.")
	codeWorkloadEnvSize     = finding.Define("WORKLOAD_ENV_SIZE", finding.Error, "`GWR_ENVOY_BOOTSTRAP` or `GWR_AGENT_CONFIG` does not fit into the 128 KiB that Linux takes for an environment variable.")
)

// Workloading is what gwr workload render builds and what it found.
type Workloading struct {
	// Target names what is built, Bundle "" for a gateway without bundles.
	Target
	Environment string
	// Findings are sorted, without duplicates.
	Findings []finding.Finding
	// Files are the paths of the resource files that hold something whose
	// findings count, sorted.
	Files []string
	// Overrides are the files of the GatewayOverrides merged into the
	// gateway, in the order in which they are merged.
	Overrides []string
	// Workload is nil if a finding is an error.
	Workload *workload.Workload
}

// Workload checks the platform inputs of o and builds the workload of a
// gateway in the only environment of o for an output format (specs 011 and
// 016). It reads no group, so o holds no --source input, and references to
// groups are not checked. An error means that the run could not be done,
// which is exit code 2.
func Workload(o Options, t Target, format string) (*Workloading, error) {
	if slices.ContainsFunc(o.Inputs, func(in load.Input) bool { return !in.Platform }) {
		panic("validate: Workload reads only platform inputs")
	}
	o.Platform = true
	loaded, err := loadFor(o, func(*load.Result) error { return nil })
	if err != nil {
		return nil, err
	}
	if t, err = t.among(loaded); err != nil {
		return nil, err
	}
	a, err := analyse(o, loaded, withoutLoads)
	if err != nil {
		return nil, err
	}
	r := &Rendering{Target: t, Environment: o.Envs[0]}
	ix := variant(a.built, r.Environment)
	if ix != nil {
		i := slices.IndexFunc(ix.GatewayVariants, func(v *index.GatewayVariant) bool {
			return !v.Unsure && v.ID.Name == t.Gateway && v.BundleName == t.Bundle
		})
		if i >= 0 {
			r.gateway = ix.GatewayVariants[i]
		}
	}
	c := &workloadConcerns{newRenderConcerns(a, r, ix, groupSelection{})}
	w := &Workloading{Target: t, Environment: r.Environment, Findings: c.findings(), Files: c.files()}
	if g := r.gateway; g != nil {
		w.Overrides = overrideFiles(g)
	}
	if finding.Count(w.Findings).Errors > 0 {
		return w, nil
	}
	if r.gateway == nil {
		return nil, fmt.Errorf("internal error: gateway %s is not known in %s, and no finding says why", t.Gateway, r.Environment)
	}
	in := workload.Input{
		Gateway: r.gateway, Index: ix, Environment: ix.Environments[r.Environment],
		File: func(n *source.Node) ([]byte, bool) {
			res, ok := a.files.lookup(n)
			if !ok || res.Problem != load.PathOK {
				return nil, false
			}
			return a.files.data(res, n)
		},
		Compose: format == workload.Compose,
	}
	if f, ok := secretStoreFinding(in); ok {
		w.Findings = finding.Sort(append(w.Findings, f))
		return w, nil
	}
	built, err := workload.Build(in)
	if a.files.err != nil {
		return nil, a.files.err
	}
	if err != nil {
		return nil, fmt.Errorf("internal error: %w", err)
	}
	if found := envSizes(in, built); len(found) > 0 {
		w.Findings = finding.Sort(append(w.Findings, found...))
		return w, nil
	}
	w.Workload = built
	return w, nil
}

// workloadConcerns decides which findings count for gwr workload render:
// those of the resources that it reads (spec 011, Findings).
type workloadConcerns struct{ *renderConcerns }

// holds reports whether every finding at a place counts: one in the Gateway
// that is built, in an override that applies to it, in the Environment, in
// a definition with a local block, or in a file that could hold one of them.
func (c *workloadConcerns) holds(p place) bool {
	if p.file != nil {
		return true // every input is a platform input
	}
	r := p.res
	if !r.Known {
		return true
	}
	switch r.Kind {
	case model.KindGateway:
		return !r.HasID || r.ID.Name == c.r.Gateway
	case model.KindGatewayOverride:
		return c.overrides(r)
	case model.KindEnvironment:
		return !r.HasID || c.shown[r.ID.Name]
	case model.KindPolicyDefinition:
		return mayBeLocal(r)
	}
	return false
}

// mayBeLocal reports whether a definition has a local block as it is
// written, or whether that cannot be read.
func mayBeLocal(r *load.Resource) bool {
	spec := field(r, "spec")
	implementation := field(r, "spec", "implementation")
	return spec == nil || spec.Kind != source.Mapping || implementation == nil || implementation.Kind != source.Mapping ||
		field(r, "spec", "implementation", "local") != nil
}

func (c *workloadConcerns) findings() []finding.Finding {
	var found []seen
	for _, x := range c.a.found {
		if x.Code == codeScopeUnchecked || c.ofOtherBundles(x) {
			continue // the command never reads groups
		}
		at := func(f finding.Finding) bool {
			return slices.ContainsFunc(c.places.of(f), c.holds)
		}
		if at(x.Finding) || x.Other != nil && at(*x.Other) {
			found = append(found, x)
		}
	}
	everything := &scope{all: true}
	return finding.Sort(everything.report(found))
}

// files returns the paths of the resource files that hold something whose
// findings count, sorted.
func (c *workloadConcerns) files() []string {
	loaded := c.a.built.Loaded
	counted := map[string]bool{}
	for _, f := range loaded.Files {
		if f.Unparsable && !c.a.dropped[f] {
			counted[f.Path] = true
		}
	}
	for _, r := range loaded.Resources {
		if !r.Replaced && c.holds(place{res: r}) {
			counted[r.File.Path] = true
		}
	}
	return slices.Sorted(maps.Keys(counted))
}

// overrideFiles returns the files of the overrides that are merged into a
// gateway, in the order of merging.
func overrideFiles(g *index.GatewayVariant) []string {
	var out []string
	for _, o := range g.Merged {
		out = append(out, o.File.Path)
	}
	return out
}

// suffix names the environment and the bundle of a finding that the
// workload finds itself, as render does (spec 011, When a rule runs).
func suffix(in workload.Input) string {
	where := " (in " + in.Index.Env
	if in.Gateway.HasBundle {
		where += "/" + in.Gateway.BundleName
	}
	return where + ")"
}

// secretStoreFinding reports a secret store that the agent cannot use in a
// pod or under Docker Compose, at the value of its type, or for a store of
// type file at the key kubernetes or compose of the gateway, or its key spec
// without it.
func secretStoreFinding(in workload.Input) (finding.Finding, bool) {
	g, env, where := in.Gateway, in.Index.Env, suffix(in)
	store := in.Environment.SecretStore.V
	block, path, field := g.Kubernetes.Key, g.Kubernetes.Path, "kubernetes.credentialsVolume"
	given := g.Kubernetes.Set() && g.Kubernetes.V.CredentialsVolume.Set()
	if in.Compose {
		block, path, field = g.Compose.Key, g.Compose.Path, "compose.credentialsDirectory"
		given = g.Compose.Set() && g.Compose.V.CredentialsDirectory.Set()
	}
	switch kind := store.Type.V; {
	case kind == "env" && !in.Compose:
		return at(codeWorkloadSecretStore, store.Type.Node, nil, "%s: a store of type env is for local runs; a pod needs vault or file%s", store.Type.Path, where), true
	case kind == "vault" && in.Compose:
		return at(codeWorkloadSecretStore, store.Type.Node, nil, "%s: the agent logs in to Vault only from a pod; Docker Compose needs env or file%s", store.Type.Path, where), true
	case kind == "file" && !given:
		if block == nil {
			block, _ = g.Root.Entry("spec")
			path = "spec"
		}
		return at(codeWorkloadSecretStore, block, nil, "%s: environment %s keeps its secrets in files, so gateway %s needs %s%s", path, env, g.ID.Name, field, where), true
	}
	return finding.Finding{}, false
}

// envSizes reports a variable of the agent that does not fit (spec 011,
// Agent configuration, Size): the bootstrap at the key envoy, the
// configuration at the value that adds the most bytes to it.
func envSizes(in workload.Input, w *workload.Workload) []finding.Finding {
	g, where := in.Gateway, suffix(in)
	var out []finding.Finding
	if !workload.FitsEnv("GWR_ENVOY_BOOTSTRAP", w.Bootstrap) {
		out = append(out, at(codeWorkloadEnvSize, g.Envoy.Key, nil, "%s: the bootstrap of Envoy has %d bytes, more than an environment variable takes%s", g.Envoy.Path, len(w.Bootstrap), where))
	}
	if !workload.FitsEnv("GWR_AGENT_CONFIG", w.AgentConfig) {
		n, path := w.Largest()
		if n == nil {
			n, path = g.Agent.Key, g.Agent.Path
		}
		out = append(out, at(codeWorkloadEnvSize, n, nil, "%s: the configuration of the agent has %d bytes, more than an environment variable takes%s", path, len(w.AgentConfig), where))
	}
	return out
}
