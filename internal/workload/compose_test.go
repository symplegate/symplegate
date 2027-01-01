package workload

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// composed builds the workload of a gateway for Compose and reads the file.
func composed(t *testing.T, gw, bundle string, files map[string]string) (*Workload, map[string]any) {
	t.Helper()
	w, err := fromFilesWith(t, gw, bundle, files, true)
	if err != nil {
		t.Fatal(err)
	}
	data, err := w.Write(Compose)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := yaml.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return w, out
}

const envStore = "secretStore: { type: env }"

// The directory above the layout is mounted, and the agent reads the layout
// below it under its own name; with bundles, the name of the bundle is
// appended (spec 016, The bundle from a directory).
func TestComposeLayout(t *testing.T) {
	const bundles = "  bundles: { sales: { groups: [sales] } }\n"
	for _, tt := range []struct{ layout, rest, bundle, dir, name string }{
		{"bundles/main", "", "", "bundles", "main"},
		{"main", "", "", ".", "main"},
		{"/main", "", "", "/", "main"},
		{"C:/main", "", "", "C:/", "main"},
		{"C:/x/main", "", "", "C:/x", "main"},
		{"/srv/bundles/main", "", "", "/srv/bundles", "main"},
		{"../a/b.c", "", "", "../a", "b.c"},
		{"./main", "", "", ".", "main"},
		{"bundles//main", "", "", "bundles/", "main"},
		{"a:b/$x/ma in", "", "", "a:b/$$x", "ma in"},
		{"bundles/main", bundles, "sales", "bundles/main", "sales"},
		{"main", bundles, "sales", "main", "sales"},
	} {
		w, file := composed(t, "main", tt.bundle, map[string]string{
			"main.yaml": gatewayText("main", tt.rest+"  compose: { layout: \""+tt.layout+"\" }\n"), "prod.yaml": environmentText(envStore),
		})
		c := agentConfigOf(t, w)
		if c.Bundle.Layout != "/etc/spg/bundle/"+tt.name || c.Bundle.Repository != "" || c.Bundle.Name != tt.bundle {
			t.Errorf("%s: the agent reads %+v", tt.layout, c.Bundle)
		}
		if want := []string{strings.TrimSuffix("r.io/b/main/"+tt.bundle, "/")}; !slices.Equal(c.Registry.AllowedSources, want) {
			t.Errorf("%s: allowed sources %q, want %q", tt.layout, c.Registry.AllowedSources, want)
		}
		mount := composeMounts(t, file, "gateway-agent")["/etc/spg/bundle"]
		if mount["type"] != "bind" || mount["source"] != tt.dir || mount["read_only"] != true {
			t.Errorf("%s: the mount is %v, want the source %s", tt.layout, mount, tt.dir)
		}
	}
	w, file := composed(t, "main", "", map[string]string{"main.yaml": gatewayText("main", ""), "prod.yaml": environmentText(envStore)})
	if c := agentConfigOf(t, w); c.Bundle.Layout != "" || c.Bundle.Repository != "r.io/b/main" {
		t.Errorf("without a layout: %+v", c.Bundle)
	}
	if mount := composeMounts(t, file, "gateway-agent")["/etc/spg/bundle"]; mount != nil {
		t.Errorf("without a layout: a mount %v", mount)
	}
}

// composeMounts returns the mounts of a service by their targets.
func composeMounts(t *testing.T, file map[string]any, service string) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, m := range file["services"].(map[string]any)[service].(map[string]any)["volumes"].([]any) {
		mount := m.(map[string]any)
		out[mount["target"].(string)] = mount
	}
	return out
}

// A file store and a login to the registry are mounted where the agent looks,
// and only the agent gets them. A path that is missing stops Compose.
func TestComposeFiles(t *testing.T) {
	w, file := composed(t, "main", "", map[string]string{
		"main.yaml": gatewayText("main", "  compose: { credentialsDirectory: secrets, credentialsEnvFile: unused.env, registryAuthFile: login.json }\n"),
		"prod.yaml": environmentText("secretStore: { type: file, pathPrefix: /var/run/x }"),
		"oas.yaml":  definitionText("oas", "oas-1-0-0", ""),
	})
	c := agentConfigOf(t, w)
	if c.Registry.AuthFile != "/var/run/secrets/spg/registry/config.json" || c.SecretStore.Type != "file" || c.SecretStore.PathPrefix != "/var/run/x" {
		t.Errorf("configuration %+v", c)
	}
	mounts := composeMounts(t, file, "gateway-agent")
	for target, source := range map[string]string{"/var/run/x": "secrets", c.Registry.AuthFile: "login.json"} {
		m := mounts[target]
		if m["type"] != "bind" || m["source"] != source || m["read_only"] != true {
			t.Errorf("the mount at %s is %v", target, m)
		}
		if bind, ok := m["bind"].(map[string]any); !ok || bind["create_host_path"] != false {
			t.Errorf("Docker would create %s: %v", source, m)
		}
	}
	services := file["services"].(map[string]any)
	if s := services["gateway-agent"].(map[string]any); s["env_file"] != nil {
		t.Errorf("a file store needs no variables: %v", s["env_file"])
	}
	for name := range services {
		if name == "gateway-agent" {
			continue
		}
		for target, m := range composeMounts(t, file, name) {
			if m["type"] != "volume" {
				t.Errorf("%s mounts %v at %s", name, m, target)
			}
		}
	}
}

// Memory is written in the units of Compose, and a container gets no swap.
func TestComposeMemory(t *testing.T) {
	for bytes, want := range map[int64]string{1 << 30: "1g", 3 << 40: "3072g", 512 << 20: "512m", 1536 << 20: "1536m", 1 << 10: "1k", 200_000_000: "200000000b", 1: "1b"} {
		if got := composeMemory(bytes); got != want {
			t.Errorf("%d bytes are %s, want %s", bytes, got, want)
		}
	}
}

// A store that a runtime cannot use builds nothing; WORKLOAD_SECRET_STORE
// says why.
func TestStoreWithoutCompose(t *testing.T) {
	for name, store := range map[string]string{"vault": vault, "file without a directory": "secretStore: { type: file, pathPrefix: /var/run/x }"} {
		if _, err := fromFilesWith(t, "main", "", map[string]string{"main.yaml": gatewayText("main", ""), "prod.yaml": environmentText(store)}, true); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
