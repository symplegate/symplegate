package schema

import (
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
	"github.com/andreaseri/gatewright/schemas"
)

// The codes of a definition that the renderer has no adapter for, or that
// does not fit it (spec 003, Adapters).
var (
	CodeDefAdapterUnknown = finding.Define("DEF_ADAPTER_UNKNOWN", finding.Error, "A policy definition names a filter that gwr does not know, or the type `extAuthz`, which gwr cannot render.")
	CodeDefAdapterSchema  = finding.Define("DEF_ADAPTER_SCHEMA", finding.Error, "A policy definition does not fit the filter or type that carries it out, for example in its settings or directions.")
	// A credential in a policy that must not receive one (spec 003,
	// Placeholders).
	CodeRenderCredentialTarget = finding.Define("RENDER_CREDENTIAL_TARGET", finding.Error, "A policy definition of type `extProc` marks a setting as a credential, but a policy of this type receives no credentials.")
)

// Adapter is what a definition must fit to be rendered.
type Adapter struct {
	// Name is the implementation.filter, or the type of a custom policy.
	Name string
	// Directions are those in which the policy can act. If there are two,
	// Single says whether it can act in one of them alone.
	Directions []string
	Single     bool
	// Config is the schema of the configuration that it accepts, nil for a
	// custom policy, which defines its own.
	Config *ConfigSchema
}

// adapters are the adapters of the renderer by their names.
var adapters = sync.OnceValue(func() map[string]*Adapter {
	request, response := []string{model.Request}, []string{model.Response}
	both := []string{model.Request, model.Response}
	out := map[string]*Adapter{}
	for _, a := range []*Adapter{
		{Name: "envoy.filters.http.jwt_authn", Directions: request},
		{Name: "envoy.filters.http.rbac", Directions: request},
		{Name: "envoy.filters.http.local_ratelimit", Directions: request},
		{Name: "envoy.filters.http.buffer", Directions: request},
		{Name: "envoy.filters.http.cors", Directions: both},
		{Name: "envoy.filters.http.header_mutation", Directions: both, Single: true},
		{Name: "gwr.contract_rate_limit", Directions: request},
		{Name: "gwr.route", Directions: request},
		{Name: "gwr.access_log", Directions: response},
		{Name: "gwr.soap_fault", Directions: response},
	} {
		a.Config = adapterConfig(a.Name)
		out[a.Name] = a
	}
	for _, a := range []*Adapter{
		{Name: model.TypeWasm, Directions: both, Single: true},
		{Name: model.TypeExtProc, Directions: both, Single: true},
	} {
		out[a.Name] = a
	}
	return out
})

// adapterConfig compiles the schema of an adapter. It panics if the file is
// broken, which its tests rule out.
func adapterConfig(name string) *ConfigSchema {
	data, err := fs.ReadFile(schemas.FS, path.Join(schemas.AdapterDir, name+".json"))
	if err != nil {
		panic(err)
	}
	docs, problems := source.Parse(name, data)
	if len(problems) > 0 {
		panic(fmt.Sprint(problems))
	}
	root := docs[0].Root
	cs, violations, err := CompileConfig(root, root, "", nil, CodeDefSchemaInvalid)
	if err != nil || cs == nil {
		panic(fmt.Sprint(name, err, violations))
	}
	cs.adapter = true
	return cs
}

// AdapterOf returns the adapter for a type of implementation and, with the
// type envoy, a filter, nil if there is none.
func AdapterOf(typ, filter string) *Adapter {
	if typ == model.TypeEnvoy {
		if a := adapters()[filter]; a != nil && a.Config != nil {
			return a
		}
		return nil
	}
	if a := adapters()[typ]; a != nil && a.Config == nil {
		return a
	}
	return nil
}

// Filters returns the filters that have an adapter, sorted.
func Filters() []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(adapters())) {
		if adapters()[name].Config != nil {
			out = append(out, name)
		}
	}
	return out
}

