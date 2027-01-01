package explain

import (
	"cmp"
	"io"
	"slices"
	"time"

	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/report"
	"github.com/symplegate/symplegate/internal/resolve"
)

// The resolved model as JSON. The order of the fields is the order of the
// keys, and a field without omitempty is always present (spec 002, Form of
// the JSON). encoding/json sorts the keys of a map byte by byte.

type jsonModel struct {
	Environment string    `json:"environment"`
	From        string    `json:"from"`
	Until       string    `json:"until,omitempty"`
	APIs        []jsonAPI `json:"apis"`
}

type jsonAPI struct {
	API       string            `json:"api"`
	Gone      bool              `json:"gone,omitempty"`
	Labels    map[string]string `json:"labels"`
	Bindings  []string          `json:"bindings"`
	Routes    []jsonRoute       `json:"routes"`
	Contracts []jsonContract    `json:"contracts"`
}

type jsonRoute struct {
	Route     jsonRouteKey   `json:"route"`
	Instances []jsonInstance `json:"instances"`
	Request   []string       `json:"request"`
	Response  []string       `json:"response"`
	Dropped   []string       `json:"dropped,omitempty"`
	Skipped   []jsonSkipped  `json:"skipped,omitempty"`
}

type jsonRouteKey struct {
	Path    string   `json:"path,omitempty"`
	Methods []string `json:"methods,omitempty"`
	Default bool     `json:"default,omitempty"`
}

type jsonInstance struct {
	ID            string               `json:"id"`
	Definition    string               `json:"definition"`
	Directions    []string             `json:"directions"`
	Phase         jsonPhase            `json:"phase"`
	PlacedBy      []string             `json:"placedBy,omitempty"`
	Config        any                  `json:"config,omitempty"`
	Capabilities  []string             `json:"capabilities"`
	Provides      []string             `json:"provides"`
	Sources       []jsonSource         `json:"sources"`
	ConfigSources any                  `json:"configSources,omitempty"`
	APIFields     map[string]jsonField `json:"apiFields,omitempty"`
	Exemption     *jsonReplacement     `json:"exemption,omitempty"`
	Allowed       []jsonAllowed        `json:"allowed,omitempty"`
}

type jsonPhase struct {
	Request  string `json:"request,omitempty"`
	Response string `json:"response,omitempty"`
}

type jsonSource struct {
	Level    resolve.Level `json:"level"`
	Resource string        `json:"resource"`
	File     string        `json:"file"`
	Line     int           `json:"line"`
}

type jsonField struct {
	File string `json:"file"`
	Line int    `json:"line"`
}

type jsonReplacement struct {
	Name     string `json:"name"`
	Mode     string `json:"mode"`
	Replaces string `json:"replaces"`
	Expires  string `json:"expires,omitempty"`
}

type jsonAllowed struct {
	Exemption string `json:"exemption"`
	Expires   string `json:"expires,omitempty"`
}

type jsonSkipped struct {
	ID string `json:"id"`
	jsonAllowed
}

type jsonContract struct {
	Client     string          `json:"client"`
	ClientID   *string         `json:"clientId,omitempty"`
	Plan       *string         `json:"plan,omitempty"`
	Status     string          `json:"status"`
	RateLimit  any             `json:"rateLimit,omitempty"`
	Credential *jsonCredential `json:"credential,omitempty"`
	Expires    string          `json:"expires,omitempty"`
}

type jsonCredential struct {
	Path    string `json:"path"`
	Version *int64 `json:"version,omitempty"`
}

// WriteJSON writes the resolved models of an API and the findings.
func (a *API) WriteJSON(w io.Writer) error {
	models := []jsonModel{}
	for _, e := range a.Environments {
		for _, s := range a.shown(e) {
			m := jsonModel{Environment: e.Name, From: instant(s.From), Until: instant(s.Until), APIs: []jsonAPI{}}
			if s.API != nil {
				m.APIs = append(m.APIs, a.json(e, s))
			}
			models = append(models, m)
		}
	}
	return report.EncodeJSON(w, struct {
		Models   []jsonModel          `json:"models"`
		Findings []report.JSONFinding `json:"findings"`
	}{models, report.JSONFindings(a.Findings)})
}

