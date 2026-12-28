package config

import (
	"encoding/json/v2"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/bundle/sign/signtest"
)

// minimal are the required fields.
const minimal = `{"gateway": "main", "environment": "prod", "envoy": {"version": "1.40.2"},
	"bundle": {"repository": "registry.internal/gatewright/bundles/main"},
	"registry": {"allowedSources": ["registry.internal/gatewright/bundles/main", "registry.internal/gateway/policies/"]},
	"secretStore": {"type": "env"}}`

func TestDefaults(t *testing.T) {
	c, err := Read(minimal)
	if err != nil {
		t.Fatal(err)
	}
	if c.Bundle.Tag != "prod" || c.Listen != ":8081" || c.DrainListen != ":8082" ||
		time.Duration(c.Bundle.PollInterval) != 30*time.Second || time.Duration(c.Credentials.RefreshInterval) != 15*time.Minute ||
		time.Duration(c.ConfirmTimeout) != 2*time.Minute || time.Duration(c.DrainTime) != 30*time.Second ||
		c.Limits.BundleBytes != 64<<20 || c.Limits.Files != 10000 || c.Limits.WasmBytes != 32<<20 {
		t.Errorf("got %+v", c)
	}
	if class := c.Trust.Bundles(); class.Mode != "off" {
		t.Errorf("without trust the mode is %q", class.Mode)
	}
}

