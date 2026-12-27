package main

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm/types"

	"github.com/andreaseri/gatewright/internal/policylog"
	"github.com/andreaseri/gatewright/internal/policylog/logtest"
	"github.com/andreaseri/gatewright/wasm/policy/policytest"
)

// The hashes are those of "secret-1", "secret-2", "s:1" and "".
const (
	hashNew   = "f7e7c36e458e80e6b6a2c67d0a9ec09bd718dadd7bfa8d6bf6e7ad526e46c2f7"
	hashOld   = "f4b6bb6548129dacf11c1a9c4dffffefd4aa6b21fcf4e9754cc03b731cbe7c25"
	hashColon = "1b25f38c1aa8553b03240e793e2562c520496a0469d683b8fcf52ce8206a7e81"
	hashEmpty = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

func contracts() []policylog.Contract {
	return []policylog.Contract{
		{Client: "sales/orders:app", ClientID: "app", Plan: "gold", Status: "active", SecretHashes: []string{hashOld, hashNew}},
		{Client: "sales:batch", ClientID: "batch", Plan: "basic", Status: "suspended", SecretHashes: []string{hashNew}},
		{Client: "sales:web", ClientID: "web", Plan: "basic", Status: "active", SecretHashes: []string{}}, // the agent found no secret
		{Client: "sales:colon", ClientID: "colon", Plan: "basic", Status: "active", SecretHashes: []string{hashColon}},
		{Client: "sales:empty", ClientID: "empty", Plan: "basic", Status: "active", SecretHashes: []string{hashEmpty}},
		{Client: "sales:other", ClientID: "other", Plan: "basic", Status: "revoked", SecretHashes: []string{hashNew}},
	}
}

func encoded(credentials string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(credentials))
}

func TestLog(t *testing.T) {
	with := func(id, secret string) map[string]string {
		return map[string]string{"x-client-id": id, "x-client-secret": secret}
	}
	invalid := policylog.Reject(401, "invalid_client", "", nil)
	policytest.Check(t, configure, []policylog.Result{policylog.Passed, policylog.Rejected, policylog.Failed}, []logtest.Case{
		{Name: "contract", Contracts: contracts(), Headers: with("app", "secret-1"), Want: policylog.Pass("", nil)},
		{Name: "no contract", Contracts: contracts(), Headers: with(logtest.Marker, logtest.Marker), Want: policylog.Reject(403, "no_contract", "", nil)},
		{Name: "suspended", Contracts: contracts(), Headers: with("batch", "secret-1"), Want: policylog.Reject(403, "contract_suspended", "", nil)},
		{Name: "wrong secret", Contracts: contracts(), Headers: with("app", logtest.Marker), Want: invalid},
		{Name: "no secret", Contracts: contracts(), Headers: map[string]string{"x-client-id": logtest.Marker}, Want: invalid},
		{Name: "no client ID", Contracts: contracts(), Headers: map[string]string{"x-client-secret": logtest.Marker}, Want: invalid},
		{Name: "no Basic", Contracts: contracts(), Headers: map[string]string{"authorization": "Basic " + logtest.Marker}, Want: invalid},
		{Name: "Basic", Contracts: contracts(), Headers: map[string]string{"authorization": encoded("app:" + logtest.Marker)}, Want: invalid},
		{Name: "definition without hashes", Contracts: []policylog.Contract{{Client: "sales/orders:app", ClientID: "app", Plan: "gold", Status: "active"}},
			Headers: with("app", "secret-1"), Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "definition without needs", Headers: with("app", "secret-1"), Want: policylog.Fail(""), Effect: policylog.EffectDenied},
	})
}

