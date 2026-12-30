package oasload

import (
	"strings"
)

// JSONType reports whether a media type of a request is JSON:
// application/json, text/json, which ASP.NET Core reads as JSON, or a +json
// type.
func JSONType(base string) bool {
	return base == "application/json" || base == "text/json" || strings.HasSuffix(base, "+json") && strings.Contains(base, "/")
}
