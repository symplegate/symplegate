package oas

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/oasload"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
)

// The routes hold their paths in one form: every byte outside the
// characters that a path may hold unescaped (RFC 3986, section 3.3, and
// [ ], which Go leaves alone too) is %XX with upper-case digits, every other
// byte is itself. Unlike url.URL.EscapedPath, the form of one byte does not
// depend on the others, so a route, a base path and a request agree. The
// check looks a request up with this form set as the RawPath of its URL.

// routePath writes a decoded path in the form of the routes: the operation
// of the decoded path (spec 010, Finding the operation).
func routePath(decoded string) string {
	var sb strings.Builder
	for i := 0; i < len(decoded); i++ {
		oasload.WritePathByte(&sb, decoded[i])
	}
	return sb.String()
}

// newChecker builds the router for a base path. It reads a copy of the
// document whose paths are in the form of the routes; with a base path, the
// copy has it as its only server and no servers of paths. The paths and
// operations are those of the document, so a route leads to them.
func (d *Document) newChecker(basePath string) (*Checker, error) {
	cp := *d.OpenAPI()
	if basePath != "" {
		u, err := url.Parse(basePath)
		if err != nil || !strings.HasPrefix(basePath, "/") || strings.HasPrefix(basePath, "//") || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("oas: the base path %s is no path", oasload.Quote(basePath))
		}
		p, err := oasload.ServerPath(basePath)
		if err != nil {
			return nil, err
		}
		cp.Servers = openapi3.Servers{{URL: p}}
	}
	paths := openapi3.NewPaths()
	for key, item := range d.Routes() {
		if basePath != "" {
			copied := *item
			copied.Servers = nil
			item = &copied
		}
		paths.Set(key, item)
	}
	cp.Paths = paths
	router, err := gorillamux.NewRouterWithLiteralPrefixPriority(&cp)
	if err != nil {
		return nil, err
	}
	folded, foldOf, err := foldedRouter(&cp)
	if err != nil {
		return nil, err
	}
	return &Checker{doc: &cp, router: router, folded: folded, foldOf: foldOf, bodies: &bodies{d.Bodies()}, patterns: d.Patterns(), names: d.Names()}, nil
}

// foldedRouter builds a router of the routes with their text folded by
// case, for the second lookup of a path (spec 010, Finding the operation).
// Routes that fold to the same, their variables unnamed, become one; of
// each method the route first in order wins. foldOf gives the folded route
// of each route, its variables unnamed.
func foldedRouter(cp *openapi3.T) (routers.Router, map[string]string, error) {
	fp := *cp
	fp.Servers = foldServers(cp.Servers)
	paths := openapi3.NewPaths()
	foldOf := map[string]string{}
	keyOf := map[string]string{} // the folded route that holds each unnamed one
	for _, key := range slices.Sorted(maps.Keys(cp.Paths.Map())) {
		item := cp.Paths.Value(key)
		folded := foldKey(key)
		unnamed := oasload.VariableRE.ReplaceAllString(folded, "{}")
		foldOf[key] = unnamed
		if have, ok := keyOf[unnamed]; ok {
			merged := *paths.Value(have)
			for method, op := range item.Operations() {
				if merged.GetOperation(method) == nil {
					merged.SetOperation(method, op)
				}
			}
			paths.Set(have, &merged)
			continue
		}
		keyOf[unnamed] = folded
		copied := *item
		copied.Servers = foldServers(item.Servers)
		paths.Set(folded, &copied)
	}
	fp.Paths = paths
	router, err := gorillamux.NewRouterWithLiteralPrefixPriority(&fp)
	return router, foldOf, err
}

// foldKey folds the text of a route between its variables by case, as
// foldPath folds a request.
func foldKey(key string) string {
	var sb strings.Builder
	last := 0
	for _, m := range oasload.VariableRE.FindAllStringIndex(key, -1) {
		sb.WriteString(foldPath(key[last:m[0]]))
		sb.WriteString(key[m[0]:m[1]])
		last = m[1]
	}
	sb.WriteString(foldPath(key[last:]))
	return sb.String()
}

// foldPath folds a path in the form of the routes by case and writes it in
// that form again. An encoded slash becomes a slash, as in a decoded path.
func foldPath(route string) string {
	decoded, err := url.PathUnescape(route)
	if err != nil {
		return route // the form of the routes has valid escapes only
	}
	return routePath(oasload.FoldCase(decoded))
}

// foldServers gives the servers with their paths folded by case.
func foldServers(servers openapi3.Servers) openapi3.Servers {
	if len(servers) == 0 {
		return nil
	}
	out := make(openapi3.Servers, len(servers))
	for i, s := range servers {
		cp := *s
		cp.URL = foldPath(s.URL)
		out[i] = &cp
	}
	return out
}