func TestCheck(t *testing.T) {
	type headers = [][2]string
	id, secret := "x-client-id", "x-client-secret"
	for name, c := range map[string]struct {
		config  string
		headers headers
		want    string   // code, or client and plan
		left    []string // the headers behind the policy
	}{
		"two headers":                   {`{}`, headers{{id, "app"}, {secret, "secret-1"}}, "app gold", []string{id}},
		"rotated secret":                {`{}`, headers{{id, "app"}, {secret, "secret-2"}}, "app gold", []string{id}},
		"hash instead of the secret":    {`{}`, headers{{id, "app"}, {secret, hashNew}}, "invalid_client", nil},
		"other case of the ID":          {`{}`, headers{{id, "App"}, {secret, "secret-1"}}, "no_contract", nil},
		"other case of the names":       {`{"idHeader":"X-Key"}`, headers{{"x-key", "app"}, {secret, "secret-1"}}, "app gold", []string{"x-key"}},
		"another header by default":     {`{"idHeader":"x-key"}`, headers{{id, "app"}, {secret, "secret-1"}}, "invalid_client", nil},
		"no credentials":                {`{}`, nil, "invalid_client", nil},
		"no secret":                     {`{}`, headers{{id, "app"}}, "invalid_client", nil},
		"empty secret":                  {`{}`, headers{{id, "app"}, {secret, ""}}, "invalid_client", nil},
		"empty client ID":               {`{}`, headers{{id, ""}, {secret, "secret-1"}}, "invalid_client", nil},
		"two client IDs":                {`{}`, headers{{id, "app"}, {id, "app"}, {secret, "secret-1"}}, "invalid_client", nil},
		"two secrets":                   {`{}`, headers{{id, "app"}, {secret, "secret-1"}, {secret, "secret-1"}}, "invalid_client", nil},
		"no hash":                       {`{}`, headers{{id, "web"}, {secret, "secret-1"}}, "invalid_client", nil},
		"suspended":                     {`{}`, headers{{id, "batch"}, {secret, "secret-1"}}, "contract_suspended", nil},
		"suspended with a wrong secret": {`{}`, headers{{id, "batch"}, {secret, "secret-2"}}, "invalid_client", nil},
		"another status":                {`{}`, headers{{id, "other"}, {secret, "secret-1"}}, "contract_suspended", nil},

		"Basic":                       {`{}`, headers{{"authorization", encoded("app:secret-1")}}, "app gold", nil},
		"Basic in lower case":         {`{}`, headers{{"authorization", "basic  " + encoded("app:secret-1")[6:]}}, "app gold", nil},
		"Basic with a colon":          {`{}`, headers{{"authorization", encoded("colon:s:1")}}, "colon basic", nil},
		"Basic without a colon":       {`{}`, headers{{"authorization", encoded("app")}}, "invalid_client", nil},
		"Basic without a client ID":   {`{}`, headers{{"authorization", encoded(":secret-1")}}, "invalid_client", nil},
		"Basic without credentials":   {`{}`, headers{{"authorization", "Basic"}}, "invalid_client", nil},
		"Basic that is no Base64":     {`{}`, headers{{"authorization", encoded("app:secret-1") + "!"}}, "invalid_client", nil},
		"Basic twice":                 {`{}`, headers{{"authorization", encoded("app:secret-1")}, {"authorization", encoded("app:secret-1")}}, "invalid_client", nil},
		"Basic and a token":           {`{}`, headers{{"authorization", "Bearer x"}, {"authorization", encoded("app:secret-1")}}, "invalid_client", nil},
		"a token":                     {`{}`, headers{{"authorization", "Bearer x"}}, "invalid_client", nil},
		"headers next to a token":     {`{}`, headers{{id, "app"}, {secret, "secret-1"}, {"authorization", "Bearer x"}}, "app gold", []string{id, "authorization"}},
		"headers next to Basic":       {`{}`, headers{{id, "app"}, {secret, "secret-1"}, {"authorization", encoded("user:password")}}, "app gold", []string{id, "authorization"}},
		"secret next to Basic":        {`{}`, headers{{secret, "secret-1"}, {"authorization", encoded("app:secret-1")}}, "invalid_client", nil},
		"Basic as a token":            {`{}`, headers{{"authorization", "Bearer " + encoded("app:secret-1")[6:]}}, "invalid_client", nil},
		"client ID next to Basic":     {`{}`, headers{{id, "app"}, {"authorization", encoded("app:secret-1")}}, "invalid_client", nil},
		"empty secret of a client":    {`{}`, headers{{id, "empty"}, {secret, ""}}, "invalid_client", nil},
		"empty secret of a client, 2": {`{}`, headers{{"authorization", encoded("empty:")}}, "invalid_client", nil},
	} {
		document, err := json.Marshal(policylog.Document{Config: json.RawMessage(c.config), Contracts: contracts(), Context: policylog.Context{
			Definition: "gwr-client-contract@1.0.0", ID: "gwr-client-contract", Directions: []string{"request"}, LogLevel: policylog.Info}})
		if err != nil {
			t.Fatal(err)
		}
		host := policytest.Start(configure, document, policylog.Request{})
		stream := host.InitializeHttpContext()
		host.CallOnRequestHeaders(stream, append(headers{{":path", "/"}}, c.headers...), true)
		got, left := "", []string(nil)
		if sent := host.GetSentLocalResponse(stream); sent != nil {
			got = string(sent.Data)
		} else {
			client, _ := host.GetProperty([]string{"client_id"})
			plan, _ := host.GetProperty([]string{"plan"})
			got = string(client) + " " + string(plan)
			for _, h := range host.GetCurrentRequestHeaders(stream) {
				if h[0] != ":path" {
					left = append(left, h[0])
				}
			}
		}
		if got != c.want || !slices.Equal(left, c.left) {
			t.Errorf("%s: got %q and the headers %q, want %q and %q", name, got, left, c.want, c.left)
		}
		if log := host.Lines(); strings.Contains(log, "secret-1") || strings.Contains(log, "secret-2") || len(host.Declared) != 2 {
			t.Errorf("%s: %d properties declared, log\n%s", name, len(host.Declared), log)
		}
		host.Close()
	}
}

