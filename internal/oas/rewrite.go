package oas

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/symplegate/symplegate/internal/oasload"

	"github.com/getkin/kin-openapi/openapi3"
)

// The routes hold their paths in one form: every byte outside the
// characters that a path may hold unescaped (RFC 3986, section 3.3, and
// [ ], which Go leaves alone too) is %XX with upper-case digits, every other
// byte is itself. Unlike url.URL.EscapedPath, the form of one byte does not
// depend on the others, so a route, a base path and a request agree
// (oasload.RoutePath, oasload.CanonicalPath).

// newChecker builds the routers for a base path: with none, the paths
// under the base paths of their servers; with one, every path under it
// alone. The routes lead to the paths and operations of the document.
func (d *Document) newChecker(basePath string) (*Checker, error) {
	var base *openapi3.Server
	if basePath != "" {
		u, err := url.Parse(basePath)
		if err != nil || !strings.HasPrefix(basePath, "/") || strings.HasPrefix(basePath, "//") || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("oas: the base path %s is no path", oasload.Quote(basePath))
		}
		p, err := oasload.ServerPath(basePath)
		if err != nil {
			return nil, err
		}
		base = &openapi3.Server{URL: p}
	}
	doc := d.OpenAPI()
	return &Checker{doc: doc, routers: oasload.NewRouters(doc, d.Routes(), base), bodies: &bodies{d.Bodies()}, patterns: d.Patterns(), names: d.Names()}, nil
}
