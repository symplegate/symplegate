package oas

import (
	"context"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/andreaseri/gatewright/internal/oasload"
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
// for braces, and base paths that it reads as a host or a scheme. Then
// documents that both read alike, which route.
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
	{routeDoc("/orders/{id}}", "id", ""), true},
	{routeDoc("/orders/{", "", ""), true},
	{routeDoc("/orders/{id}", "id", "/a"+strings.Repeat("-", 49)), true},
	{routeDoc("/orders/{id}", "id", "https://h/a//b"), true},
	{routeDoc("/orders/{id}", "id", "https://h/a//"), true},
	{routeDoc("/orders/{id}", "id", "//cdn.example.com/v1"), true},
	{strings.Replace(routeDoc("/orders/{id}", "id", "https://api.example.com/{basePath}"), "}\" }", "}\", variables: { basePath: { default: v2 } } }", 1), true},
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
// to find that operation. It leaves out the paths and base paths that the
// spec makes 404 on purpose: with %2F, because the check looks the decoded
// path up first, and with a segment . or .. (spec 010, Finding the
// operation). It gives the number of requests.
func routesEach(t *testing.T, name string, d *Document) (requests int) {
	t.Helper()
	c, err := d.Checker("")
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return 0
	}
	unreachable := func(p string) bool { return strings.Contains(p, "%2F") || dotSegment(p) }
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
			if unreachable(base + key) {
				continue
			}
			for method := range item.Operations() {
				requests++
				want := method + " " + c.documentPath(key)
				if got, _, err := c.Check(context.Background(), &Request{Method: method, Path: base + path}); got != want || err != nil {
					t.Errorf("%s: %s %s finds %q, %v; want %q", name, method, base+path, got, err, want)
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
