package oas

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"
)

// bigDoc makes a document with n operations that post a body and n that get
// with parameters, and one schema per body. shape says how the schemas
// refer to each other: "circle" to the next three, "dense" to ten others,
// "tree" to none.
func bigDoc(version, shape string, n int) []byte {
	var sb strings.Builder
	fmt.Fprintf(&sb, "openapi: %s\ninfo: { title: big, version: \"1.0.0\" }\nservers: [ { url: https://api.example.com/v1 } ]\npaths:\n", version)
	for i := range n {
		fmt.Fprintf(&sb, `  /r%d/{id}:
    parameters:
      - { name: id, in: path, required: true, schema: { type: string, pattern: "^[a-z0-9-]{1,40}$" } }
    get:
      operationId: get%d
      summary: Reads a resource
      description: >-
        Reads one resource of kind %d with all of its fields and the links to the resources it refers to.
        A client that has read a resource before can send its tag and gets an empty answer if nothing changed.
        The answer lists the fields in the order of the schema, and leaves out the fields that have no value.
        Resources that were archived more than a year ago are not found, and their keys are not given again.
      parameters:
        - { name: limit, in: query, schema: { type: integer, minimum: 1, maximum: 100 } }
        - { name: X-Tenant, in: header, required: true, schema: { type: string, maxLength: 64 } }
      responses:
        "200":
          description: the resource
          content:
            application/json:
              schema: { $ref: "#/components/schemas/S%d" }
        "304": { description: the resource has not changed since the client read it }
        "404": { description: there is no resource with this key or it was archived long ago }
    post:
      operationId: post%d
      summary: Creates a resource
      description: Creates one resource of this kind; the backend gives it its key and answers with the place where it can be read.
      requestBody:
        required: true
        content:
          application/json:
            schema: { $ref: "#/components/schemas/S%d" }
      responses:
        "201": { description: the resource is created and the header Location says where it can be read }
        "409": { description: a resource with this reference exists already }
`, i, i, i, i, i, i)
	}
	sb.WriteString("components:\n  schemas:\n")
	for i := range n {
		fmt.Fprintf(&sb, `    S%d:
      type: object
      description: The resource of kind %d, as the backend stores it and as clients send it when they create one.
      required: [id, name, amount]
      properties:
        id: { type: string, maxLength: 40, description: the key of the resource }
        name: { type: string, minLength: 1, maxLength: 200 }
        amount: { type: number, minimum: 0, multipleOf: 0.01 }
        currency: { type: string, enum: [EUR, USD, CHF, GBP] }
        created: { type: string, format: date-time }
        tags: { type: array, maxItems: 20, items: { type: string, maxLength: 30 } }
        note: { type: string, maxLength: 2000, description: a free text that the backend shows to the people who handle the resource }
        status: { type: string, enum: [draft, open, paid, cancelled, archived], description: where the resource is in its life }
        priority: { type: integer, minimum: 1, maximum: 5, description: how soon the people who handle the resource look at it }
        owner: { type: string, maxLength: 100, description: the team that owns the resource and answers questions about it }
        source: { type: string, enum: [web, app, partner, import], description: the channel through which the resource arrived }
        reference: { type: string, pattern: "^[A-Z]{2}-[0-9]{4,10}$", description: the reference that the client gives it }
        contact:
          type: object
          description: who to ask about the resource
          required: [email]
          properties:
            name: { type: string, maxLength: 100 }
            email: { type: string, format: email, maxLength: 254 }
            phone: { type: string, pattern: "^[+][0-9 ]{6,20}$" }
        address:
          type: object
          description: where the resource is delivered, if it is delivered at all
          additionalProperties: false
          properties:
            street: { type: string, maxLength: 100 }
            city: { type: string, maxLength: 100 }
            postcode: { type: string, maxLength: 16 }
            country: { type: string, minLength: 2, maxLength: 2 }
        lines:
          type: array
          maxItems: 500
          items:
            type: object
            required: [sku, quantity]
            properties:
              sku: { type: string, maxLength: 40 }
              quantity: { type: integer, minimum: 1 }
              price: { type: number, minimum: 0.01 }
`, i, i)
		switch shape {
		case "circle":
			fmt.Fprintf(&sb, "        next: { $ref: \"#/components/schemas/S%d\" }\n        list: { type: array, items: { $ref: \"#/components/schemas/S%d\" } }\n      allOf:\n        - properties: { other: { $ref: \"#/components/schemas/S%d\" } }\n",
				(i+1)%n, (i+2)%n, (i+3)%n)
		case "dense":
			for k := 1; k <= 10; k++ {
				fmt.Fprintf(&sb, "        r%d: { $ref: \"#/components/schemas/S%d\" }\n", k, (i*7+k*31)%n)
			}
		}
	}
	return []byte(sb.String())
}

