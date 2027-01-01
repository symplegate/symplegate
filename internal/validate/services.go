package validate

import (
	"iter"
	"maps"
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/gateway"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
)

// The codes of the services of an environment (spec 001, Services of an
// environment).
var (
	codeEnvServiceTLS    = finding.Define("ENV_SERVICE_TLS", finding.Error, "A service of an environment sets `tls` although its `url` uses `http`, gives its client certificate a version that the secret store cannot have, or names a file in `ca` that is no file of CA certificates.")
	codeEnvServiceUnused = finding.Define("ENV_SERVICE_UNUSED", finding.Warning, "An environment gives an address to a service that no policy definition without a `local` block names, so the address has no effect.")
)

// environmentServices checks the services of every environment. Environments
// have no override, so the rule runs once. An entry with a SCHEMA finding takes
// part in none of the checks.
func environmentServices(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	named, all := gateway.ExternalServices(ix)
	for _, e := range slices.Sorted(maps.Keys(ix.Environments)) {
		env := ix.Environments[e]
		for name, s := range knownServices(env) {
			out = append(out, serviceTLS(env, s)...)
			if all && !named[name] {
				out = append(out, at(codeEnvServiceUnused, env.Services.V[name].Key, env.Units, "%s: %q is the service of no definition without a local block", env.Services.Path, name))
			}
		}
	}
	return out
}

// serviceTLS checks tls as API_UPSTREAM_TLS does for an API: an http URL, at
// the key tls, and the version of the client certificate. The files stage
// checks the content of ca.
func serviceTLS(env *model.Environment, s *model.Service) []finding.Finding {
	var out []finding.Finding
	if s.TLS.Set() && strings.HasPrefix(s.URL.V, "http://") {
		out = append(out, at(codeEnvServiceTLS, s.TLS.Key, env.Units, "%s: needs an https url", s.TLS.Path))
	}
	v, ok := certificateVersion(s.TLS)
	switch {
	case !ok:
	case v.V < 1:
		out = append(out, at(codeEnvServiceTLS, v.Node, env.Units, "%s: must be 1 or more", v.Path))
	case versionless(env):
		out = append(out, at(codeEnvServiceTLS, v.Node, env.Units, "%s: only a vault secret store has versions", v.Path))
	}
	return out
}

// knownServices yields the services of an environment that no SCHEMA finding
// leaves out, by their names.
func knownServices(env *model.Environment) iter.Seq2[string, *model.Service] {
	return func(yield func(string, *model.Service) bool) {
		if !env.Services.Set() {
			return
		}
		for _, name := range slices.Sorted(maps.Keys(env.Services.V)) {
			if s := env.Services.V[name]; s.Set() && !yield(name, s.V) {
				return
			}
		}
	}
}
