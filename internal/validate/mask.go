package validate

import (
	"slices"
	"strconv"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// The keys of a map below a property marked x-type: credential count as
// part of its value, which never appears in any output (spec 001, Messages
// and secrets): a message names them <key> in a path. The properties are
// found in every document as written, also in the parts that a SCHEMA
// finding leaves out of the merge and the checks, and in a document whose
// identity cannot be read, because those findings are where such a key
// would appear. The configSchema is read as written too, from every
// definition of the name a ref names, whatever its version and also if the
// load stage leaves it out, so that neither an invalid configSchema nor a
// definition that cannot be resolved switches masking off.

// maskedPath is the path of a node as messages write it, and the same path
// with the keys below the credential property written <key>.
type maskedPath struct{ path, masked string }

// masks returns the masked paths of the nodes strictly below a credential
// property, by position. A block map shares its position with its first
// key, so a position can hold several paths.
func masks(b *index.Built) map[finding.Position][]maskedPath {
	w := &maskWalk{out: map[finding.Position][]maskedPath{}, refs: map[string][]string{}, schemas: map[string][]any{}}
	// An override may give an entry of its group another ref: the entry's
	// config is masked with the definitions of all the refs it has in the
	// group's documents.
	for _, collect := range []bool{true, false} {
		w.collect = collect
		for _, r := range b.Loaded.Resources {
			if r.Doc == nil || r.Doc.Root == nil {
				continue
			}
			spec := r.Doc.Root.Get("spec")
			if spec == nil || spec.Kind != source.Mapping {
				continue
			}
			switch r.Kind {
			case model.KindGroup, model.KindGroupOverride:
				// The group path is read on its own, so that an override
				// whose environment cannot be read counts too, and it may
				// be "".
				w.group(spec, groupOf{r.Group, r.HasGroup})
			case model.KindPolicy:
				w.entry(spec, "", groupOf{})
			case model.KindPolicyBinding:
				w.entries(spec.Get("require"), "require", groupOf{})
			case model.KindExemption:
				w.entry(spec.Get("replacement"), "replacement", groupOf{})
			case model.KindPolicyDefinition:
				if collect {
					w.addDefinition(r.Doc.Root.Get("metadata").Get("name"), spec)
				} else {
					w.definition(spec)
				}
			}
		}
	}
	return w.out
}

// mask rewrites the path in the message of a finding at a node below a
// credential property: the longest path recorded at its position that the
// message starts with.
func mask(f finding.Finding, masks map[finding.Position][]maskedPath) finding.Finding {
	best := -1
	for i, m := range masks[f.Position] {
		rest, ok := strings.CutPrefix(f.Message, m.path)
		if !ok || (rest != "" && !strings.ContainsAny(rest[:1], ":.[ ")) {
			continue
		}
		if best < 0 || len(m.path) > len(masks[f.Position][best].path) {
			best = i
		}
	}
	if best >= 0 {
		m := masks[f.Position][best]
		f.Message = m.masked + f.Message[len(m.path):]
	}
	return f
}

type maskWalk struct {
	out map[finding.Position][]maskedPath
	// collect is true in the first pass, which only records the refs of
	// group entries by group and path, and the configSchemas of the
	// definitions by name.
	collect bool
	refs    map[string][]string
	schemas map[string][]any
}

// groupOf is the group of the document an entry is in, if it is a Group or a
// GroupOverride whose group path can be read.
type groupOf struct {
	path string
	ok   bool
}

// group walks the entries of a Group or a GroupOverride.
func (w *maskWalk) group(spec *source.Node, path groupOf) {
	each(spec.Get("apis"), func(name string, api *source.Node) {
		p := "apis." + name
		w.entries(api.Get("policies"), p+".policies", path)
		if routes := api.Get("routes"); routes != nil && routes.Kind == source.Sequence {
			for i, r := range routes.Content {
				w.entries(r.Get("policies"), p+".routes["+strconv.Itoa(i)+"].policies", path)
			}
		}
	})
	each(spec.Get("policies"), func(name string, e *source.Node) {
		w.entry(e, "policies."+name, path)
	})
	each(spec.Get("policyBindings"), func(name string, b *source.Node) {
		w.entries(b.Get("require"), "policyBindings."+name+".require", path)
	})
	each(spec.Get("exemptions"), func(name string, e *source.Node) {
		w.entry(e.Get("replacement"), "exemptions."+name+".replacement", path)
	})
}

// each calls f for every entry of a map node whose value is a map.
func each(n *source.Node, f func(string, *source.Node)) {
	if n == nil || n.Kind != source.Mapping {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i+1].Kind == source.Mapping {
			f(n.Content[i].Value, n.Content[i+1])
		}
	}
}

