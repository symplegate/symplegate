// Package catalog knows the policies that Symplegate ships. It holds their
// names only: the definitions come from the configuration repository like
// all others (spec 002, Reserved names).
package catalog

import (
	"slices"
	"strings"
)

// Prefix begins the name of every standard policy and is reserved for them.
const Prefix = "spg-"

// names are the names in the table "Standard policies" of docs/concept.md,
// whatever their phase. A name is added together with its row there and
// stays when a later release no longer ships the policy.
var names = []string{
	"spg-client-contract",
	"spg-jwt",
	"spg-ip-allow-list",
	"spg-contract-rate-limit",
	"spg-rate-limit",
	"spg-size-limit",
	"spg-oas-validation",
	"spg-wsdl-validation",
	"spg-cors",
	"spg-header-mutation",
	"spg-access-log",
	"spg-soap-fault",
	"spg-message-logging",
	"spg-hmac-signature",
}

// Reserved reports whether a name begins with the reserved prefix, byte by
// byte.
func Reserved(name string) bool { return strings.HasPrefix(name, Prefix) }

// Standard reports whether a name is that of a standard policy.
func Standard(name string) bool { return slices.Contains(names, name) }