// Spec 010, acceptance criterion 16: a document of 1 MB with 500 operations
// loads within 2 seconds, for 3.0 and 3.1, also if all schemas refer to each
// other.
func TestLoadTime(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures time")
	}
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for _, shape := range []string{"circle", "dense", "tree"} {
			data := bigDoc(version, shape, 250)
			dir := files("openapi.yaml", string(data))
			var d *Document
			took := timed(func() { d = mustLoad(t, dir, "openapi.yaml") })
			t.Logf("%s %s: %d KB, %d operations, loaded in %v, Bytes() %d MB",
				version, shape, len(data)>>10, 2*len(d.OpenAPI().Paths.Map()), took, d.Bytes()>>20)
			if len(data) < 1<<20 {
				t.Errorf("the document has only %d KB", len(data)>>10)
			}
			// Criterion 16 states its 2 s for a CI runner, so the bar does not
			// count the speed of the machine (bar).
			if took.lower() > 2*time.Second {
				t.Errorf("%s %s: the load took %v, bar 2s on any machine (criterion 16)", version, shape, took)
			}
		}
	}
}

func asJSON(t *testing.T, data []byte) []byte {
	var v any
	if err := yaml.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// retained measures the heap that the result of f holds.
func retained(f func() any) (uint64, any) {
	before := settled()
	v := f()
	after := settled()
	runtime.KeepAlive(v)
	if after.HeapAlloc < before.HeapAlloc {
		return 0, v
	}
	return after.HeapAlloc - before.HeapAlloc, v
}

// settled collects until the heap stays the same from one collection to
// the next, at most ten times, and returns its statistics. Under load the
// heap can still shrink after two collections, and a document of a few KB
// then seems to hold half of what it holds.
func settled() runtime.MemStats {
	var prev, m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&prev)
	for range 10 {
		runtime.GC()
		runtime.ReadMemStats(&m)
		if m.HeapAlloc == prev.HeapAlloc {
			break
		}
		prev = m
	}
	return m
}

// smallDoc makes a document of n operations whose bodies have small inline
// schemas: few bytes, many schemas.
func smallDoc(n int) []byte {
	var sb strings.Builder
	sb.WriteString("openapi: 3.1.0\ninfo: { title: t, version: \"1\" }\npaths:\n")
	for i := range n {
		fmt.Fprintf(&sb, `  /p%d:
    post:
      requestBody: { content: { application/json: { schema: { properties: { a: {}, b: { type: integer }, c: { items: {} }, d: { type: string } } } } } }
      responses: { "204": { description: ok } }
`, i)
	}
	return []byte(sb.String())
}

// hexDoc makes a document of n paths whose variable a hexadecimal digit
// follows: a segment of fixed text and a variable, which gorilla/mux gave a
// pattern of whole escapes of its own.
func hexDoc(n int) []byte {
	var sb strings.Builder
	sb.WriteString("openapi: 3.1.0\ninfo: { title: t, version: \"1\" }\nservers: [ { url: https://api.example.com/v1 } ]\npaths:\n")
	for i := range n {
		fmt.Fprintf(&sb, `  /p%d/{id}A:
    parameters: [ { name: id, in: path, required: true, schema: { type: string } } ]
    get: { responses: { "204": { description: ok } } }
`, i)
	}
	return []byte(sb.String())
}

