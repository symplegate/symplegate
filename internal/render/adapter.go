package render

import (
	"encoding/json"

	"github.com/andreaseri/gatewright/internal/resolve"
)

// input is what an adapter builds the filter of an instance from.
type input struct {
	id  string
	api *resolve.API
	// config is merged, and the schema of the adapter accepts it.
	config *resolve.Value
}

// builds are the functions that build the message of a filter, by the name of
// the adapter. They depend on nothing but their input. Whatever the schema of
// the adapter accepts can be built, and Envoy accepts it. An adapter without
// a function is known to gwr validate only.
var builds = map[string]func(input) message{
	"envoy.filters.http.buffer":          buildBuffer,
	"envoy.filters.http.local_ratelimit": buildRateLimit,
	"envoy.filters.http.rbac":            buildRBAC,
}

// decode reads a configuration that the schema of the adapter accepts.
func decode[T any](v *resolve.Value) T {
	var out T
	data, err := json.Marshal(v.Plain())
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	if err != nil {
		panic(err)
	}
	return out
}
