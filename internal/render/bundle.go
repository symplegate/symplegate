package render

import (
	"cmp"
	"errors"
	"maps"
	"slices"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/gateway"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// Target is what the manifest says besides the slices.
type Target struct {
	// Bundle is the name of the bundle, "" for the only one of a gateway.
	Bundle string
	// Partial is true if the slices lack a part of the bundle.
	Partial bool
	// Version is the release of gwr, "" for another build.
	Version string
}

// Bundle is a finished bundle.
type Bundle struct {
	Manifest *bundle.Manifest
	// Files are the contents of the directory by their path, without the
	// manifest.
	Files map[string][]byte
	// Watched is the most files that Envoy watches at once: at a boundary, also
	// those that only the slice before has, until its listeners are drained.
	Watched int
}

// Assemble renders the slices of a bundle, of which there is at least one,
// and puts them together (spec 005). It hands every slice to each, unless that
// is nil, and keeps only what differs from the slice before.
func Assemble(models []Model, t Target, each func(slice int, s *State) error) (*Bundle, error) {
	envoy, _ := gateway.EnvoyVersion(models[0].Gateway.Envoy.V.Image.V)
	m := &bundle.Manifest{
		FormatVersion: bundle.FormatVersion, Gateway: models[0].Gateway.ID.Name, Bundle: t.Bundle, Environment: models[0].Environment.ID.Name,
		Partial: t.Partial, Generator: bundle.Generator{Name: "gwr", Version: t.Version}, Envoy: bundle.Envoy{Version: envoy},
		ReferenceTime: bundle.Instant(models[0].From),
	}
	m.Signature.Required, m.Status = trustOf(models[0].Environment)
	out := &Bundle{Manifest: m, Files: map[string][]byte{}}
	put := func(path string, data []byte) bundle.File {
		out.Files[path] = data
		return bundle.File{Path: path, Type: bundle.TypeOf(path), SHA256: bundle.Digest(data)}
	}
	r := &slicer{}
	var last map[string][]byte
	all := newBuilder(models[0]) // what any slice needs
	for n, model := range models {
		s, err := r.slice(model)
		if err != nil {
			return nil, err
		}
		if each != nil {
			if err := each(n, s); err != nil {
				return nil, err
			}
		}
		all.need(s)
		files := map[string][]byte{}
		for name, data := range s.Encode() {
			files["envoy/"+name] = data
		}
		changed, removed := bundle.Diff(last, files)
		var list []bundle.File
		for _, path := range changed {
			list = append(list, put(bundle.Prefix(n)+path, files[path]))
		}
		if n == 0 {
			m.Files = list
		} else {
			m.Schedule = append(m.Schedule, bundle.Entry{Slice: n, At: bundle.Instant(model.From), Files: list, Remove: removed})
		}
		out.Watched = max(out.Watched, len(files)+len(removed))
		last = files
	}
	if all.err != nil {
		return nil, all.err
	}
	for path, data := range all.data {
		m.Files = append(m.Files, put("files/"+path, data))
	}
	slices.SortFunc(m.Files, func(a, b bundle.File) int { return cmp.Compare(a.Path, b.Path) })
	for _, path := range slices.Sorted(maps.Keys(all.modules)) {
		d := all.modules[path]
		i := d.Implementation.V
		m.Artifacts = append(m.Artifacts, bundle.Artifact{Type: bundle.TypeWasm, Name: d.ID.Name, Image: i.Image.V, Digest: i.Digest.V, Path: path})
	}
	for _, name := range slices.Sorted(maps.Keys(all.services)) {
		m.Services = append(m.Services, all.services[name])
	}
	places := bundle.Places(out.Files)
	for _, id := range slices.Sorted(maps.Keys(all.credentials)) {
		c := all.credentials[id]
		c.Files = places[id]
		m.Credentials = append(m.Credentials, c)
	}
	m.Agent.MinVersion = bundle.MinAgent(m).Since
	if problems := bundle.Check(m, out.Files); len(problems) > 0 {
		return nil, errors.New("internal error: the bundle is not valid: " + problems[0].Text)
	}
	return out, nil
}

// slicer renders slices one after the other, and a group whose APIs are the
// same as in the slice before only once: resolve.Slices shares what a boundary
// does not change.
type slicer struct{ groups map[string]rendered }

// rendered is what a slice has of a group.
type rendered struct {
	apis  []*resolve.API
	state *State
}

func (s *slicer) slice(m Model) (*State, error) {
	groups := map[string]rendered{}
	var states []*State
	for _, apis := range byGroup(served(m.APIs)) {
		path := apis[0].Group.Path
		g := s.groups[path]
		if !slices.Equal(g.apis, apis) {
			state, err := group(m, apis)
			if err != nil {
				return nil, err
			}
			g = rendered{apis, state}
		}
		groups[path] = g
		states = append(states, g.state)
	}
	s.groups = groups
	return compose(m, states)
}

// trustOf returns what the trust of an environment says about a bundle (spec
// 007): whether it needs a signature, and how status records are verified,
// nil if they are not.
func trustOf(e *model.Environment) (signed bool, status *bundle.Status) {
	trust := e.Trust.V
	if trust == nil {
		return false, nil
	}
	mode := func(class string) string {
		c := trust.Verify.V[class]
		if c == nil {
			return "off"
		}
		return cmp.Or(c.Mode.V, "enforce")
	}
	signed = mode("bundle") == "enforce"
	if mode("status") == "off" {
		return signed, nil
	}
	status = &bundle.Status{Mode: mode("status")}
	for _, name := range trust.Verify.V["status"].Signers.V {
		listed := slices.ContainsFunc(status.Signers, func(s bundle.Signer) bool { return s.Name == name.V })
		for _, s := range trust.Signers.V {
			// An agent signs only with a key.
			if s.SignerName.V == name.V && s.PublicKey.Set() && !listed {
				status.Signers = append(status.Signers, bundle.Signer{Name: name.V, PublicKey: s.PublicKey.V})
			}
		}
	}
	return signed, status
}