// baseDoc gives a document of bigDoc a server with n base paths.
func baseDoc(data []byte, n int) []byte {
	var enum []string
	for i := range n {
		enum = append(enum, fmt.Sprintf("v%d", i))
	}
	return []byte(strings.Replace(string(data), "servers: [ { url: https://api.example.com/v1 } ]",
		fmt.Sprintf(`servers: [ { url: "https://api.example.com/{v}", variables: { v: { default: v0, enum: [%s] } } } ]`, strings.Join(enum, ", ")), 1))
}

// Bytes is within a third of the heap that a loaded document holds with
// its routers; the constants of estimate come from this measurement.
func TestLoadMemory(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures memory")
	}
	type doc struct {
		name string
		data []byte
	}
	var docs []doc
	for _, c := range []struct {
		version, shape string
		n              int
	}{
		{"3.0.3", "tree", 1}, {"3.1.0", "tree", 1},
		{"3.0.3", "circle", 25}, {"3.1.0", "dense", 25},
		{"3.0.3", "circle", 250}, {"3.1.0", "circle", 250},
		{"3.0.3", "dense", 250}, {"3.1.0", "dense", 250},
		{"3.0.3", "tree", 250}, {"3.1.0", "tree", 250},
	} {
		docs = append(docs, doc{fmt.Sprintf("%s %s %d", c.version, c.shape, c.n), bigDoc(c.version, c.shape, c.n)})
	}
	docs = append(docs,
		doc{"3.0.3 circle 250 json", asJSON(t, bigDoc("3.0.3", "circle", 250))},
		doc{"3.1.0 tree 25 json", asJSON(t, bigDoc("3.1.0", "tree", 25))},
		// const: null makes the load keep the lines of the elements.
		doc{"3.1.0 tree 250 const null", append(bigDoc("3.1.0", "tree", 250), "    Gone: { const: null }\n"...)},
		doc{"3.1.0 dense 250 const null", append(bigDoc("3.1.0", "dense", 250), "    Gone: { const: null }\n"...)},
		doc{"3.1.0 tree 25 const null", append(bigDoc("3.1.0", "tree", 25), "    Gone: { const: null }\n"...)},
		// Each base path is a route for every path.
		doc{"3.0.3 tree 25, 256 base paths", baseDoc(bigDoc("3.0.3", "tree", 25), 256)},
		doc{"3.1.0 tree 250, 16 base paths", baseDoc(bigDoc("3.1.0", "tree", 250), 16)},
		doc{"small 500, 64 base paths", baseDoc([]byte(strings.Replace(string(smallDoc(500)), "paths:", "servers: [ { url: https://api.example.com/v1 } ]\npaths:", 1)), 64)},
		// Segments of fixed text and a variable.
		doc{"hex 250, 2 base paths", baseDoc(hexDoc(250), 2)},
		doc{"hex 1000", hexDoc(1000)},
		doc{"small 10", smallDoc(10)},
		doc{"small 1000", smallDoc(1000)},
		doc{"minimal", fmt.Appendf(nil, minimal, "3.1.0")},
	)
	for _, name := range []string{"bodies-3.0.yaml", "bodies-3.1.yaml"} {
		data, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, doc{name, data})
	}
	// The first load allocates what the libraries keep for every later one.
	mustLoad(t, files("openapi.yaml", fmt.Sprintf(minimal, "3.0.3")), "openapi.yaml")
	for _, c := range docs {
		name := "openapi.yaml"
		if c.data[0] == '{' {
			name = "openapi.json"
		}
		dir := files(name, string(c.data))
		held, v := retained(func() any { return mustLoad(t, dir, name) })
		d := v.(*Document)
		router, _ := retained(func() any { c, _ := d.Checker("/"); return c })
		t.Logf("%s: %d KB read, %d bodies, %d KB held, one more router %d KB, Bytes() %d KB (%.2f)",
			c.name, len(c.data)>>10, len(d.Bodies().Schemas), held>>10, router>>10,
			d.Bytes()>>10, float64(d.Bytes())/float64(held))
		if r := float64(d.Bytes()) / float64(held); r < 0.75 || r > 1.33 {
			t.Errorf("%s: Bytes() = %d, the document holds %d", c.name, d.Bytes(), held)
		}
	}
}