// A rejection names the client as the configuration does, once the request has
// named one with a contract.
func TestClientInLine(t *testing.T) {
	document, err := json.Marshal(policylog.Document{Config: json.RawMessage(`{}`), Contracts: contracts(), Context: policylog.Context{
		Definition: "gwr-client-contract@1.0.0", ID: "gwr-client-contract", Directions: []string{"request"}, LogLevel: policylog.Info}})
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"app": `"client":"sales/orders:app"`, "batch": `"client":"sales:batch"`} {
		host := policytest.Start(configure, document, policylog.Request{})
		host.CallOnRequestHeaders(host.InitializeHttpContext(), [][2]string{{":path", "/"}, {"x-client-id", id}, {"x-client-secret", map[string]string{"app": "wrong", "batch": "secret-1"}[id]}}, true)
		if log := host.Lines(); !strings.Contains(log, want) {
			t.Errorf("%s: no %s in\n%s", id, want, log)
		}
		host.Close()
	}
}

// The module starts with every document that its configSchema allows, also
// without a contract.
func TestStart(t *testing.T) {
	for document, want := range map[string]types.OnPluginStartStatus{
		`{"config":{},"contracts":[],"context":{"directions":["request"],"logLevel":"error"}}`:                 types.OnPluginStartStatusOK,
		`{"config":{},"context":{"directions":["request"],"logLevel":"error"}}`:                                types.OnPluginStartStatusOK,
		`{"config":{"idHeader":"x-key","secret-1":1},"context":{"directions":["request"],"logLevel":"error"}}`: types.OnPluginStartStatusOK,
		`{"config":{"idHeader":7},"contracts":[],"context":{"directions":["request"],"logLevel":"error"}}`:     types.OnPluginStartStatusFailed,
		`{"config":{},"contracts":[],"context":{"directions":["request","response"],"logLevel":"error"}}`:      types.OnPluginStartStatusFailed,
		`{"config":{},"contracts":[{"clientId":7}],"context":{"directions":["request"],"logLevel":"error"}}`:   types.OnPluginStartStatusFailed,
	} {
		host := policytest.Start(configure, []byte(document), policylog.Request{})
		if host.Status != want {
			t.Errorf("%s: %v, want %v\n%s", document, host.Status, want, host.Lines())
		}
		host.Close()
	}
}
