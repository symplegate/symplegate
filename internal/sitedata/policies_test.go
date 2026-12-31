package sitedata

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"go.yaml.in/yaml/v4"

	"github.com/andreaseri/gatewright/catalog"
)

const policiesDir = "../../site/data/policies"

// TestSiteDataPolicies compares site/data/policies with the data of the
// catalog; GWR_UPDATE_GOLDEN=1 writes it, as make site-data does. It fails
// for every setting without a description, also after writing, because the
// policy pages show the descriptions.
func TestSiteDataPolicies(t *testing.T) {
	data, missing, err := Policies(catalog.Definitions)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("GWR_UPDATE_GOLDEN") == "1" {
		if err := Write(policiesDir, data); err != nil {
			t.Fatal(err)
		}
	} else {
		diffs, err := Check(policiesDir, data)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range diffs {
			t.Errorf("site/data/policies/%s; run make site-data", d)
		}
	}
	for _, m := range missing {
		t.Errorf("a setting without a description: %s %s (%s)", m.Kind, m.Path, m.Schema)
	}
}

// definitionFile is a PolicyDefinition with the given parts of its spec.
func definitionFile(name, version, spec string) string {
	return "apiVersion: gatewright.org/v1alpha1\nkind: PolicyDefinition\nmetadata:\n  name: " + name + "\n  version: " + version + "\nspec:\n" + spec
}

const sizeLimit = `  interface:
    category: traffic
    directions: [request]
    defaultPhase:
      request: custom
    capabilities: [can-reject, {name: logs-headers, when: config.includeHeaders, directions: [request]}]
    configSchema:
      type: object
      required: [maxRequestBytes]
      properties:
        maxRequestBytes:
          description: The size.
          type: integer
          x-merge: min
  implementation:
    type: envoy
    filter: envoy.filters.http.buffer
`

func policyOf(t *testing.T, files fstest.MapFS, name string) *policy {
	t.Helper()
	out, _, err := Policies(files)
	if err != nil {
		t.Fatal(err)
	}
	var p policy
	if err := yaml.Unmarshal(out[name+".yaml"], &p); err != nil {
		t.Fatal(err)
	}
	return &p
}

func TestPoliciesSummary(t *testing.T) {
	p := policyOf(t, fstest.MapFS{"size/1.0.0.yaml": {Data: []byte(definitionFile("size", "1.0.0", sizeLimit))}}, "size")
	if p.Name != "size" || p.Version != "1.0.0" || p.Category != "traffic" {
		t.Errorf("%s %s %s", p.Name, p.Version, p.Category)
	}
	if len(p.Runs) != 1 || *p.Runs[0] != (runsIn{Direction: "request", Phase: "custom"}) {
		t.Errorf("runs: %+v", p.Runs)
	}
	if len(p.Capabilities) != 2 || p.Capabilities[0].Name != "can-reject" || p.Capabilities[0].When != "" || p.Capabilities[1].Name != "logs-headers" || p.Capabilities[1].When != "config.includeHeaders" || strings.Join(p.Capabilities[1].Directions, " ") != "request" {
		t.Errorf("capabilities: %+v", p.Capabilities)
	}
	if *p.CarriedBy != (carrier{Type: "envoy", Name: "envoy.filters.http.buffer"}) {
		t.Errorf("carried by %+v", p.CarriedBy)
	}
	if len(p.Settings) != 1 || p.Settings[0].Path != "" || len(p.Settings[0].Fields) != 1 {
		t.Fatalf("settings: %+v", p.Settings)
	}
	if f := p.Settings[0].Fields[0]; f.Name != "maxRequestBytes" || !f.Required || f.Merge != "can lower it" || f.Description != "The size." {
		t.Errorf("field: %+v", f)
	}
}

