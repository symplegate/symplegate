package oas

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/andreaseri/gatewright/internal/oasload"

	"github.com/getkin/kin-openapi/routers"
)

// gwr validate loads with internal/oasload, the validator with Load, which
// adds the build of the router (spec 010, The same check in the pipeline).
// The load refuses what the router cannot build, so every document that
// oasload accepts also routes, with the same findings.

// routeRoots are the directories of the repository that hold OpenAPI
// documents for tests.
var routeRoots = []string{"../../testdata", "testdata", "../oasload/testdata"}

// routeSeeds are documents that the router reads otherwise than the
// library, which both loads refuse alike: template variables with a colon,
// which gorilla/mux reads as the start of a pattern, also one that it
// cannot compile, a brace inside a variable, a final asterisk, a variable
// named twice, runs of hyphens or underscores in a server, which it takes
// for braces, and base paths that it reads as a host or a scheme. Both
// refuse a path or a base path that no request reaches, with %2F or a
// segment . or .. (spec 010, DOCUMENT_UNSUPPORTED), and a variable without
// a name in a path without operations, on which the build of the router
// fails. Then documents that both read alike, which route.
var routeSeeds = []struct {
	doc      string
	accepted bool
}{
	{routeDoc("/orders/{id:[0-9]+}", "id", ""), false},
	{routeDoc("/orders/{id:(}", "id", ""), false},
	{routeDoc("/orders/{id:}", "id", ""), false},
	{routeDoc("/orders/{id:(a)}", "id", ""), false},
	{routeDoc("/files/{path:.*}", "path", ""), false},
	{routeDoc("/files/{path*}", "path", ""), false},
	{routeDoc("/orders/{a{id}b}", "a{id", ""), false},
	{routeDoc("/orders/{id}/{id}", "id", ""), false},
	{routeDoc("/orders/{id}", "id", "/a"+strings.Repeat("-", 50)+"b"), false},
	{routeDoc("/orders/{id}", "id", "/a"+strings.Repeat("_", 50)), false},
	{routeDoc("/orders/{id}", "id", "/"+strings.Repeat("-", 50)+"x"+strings.Repeat("_", 50)), false},
	{routeDoc("/orders/{id}", "id", "https://h//api:v1"), false},
	{routeDoc("/orders/{id}", "id", "https://h//v1"), false},
	{routeDoc("/orders/{id}", "id", "/%2Fapi:x/v1"), false},
	{routeDoc("/orders/{id}", "id", "/proxy/http://b/v1"), false},
	{strings.Replace(routeDoc("/orders/{id}", "id", "https://api.example.com/{basePath}"), "}\" }", "}\", variables: { basePath: { default: /v2 } } }", 1), false},
	{routeDoc("/files/a%2Fb/{id}", "id", ""), false},
	{routeDoc("/files/a%2fb", "", ""), false},
	{routeDoc("/a/./{id}", "id", ""), false},
	{routeDoc("/a/%2E%2E/{id}", "id", ""), false},
	{routeDoc("/orders/{id}", "id", "/a%2Fb"), false},
	{routeDoc("/orders/{id}", "id", "https://h/a/%2e%2E/v1"), false},
	{"openapi: 3.1.0\ninfo: { title: t, version: \"1.0.0\" }\npaths:\n  \"/{}\": {}\n", false},
	{"openapi: 3.0.3\ninfo: { title: t, version: \"1.0.0\" }\npaths:\n  \"/a/{}x\": { parameters: [] }\n", false},
	{routeDoc("/orders/{id}}", "id", ""), true},
	{routeDoc("/orders/{", "", ""), true},
	{routeDoc("/orders/{id}", "id", "/a"+strings.Repeat("-", 49)), true},
	{routeDoc("/orders/{id}", "id", "https://h/a//b"), true},
	{routeDoc("/orders/{id}", "id", "https://h/a//"), true},
	{routeDoc("/orders/{id}", "id", "//cdn.example.com/v1"), true},
	{strings.Replace(routeDoc("/orders/{id}", "id", "https://api.example.com/{basePath}"), "}\" }", "}\", variables: { basePath: { default: v2 } } }", 1), true},
	{routeDoc("/files/a%2Ejson", "", ""), true},
	{routeDoc("/a/..;v/{id}", "id", ""), true},
	{routeDoc("/a/{x%2Fy}", "x%2Fy", ""), true},
	{routeDoc("/orders/{id}", "id", "https://h/a/../v1"), true},
	{routeDoc("/orders/{id}", "id", "/v1/.;x"), true},
}

// routeDoc makes a document with one path, its parameter and a server.
func routeDoc(path, param, server string) string {
	doc := "openapi: 3.1.0\ninfo: { title: t, version: \"1.0.0\" }\n"
	if server != "" {
		doc += "servers: [{ url: \"" + server + "\" }]\n"
	}
	doc += "paths:\n  \"" + path + "\":\n    get:\n"
	if param != "" {
		doc += "      parameters: [{ name: \"" + param + "\", in: path, required: true, schema: { type: string } }]\n"
	}
	return doc + "      responses: { \"204\": { description: done } }\n"
}

