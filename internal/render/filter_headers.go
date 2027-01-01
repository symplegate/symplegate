package render

import (
	"maps"
	"slices"
	"strings"

	rules "github.com/envoyproxy/go-control-plane/envoy/config/common/mutation_rules/v3"
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	headermutation "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/header_mutation/v3"

	"github.com/symplegate/symplegate/internal/model"
)

// headerChanges are the options of header_mutation for one direction.
type headerChanges struct {
	Remove      []string
	Set, Append map[string]string
}

func buildHeaders(in input) message {
	config := decode[struct{ Request, Response headerChanges }](in.config)
	out := &headermutation.Mutations{}
	// What a policy says about a direction in which it does not run has no
	// effect.
	if slices.Contains(in.directions, model.Request) {
		out.RequestMutations = config.Request.mutations()
	}
	if slices.Contains(in.directions, model.Response) {
		out.ResponseMutations = config.Response.mutations()
	}
	return &headermutation.HeaderMutation{Mutations: out}
}

func (c headerChanges) mutations() []*rules.HeaderMutation {
	var out []*rules.HeaderMutation
	for _, name := range c.Remove {
		out = append(out, &rules.HeaderMutation{Action: &rules.HeaderMutation_Remove{Remove: name}})
	}
	add := func(values map[string]string, action core.HeaderValueOption_HeaderAppendAction) {
		for _, name := range slices.Sorted(maps.Keys(values)) {
			out = append(out, &rules.HeaderMutation{Action: &rules.HeaderMutation_Append{Append: header(name, literal(values[name]), action)}})
		}
	}
	add(c.Set, core.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD)
	add(c.Append, core.HeaderValueOption_APPEND_IF_EXISTS_OR_ADD)
	return out
}

// literal returns the format of Envoy that gives a text. "%" starts a
// variable there.
func literal(text string) string { return strings.ReplaceAll(text, "%", "%%") }