// The highest version gives the summary and the settings, and the versions
// are listed from the highest down, by number, not by text.
func TestPoliciesVersions(t *testing.T) {
	older := strings.Replace(sizeLimit, "traffic", "validation", 1)
	p := policyOf(t, fstest.MapFS{
		"size/1.2.0.yaml":  {Data: []byte(definitionFile("size", "1.2.0", older))},
		"size/1.10.0.yaml": {Data: []byte(definitionFile("size", "1.10.0", sizeLimit))},
		"size/1.9.1.yaml":  {Data: []byte(definitionFile("size", "1.9.1", older))},
	}, "size")
	if p.Version != "1.10.0" || p.Category != "traffic" || strings.Join(p.Versions, " ") != "1.10.0 1.9.1 1.2.0" {
		t.Errorf("%s %s %v", p.Version, p.Category, p.Versions)
	}
}

// A feature of gwr is named by the part of Envoy that carries it out, a
// module by its image, and a service by its name and, in the pod, its image. A policy without properties has no
// settings.
func TestPoliciesCarriedBy(t *testing.T) {
	spec := func(impl string) string {
		return "  interface:\n    category: logging\n    directions: [response]\n    configSchema: {type: object, additionalProperties: false}\n  implementation:\n" + impl
	}
	files := fstest.MapFS{
		"log/1.0.0.yaml":     {Data: []byte(definitionFile("log", "1.0.0", spec("    type: envoy\n    filter: gwr.access_log\n")))},
		"module/1.0.0.yaml":  {Data: []byte(definitionFile("module", "1.0.0", spec("    type: wasm\n    image: example.com/module:1.0.0\n")))},
		"fault/1.0.0.yaml":   {Data: []byte(definitionFile("fault", "1.0.0", spec("    type: envoy\n    filter: gwr.soap_fault\n")))},
		"service/1.0.0.yaml": {Data: []byte(definitionFile("service", "1.0.0", spec("    type: extProc\n    service: check\n    timeout: 1s\n    local:\n      image: example.com/service:1.0.0\n      digest: sha256:"+strings.Repeat("0", 64)+"\n")))},
		"remote/1.0.0.yaml":  {Data: []byte(definitionFile("remote", "1.0.0", spec("    type: extAuthz\n    service: decide\n    timeout: 1s\n")))},
	}
	for name, want := range map[string]carrier{
		"log":     {Type: "envoy", Name: "envoy.access_loggers.stdout"},
		"fault":   {Type: "envoy", Name: "envoy.filters.http.custom_response", Also: "the local replies of Envoy for the errors of the gateway"},
		"module":  {Type: "wasm", Image: "example.com/module:1.0.0"},
		"service": {Type: "extProc", Service: "check", Image: "example.com/service:1.0.0"},
		"remote":  {Type: "extAuthz", Service: "decide"},
	} {
		p := policyOf(t, files, name)
		if *p.CarriedBy != want {
			t.Errorf("%s: %+v", name, p.CarriedBy)
		}
		if len(p.Settings) != 0 {
			t.Errorf("%s: settings %+v", name, p.Settings)
		}
	}
	files["other/1.0.0.yaml"] = &fstest.MapFile{Data: []byte(definitionFile("other", "1.0.0", spec("    type: envoy\n    filter: gwr.unknown\n")))}
	if _, _, err := Policies(files); err == nil || !strings.Contains(err.Error(), "gwr.unknown") {
		t.Errorf("an unknown feature: %v", err)
	}
}

