package schema

import (
	"strings"
	"testing"
)

// Every form and limit of the values in a Gateway (spec 011, Forms). A
// field is written into an otherwise valid document; a refused value is one
// finding, whose message is that of the field.
func TestGatewayForms(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	images := func(image, sum string) string { return "{ image: \"" + image + "\", digest: \"" + sum + "\" }" }
	const repository = "must be an OCI repository without tag and digest, such as registry.example.com/team/bundles"
	const source = "must be an OCI repository without tag and digest, or only a host with an optional port"
	const image = "must be an OCI image reference without digest, such as registry.example.com/team/image:1.0.0"
	const sum = "must be sha256: followed by 64 lower-case hexadecimal digits"
	const name = "must be a name of lower-case letters, digits and hyphens, at most 63 characters"
	const host = "must be a lower-case DNS name without port, at most 253 characters"
	const path = "must be a group path without a leading /: names of lower-case letters, digits and hyphens, joined by /"
	const quantity = "must be a Kubernetes quantity greater than 0 of at most 64 characters, such as 500m or 256Mi"
	const poll, refresh = "must be a whole number of ms, s, m or h, from 5s to 24h", "must be a whole number of ms, s, m or h, from 1m to 24h"
	const drain = "must be a whole number of s, m or h, such as 30s, of at most 24h"
	const level = "must be one of error, warning, info, debug"
	const most = "must be at most 2147483647"
	const machine = "must be a path of 1 to 1024 characters, none of them a control character"
	const layout = "must be a path of at most 1024 characters that ends with a name, not with /, . or .., without a backslash and control characters"
	const definition = "must be a definition reference name, name@MAJOR or name@MAJOR.MINOR.PATCH: a name of lower-case letters, digits and hyphens, at most 63 characters, and a version without leading zeros"
	for _, tt := range []struct {
		field   string // in it, "*" stands for the value
		good    []string
		bad     []string
		message string
	}{
		{"listener: { port: * }", []string{"1024", "65535", "8080.0"}, []string{"1023", "0"}, "must be at least 1024"},
		{"listener: { port: * }", nil, []string{"65536"}, "must be at most 65535"},
		{"listener: { port: * }", nil, []string{"'8080'", "8080.5"}, "must be an integer"},
		{"listener: { trustedProxies: * }", []string{"0", "2147483647"}, []string{"-1"}, "must be at least 0"},
		{"listener: { trustedProxies: * }", nil, []string{"2147483648"}, most},
		{"listener: { maxConnections: * }", []string{"1", "2147483647"}, []string{"0"}, "must be at least 1"},
		{"listener: { maxConnections: * }", nil, []string{"2147483648"}, most},
		{"replicas: *", []string{"0", "2147483647"}, []string{"-1"}, "must be at least 0"},
		{"replicas: *", nil, []string{"2147483648"}, most},
		{"envoy: { image: \"r.io/e:v1\", digest: \"" + digest + "\", maxSubscriptions: * }", []string{"1", "2147483647"}, []string{"0"}, "must be at least 1"},
		{"envoy: { image: \"r.io/e:v1\", digest: \"" + digest + "\", maxSubscriptions: * }", nil, []string{"2147483648"}, most},
		{"envoy: { image: *, digest: \"" + digest + "\" }", []string{"envoyproxy/envoy:v1.40.2", "r.io:5000/e", "envoy"}, []string{"Envoy", "\"e@" + digest + "\"", "''"}, image},
		{"agent: { image: *, digest: \"" + digest + "\" }", []string{"r.io/gateway-agent:0.1.0"}, []string{"r.io/Agent:0.1.0", "\"a@" + digest + "\""}, image},
		{"envoy: { image: e, digest: * }", []string{"\"" + digest + "\""}, []string{"\"" + digest[:20] + "\"", strings.Repeat("a", 64)}, sum},
		{"agent: { image: a, digest: * }", []string{"\"" + digest + "\""}, []string{"\"" + digest + "a\"", "\"" + strings.ToUpper(digest) + "\""}, sum},
		{"agent: { pollInterval: * }", []string{"5s", "5000ms", "1m", "24h", "005s"}, []string{"4s", "4999ms", "25h", "86401s", "'5'", "1d", "-5s", "5.5s"}, poll},
		{"agent: { credentialRefreshInterval: * }", []string{"60s", "60000ms", "1m", "24h"}, []string{"59s", "59999ms", "1441m", "'5'"}, refresh},
		{"agent: { ca: * }", []string{"files/ca.pem"}, []string{"5"}, "must be a string"},
		{"drainTime: *", []string{"0s", "30s", "1440m", "24h"}, []string{"500ms", "86401s", "25h", "1d", "''"}, drain},
		{"bundle: { repository: * }", []string{"r.io/b", "localhost:5000/a/b", "R.io/b", "b"}, []string{"r.io/b:1", "\"r.io/b@" + digest + "\"", "r.io/B", "r.io/", "https://r.io/b"}, repository},
		{"bundle: { repository: b, allowedSources: [*] }", []string{"r.io", "r.io:5000", "r.io/", "r.io/a", "r.io/a/"}, []string{"r.io/a:1", "''", "r.io//", "https://r.io"}, source},
		{"bundle: { repository: b, allowedSources: * }", []string{"[]"}, []string{"r.io"}, "must be a list"},
		{"policyContainers: *", []string{"[]"}, []string{"spg-jwt", "{}"}, "must be a list"},
		{"policyContainers: [*]", []string{"spg-jwt", "spg-jwt@1", "'sales:jwt'"}, []string{"Jwt", "spg-jwt@01"}, definition},
		{"logging: { level: * }", []string{"error", "warning", "info", "debug"}, []string{"warn", "Error", "1"}, level},
		{"logging: { policies: { spg-jwt: * } }", []string{"error", "debug"}, []string{"trace"}, level},
		{"logging: { policies: { *: info } }", []string{"spg-jwt", "'spg-jwt@1'"}, []string{"Spg"}, definition},
		{"resources: { envoy: { cpu: * } }", []string{"1", "500m", "1.5"}, []string{"'0'", "one", "'-1'"}, quantity},
		{"resources: { envoy: { cpu: * } }", nil, []string{"0", "-1", "0.0"}, "must be greater than 0"},
		{"resources: { envoy: { memory: * } }", []string{"256Mi", "1e9", strings.Repeat("0", 61) + "1Gi"}, []string{"0Mi", "256MB", strings.Repeat("0", 62) + "1Gi", strings.Repeat("x", 65)}, quantity},
		{"resources: { agent: { cpu: * } }", []string{"1"}, []string{"'0'"}, quantity},
		{"resources: { agent: { memory: * } }", []string{"64Mi"}, []string{"'0'"}, quantity},
		{"resources: { services: { x: { cpu: * } } }", []string{"1"}, []string{"'0'"}, quantity},
		{"resources: { services: { x: { memory: * } } }", []string{"64Mi"}, []string{"'0'"}, quantity},
		{"kubernetes: { serviceAccount: * }", []string{"gateway", "a.b-c"}, []string{"Gateway", "a_b"}, host},
		{"kubernetes: { registrySecret: * }", []string{"registry", "a.b"}, []string{"a_b"}, host},
		{"kubernetes: { monitoringNamespaces: [*] }", []string{"monitoring"}, []string{"a.b", "Monitoring"}, name},
		{"kubernetes: { credentialsVolume: { secret: * } }", []string{"{ secretName: a, items: [1] }", "{}"}, []string{"a", "[]"}, "must be a map"},
		{"compose: { layout: * }", []string{"bundles/main", "main", "/srv/b", "../b", "./b", "~/b/.main", "a/..b", "a/...", "a//b", "'a: b/$c d'", strings.Repeat("x", 1024)},
			[]string{"''", ".", "..", "/", "bundles/", "bundles/.", "bundles/..", "/..", strings.Repeat("x", 1025), `'a\b'`, `"a\nb"`, `"a\u007f/b"`, `"\ta"`}, layout},
		{"compose: { layout: * }", nil, []string{"[a]", "5"}, "must be a string"},
		{"compose: { credentialsEnvFile: * }", []string{"credentials.env", "/srv/x", "'C:\\x'", "\"ü ß\"", strings.Repeat("ü", 1024)}, []string{"''", `"a\nb"`, `"\0"`, `"a\x91b"`}, machine},
		{"compose: { credentialsDirectory: * }", []string{"credentials", "/", "."}, []string{"''", `"a\tb"`}, machine},
		{"compose: { registryAuthFile: * }", []string{"~/.docker/config.json"}, []string{"''", strings.Repeat("x", 1025)}, machine},
		{"apis: { selector: {}, groups: [*] }", []string{"sales", "sales/orders"}, []string{"/sales", "sales/", "sales//orders", "Sales", "''"}, path},
		{"bundles: { a: { groups: [*] } }", []string{"sales", "sales/orders"}, []string{"/sales", "Sales"}, path},
		{"bundles: { a: { groups: [sales], except: [*] } }", []string{"sales/orders"}, []string{"/sales", "Sales"}, path},
		{"bundles: *", []string{"{ a: { groups: [] } }"}, []string{"[]"}, "must be a map"},
	} {
		check := func(value string) []string {
			fields := map[string]string{"apis": "{ selector: {} }", "bundle": "{ repository: r.io/b }", "envoy": images("e:v1", digest), "agent": images("a:1", digest)}
			key, rest, _ := strings.Cut(strings.Replace(tt.field, "*", value, 1), ": ")
			fields[key] = rest
			if key == "agent" && !strings.Contains(rest, "image") {
				fields[key] = strings.TrimSuffix(images("a:1", digest), " }") + ", " + strings.TrimPrefix(rest, "{ ")
			}
			text := envelope + "kind: Gateway\nmetadata: {name: main}\nspec:\n"
			for k, v := range fields {
				text += "  " + k + ": " + v + "\n"
			}
			return checkDoc(t, text)
		}
		for _, v := range tt.good {
			if got := check(v); len(got) > 0 {
				t.Errorf("%s with %s: %q", tt.field, v, got)
			}
		}
		for _, v := range tt.bad {
			if got := check(v); len(got) != 1 || !strings.HasSuffix(got[0], tt.message) {
				t.Errorf("%s with %s: got %q, want one finding %q", tt.field, v, got, tt.message)
			}
		}
	}
}