// Every optional field that needs no other test.
func TestAllFields(t *testing.T) {
	c, err := Read(with(t, map[string]any{
		"bundle":         map[string]any{"name": "finance", "repository": "registry.internal:5000/bundles/main/finance", "tag": "Prod_1", "pollInterval": "10s"},
		"registry":       map[string]any{"authFile": "/var/run/secrets/gwr/registry/config.json", "allowedSources": []any{"registry.internal"}},
		"caBundle":       certificate,
		"secretStore":    map[string]any{"type": "vault", "address": "https://vault.internal:8200", "auth": map[string]any{"method": "kubernetes", "role": "gateway-agent", "audience": "vault", "mount": "clusters/one"}, "pathPrefix": "kv/gateway"},
		"credentials":    map[string]any{"refreshInterval": "24h"},
		"confirmTimeout": "1500ms",
		"limits":         map[string]any{"bundleBytes": 1000, "files": 10, "wasmBytes": 2000},
		"listen":         "127.0.0.1:0", "drainListen": "[::1]:8082", "drainTime": "1m",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Bundle.Name != "finance" || c.Bundle.Tag != "Prod_1" || time.Duration(c.Bundle.PollInterval) != 10*time.Second || c.CABundle != certificate ||
		c.SecretStore.Auth.Role != "gateway-agent" || c.SecretStore.Auth.Mount != "clusters/one" || c.SecretStore.PathPrefix != "kv/gateway" || time.Duration(c.Credentials.RefreshInterval) != 24*time.Hour ||
		time.Duration(c.ConfirmTimeout) != 1500*time.Millisecond || c.Limits.BundleBytes != 1000 || c.Limits.Files != 10 || c.Limits.WasmBytes != 2000 ||
		c.Listen != "127.0.0.1:0" || c.DrainListen != "[::1]:8082" || time.Duration(c.DrainTime) != time.Minute || c.Registry.AuthFile == "" {
		t.Errorf("got %+v", c)
	}
}

// with returns the minimal configuration with other values. nil takes a field
// away.
func with(t *testing.T, fields map[string]any) string {
	t.Helper()
	all := map[string]any{}
	if err := json.Unmarshal([]byte(minimal), &all); err != nil {
		t.Fatal(err)
	}
	maps.Copy(all, fields)
	maps.DeleteFunc(all, func(_ string, v any) bool { return v == nil })
	data, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

type object = map[string]any

func TestProblems(t *testing.T) {
	vault := func(fields object) object {
		out := object{"type": "vault", "address": "https://v:8200", "auth": object{"method": "kubernetes", "role": "r"}, "pathPrefix": "kv"}
		maps.Copy(out, fields)
		return object{"secretStore": out}
	}
	bundle := func(fields object) object {
		out := object{"repository": "r.io/a"}
		maps.Copy(out, fields)
		return object{"bundle": out}
	}
	key := signtest.NewKey(t).Public(t)
	trust := func(signers []any, class object) object {
		return object{"trust": object{"signers": signers, "verify": object{"bundle": class}}}
	}
	for name, tt := range map[string]struct {
		fields object
		want   string
	}{
		"no gateway":             {object{"gateway": nil}, "gateway: must be a name of"},
		"a gateway in capitals":  {object{"gateway": "Main"}, "gateway: must be a name of"},
		"no environment":         {object{"environment": nil}, "environment: must be a name of"},
		"no version":             {object{"envoy": nil}, "envoy.version: must be a version"},
		"half a version":         {object{"envoy": object{"version": "1.40"}}, "envoy.version: must be a version"},
		"a version with v":       {object{"envoy": object{"version": "v1.40.2"}}, "envoy.version: must be a version"},
		"a pre-release":          {object{"envoy": object{"version": "1.40.2-dev"}}, "envoy.version: must be a version"},
		"no bundle":              {object{"bundle": nil}, "bundle: needs either repository or layout"},
		"both sources":           {bundle(object{"layout": "/x"}), "bundle: needs either repository or layout"},
		"a repository only":      {bundle(object{"repository": "bundles/main"}), "bundle.repository: must be a repository with its host"},
		"a bad name":             {bundle(object{"name": "a_b"}), "bundle.name: must be a name of"},
		"a bad tag":              {bundle(object{"tag": "a/b"}), "bundle.tag: is no tag"},
		"a short poll":           {bundle(object{"pollInterval": "4s"}), "bundle.pollInterval: must be from 5s to 24h"},
		"a long poll":            {bundle(object{"pollInterval": "25h"}), "bundle.pollInterval: must be from 5s to 24h"},
		"a poll of parts":        {bundle(object{"pollInterval": "1h30m"}), "bundle.pollInterval: must be a whole number of ms, s, m or h"},
		"a poll without a unit":  {bundle(object{"pollInterval": 30}), "bundle.pollInterval: it has a value of another type"},
		"a poll that overflows":  {bundle(object{"pollInterval": "99999999999h"}), "bundle.pollInterval: must be a whole number of ms, s, m or h"},
		"no sources":             {object{"registry": nil}, "registry.allowedSources: must list repositories"},
		"an empty source":        {object{"registry": object{"allowedSources": []any{"r.io", ""}}}, "registry.allowedSources.1: must be a repository or a host"},
		"no certificate":         {object{"caBundle": "x"}, "caBundle: must be certificates in PEM"},
		"no store":               {object{"secretStore": nil}, "secretStore.type: must be vault, file or env"},
		"a store of Kubernetes":  {object{"secretStore": object{"type": "kubernetes"}}, "secretStore.type: must be vault, file or env"},
		"a file store, no path":  {object{"secretStore": object{"type": "file"}}, "secretStore.pathPrefix: must be the absolute path of a directory"},
		"a file store, relative": {object{"secretStore": object{"type": "file", "pathPrefix": "x"}}, "secretStore.pathPrefix: must be the absolute path of a directory"},
		"a file store, up":       {object{"secretStore": object{"type": "file", "pathPrefix": "/x/../y"}}, "secretStore.pathPrefix: must be the absolute path of a directory"},
		"env with a path":        {object{"secretStore": object{"type": "env", "pathPrefix": "x"}}, "secretStore.pathPrefix: is not allowed with the type env"},
		"file with an address":   {object{"secretStore": object{"type": "file", "pathPrefix": "/x", "address": "https://v"}}, "secretStore.address: is allowed only with the type vault"},
		"file with a login":      {object{"secretStore": object{"type": "file", "pathPrefix": "/x", "auth": object{}}}, "secretStore.auth: is allowed only with the type vault"},
		"vault without a path":   {vault(object{"pathPrefix": ""}), "secretStore.pathPrefix: must be a path with the mount first"},
		"vault with a slash":     {vault(object{"pathPrefix": "/kv"}), "secretStore.pathPrefix: must be a path with the mount first"},
		"vault, a bad mount":     {vault(object{"auth": object{"method": "kubernetes", "role": "r", "mount": "a//b"}}), "secretStore.auth.mount: must be the path of a mount"},
		"vault without address":  {vault(object{"address": ""}), "secretStore.address: must be an http or https URL"},
		"vault with a password":  {vault(object{"address": "https://u:hidden@v"}), "secretStore.address: must be an http or https URL"},
		"vault with only a user": {vault(object{"address": "https://hidden@v"}), "secretStore.address: must be an http or https URL"},
		"vault without a host":   {vault(object{"address": "https:///x"}), "secretStore.address: must be an http or https URL"},
		"vault with a port":      {vault(object{"address": "http://:8200"}), "secretStore.address: must be an http or https URL"},
		"vault elsewhere":        {vault(object{"address": "ftp://v"}), "secretStore.address: must be an http or https URL"},
		"vault on a socket":      {vault(object{"address": "unix:///x"}), "secretStore.address: must be an http or https URL"},
		"vault with a query":     {vault(object{"address": "https://v?x=1"}), "secretStore.address: must be an http or https URL"},
		"vault with a fragment":  {vault(object{"address": "https://v#x"}), "secretStore.address: must be an http or https URL"},
		"vault without login":    {object{"secretStore": object{"type": "vault", "address": "https://v:8200", "pathPrefix": "kv"}}, "secretStore.auth.method: must be kubernetes; secretStore.auth.role: is required"},
		"vault, another login":   {vault(object{"auth": object{"method": "token", "role": "r"}}), "secretStore.auth.method: must be kubernetes"},
		"vault without a role":   {vault(object{"auth": object{"method": "kubernetes"}}), "secretStore.auth.role: is required"},
		"a short refresh":        {object{"credentials": object{"refreshInterval": "59s"}}, "credentials.refreshInterval: must be from 1m to 24h"},
		"a short time-out":       {object{"confirmTimeout": "999ms"}, "confirmTimeout: must be from 1s to 24h"},
		"a drain of parts":       {object{"drainTime": "1500ms"}, "drainTime: must be whole seconds"},
		"a long drain":           {object{"drainTime": "86401s"}, "drainTime: must be from 0s to 24h"},
		"no bytes":               {object{"limits": object{"bundleBytes": 0}}, "limits.bundleBytes: must be greater than 0"},
		"no files":               {object{"limits": object{"files": -1}}, "limits.files: must be greater than 0"},
		"zero files":             {object{"limits": object{"files": 0}}, "limits.files: must be greater than 0"},
		"no modules":             {object{"limits": object{"wasmBytes": 0}}, "limits.wasmBytes: must be greater than 0"},
		"endless bytes":          {object{"limits": object{"bundleBytes": 1 << 62}}, "limits.bundleBytes: must be less than 4611686018427387904"},
		"endless files":          {object{"limits": object{"files": math.MaxInt32}}, "limits.files: must be less than 2147483647"},
		"endless modules":        {object{"limits": object{"wasmBytes": math.MaxInt64}}, "limits.wasmBytes: must be less than 9223372036854775807"},
		"an address without":     {object{"listen": "8081"}, "listen: must be an address with a port"},
		"a port too high":        {object{"listen": ":65536"}, "listen: must be an address with a port"},
		"a named port":           {object{"drainListen": ":http"}, "drainListen: must be an address with a port"},
		"the same address":       {object{"drainListen": ":8081"}, "drainListen: must differ from listen"},
		"an unknown field below": {trust([]any{object{"name": "a", "keyless": object{"isuer": "x"}}}, object{"mode": "off"}), "trust.signers.0.keyless.isuer: this version of the agent does not know the field"},
		"an unknown field":       {object{"status": object{"repository": "r.io/a"}}, "status: this version of the agent does not know the field"},
		"unknown and below":      {bundle(object{"pollIntervall": "10s"}), "bundle.pollIntervall: this version of the agent does not know the field"},
		"another letter case":    {object{"Gateway": "x"}, "Gateway: this version of the agent does not know the field"},
		"a list for a map":       {object{"envoy": []any{}}, "envoy: it has a value of another type"},
		"no signer listed":       {trust(nil, object{}), "trust.verify.bundle.signers: must list a signer"},
		"another signer":         {trust([]any{object{"name": "a", "publicKey": key}}, object{"signers": []any{"b"}}), "trust.verify.bundle.signers.0: names no signer of trust.signers"},
		"another mode":           {trust([]any{object{"name": "a", "publicKey": key}}, object{"signers": []any{"a"}, "mode": "on"}), "trust.verify.bundle.mode: must be enforce, warn or off"},
		"a signer with both":     {trust([]any{object{"name": "a", "publicKey": key, "keyless": object{}}}, object{"mode": "off"}), "trust.signers.0: needs either publicKey or keyless"},
		"a signer with neither":  {trust([]any{object{"name": "a"}}, object{"mode": "off"}), "trust.signers.0: needs either publicKey or keyless"},
		"a signer without name":  {trust([]any{object{"publicKey": key}}, object{"mode": "off"}), "trust.signers.0.name: must be a name of"},
		"a signer twice":         {trust([]any{object{"name": "a", "publicKey": key}, object{"name": "a", "publicKey": key}}, object{"mode": "off"}), "trust.signers.1.name: is there twice"},
		"a broken key":           {trust([]any{object{"name": "a", "publicKey": "x"}}, object{"mode": "off"}), "trust.signers.0.publicKey: must be a public key in PEM"},
		"a class nobody reads":   {object{"trust": object{"verify": object{"image": object{"mode": "off"}}}}, "trust.verify.image: this version of the agent does not know the field"},
		"signers of the modules": {object{"trust": object{"verify": object{"wasm": object{}}}}, "trust.verify.wasm.signers: must list a signer"},
	} {
		t.Run(name, func(t *testing.T) {
			c, err := Read(with(t, tt.fields))
			if err == nil {
				t.Fatalf("no error, got %+v", c)
			}
			if !strings.HasPrefix(err.Error(), tt.want) || strings.Contains(err.Error(), "hidden") {
				t.Errorf("got  %s\nwant %s", err, tt.want)
			}
		})
	}
}

// The ends of every range belong to it.
func TestBounds(t *testing.T) {
	low := object{"bundle": object{"repository": "r.io/a", "pollInterval": "5s"}, "credentials": object{"refreshInterval": "1m"}, "confirmTimeout": "1s", "drainTime": "0s",
		"limits": object{"bundleBytes": 1, "files": 1, "wasmBytes": 1}, "listen": ":0", "drainListen": "[::1]:65535",
		"secretStore": object{"type": "vault", "address": "http://v:8200/", "auth": object{"method": "kubernetes", "role": "r"}, "pathPrefix": "kv"},
		"trust":       object{"verify": object{"bundle": object{"mode": "off"}, "wasm": object{"mode": "off"}}}}
	high := object{"bundle": object{"repository": "r.io/a", "pollInterval": "24h"}, "credentials": object{"refreshInterval": "24h"}, "confirmTimeout": "24h", "drainTime": "24h",
		"limits": object{"bundleBytes": 1<<62 - 1, "files": math.MaxInt32 - 1, "wasmBytes": math.MaxInt64 - 1}}
	for _, fields := range []object{low, high} {
		if _, err := Read(with(t, fields)); err != nil {
			t.Error(err)
		}
	}
	if c, err := Read(with(t, low)); err != nil || c.SecretStore.Auth.Mount != "kubernetes" {
		t.Errorf("the default of auth.mount: %+v, %v", c, err)
	}
}

func TestUnused(t *testing.T) {
	keyless, key := object{"name": "ci", "keyless": object{}}, object{"name": "key", "publicKey": signtest.NewKey(t).Public(t)}
	const wasm = "trust.verify.wasm: this version of the agent does not verify the signatures of modules"
	const signer = "trust.verify.bundle: this version of the agent cannot verify the keyless signers ci"
	for name, tt := range map[string]struct {
		verify object
		want   []string
	}{
		"nothing": {object{}, nil},
		"both":    {object{"bundle": object{"signers": []any{"ci", "key"}}, "wasm": object{"signers": []any{"key"}}}, []string{wasm, signer}},
		"warn":    {object{"bundle": object{"mode": "warn", "signers": []any{"ci"}}, "wasm": object{"mode": "warn", "signers": []any{"ci"}}}, []string{wasm, signer}},
		"off":     {object{"bundle": object{"mode": "off", "signers": []any{"ci"}}, "wasm": object{"mode": "off", "signers": []any{"ci"}}}, nil},
		"a key":   {object{"bundle": object{"signers": []any{"key"}}}, nil},
	} {
		c, err := Read(with(t, object{"trust": object{"signers": []any{keyless, key}, "verify": tt.verify}}))
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if got := c.Unused(); !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %q, want %q", name, got, tt.want)
		}
	}
}

// A null is no way to leave a field out: for a class of trust it would turn the
// check off.
func TestNull(t *testing.T) {
	for want, fields := range map[string]string{
		"trust":                               `"trust": null`,
		"trust.verify":                        `"trust": {"verify": null}`,
		"trust.verify.bundle":                 `"trust": {"verify": {"bundle": null}}`,
		"trust.signers.0":                     `"trust": {"signers": [null]}`,
		"trust.signers.0.keyless":             `"trust": {"signers": [{"name": "a", "keyless": null}]}`,
		"registry.allowedSources":             `"registry": {"allowedSources": null}`,
		"limits":                              `"limits": null`,
		"limits.files":                        `"limits": {"files": null}`,
		"confirmTimeout":                      `"confirmTimeout": null`,
		"secretStore.auth":                    `"secretStore": {"type": "env", "auth": null}`,
		"trust.signers.0.keyless.trustedRoot": `"trust": {"signers": [{"name": "a", "keyless": {"trustedRoot": null}}]}`,
	} {
		if _, err := Read("{" + fields + "}"); err == nil || err.Error() != want+": must not be null" {
			t.Errorf("got %v, want %s", err, want)
		}
	}
	if _, err := Read("null"); err == nil || err.Error() != "must not be null" {
		t.Errorf("got %v", err)
	}
}

func TestSources(t *testing.T) {
	for source, want := range map[string]bool{
		"r.io": true, "r.io/": true, "r.io:5000": true, "registry": true, "gateway/bundles": true, "r.io/a/b/": true, "r.io:5000/a": true,
		"": false, "/": false, "https://r.io": false, "r.io/a:1.0": false, "r.io/a@sha256:00": false, "r.io/*": false, " r.io": false, "r.io//": false, "/a": false,
	} {
		_, err := Read(with(t, object{"registry": object{"allowedSources": []any{"r.io", source}}}))
		if got := err == nil; got != want || !got && !strings.HasPrefix(err.Error(), "registry.allowedSources.1: ") {
			t.Errorf("%q: %v", source, err)
		}
	}
}

func TestUnreadable(t *testing.T) {
	for text, want := range map[string]string{
		"":                                 "it is missing",
		"{":                                "it is not valid JSON",
		"gateway: main":                    "it is not valid JSON",
		`{"gateway": "a"} x`:               "it is not valid JSON",
		"[]":                               "it has a value of another type",
		`{"gateway": "a", "gateway": "b"}`: "gateway: it is not valid JSON: duplicate object member name",
	} {
		if _, err := Read(text); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: got %v, want %s", text, err, want)
		}
	}
	// Every rule that is broken is named, not only the first one.
	if _, err := Read(`{}`); err == nil || strings.Count(err.Error(), "; ") != 5 {
		t.Errorf("got %v", err)
	}
}

func TestBundles(t *testing.T) {
	key := signtest.NewKey(t).Public(t)
	c, err := Read(with(t, object{"trust": object{
		"signers": []any{
			object{"name": "old", "publicKey": key}, object{"name": "new", "publicKey": key}, object{"name": "other", "publicKey": key},
			object{"name": "ci", "keyless": object{"issuer": "https://ci"}}, object{"name": "unused", "keyless": object{}},
		},
		"verify": object{"bundle": object{"signers": []any{"new", "ci", "old"}}, "wasm": object{"mode": "warn", "signers": []any{"other"}}},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	class := c.Trust.Bundles()
	var names []string
	for _, s := range class.Signers {
		names = append(names, s.Name)
	}
	if class.Mode != "" || !slices.Equal(names, []string{"old", "new"}) || !slices.Equal(class.Keyless, []string{"ci"}) {
		t.Errorf("got the mode %q, the signers %v and without a key %v", class.Mode, names, class.Keyless)
	}
}

func TestAllowed(t *testing.T) {
	c, err := Read(minimal)
	if err != nil {
		t.Fatal(err)
	}
	for image, want := range map[string]bool{
		"registry.internal/gatewright/bundles/main": true, "registry.internal/gateway/policies/x:1.0.0": true, "registry.internal/gatewright/bundles/main:prod": true,
		"registry.internal/gatewright/bundles/main2": false, "registry.internal/gateway/policy/x:1.0.0": false,
	} {
		if c.Allowed(image) != want {
			t.Errorf("Allowed(%q) != %t", image, want)
		}
	}
}

func TestShort(t *testing.T) {
	for d, want := range map[time.Duration]string{24 * time.Hour: "24h", time.Minute: "1m", 5 * time.Second: "5s", 90 * time.Minute: "1h30m", 90 * time.Second: "1m30s"} {
		if got := short(d); got != want {
			t.Errorf("short(%v) = %s, want %s", d, got, want)
		}
	}
}

func TestCheckBootstrap(t *testing.T) {
	for text, want := range map[string]string{
		"node: {id: main}":                  "",
		`{"node": {"id": "main"}}`:          "",
		"---\nnode: {}\n":                   "",
		"":                                  "it is missing",
		"# nothing\n":                       "it is empty",
		"- a":                               "it is no YAML mapping",
		"main":                              "it is no YAML mapping",
		"a: [":                              "it is not valid YAML",
		"a: 1\n---\nb: 2\n":                 "it has more than one YAML document",
		"a: 1\n---\nb: [\n":                 "it has more than one YAML document",
		`{"a": "${gwr:credential:hidden}"}`: "it contains a placeholder of a bundle",
	} {
		got := ""
		if err := CheckBootstrap(text); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

// certificate is a CA certificate of its own.
const certificate = `-----BEGIN CERTIFICATE-----
MIIBWjCCAQGgAwIBAgIBATAKBggqhkjOPQQDAjAVMRMwEQYDVQQDEwpFeGFtcGxl
IENBMB4XDTI2MDEwMTAwMDAwMFoXDTQ2MDEwMTAwMDAwMFowFTETMBEGA1UEAxMK
RXhhbXBsZSBDQTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABOzqYDzClU5zBX8j
rAc9jxhVRMKUQde203YeFSjKK9b9Z4wt/lZrPxU4JcAkXkL2WhgD72u3K6w1mGEL
ZgWNQGqjQjBAMA4GA1UdDwEB/wQEAwICBDAPBgNVHRMBAf8EBTADAQH/MB0GA1Ud
DgQWBBR+A2vUqGBdhRGOghYW3biyCaFpZDAKBggqhkjOPQQDAgNHADBEAiATvj6x
OKUKadMQgUq2LN9toAJ+iW06N6BShFUblA6gdwIgUjGKr3/MavIsQdC+JDfSdq0Y
OjfahFsE5lyIWEjubUs=
-----END CERTIFICATE-----
`