// What a lower level may do follows x-merge and the type of the setting
// (spec 002, Merging configuration).
func TestPoliciesMerge(t *testing.T) {
	schema := `  interface:
    category: traffic
    directions: [request]
    configSchema:
      type: object
      properties:
        locked: {description: d, type: string}
        any: {description: d, type: string, x-merge: override}
        number: {description: d, type: integer, x-merge: max}
        duration: {description: d, type: string, x-type: duration, x-merge: min}
        flag: {description: d, type: boolean, x-merge: min}
        mode: {description: d, enum: [report, reject], x-merge: max}
        level: {description: d, enum: [low, high], x-merge: min}
        names: {description: d, type: array, items: {type: string}, x-merge: intersect}
        networks: {description: d, type: array, items: {type: string, x-type: cidr}, x-merge: intersect}
        headers: {description: d, type: object, additionalProperties: {type: string}}
        nested:
          description: d
          type: object
          properties:
            inner: {description: d, type: integer, x-merge: min}
        durEnum: {description: d, type: string, x-type: duration, enum: [10s, 1s], x-merge: min}
        numEnum: {description: d, enum: [3, 1, 2], x-merge: min}
        boolEnum: {description: d, enum: [true, false], x-merge: min}
        free: {description: d, type: object}
        freeTrue: {description: d, type: object, additionalProperties: true}
        limits: {description: d, type: object, additionalProperties: {type: integer, x-merge: min}}
        refNets: {description: d, type: array, items: {$ref: "#/$defs/net"}, x-merge: intersect}
        rules:
          description: d
          type: array
          x-merge: override
          items: {type: object, properties: {name: {description: d, type: string}}}
        whole:
          description: d
          type: object
          x-merge: override
          properties:
            inner: {description: d, type: integer}
        since: {description: d, type: string, default: 2026-01-01}
      $defs:
        net: {type: string, x-type: cidr}
  implementation:
    type: envoy
    filter: envoy.filters.http.buffer
`
	p := policyOf(t, fstest.MapFS{"m/1.0.0.yaml": {Data: []byte(definitionFile("m", "1.0.0", schema))}}, "m")
	got := map[string]string{}
	for _, lv := range p.Settings {
		for _, f := range lv.Fields {
			got[strings.TrimPrefix(lv.Path+"."+f.Name, ".")] = f.Merge
		}
	}
	types := map[string]string{}
	for _, lv := range p.Settings {
		for _, f := range lv.Fields {
			types[f.Name] = f.Type[0].Text
		}
	}
	if types["duration"] != "duration" || types["networks"] != "list of network" || types["locked"] != "string" {
		t.Errorf("types: %v", types)
	}
	// A date keeps its text, as gwr reads it.
	for _, f := range p.Settings[0].Fields {
		if f.Name == "since" && f.Default != `"2026-01-01"` {
			t.Errorf("the default of since is %q", f.Default)
		}
	}
	for name, want := range map[string]string{
		"locked":       "cannot change it",
		"any":          "can set any value",
		"number":       "can raise it",
		"duration":     "can shorten it",
		"flag":         "can change true to false",
		"mode":         "can pick a later value",
		"level":        "can pick an earlier value",
		"names":        "can remove items, not all",
		"networks":     "can remove networks or narrow them, not all",
		"headers":      "can add keys, not change one",
		"nested":       "can change its fields as they allow",
		"nested.inner": "can lower it",
		"durEnum":      "can shorten it",
		"numEnum":      "can lower it",
		"boolEnum":     "can change true to false",
		"free":         "can add keys, not change one",
		"freeTrue":     "can add keys, not change one",
		"limits":       "can add keys; for a key it inherits: can lower it",
		"refNets":      "can remove networks or narrow them, not all",
		"rules":        "can set any value",
		"rules[].name": "",
		"whole":        "can set any value",
		"whole.inner":  "",
	} {
		if got[name] != want {
			t.Errorf("%s: %q, want %q", name, got[name], want)
		}
	}
}

func TestPoliciesMissingDescription(t *testing.T) {
	spec := strings.Replace(sizeLimit, "          description: The size.\n", "", 1)
	_, missing, err := Policies(fstest.MapFS{"size/1.0.0.yaml": {Data: []byte(definitionFile("size", "1.0.0", spec))}})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0].Path != "maxRequestBytes" || missing[0].Kind != "size/1.0.0.yaml" {
		t.Errorf("%+v", missing)
	}
}

func TestPoliciesErrors(t *testing.T) {
	for name, files := range map[string]fstest.MapFS{
		"a file outside a directory": {"size.yaml": {Data: []byte(definitionFile("size", "1.0.0", sizeLimit))}},
		"another name":               {"size/1.0.0.yaml": {Data: []byte(definitionFile("other", "1.0.0", sizeLimit))}},
		"another version":            {"size/1.0.0.yaml": {Data: []byte(definitionFile("size", "1.0.1", sizeLimit))}},
		"broken YAML":                {"size/1.0.0.yaml": {Data: []byte("spec: [")}},
		"no implementation":          {"size/1.0.0.yaml": {Data: []byte(definitionFile("size", "1.0.0", "  interface: {category: traffic}\n"))}},
	} {
		if _, _, err := Policies(files); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
