package oasload

import (
	"slices"
	"strings"
	"testing"
)

// cutRefs reaches every reference to a schema, wherever the document holds
// one, and restore puts every target back.
func TestCutRefs(t *testing.T) {
	const doc = `openapi: 3.1.0
info: { title: t, version: "1.0.0" }
paths:
  /a/{id}:
    parameters:
      - { name: id, in: path, required: true, schema: { $ref: "#/components/schemas/S" } }
    post:
      parameters:
        - { $ref: "#/components/parameters/P" }
        - name: q
          in: query
          content: { application/json: { schema: { $ref: "#/components/schemas/S" } } }
      requestBody:
        content:
          application/json:
            schema: { $ref: "#/components/schemas/Pet" }
          application/merge-patch+json:
            schema: { $ref: "pets.yaml#/Pet" }
      responses:
        "200":
          description: ok
          headers: { X-Rate: { $ref: "#/components/headers/H" } }
          content: { application/json: { schema: { $ref: "#/components/schemas/S" } } }
      callbacks:
        done:
          "{$request.body#/url}":
            post:
              requestBody: { content: { application/json: { schema: { $ref: "#/components/schemas/S" } } } }
              responses: { "204": { description: done } }
webhooks:
  ping:
    post:
      requestBody: { content: { application/json: { schema: { $ref: "#/components/schemas/S" } } } }
      responses: { "204": { description: done } }
components:
  parameters:
    P: { name: p, in: query, schema: { $ref: "#/components/schemas/S" } }
  headers:
    H: { schema: { $ref: "#/components/schemas/S" } }
  requestBodies:
    B: { content: { application/json: { schema: { $ref: "#/components/schemas/S" } } } }
  responses:
    R: { description: r, content: { application/json: { schema: { $ref: "#/components/schemas/S" } } } }
  schemas:
    S: { type: string }
    Cat: { type: object, properties: { kind: { type: string } } }
    Dog: { type: object, properties: { kind: { type: string } } }
    Pet:
      oneOf: [ { $ref: "#/components/schemas/Cat" }, { $ref: "#/components/schemas/Dog" } ]
      discriminator: { propertyName: kind, mapping: { cat: "#/components/schemas/Cat", dog: "#/components/schemas/Dog" } }
    All:
      properties: { p: { $ref: "#/components/schemas/S" } }
      items: { $ref: "#/components/schemas/S" }
      additionalProperties: { $ref: "#/components/schemas/S" }
      allOf: [ { $ref: "#/components/schemas/S" } ]
      anyOf: [ { $ref: "#/components/schemas/S" } ]
      not: { $ref: "#/components/schemas/S" }
      prefixItems: [ { $ref: "#/components/schemas/S" } ]
      contains: { $ref: "#/components/schemas/S" }
      patternProperties: { "^x": { $ref: "#/components/schemas/S" } }
      dependentSchemas: { a: { $ref: "#/components/schemas/S" } }
      propertyNames: { $ref: "#/components/schemas/S" }
      if: { $ref: "#/components/schemas/S" }
      then: { $ref: "#/components/schemas/S" }
      else: { $ref: "#/components/schemas/S" }
      unevaluatedItems: { $ref: "#/components/schemas/S" }
      unevaluatedProperties: { $ref: "#/components/schemas/S" }
      contentSchema: { $ref: "#/components/schemas/S" }
      $defs: { d: { $ref: "#/components/schemas/S" } }
`
	// The library resolves a mapping only in another file.
	const pets = `Pet:
  oneOf: [ { $ref: "#/Cat" }, { $ref: "#/Dog" } ]
  discriminator: { propertyName: kind, mapping: { cat: "#/Cat", dog: "#/Dog" } }
Cat: { type: object, properties: { kind: { type: string } } }
Dog: { type: object, properties: { kind: { type: string } } }
`
	d := mustLoad(t, files("openapi.yaml", doc, "pets.yaml", pets), "openapi.yaml")
	c := cutRefs(d.doc)
	want := strings.Count(doc, `$ref: "#/components/schemas/`) + strings.Count(doc, `$ref: "pets.yaml`) + strings.Count(pets, "$ref")
	if len(c.refs) != want {
		t.Errorf("cut %d references, the documents have %d", len(c.refs), want)
	}
	if len(c.mappings) != 2 {
		t.Errorf("cut %d entries of mappings, want 2", len(c.mappings))
	}
	old := map[string]any{}
	for i, sr := range c.refs {
		old[sr.Ref] = c.old[i]
		if sr.Value == nil || len(sr.Value.Type.Slice()) > 0 || len(sr.Value.Properties) > 0 || sr.Value.OneOf != nil {
			t.Errorf("the reference %s is not cut", sr.Ref)
		}
	}
	pet := d.doc.Paths.Value("/a/{id}").Post.RequestBody.Value.Content["application/merge-patch+json"].Schema
	mapping := c.old[slices.Index(c.refs, pet)].Discriminator.Mapping
	for key, m := range mapping {
		if m.Value == nil || len(m.Value.Properties) > 0 {
			t.Errorf("the mapping entry %s is not cut", key)
		}
	}
	c.restore()
	for _, sr := range c.refs {
		if sr.Value != old[sr.Ref] || sr.Value == nil || (sr.Value.Type == nil && sr.Value.OneOf == nil) {
			t.Errorf("the reference %s is not restored", sr.Ref)
		}
	}
	for key, m := range mapping {
		if m.Value == nil || len(m.Value.Properties) != 1 {
			t.Errorf("the mapping entry %s is not restored", key)
		}
	}
}
