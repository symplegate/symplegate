package oasload

import (
	"maps"
	"slices"

	"github.com/getkin/kin-openapi/openapi3"
)

// refCut holds the schema references of a document whose targets are cut
// to an empty schema while doc.Validate runs (load.go, validate).
type refCut struct {
	seen     map[*openapi3.Schema]bool
	order    []*openapi3.Schema // every schema of the document, in the order of the walk
	cut      map[*openapi3.SchemaRef]bool
	items    map[*openapi3.PathItem]bool
	refs     []*openapi3.SchemaRef
	old      []*openapi3.Schema
	mappings []mappingCut
	roots    map[*openapi3.Schema]bool // the schemas that components hold
	// dropped holds the encodings that lost a header with a reference.
	dropped map[*openapi3.Encoding]bool
}

// mappingCut is an entry of a discriminator mapping. The mapping holds its
// references by value, so the cut replaces the entry.
type mappingCut struct {
	m   map[string]openapi3.MappingRef
	key string
	old openapi3.MappingRef
}

// cutRefs walks every place of the document that holds a schema and cuts
// the target of each reference. Every schema is entered once, so the walk
// takes linear time.
func cutRefs(doc *openapi3.T) *refCut {
	c := &refCut{seen: map[*openapi3.Schema]bool{}, cut: map[*openapi3.SchemaRef]bool{}, items: map[*openapi3.PathItem]bool{}, roots: map[*openapi3.Schema]bool{}, dropped: map[*openapi3.Encoding]bool{}}
	if comp := doc.Components; comp != nil {
		for _, name := range slices.Sorted(maps.Keys(comp.Schemas)) {
			sr := comp.Schemas[name]
			if sr != nil && sr.Ref == "" && sr.Value != nil {
				c.roots[sr.Value] = true
			}
			c.schemaRef(sr)
		}
		for _, name := range slices.Sorted(maps.Keys(comp.Parameters)) {
			if p := comp.Parameters[name]; p != nil {
				c.parameter(p.Value)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(comp.Headers)) {
			c.header(comp.Headers[name])
		}
		for _, name := range slices.Sorted(maps.Keys(comp.RequestBodies)) {
			if rb := comp.RequestBodies[name]; rb != nil && rb.Value != nil {
				c.content(rb.Value.Content)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(comp.Responses)) {
			c.response(comp.Responses[name])
		}
		for _, name := range slices.Sorted(maps.Keys(comp.Callbacks)) {
			c.callback(comp.Callbacks[name])
		}
	}
	paths := doc.Paths.Map()
	for _, key := range slices.Sorted(maps.Keys(paths)) {
		c.pathItem(paths[key])
	}
	for _, name := range slices.Sorted(maps.Keys(doc.Webhooks)) {
		c.pathItem(doc.Webhooks[name])
	}
	empty := &openapi3.Schema{}
	for _, sr := range c.refs {
		sr.Value = empty
	}
	for _, m := range c.mappings {
		e := m.old
		e.Value = empty
		m.m[m.key] = e
	}
	return c
}

// restore puts every target back.
func (c *refCut) restore() {
	for i := len(c.refs) - 1; i >= 0; i-- {
		c.refs[i].Value = c.old[i]
	}
	for i := len(c.mappings) - 1; i >= 0; i-- {
		m := c.mappings[i]
		m.m[m.key] = m.old
	}
}

// targets gives the targets that no component holds, such as a schema in
// another file, each once.
func (c *refCut) targets() []*openapi3.Schema {
	seen := map[*openapi3.Schema]bool{}
	var out []*openapi3.Schema
	add := func(s *openapi3.Schema) {
		if s != nil && !c.roots[s] && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range c.old {
		add(s)
	}
	for _, m := range c.mappings {
		add(m.old.Value)
	}
	return out
}

func (c *refCut) pathItem(item *openapi3.PathItem) {
	if item == nil || c.items[item] {
		return
	}
	c.items[item] = true
	for _, p := range item.Parameters {
		if p != nil {
			c.parameter(p.Value)
		}
	}
	ops := item.Operations()
	for _, method := range slices.Sorted(maps.Keys(ops)) {
		op := ops[method]
		for _, p := range op.Parameters {
			if p != nil {
				c.parameter(p.Value)
			}
		}
		if op.RequestBody != nil && op.RequestBody.Value != nil {
			c.content(op.RequestBody.Value.Content)
		}
		if op.Responses != nil {
			responses := op.Responses.Map()
			for _, code := range slices.Sorted(maps.Keys(responses)) {
				c.response(responses[code])
			}
		}
		for _, name := range slices.Sorted(maps.Keys(op.Callbacks)) {
			c.callback(op.Callbacks[name])
		}
	}
}

func (c *refCut) callback(cb *openapi3.CallbackRef) {
	if cb == nil || cb.Value == nil {
		return
	}
	items := cb.Value.Map()
	for _, expr := range slices.Sorted(maps.Keys(items)) {
		c.pathItem(items[expr])
	}
}

func (c *refCut) response(r *openapi3.ResponseRef) {
	if r == nil || r.Value == nil {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(r.Value.Headers)) {
		c.header(r.Value.Headers[name])
	}
	c.content(r.Value.Content)
}

func (c *refCut) header(h *openapi3.HeaderRef) {
	if h != nil && h.Value != nil {
		c.parameter(&h.Value.Parameter)
	}
}

func (c *refCut) parameter(p *openapi3.Parameter) {
	if p == nil {
		return
	}
	c.schemaRef(p.Schema)
	c.content(p.Content)
}

func (c *refCut) content(content openapi3.Content) {
	for _, key := range slices.Sorted(maps.Keys(content)) {
		mt := content[key]
		if mt == nil {
			continue
		}
		c.schemaRef(mt.Schema)
		c.schemaRef(mt.ItemSchema)
		for _, name := range slices.Sorted(maps.Keys(mt.Encoding)) {
			if e := mt.Encoding[name]; e != nil {
				for _, h := range slices.Sorted(maps.Keys(e.Headers)) {
					if unresolvedHeader(e.Headers[h]) {
						delete(e.Headers, h)
						c.dropped[e] = true
						continue
					}
					c.header(e.Headers[h])
				}
			}
		}
	}
}

// unresolvedHeader reports whether a header of an encoding holds a
// reference: the library resolves none there, and doc.Validate would refuse
// a valid document. The check of a request never reads these headers, so
// such a header is left out (spec 010, API_DOCUMENT_INVALID); it counts as
// one that asserts something (uncheckedParts). A header in its content goes
// through content again.
func unresolvedHeader(h *openapi3.HeaderRef) bool {
	if h == nil {
		return false
	}
	if h.Value == nil {
		return h.Ref != ""
	}
	found := false
	schema := func(sr *openapi3.SchemaRef) {
		found = found || sr != nil && sr.Value == nil && sr.Ref != ""
	}
	examples := func(m openapi3.Examples) {
		for _, e := range m {
			found = found || e != nil && e.Value == nil && e.Ref != ""
		}
	}
	roots := []*openapi3.SchemaRef{h.Value.Schema}
	examples(h.Value.Examples)
	for _, mt := range h.Value.Content {
		if mt != nil {
			roots = append(roots, mt.Schema, mt.ItemSchema)
			examples(mt.Examples)
		}
	}
	seen := map[*openapi3.Schema]bool{}
	for _, root := range roots {
		schema(root)
		eachSchema(root, seen, func(s *openapi3.Schema) {
			subschemas(s, schema, func(m map[string]openapi3.MappingRef, key string) {
				found = found || m[key].Value == nil && m[key].Ref != ""
			})
		})
	}
	return found
}

func (c *refCut) schemaRef(sr *openapi3.SchemaRef) {
	if sr == nil || sr.Value == nil {
		return
	}
	if sr.Ref != "" && !c.cut[sr] {
		// A parameter or header that components hold is met once per use.
		c.cut[sr] = true
		c.refs = append(c.refs, sr)
		c.old = append(c.old, sr.Value)
	}
	c.schema(sr.Value)
}

// schema enters the places of one schema that hold schemas.
func (c *refCut) schema(s *openapi3.Schema) {
	if c.seen[s] {
		return
	}
	c.seen[s] = true
	c.order = append(c.order, s)
	subschemas(s, c.schemaRef, func(m map[string]openapi3.MappingRef, key string) {
		e := m[key]
		if e.Value == nil {
			return
		}
		if e.Ref != "" {
			c.mappings = append(c.mappings, mappingCut{m: m, key: key, old: e})
		}
		c.schema(e.Value)
	})
}

// subschemas calls ref for each place of a schema that holds a schema, in a
// fixed order: every keyword that WalkSchemas knows. It calls mapping for
// each entry of the discriminator mapping, which holds its schemas by value.
func subschemas(s *openapi3.Schema, ref func(*openapi3.SchemaRef), mapping func(map[string]openapi3.MappingRef, string)) {
	schemaMap := func(m openapi3.Schemas) {
		for _, name := range slices.Sorted(maps.Keys(m)) {
			ref(m[name])
		}
	}
	schemaMap(s.Properties)
	ref(s.Items)
	ref(s.AdditionalProperties.Schema)
	for _, l := range []openapi3.SchemaRefs{s.AllOf, s.AnyOf, s.OneOf} {
		for _, sr := range l {
			ref(sr)
		}
	}
	ref(s.Not)
	for _, sr := range s.PrefixItems {
		ref(sr)
	}
	ref(s.Contains)
	schemaMap(s.PatternProperties)
	schemaMap(s.DependentSchemas)
	ref(s.PropertyNames)
	ref(s.If)
	ref(s.Then)
	ref(s.Else)
	ref(s.UnevaluatedItems.Schema)
	ref(s.UnevaluatedProperties.Schema)
	ref(s.ContentSchema)
	schemaMap(s.Defs)
	if d := s.Discriminator; d != nil {
		for _, key := range slices.Sorted(maps.Keys(d.Mapping)) {
			mapping(d.Mapping, key)
		}
	}
}

// eachSchema calls fn for the schema of sr and every schema below it, each
// once: seen holds the schemas already met. Unlike WalkSubtree it builds no
// pointer for each schema, which in a document whose schemas refer to each
// other in a circle grow with the depth and cost hundreds of megabytes.
func eachSchema(sr *openapi3.SchemaRef, seen map[*openapi3.Schema]bool, fn func(*openapi3.Schema)) {
	var walk func(s *openapi3.Schema)
	walk = func(s *openapi3.Schema) {
		if s == nil || seen[s] {
			return
		}
		seen[s] = true
		fn(s)
		subschemas(s, func(sub *openapi3.SchemaRef) {
			if sub != nil {
				walk(sub.Value)
			}
		}, func(m map[string]openapi3.MappingRef, key string) {
			walk(m[key].Value)
		})
	}
	if sr != nil {
		walk(sr.Value)
	}
}
