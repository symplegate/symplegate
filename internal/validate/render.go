package validate

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/changed"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/gateway"
	"github.com/andreaseri/gatewright/internal/imageref"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/render"
	"github.com/andreaseri/gatewright/internal/source"
	"github.com/andreaseri/gatewright/internal/trust"
)

// Target names the gateway and the bundle that gwr render renders, as the
// options give them: each "" for the only one.
type Target struct{ Gateway, Bundle string }

// Rendering is what gwr render renders and what it found.
type Rendering struct {
	// Target names what is rendered, Bundle "" for a gateway without bundles.
	Target
	Environment string
	// Partial is true for a preview.
	Partial bool
	// Findings are sorted, without duplicates.
	Findings []finding.Finding
	// Files are the paths of the resource files that hold something whose
	// findings count, and of the -f inputs, sorted.
	Files []string
	// Slices are the time slices of the bundle, nil if a finding is an error.
	Slices []render.Model
	// gateway is what is rendered as it is merged, nil if a finding leaves
	// it out.
	gateway *index.GatewayVariant
}

// Render checks the inputs as gwr validate does, and returns the slices of a
// bundle in the only environment of o with the findings that count for it
// (spec 003, Command). An error means that the run could not be done, which
// is exit code 2.
func Render(o Options, t Target) (*Rendering, error) {
	var lines []changed.Line
	loaded, err := loadFor(o, func(*load.Result) (err error) {
		if o.HasChanged {
			lines, err = readChanged(o.Changed, o.Stdin)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if t, err = t.among(loaded); err != nil {
		return nil, err
	}
	a, err := analyse(o, loaded, withLoads)
	if err != nil {
		return nil, err
	}
	selected, err := selectGroups(o, lines, a)
	if err != nil {
		return nil, err
	}
	r := &Rendering{Target: t, Environment: o.Envs[0], Partial: o.Groups != nil || o.HasChanged || o.Platform || len(o.Piped) > 0}
	ix := variant(a.built, r.Environment)
	if ix != nil {
		i := slices.IndexFunc(ix.GatewayVariants, func(v *index.GatewayVariant) bool {
			return !v.Unsure && v.ID.Name == t.Gateway && v.BundleName == t.Bundle
		})
		if i >= 0 {
			r.gateway = ix.GatewayVariants[i]
		}
	}
	c := newRenderConcerns(a, r, ix, selected)
	r.Findings, r.Files = c.findings(), c.files()
	if finding.Count(r.Findings).Errors > 0 {
		return r, nil
	}
	if r.gateway == nil {
		return nil, fmt.Errorf("internal error: gateway %s is not known in %s, and no finding says why", t.Gateway, r.Environment)
	}
	for _, s := range a.resolved.resolvers[r.Environment].Slices(o.Now, c.apis...) {
		r.Slices = append(r.Slices, render.Model{
			Gateway: r.gateway.Gateway, Environment: ix.Environments[r.Environment], APIs: s.APIs, From: s.From,
			File: a.files.packed, CA: a.files.trusted,
		})
	}
	return r, nil
}

// trusted returns the certificates that an API trusts its backend with, ""
// if it names none.
func (f *files) trusted(a *model.API) string {
	if a.UpstreamTLS.V == nil || !a.UpstreamTLS.V.CA.Set() {
		return ""
	}
	ca := a.UpstreamTLS.V.CA.Node
	res, ok := f.lookup(ca)
	if !ok || res.Problem != load.PathOK {
		return ""
	}
	data, _ := f.data(res, ca)
	return trust.Certificates(data)
}

// among fills in what the options leave out, or says what is wrong with it.
// A name exists if it can be read, also if the load stage leaves the
// resource out, because a finding says so then.
func (t Target) among(l *load.Result) (Target, error) {
	bundles, unread := map[string][]string{}, map[string]bool{}
	for _, r := range l.Resources {
		if r.Replaced || !r.Known || !r.HasID || r.Kind != model.KindGateway {
			continue
		}
		name := r.ID.Name
		list := field(r, "spec", "bundles")
		if spec := field(r, "spec"); spec == nil || spec.Kind != source.Mapping || list != nil && (list.Kind != source.Mapping || len(list.Content) == 0) {
			unread[name] = true
		}
		bundles[name] = append(bundles[name], bundleNames(r)...)
	}
	gateways := slices.Sorted(maps.Keys(bundles))
	hold := "the inputs hold the " + listOf("gateway", gateways)
	switch {
	case len(gateways) == 0:
		return t, errors.New("no Gateway is among the inputs, so there is nothing to render")
	case t.Gateway == "" && len(gateways) > 1:
		return t, errors.New("--gateway is required: " + hold)
	case t.Gateway == "":
		t.Gateway = gateways[0]
	case !slices.Contains(gateways, t.Gateway):
		return t, fmt.Errorf("unknown value %q for --gateway: %s", t.Gateway, hold)
	}
	names := slices.Compact(slices.Sorted(slices.Values(bundles[t.Gateway])))
	has := "gateway " + t.Gateway + " has no bundles"
	if len(names) > 0 {
		has = "gateway " + t.Gateway + " has the " + listOf("bundle", names)
	}
	switch {
	case unread[t.Gateway]:
	case t.Bundle == "" && len(names) > 1:
		return t, errors.New("--bundle is required: " + has)
	case t.Bundle == "" && len(names) == 1:
		t.Bundle = names[0]
	case t.Bundle != "" && !slices.Contains(names, t.Bundle):
		return t, fmt.Errorf("unknown value %q for --bundle: %s", t.Bundle, has)
	}
	return t, nil
}

// bundleNames returns the names of the bundles of a Gateway as they are
// written, also of one that a finding leaves out.
func bundleNames(r *load.Resource) []string {
	list := field(r, "spec", "bundles")
	if list == nil || list.Kind != source.Mapping {
		return nil
	}
	var names []string
	for i := 0; i+1 < len(list.Content); i += 2 {
		names = append(names, list.Content[i].Resolved().Value)
	}
	return names
}

func listOf(noun string, names []string) string {
	if len(names) != 1 {
		noun += "s"
	}
	return noun + " " + strings.Join(names, ", ")
}

// The codes that only gwr render reports, because they need the finished
// bundle.
var (
	codeRenderSubscriptions = finding.Define("RENDER_SUBSCRIPTIONS", finding.Error, "Envoy has to watch more files of the bundle at once than `envoy.maxSubscriptions` of the gateway allows, 60 by default.")
	codeBundleSize          = finding.Define("BUNDLE_SIZE", finding.Error, "The bundle has more than 64 MiB of files, or more than 10000 files, the most that the agent accepts by default.")
	codeBundleAgentVersion  = finding.Define("BUNDLE_AGENT_VERSION", finding.Error, "The bundle needs a newer agent than the version in the gateway's `agent.image`.")
	codeBundleAgentBehind   = finding.Define("BUNDLE_AGENT_BEHIND", finding.Warning, "The agent in the gateway's `agent.image` is older than this gwr.")
)

// Finished is what Limits needs to know of a finished bundle.
type Finished struct {
	// Files is how many files the bundle has besides its manifest, which is
	// not in the layer that the agent unpacks, and Bytes how many bytes they
	// have together.
	Files, Bytes int
	// Watched is the most files that Envoy watches at once.
	Watched int
	// Needs is the feature that needs the newest agent.
	Needs bundle.Feature
	// Version is the release of gwr, "" for another build.
	Version string
}

// Limits returns what the gateway does not take of a finished bundle (spec
// 003, File subscriptions; spec 005, Findings).
func (r *Rendering) Limits(b Finished) []finding.Finding {
	g := r.gateway
	in := " (in " + r.Environment
	if g.HasBundle {
		in += "/" + r.Bundle
	}
	in += ")"
	var out []finding.Finding
	add := func(code finding.Code, n *source.Node, format string, args ...any) {
		f := at(code, n, nil, format, args...)
		f.Message += in
		out = append(out, f)
	}
	if v := g.Envoy.V.MaxSubscriptions; int64(b.Watched) > gateway.MaxSubscriptions(g.Gateway) {
		if v.Set() {
			add(codeRenderSubscriptions, v.Node, "%s: too low for the %d xDS files that Envoy reads", v.Path, b.Watched)
		} else {
			add(codeRenderSubscriptions, g.Envoy.Key, "%s: the default of maxSubscriptions is too low for the %d xDS files that Envoy reads", g.Envoy.Path, b.Watched)
		}
	}
	key, path := g.APIs.Key, g.APIs.Path
	if g.HasBundle {
		x := g.Bundles.V[r.Bundle]
		key, path = x.Key, x.Path
	}
	if b.Bytes > bundle.MaxBytes {
		add(codeBundleSize, key, "%s: the files of the bundle have %d bytes, the agent accepts %d", path, b.Bytes, bundle.MaxBytes)
	}
	if b.Files > bundle.MaxFiles {
		add(codeBundleSize, key, "%s: the bundle has %d files, the agent accepts %d", path, b.Files, bundle.MaxFiles)
	}
	image := g.Agent.V.Image
	switch agent := imageref.Tag(image.V); {
	case !bundle.Understands(agent, b.Needs.Since):
		add(codeBundleAgentVersion, image.Node, "%s: agent %s is too old, %s needs at least %s", image.Path, agent, b.Needs.Name, b.Needs.Since)
	case b.Version != "" && bundle.Compare(agent, b.Version) < 0:
		add(codeBundleAgentBehind, image.Node, "%s: agent %s is older than gwr %s, upgrade the agents first", image.Path, agent, b.Version)
	}
	return finding.Sort(out)
}
