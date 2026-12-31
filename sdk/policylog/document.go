// Package policylog holds what every custom policy shares, whatever it is
// built as: the JSON document that it receives, and the verdict that it gives
// about a message (spec 003, Custom policies and Logging of custom policies).
// It needs only the standard library, because it is also built into Wasm
// modules.
package policylog

import "encoding/json"

// Document is what the renderer gives to an instance of a custom policy. A
// policy ignores fields that are not here: gwr can be newer than the policy.
type Document struct {
	Context Context         `json:"context"`
	Config  json.RawMessage `json:"config"`
	// Contracts are those of the API, nil if the definition does not need
	// them, which is not the same as an API without contracts.
	Contracts []Contract `json:"contracts,omitzero"`
}

// Context names the instance.
type Context struct {
	Gateway     string `json:"gateway"`
	Environment string `json:"environment"`
	Group       string `json:"group"`
	API         string `json:"api"`
	Definition  string `json:"definition"` // <name>@<version>
	ID          string `json:"id"`
	// Directions are those in which this filter acts.
	Directions []string `json:"directions"`
	LogLevel   Level    `json:"logLevel"`

	// The rest is only for services. A limit is there if the service gets the
	// body.
	TimeoutMs        int64  `json:"timeoutMs,omitempty"`
	OnFailure        string `json:"onFailure,omitempty"`
	MaxRequestBytes  int64  `json:"maxRequestBytes,omitempty"`
	MaxResponseBytes int64  `json:"maxResponseBytes,omitempty"`
}

// Contract is a contract of the API.
type Contract struct {
	Client   string `json:"client"`
	ClientID string `json:"clientId"`
	Plan     string `json:"plan"`
	Status   string `json:"status"` // active or suspended
	// SecretHashes are there if the definition needs them. An empty list
	// denies the client.
	SecretHashes []string `json:"secretHashes,omitzero"`
}
