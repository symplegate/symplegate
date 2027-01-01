// Command spg-client-contract is the standard policy that lets only clients
// with a contract call an API (spec 003, Contracts). It reads the client ID
// and the secret from two headers or from HTTP Basic, and states the client
// and its plan for the policies behind it.
package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/symplegate/symplegate/sdk/policylog"
	"github.com/symplegate/symplegate/sdk/wasmpolicy"
)

const secretHeader = "x-client-secret"

func main() {}

func init() { wasmpolicy.Register(configure) }

func configure(d *policylog.Document) (wasmpolicy.Policy, error) {
	c := checker{contracts: map[string]policylog.Contract{}}
	config := struct {
		IDHeader string `json:"idHeader"`
	}{IDHeader: "x-client-id"}
	if json.Unmarshal(d.Config, &config) != nil {
		return wasmpolicy.Policy{}, errors.New("config has a value of another type") // the error could name a value
	}
	c.idHeader = config.IDHeader
	c.incomplete = d.Contracts == nil
	for _, contract := range d.Contracts {
		c.incomplete = c.incomplete || contract.SecretHashes == nil
		c.contracts[contract.ClientID] = contract
	}
	return wasmpolicy.Policy{Request: c.check, Identifies: true}, nil
}

// checker is the policy with the contracts of one API.
type checker struct {
	idHeader  string
	contracts map[string]policylog.Contract // by client ID
	// incomplete is true if the definition of the policy lacks one of the
	// needs that this module has.
	incomplete bool
}

func (c checker) check(m *wasmpolicy.Message) policylog.Verdict {
	if c.incomplete {
		return policylog.Fail("the definition of the policy must need contracts and credentialHashes")
	}
	id, secret, why := c.credentials(m)
	if why != "" {
		return policylog.Reject(401, "invalid_client", why, nil)
	}
	contract, ok := c.contracts[id]
	if !ok {
		return policylog.Reject(403, "no_contract", "no contract of this client for the API", nil)
	}
	if !matches(secret, contract.SecretHashes) {
		return policylog.Reject(401, "invalid_client", "wrong secret", contractOf(contract))
	}
	if contract.Status != "active" {
		return policylog.Reject(403, "contract_suspended", "the contract is suspended", contractOf(contract))
	}
	m.Identify(contract.ClientID, contract.Plan)
	return policylog.Pass("", nil)
}

// contractOf names the client of a contract in a line. The name is that of the
// configuration, not of the request.
func contractOf(c policylog.Contract) any { return map[string]string{"client": c.Client} }

// credentials takes the client ID and the secret from the request, or says why
// it has none. It removes the header that held the secret. Next to the two
// headers, authorization stays: it may be for the backend.
func (c checker) credentials(m *wasmpolicy.Message) (id, secret, why string) {
	ids, secrets := m.Headers(c.idHeader), m.Headers(secretHeader)
	switch {
	case len(ids)+len(secrets) == 0:
		id, secret, why = basic(m)
	case len(ids) > 1 || len(secrets) > 1:
		why = "more than one client ID or secret"
	case len(ids) == 1 && len(secrets) == 1:
		id, secret = ids[0], secrets[0]
		m.RemoveHeader(secretHeader)
	}
	// An empty secret is none, also if the secret store holds an empty value.
	if why == "" && (id == "" || secret == "") {
		why = "no client ID or no secret"
	}
	return id, secret, why
}

// basic reads HTTP Basic (RFC 7617). Other schemes belong to other policies,
// so their header stays.
func basic(m *wasmpolicy.Message) (id, secret, why string) {
	const header = "authorization"
	values := m.Headers(header)
	if len(values) > 1 {
		return "", "", "more than one header authorization"
	}
	if len(values) == 0 {
		return "", "", ""
	}
	scheme, rest, _ := strings.Cut(values[0], " ")
	if !strings.EqualFold(scheme, "basic") {
		return "", "", ""
	}
	text, err := base64.StdEncoding.DecodeString(strings.TrimLeft(rest, " "))
	if err != nil {
		return "", "", "HTTP Basic without Base64"
	}
	id, secret, _ = strings.Cut(string(text), ":")
	m.RemoveHeader(header)
	return id, secret, ""
}

// matches reports whether a secret has one of the hashes. It takes as long for
// a wrong secret as for the right one.
func matches(secret string, hashes []string) bool {
	sum := sha256.Sum256([]byte(secret))
	own := []byte(hex.EncodeToString(sum[:]))
	found := 0
	for _, h := range hashes {
		found |= subtle.ConstantTimeCompare(own, []byte(h))
	}
	return found == 1
}
