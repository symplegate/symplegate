package catalogimport

import (
	"fmt"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/source"
	"github.com/symplegate/symplegate/internal/version"
)

var codeCatalogModified = finding.Define("CATALOG_MODIFIED", finding.Warning, "A policy definition has the name and version of a standard policy, but not its content.")

// modified reports each definition among the platform inputs that has the
// name and version of one in the catalog, and other content (spec 014,
// Changed copies).
func (c Catalog) modified(held []*load.Resource) []finding.Finding {
	var out []finding.Finding
	for _, r := range held {
		d := c.find(r.ID.Name, r.ID.Version)
		if d == nil || source.Equal(content(d.root), content(r.Doc.Root)) {
			continue
		}
		out = append(out, finding.Finding{
			Code:     codeCatalogModified,
			Severity: codeCatalogModified.Severity(),
			Position: finding.Position{File: r.IDNode.File, Line: r.IDNode.Line, Column: r.IDNode.Column},
			Message:  fmt.Sprintf("%s@%s differs from the definition of %s; a newer version will not have the change", d.Name, d.Version, version.Phrase()),
			Units:    []finding.Unit{r.Unit()},
		})
	}
	return out
}

// content returns the values of a definition without those of image, which a
// mirror changes. That a definition has an image still counts.
func content(root *source.Node) any {
	v, _ := root.Plain()
	doc, _ := v.(map[string]any)
	spec, _ := doc["spec"].(map[string]any)
	implementation, _ := spec["implementation"].(map[string]any)
	local, _ := implementation["local"].(map[string]any)
	for _, m := range []map[string]any{implementation, local} {
		if _, ok := m["image"]; ok {
			m["image"] = nil
		}
	}
	return v
}