// routeDocuments gives every OpenAPI document of the test data, by the root
// that holds it and its name below that root, so that its references to
// other files of the test data resolve.
func routeDocuments(t testing.TB) map[string][]string {
	t.Helper()
	docs := map[string][]string{}
	for _, root := range routeRoots {
		dir := os.DirFS(root)
		err := fs.WalkDir(dir, ".", func(name string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !e.IsDir() && oasload.Is(dir, name) {
				docs[root] = append(docs[root], name)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return docs
}

// sameLoads loads a document with oasload.Load and with Load, and fails
// unless Load builds the router of every document that oasload accepts, with
// the same warnings, and refuses every other with the same findings. Each
// operation of a document that both accept must route (routesEach). It
// reports whether oasload accepts the document, and the requests it sent.
func sameLoads(t *testing.T, dir fs.FS, name string) (accepted bool, requests int) {
	t.Helper()
	loaded, errLoad := oasload.Load(dir, name)
	d, err := Load(dir, name)
	if errLoad == nil {
		if err != nil {
			t.Errorf("%s: oasload accepts the document, but its router cannot be built: %v", name, err)
			return true, 0
		}
		if got, want := d.Warnings(), loaded.Warnings(); !slices.Equal(got, want) {
			t.Errorf("%s: warnings %+v, oasload %+v", name, got, want)
		}
		return true, routesEach(t, name, d)
	}
	le, ok := errors.AsType[*oasload.LoadError](errLoad)
	other, otherOK := errors.AsType[*LoadError](err)
	switch {
	case !ok:
		if err == nil || err.Error() != errLoad.Error() {
			t.Errorf("%s: oasload fails with %v, Load with %v", name, errLoad, err)
		}
	case !otherOK || !reflect.DeepEqual(other.Findings, le.Findings):
		t.Errorf("%s: oasload refuses the document with %+v, Load gives %v", name, le.Findings, err)
	}
	return false, 0
}

// routesEach sends a request for each operation and base path of a
// document, with every variable of its path set to 1, and wants the check
// to find that operation. The request writes each ; as %3B, which Tomcat
// does not cut, so that a path such as /a;v routes next to /a, and /a/..;v
// at all (spec 010, Finding the operation). It gives the number of
// requests.
func routesEach(t *testing.T, name string, d *Document) (requests int) {
	t.Helper()
	c, err := d.Checker("")
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return 0
	}
	for key, item := range d.Routes() {
		servers := item.Servers
		if len(servers) == 0 {
			servers = d.OpenAPI().Servers
		}
		bases := []string{""}
		if len(servers) > 0 {
			bases = bases[:0]
			for _, s := range servers {
				bases = append(bases, strings.TrimSuffix(s.URL, "/"))
			}
		}
		path := oasload.VariableRE.ReplaceAllString(key, "1")
		for _, base := range bases {
			target := strings.ReplaceAll(base+path, ";", "%3B")
			for method := range item.Operations() {
				requests++
				want := method + " " + c.documentPath(key)
				if got, _, err := c.Check(context.Background(), &Request{Method: method, Path: target}); got != want || err != nil {
					t.Errorf("%s: %s %s finds %q, %v; want %q", name, method, target, got, err, want)
				}
			}
		}
	}
	return requests
}

// Every OpenAPI document of the test data that oasload accepts also routes,
// and both loads refuse the others alike, also the documents that the
// router reads otherwise than the library (spec 010, acceptance criterion
// 15).
func TestLoadRoutes(t *testing.T) {
	accepted, refused, routed := 0, 0, 0
	for root, names := range routeDocuments(t) {
		dir := os.DirFS(root)
		for _, name := range names {
			ok, requests := sameLoads(t, dir, name)
			routed += requests
			if ok {
				accepted++
			} else {
				refused++
			}
		}
	}
	// The test data holds more than a hundred documents, most of them
	// valid, with more than 200 operations; a walk that finds none must
	// not pass.
	t.Logf("%d documents of the test data accepted, %d refused, %d requests routed", accepted, refused, routed)
	if accepted < 50 || refused < 10 || routed < 150 {
		t.Errorf("%d documents accepted, %d refused and %d requests routed; the walk misses the test data", accepted, refused, routed)
	}
	for i, seed := range routeSeeds {
		ok, requests := sameLoads(t, fstest.MapFS{"openapi.yaml": {Data: []byte(seed.doc)}}, "openapi.yaml")
		if ok != seed.accepted || ok && requests == 0 {
			t.Errorf("seed %d: accepted %v with %d requests, want %v:\n%s", i, ok, requests, seed.accepted, seed.doc)
		}
	}
}

// FuzzLoadRoutes starts from the seeds and, when it fuzzes, from every
// document of the test data, read as one file. Without -fuzz,
// TestLoadRoutes has loaded those documents already.
func FuzzLoadRoutes(f *testing.F) {
	for _, seed := range routeSeeds {
		f.Add([]byte(seed.doc))
	}
	if fuzz := flag.Lookup("test.fuzz"); fuzz != nil && fuzz.Value.String() != "" {
		for root, names := range routeDocuments(f) {
			for _, name := range names {
				data, err := os.ReadFile(filepath.Join(root, name))
				if err != nil {
					f.Fatal(err)
				}
				f.Add(data)
			}
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		sameLoads(t, fstest.MapFS{"openapi.yaml": {Data: data}}, "openapi.yaml")
	})
}

// FuzzPathEscapes builds a document of two paths and looks a request up in
// each way that find looks it up: decoded, as sent, cut at each ; and
// folded by case. Wherever a route matches, each value of a variable must
// start and end between two escapes of the path that the router read (spec
// 010, Finding the operation). The seeds hold the cases of
// TestCheckPathEscapes, which gorilla/mux split with its default pattern.
func FuzzPathEscapes(f *testing.F) {
	for _, seed := range [][3]string{
		{"/f/{name}A9", "/g", "/f/%C3%A9"},
		{"/f/{name}A9", "/f/{a}", "/f/%C3%A9"},
		{"/f/{name}a9", "/f/{a}", "/f/%c2%a9"},
		{"/f/{a}{b}", "/g", "/f/a%20"},
		{"/f/{a}{b}A9", "/g", "/f/xy%C3%A9"},
		{"/f/{a}9;x", "/g", "/f/%C3%A9;x"},
		{"/f/%C3{a}", "/f/{b}E9", "/f/%C3%A9"},
	} {
		f.Add(seed[0], seed[1], seed[2])
	}
	f.Fuzz(func(t *testing.T, first, second, path string) {
		doc := map[string]any{
			"openapi": "3.1.0",
			"info":    map[string]any{"title": "t", "version": "1"},
			"paths":   map[string]any{},
		}
		for _, p := range []string{first, second} {
			var params []any
			for _, m := range oasload.VariableRE.FindAllStringSubmatch(p, -1) {
				params = append(params, map[string]any{"name": m[1], "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
			}
			doc["paths"].(map[string]any)[p] = map[string]any{"get": map[string]any{
				"parameters": params,
				"responses":  map[string]any{"204": map[string]any{"description": "done"}},
			}}
		}
		data, err := json.Marshal(doc)
		if err != nil {
			return
		}
		d, err := Load(fstest.MapFS{"openapi.json": {Data: data}}, "openapi.json")
		if err != nil {
			return
		}
		c, err := d.Checker("")
		if err != nil {
			t.Fatal(err)
		}
		u, sent, v := target(path)
		if v != nil {
			return
		}
		folded := oasload.FoldCase(u.Path)
		lookups := []struct {
			router    routers.Router
			path, raw string
		}{
			{c.router, u.Path, routePath(u.Path)},
			{c.router, u.Path, oasload.CanonicalPath(sent)},
			{c.folded, folded, routePath(folded)},
		}
		if plain, cut := cutPath(sent); cut {
			lookups = append(lookups, struct {
				router    routers.Router
				path, raw string
			}{c.router, plain, routePath(plain)})
		}
		for _, l := range lookups {
			route, vars, err := lookup(l.router, http.MethodGet, l.path, l.raw)
			if err != nil {
				continue
			}
			if bad := splitEscape(route.Path, l.raw, vars); bad != "" {
				t.Errorf("%q and %q, GET %s: %s, read as %s on %s, has the values %q", first, second, path, bad, l.raw, route.Path, vars)
			}
		}
		c.Check(context.Background(), &Request{Method: http.MethodGet, Path: path})
	})
}

// splitEscape walks a route of a document without servers along the path
// that the router read, and names the first variable whose value starts or
// ends inside an escape, or "" if there is none.
func splitEscape(route, raw string, vars map[string]string) string {
	inside := func(i int) bool { return i >= 1 && raw[i-1] == '%' || i >= 2 && raw[i-2] == '%' }
	at := 0
	last := 0
	for _, m := range oasload.VariableRE.FindAllStringSubmatchIndex(route, -1) {
		literal := route[last:m[0]]
		if !strings.HasPrefix(raw[at:], literal) {
			return "the literal " + literal + " is not where the values put it"
		}
		at += len(literal)
		name := route[m[2]:m[3]]
		value, ok := vars[name]
		if !ok || !strings.HasPrefix(raw[at:], value) {
			return "the value of " + name + " is not where the values put it"
		}
		if inside(at) || inside(at+len(value)) {
			return "the value of " + name + " splits an escape"
		}
		at += len(value)
		last = m[1]
	}
	if raw[at:] != route[last:] {
		return "the end " + route[last:] + " is not where the values put it"
	}
	return ""
}