// Misfits returns where the configSchema of a definition offers what the
// adapter does not accept, or leaves open what it needs (spec 003, What
// DEF_ADAPTER_SCHEMA compares). It reads both schemas as merging does. A
// custom policy defines its own schema, and only the marks of what it cannot
// receive are reported: outside says that its service runs outside the pods. n
// is the value of the field path, whose key is key.
func (a *Adapter) Misfits(cs *ConfigSchema, outside bool, n, key *source.Node, path string, units []finding.Unit) []Violation {
	c := checker{locator: locator{root: n, start: key, base: path}, units: units, code: CodeDefAdapterSchema}
	if a.Config == nil {
		walkSchema(cs.raw, []string{}, "", func(v any, loc []string, _ string) {
			s, _ := v.(map[string]any)
			text := ""
			switch mark := s["x-type"]; {
			case mark == "file" && a.Name == model.TypeWasm:
				c.code, text = CodeDefAdapterSchema, "the adapter wasm takes no file here"
			case mark == "file" && outside:
				c.code, text = CodeDefAdapterSchema, "a service without a local block reads no files of the gateway"
			case mark == "credential" && a.Name == model.TypeExtProc:
				c.code, text = CodeRenderCredentialTarget, "a policy of type extProc receives no credentials"
			default:
				return
			}
			at := child(loc, "x-type")
			c.add(at, c.value(at), "%s: %s", c.path(at), text)
		})
		return c.out
	}
	f := &fit{
		checker: c,
		own:     newMergeView(cs.raw), its: newMergeView(a.Config.raw),
		filter: a.Name, seen: map[string]bool{},
	}
	f.follow(f.own.root(), f.its.root(), []string{})
	return f.out
}

// fit compares the schema of a definition with that of its adapter.
type fit struct {
	checker
	own, its *mergeView
	filter   string
	// seen are the pairs of values that follow has compared.
	seen map[string]bool
}

// follow compares what the two schemas say about one value. at is where the
// definition describes the value.
func (f *fit) follow(own, its applied, at []string) {
	k := own.key() + "\x00\x00" + its.key()
	if f.seen[k] || len(its) == 0 {
		return
	}
	f.seen[k] = true
	f.types(own, its)
	names := f.own.names(own)
	for _, name := range names {
		f.property(own, its, name)
	}
	// additionalProperties describes all other names, also those that only
	// the adapter knows.
	for _, name := range f.its.names(its) {
		if !slices.Contains(names, name) {
			f.rest(f.own.stating(own, name), f.its.property(its, name))
		}
	}
	f.rest(f.own.holding(own, "additionalProperties"), f.its.others(its))
	for _, required := range f.its.statements(its, "required") {
		for _, name := range required.value.([]any) {
			if name := name.(string); !f.sure(own, name) {
				f.add(at, f.entry(at), "%s: the adapter %s needs %s, so it must be required or have a default", f.path(at), f.filter, name)
			}
		}
	}
	if mine := f.own.holding(own, "items"); len(mine) > 0 {
		f.follow(f.own.apply(mine...), f.its.items(its), mine[0])
	}
}

// rest compares what an additionalProperties of the definition says about
// names that it does not state. true, false and {} say nothing about them.
func (f *fit) rest(stated [][]string, its applied) {
	mine := f.own.apply(stated...)
	if slices.ContainsFunc(mine, func(loc []string) bool { return len(f.own.at(loc)) > 0 }) {
		f.follow(mine, its, stated[0])
	}
}

// property compares a property that the definition names.
func (f *fit) property(own, its applied, name string) {
	stated := f.own.stating(own, name)
	mine := f.own.apply(stated...)
	theirs := f.its.property(its, name)
	switch {
	case f.ruledOut(own, name):
	case len(theirs) > 0:
		f.follow(mine, theirs, stated[0])
	default:
		known := strings.Join(f.its.names(its), ", ")
		if known == "" {
			known = "none"
		}
		for _, loc := range stated {
			if loc[len(loc)-2] == "properties" {
				f.add(loc, f.key(loc), "%s: the adapter %s does not know this property; it knows: %s", f.path(loc), f.filter, known)
			}
		}
	}
}

// ruledOut reports whether no config may have a property.
func (f *fit) ruledOut(own applied, name string) bool {
	_, no := f.own.closure(f.own.stating(own, name)...)
	return no
}

// sure reports whether every complete config has a property.
func (f *fit) sure(own applied, name string) bool {
	if len(f.own.statements(f.own.property(own, name), "default")) > 0 {
		return true
	}
	return slices.ContainsFunc(f.own.statements(own, "required"), func(s statement) bool {
		names, _ := s.value.([]any)
		return slices.Contains(names, any(name))
	})
}

// types compares the types and marks of one value.
func (f *fit) types(own, its applied) {
	if want, ok := f.its.stated(its, "type"); ok {
		allowed := typeSet(want)
		for _, s := range f.own.statements(own, "type") {
			if slices.ContainsFunc(typeSet(s.value), func(t string) bool { return !slices.Contains(allowed, t) }) {
				f.add(s.loc, f.value(s.loc), "%s: the adapter %s accepts only %s", f.path(s.loc), f.filter, strings.Join(allowed, " or "))
			}
		}
	}
	mark, _ := f.its.stated(its, "x-type")
	for _, s := range f.own.statements(own, "x-type") {
		if (s.value == "file" || s.value == "credential") && s.value != mark {
			f.add(s.loc, f.value(s.loc), "%s: the adapter %s takes no %s here", f.path(s.loc), f.filter, s.value)
		}
	}
}
