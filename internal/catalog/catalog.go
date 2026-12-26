// Package catalog knows the policies that Gatewright ships. It holds their
// names only: the definitions come from the configuration repository like
// all others (spec 002, Reserved names).
package catalog

import (
	"slices"
	"strings"
)

// Prefix begins the name of every standard policy and is reserved for them.
const Prefix = "gwr-"

// names are the names in the table "Standard policies" of docs/concept.md,
// whatever their phase. A name is added together with its row there and
// stays when a later release no longer ships the policy.
var names = []string{
	"gwr-client-contract",
	"gwr-jwt",
	"gwr-ip-allow-list",
	"gwr-contract-rate-limit",
	"gwr-rate-limit",
	"gwr-size-limit",
	"gwr-oas-validation",
	"gwr-wsdl-validation",
	"gwr-cors",
	"gwr-header-mutation",
	"gwr-access-log",
	"gwr-soap-fault",
	"gwr-message-logging",
	"gwr-hmac-signature",
}

// Reserved reports whether a name begins with the reserved prefix, byte by
// byte.
func Reserved(name string) bool { return strings.HasPrefix(name, Prefix) }

// Standard reports whether a name is that of a standard policy.
func Standard(name string) bool { return slices.Contains(names, name) }