// entries walks a list of entries.
func (w *maskWalk) entries(n *source.Node, path string, group groupOf) {
	if n == nil || n.Kind != source.Sequence {
		return
	}
	for i, e := range n.Content {
		w.entry(e, path+"["+strconv.Itoa(i)+"]", group)
	}
}

// entry records the ref of an entry, or masks below the credential
// properties of its config according to the definitions its refs resolve
// to.
func (w *maskWalk) entry(e *source.Node, path string, group groupOf) {
	if e == nil || e.Kind != source.Mapping {
		return
	}
	var refs []string
	if n := e.Get("ref"); n != nil && n.Kind == source.Scalar {
		refs = append(refs, n.Value)
	}
	key := group.path + "\x00" + path
	if w.collect {
		if group.ok {
			w.refs[key] = append(w.refs[key], refs...)
		}
		return
	}
	config := e.Get("config")
	if config == nil {
		return
	}
	if group.ok {
		refs = append(refs, w.refs[key]...)
	}
	names := make([]string, 0, len(refs))
	for _, ref := range refs {
		names = append(names, refName(ref))
	}
	slices.Sort(names)
	v, _ := config.Plain()
	for _, name := range slices.Compact(names) {
		for _, cs := range w.schemas[name] {
			for _, loc := range schema.Credentials(cs, v) {
				if n, p, ok := locate(config, join(path, "config"), loc); ok {
					w.below(n, p, p)
				}
			}
		}
	}
}

// refName returns the definition name a reference names: without a
// <group-path>: prefix, which is REF_CROSS_GROUP, and without its version,
// also if the reference is malformed.
func refName(ref string) string {
	if i := strings.LastIndex(ref, ":"); i >= 0 {
		ref = ref[i+1:]
	}
	name, _, _ := strings.Cut(ref, "@")
	return name
}

// addDefinition records the configSchema of a definition, as written, by
// the name its metadata.name states.
func (w *maskWalk) addDefinition(name, spec *source.Node) {
	cs := spec.Get("interface").Get("configSchema")
	if name == nil || name.Kind != source.Scalar || cs == nil {
		return
	}
	v, _ := cs.Plain()
	w.schemas[name.Value] = append(w.schemas[name.Value], v)
}

// definition masks below the default, const, enum and examples values of
// the credential properties of a definition's configSchema.
func (w *maskWalk) definition(spec *source.Node) {
	cs := spec.Get("interface").Get("configSchema")
	if cs == nil {
		return
	}
	v, _ := cs.Plain()
	for _, loc := range schema.CredentialValues(v) {
		if n, p, ok := locate(cs, "interface.configSchema", loc); ok {
			w.below(n, p, p)
		}
	}
}

// locate returns the node at loc below n and its path in messages.
func locate(n *source.Node, path string, loc []string) (*source.Node, string, bool) {
	for _, token := range loc {
		if n.Kind == source.Sequence {
			path += "[" + token + "]"
		} else {
			path = join(path, token)
		}
		var ok bool
		if _, n, ok = n.At([]string{token}); !ok {
			return nil, "", false
		}
	}
	return n, path, true
}

// below records the nodes below n.
func (w *maskWalk) below(n *source.Node, path, masked string) {
	add := func(n *source.Node, p, m string) {
		w.out[pos(n)] = append(w.out[pos(n)], maskedPath{p, m})
	}
	switch n.Kind {
	case source.Mapping:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			p, m := join(path, k.Value), masked+".<key>"
			add(k, p, m)
			add(v, p, m)
			w.below(v, p, m)
		}
	case source.Sequence:
		for i, item := range n.Content {
			p, m := path+"["+strconv.Itoa(i)+"]", masked+"["+strconv.Itoa(i)+"]"
			add(item, p, m)
			w.below(item, p, m)
		}
	}
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}