// What a Gateway requires, and what an override does not (spec 011).
func TestGatewayRequired(t *testing.T) {
	const gateway = "kind: Gateway\nmetadata: {name: main}\nspec: "
	sum := "digest: \"sha256:" + strings.Repeat("a", 64) + "\""
	full := "{ apis: { selector: {} }, bundle: { repository: r.io/b }, envoy: { image: e, " + sum + " }, agent: { image: a, " + sum + " }"
	for _, tt := range []struct{ doc, want string }{
		{gateway + "{}", "agent is missing|apis is missing|bundle is missing|envoy is missing"},
		{gateway + full + " }", ""},
		{gateway + strings.Replace(full, "selector: {}", "", 1) + " }", "apis: selector is missing"},
		{gateway + strings.Replace(full, "repository: r.io/b", "", 1) + " }", "bundle: repository is missing"},
		{gateway + strings.Replace(full, "image: e, ", "", 1) + " }", "envoy: image is missing"},
		{gateway + strings.Replace(full, "image: a, ", "", 1) + " }", "agent: image is missing"},
		{gateway + strings.Replace(full, "image: a, "+sum, "image: a", 1) + " }", "agent: digest is missing"},
		{gateway + strings.Replace(full, "image: e, "+sum, "image: e", 1) + " }", "envoy: digest is missing"},
		{gateway + full + ", bundles: { x: {} } }", "bundles.x: groups is missing"},
		{gateway + full + ", bundles: {} }", "bundles: must not be empty"},
		{"kind: GatewayOverride\nmetadata: { gateway: main, environment: prod }\nspec: {}", ""},
		{"kind: GatewayOverride\nmetadata: { gateway: main, bundle: x }\nspec: { envoy: {}, agent: {}, bundle: {} }", ""},
	} {
		var got []string
		for _, line := range checkDoc(t, envelope+tt.doc+"\n") {
			_, message, _ := strings.Cut(line, " ")
			got = append(got, strings.TrimPrefix(message, "spec: "))
		}
		if strings.Join(got, "|") != tt.want {
			t.Errorf("%s: got %q, want %q", tt.doc, got, tt.want)
		}
	}
}