// instant writes the start of a slice, "" for none.
func instant(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func (a *API) json(e *Environment, s *Slice) jsonAPI {
	out := jsonAPI{
		API:       a.Name,
		Gone:      s.API.Gone,
		Labels:    resolve.Labels(s.API.Group.Path, s.API.API),
		Bindings:  bindingNames(s.API.Bindings),
		Routes:    []jsonRoute{},
		Contracts: []jsonContract{},
	}
	for _, c := range s.Chains {
		r := jsonRoute{Instances: []jsonInstance{}, Request: ids(c.Request), Response: ids(c.Response), Dropped: c.Dropped}
		if c.Route == nil {
			r.Route.Default = true
		} else {
			r.Route.Path = c.Route.RoutePath.V
			r.Route.Methods, _ = resolve.Strings(c.Route.Methods)
		}
		for _, i := range byID(c.Instances) {
			r.Instances = append(r.Instances, a.instance(e, s.API, c, i))
		}
		for _, x := range c.Skipped {
			r.Skipped = append(r.Skipped, jsonSkipped{x.ID, jsonAllowed{x.By.FullName(), x.By.Expires.V}})
		}
		out.Routes = append(out.Routes, r)
	}
	for _, c := range s.API.Contracts {
		out.Contracts = append(out.Contracts, a.contract(c))
	}
	return out
}

func bindingNames(bindings []*resolve.Binding) []string {
	out := []string{}
	for _, b := range bindings {
		out = append(out, b.FullName())
	}
	return out
}

func ids(instances []*resolve.Instance) []string {
	out := []string{}
	for _, i := range instances {
		out = append(out, i.ID)
	}
	return out
}

func byID(instances []*resolve.Instance) []*resolve.Instance {
	return slices.SortedFunc(slices.Values(instances), func(a, b *resolve.Instance) int { return cmp.Compare(a.ID, b.ID) })
}

func (a *API) instance(e *Environment, api *resolve.API, c *resolve.Chain, i *resolve.Instance) jsonInstance {
	out := jsonInstance{
		ID:           i.ID,
		Definition:   version(i),
		Directions:   append([]string{}, i.Directions...),
		Phase:        jsonPhase{i.Phases[model.Request], i.Phases[model.Response]},
		Capabilities: append([]string{}, e.Resolver.Capabilities(i)...),
		Provides:     append([]string{}, slices.Compact(slices.Sorted(slices.Values(i.Facts())))...),
	}
	for _, b := range api.Bindings {
		if slices.Contains(i.PlacedBy[model.Request], b) || slices.Contains(i.PlacedBy[model.Response], b) {
			out.PlacedBy = append(out.PlacedBy, b.FullName())
		}
	}
	for _, x := range i.Entries {
		n := resolve.Start(x.Entry)
		out.Sources = append(out.Sources, jsonSource{x.Level, resource(x), n.File, n.Line})
	}
	if i.Config != nil {
		cfg := a.config(i)
		out.Config, out.ConfigSources = cfg.print(), cfg.sources()
		for _, f := range cfg.fields() {
			// An API has only one of the two fields.
			out.APIFields = map[string]jsonField{f.Field(): {f.Node.File, f.Node.Line}}
		}
	}
	if r := i.Replaces(); r != nil {
		x := i.Entries[0].Exemption
		out.Exemption = &jsonReplacement{x.FullName(), x.Mode.V, r.ID, x.Expires.V}
	}
	for _, x := range c.Allowed[i] {
		out.Allowed = append(out.Allowed, jsonAllowed{x.FullName(), x.Expires.V})
	}
	return out
}

func (a *API) config(i *resolve.Instance) *config {
	return newConfig(a.Knowledge, i.Definition.ID.Name, i.Config, i.Entries)
}

// version writes the definition of an instance with its version.
func version(i *resolve.Instance) string { return i.Definition.ID.Name + "@" + i.Definition.ID.Version }

// resource names what holds an entry: a binding or an exemption, or the API
// for an entry of an API or a route.
func resource(e *resolve.Entry) string {
	switch {
	case e.Binding != nil:
		return e.Binding.FullName()
	case e.Exemption != nil:
		return e.Exemption.FullName()
	}
	return e.Group.Path + ":" + e.API.Name
}

func (a *API) contract(c *resolve.Contract) jsonContract {
	out := jsonContract{Client: c.Client.V, Status: status(c), Expires: c.Expires.V}
	if plan, ok := c.Plan.Node.Text(); ok {
		out.Plan = &plan
	}
	if c.ClientKnown {
		out.ClientID = &c.ClientID
		out.Credential = &jsonCredential{Path: c.Credential}
		if c.CredentialVersion.Set() {
			out.Credential.Version = &c.CredentialVersion.V
		}
	}
	if c.Limit != nil {
		out.RateLimit = newConfig(a.Knowledge, index.RateLimitName, c.Limit.Value, nil).print()
	}
	return out
}

func status(c *resolve.Contract) string {
	if c.Suspended.V {
		return "suspended"
	}
	return "active"
}

type jsonMatches struct {
	Environment string   `json:"environment"`
	Count       *int     `json:"count,omitempty"`
	APIs        []string `json:"apis"`
}

// WriteJSON writes the APIs that a binding matches and the findings.
func (b *Binding) WriteJSON(w io.Writer) error {
	environments := []jsonMatches{}
	for _, m := range b.Environments {
		x := jsonMatches{Environment: m.Environment, APIs: append([]string{}, m.APIs...)}
		if m.Known {
			n := len(m.APIs)
			x.Count = &n
		}
		environments = append(environments, x)
	}
	return report.EncodeJSON(w, struct {
		Binding      string               `json:"binding"`
		Environments []jsonMatches        `json:"environments"`
		Findings     []report.JSONFinding `json:"findings"`
	}{b.Name, environments, report.JSONFindings(b.Findings)})
}
