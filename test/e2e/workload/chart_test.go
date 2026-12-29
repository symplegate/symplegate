package workload_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

const (
	chartDir  = "../../../deploy/helm/gatewright"
	chartPage = "../../../site/content/reference/helm-chart.md"
	golden    = "../../../testdata/workload"
	// kubeVersion is a version that the chart takes; helm template has no
	// cluster to ask.
	kubeVersion = "1.37.0"
)

// helm runs one major version of Helm on the chart, with directories of its
// own for what Helm keeps.
type helm struct {
	*testing.T
	binary string
}

// helms runs a test with Helm 3 and with Helm 4.
func helms(t *testing.T, test func(helm)) {
	for _, major := range []string{"3", "4"} {
		t.Run("helm"+major, func(t *testing.T) {
			binary := os.Getenv("HELM" + major)
			if binary == "" {
				t.Skip("scripts/cluster.sh names Helm in $HELM" + major)
			}
			for _, name := range []string{"HELM_CACHE_HOME", "HELM_CONFIG_HOME", "HELM_DATA_HOME"} {
				t.Setenv(name, t.TempDir())
			}
			test(helm{t, binary})
		})
	}
}

// template runs helm template with values files, given as texts or as paths.
func (h helm) template(version string, values ...string) (string, error) {
	h.Helper()
	args := []string{"template", "gateway", chartDir, "--kube-version", version}
	for _, v := range values {
		if strings.Contains(v, "\n") {
			path := filepath.Join(h.TempDir(), "values.yaml")
			if err := os.WriteFile(path, []byte(v), 0o644); err != nil {
				h.Fatal(err)
			}
			v = path
		}
		args = append(args, "-f", v)
	}
	cmd := exec.Command(h.binary, args...)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		return "", errors.New(errs.String())
	}
	return out.String(), nil
}

// manifests are resources by kind and name.
type manifests map[string]map[string]any

func parse(t *testing.T, text string) manifests {
	t.Helper()
	out := manifests{}
	dec := yaml.NewDecoder(strings.NewReader(text))
	for {
		var doc map[string]any
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("%v in\n%s", err, text)
		}
		if doc == nil {
			continue
		}
		key := doc["kind"].(string) + "/" + at(doc, "metadata")["name"].(string)
		if out[key] != nil {
			t.Fatalf("two resources %s", key)
		}
		out[key] = doc
	}
}

// at returns the map at a path of keys and creates what is missing.
func at(m map[string]any, path ...string) map[string]any {
	for _, key := range path {
		next, ok := m[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			m[key] = next
		}
		m = next
	}
	return m
}

// compare reports each resource that differs.
func compare(t *testing.T, got, want manifests) {
	t.Helper()
	for _, key := range slices.Sorted(maps.Keys(want)) {
		if !reflect.DeepEqual(got[key], want[key]) {
			g, _ := json.MarshalIndent(got[key], "", " ")
			w, _ := json.MarshalIndent(want[key], "", " ")
			t.Errorf("%s is\n%s\nwant\n%s", key, g, w)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(got)) {
		if want[key] == nil {
			t.Errorf("%s is too much", key)
		}
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Spec 016, criterion 1: with its defaults, the chart gives the resources of
// the format kubernetes.
func TestChart(t *testing.T) {
	cases, err := filepath.Glob(golden + "/*/*.helm-values.yaml")
	if err != nil || len(cases) == 0 {
		t.Fatalf("no golden cases: %v", err)
	}
	helms(t, func(h helm) {
		for _, values := range cases {
			stem := strings.TrimSuffix(values, ".helm-values.yaml")
			out, err := h.template(kubeVersion, values)
			if err != nil {
				h.Errorf("%s: %v", stem, err)
				continue
			}
			compare(h.T, parse(h.T, out), parse(h.T, read(h.T, stem+".kubernetes.yaml")))
		}
	})
}

// Spec 016, criterion 2: the chart refuses missing and unknown values and an
// old cluster, and names what is wrong.
func TestChartRefuses(t *testing.T) {
	valid := read(t, golden+"/example/prod.helm-values.yaml")
	without := func(line string) string {
		if strings.Count(valid, line) != 1 {
			t.Fatalf("%q is not once in the values", line)
		}
		return strings.Replace(valid, line, "", 1)
	}
	helms(t, func(h helm) {
		for name, tt := range map[string]struct {
			version string
			values  []string
			want    []string
		}{
			"no values file":            {kubeVersion, nil, []string{"gatewright", "'name'", "'labels'", "'service'", "'networkPolicy'", "'pod'", "'initContainers'", "'envoy'", "'volumes'"}},
			"no name":                   {kubeVersion, []string{without("\n  name: gatewright-main")}, []string{"gatewright", "'name'"}},
			"a key of a newer gwr":      {kubeVersion, []string{valid, "gatewright:\n  sidecars: []\n"}, []string{"gatewright", "'sidecars'"}},
			"a newer key below service": {kubeVersion, []string{valid, "gatewright:\n  service: { tlsPort: 8443 }\n"}, []string{"gatewright/service", "'tlsPort'"}},
			"an unknown option":         {kubeVersion, []string{valid, "autoscalling: { create: true }\n"}, []string{"'autoscalling'"}},
			"an unknown option below":   {kubeVersion, []string{valid, "service: { ports: 80 }\n"}, []string{"service", "'ports'"}},
			"a number as a label":       {kubeVersion, []string{valid, "pod: { labels: { cost: 7 } }\n"}, []string{"pod/labels/cost"}},
			// Helm takes an empty value for the wish to drop the default. A
			// policy would vanish without a word.
			"an empty block":  {kubeVersion, []string{valid, "networkPolicy:\n"}, []string{"'networkPolicy'"}},
			"an empty switch": {kubeVersion, []string{valid, "networkPolicy:\n  create:\n"}, []string{"networkPolicy", "'create'"}},
			"an empty number": {kubeVersion, []string{valid, "podDisruptionBudget: { create: true, maxUnavailable: null }\n"}, []string{"podDisruptionBudget", "'maxUnavailable'"}},
			// The second line would stand beside the template of the pods.
			"a name with two lines": {kubeVersion, []string{valid, "pod:\n  priorityClassName: |-\n    template:\n     spec: {}\n"}, []string{"pod/priorityClassName"}},
			// toYaml of Helm gives nothing for these, and no error.
			"a control character from gwr":   {kubeVersion, []string{valid, "gatewright: { initContainers: [ { name: \"a\\x91\" } ] }\n"}, []string{"gatewright.initContainers cannot be written"}},
			"a control character in a label": {kubeVersion, []string{valid, "labels: { a: \"\\x91\" }\n"}, []string{"labels cannot be written"}},
			"a control character in an option": {kubeVersion, []string{valid, "service: { annotations: { a: \"\\x7f\", internal: \"yes\" } }\n"},
				[]string{"service.annotations cannot be written"}},
			"a control character in a manifest": {kubeVersion, []string{valid, "extraObjects: [ { kind: ConfigMap, metadata: { name: \"\\uffff\" } } ]\n"},
				[]string{"extraObjects cannot be written"}},
			"an old cluster": {"1.28.0", []string{valid}, []string{">=1.29.0-0", "1.28.0"}},
			"the autoscaler and replicas": {kubeVersion, []string{valid, "autoscaling: { create: true }\n"},
				[]string{"remove replicas from the Gateway"}},
			"a label of gwr": {kubeVersion, []string{valid, "labels: { app.kubernetes.io/name: other }\n"},
				[]string{"labels sets app.kubernetes.io/name"}},
			"a label of gwr on the pods": {kubeVersion, []string{valid, "pod: { labels: { app.kubernetes.io/instance: other } }\n"},
				[]string{"pod.labels sets app.kubernetes.io/instance"}},
		} {
			_, err := h.template(tt.version, tt.values...)
			if err == nil {
				h.Errorf("%s: no error", name)
				continue
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					h.Errorf("%s: %q is not in: %v", name, w, err)
				}
			}
		}
		// Versions of a cloud count like others.
		if _, err := h.template("v1.31.2-gke.1000", valid); err != nil {
			h.Error(err)
		}
	})
}

// Spec 016, criterion 3: every option gives its resource or field and changes
// nothing else, least of all a container.
func TestChartOptions(t *testing.T) {
	const name = "gatewright-main"
	values := golden + "/example/prod.helm-values.yaml"
	noReplicas := strings.Replace(read(t, values), "\n  replicas: 4", "", 1)
	own := func() map[string]any {
		return map[string]any{"app.kubernetes.io/name": "gatewright", "app.kubernetes.io/instance": "main"}
	}
	metadata := func() map[string]any { return map[string]any{"name": name, "labels": own()} }
	deployment, service := "Deployment/"+name, "Service/"+name
	pod := func(m manifests) map[string]any { return at(m[deployment], "spec", "template") }
	tests := []struct {
		option, values string
		change         func(manifests)
	}{
		{"serviceAccount.create", "serviceAccount: { create: false }", func(m manifests) { delete(m, "ServiceAccount/"+name) }},
		{"serviceAccount.annotations", `serviceAccount: { annotations: { id: "7" } }`, func(m manifests) {
			at(m["ServiceAccount/"+name], "metadata", "annotations")["id"] = "7"
		}},
		{"service.type", "service: { type: LoadBalancer }", func(m manifests) { at(m[service], "spec")["type"] = "LoadBalancer" }},
		{"service.port", "service: { port: 443 }", func(m manifests) {
			at(m[service], "spec")["ports"] = []any{map[string]any{"port": 443, "targetPort": 8080}}
		}},
		{"service.annotations", "service: { annotations: { a: b } }", func(m manifests) { at(m[service], "metadata", "annotations")["a"] = "b" }},
		{"networkPolicy.create", "networkPolicy: { create: false }", func(m manifests) { delete(m, "NetworkPolicy/"+name) }},
		{"podDisruptionBudget.create", "podDisruptionBudget: { create: true }", func(m manifests) {
			m["PodDisruptionBudget/"+name] = map[string]any{"apiVersion": "policy/v1", "kind": "PodDisruptionBudget", "metadata": metadata(),
				"spec": map[string]any{"maxUnavailable": 1, "selector": map[string]any{"matchLabels": own()}}}
		}},
		{"podDisruptionBudget.maxUnavailable", "podDisruptionBudget: { create: true, maxUnavailable: 25% }", func(m manifests) {
			m["PodDisruptionBudget/"+name] = map[string]any{"apiVersion": "policy/v1", "kind": "PodDisruptionBudget", "metadata": metadata(),
				"spec": map[string]any{"maxUnavailable": "25%", "selector": map[string]any{"matchLabels": own()}}}
		}},
		{"pod.labels", `pod: { labels: { cost: "7" } }`, func(m manifests) { at(pod(m), "metadata", "labels")["cost"] = "7" }},
		{"pod.annotations", `pod: { annotations: { scrape: "true" } }`, func(m manifests) { at(pod(m), "metadata", "annotations")["scrape"] = "true" }},
		{"pod.nodeSelector", "pod: { nodeSelector: { pool: edge } }", func(m manifests) { at(pod(m), "spec", "nodeSelector")["pool"] = "edge" }},
		{"pod.tolerations", "pod: { tolerations: [ { key: edge, operator: Exists } ] }", func(m manifests) {
			at(pod(m), "spec")["tolerations"] = []any{map[string]any{"key": "edge", "operator": "Exists"}}
		}},
		{"pod.affinity", "pod: { affinity: { podAntiAffinity: { x: [ 1 ] } } }", func(m manifests) {
			at(pod(m), "spec", "affinity", "podAntiAffinity")["x"] = []any{1}
		}},
		{"pod.topologySpreadConstraints", "pod: { topologySpreadConstraints: [ { maxSkew: 1 } ] }", func(m manifests) {
			at(pod(m), "spec")["topologySpreadConstraints"] = []any{map[string]any{"maxSkew": 1}}
		}},
		{"pod.priorityClassName", `pod: { priorityClassName: "10" }`, func(m manifests) { at(pod(m), "spec")["priorityClassName"] = "10" }},
		// They reach every resource, but no selector and no pod.
		{"labels", `labels: { team: platform }
pod: { labels: { cost: "7" } }
podDisruptionBudget: { create: true }`, func(m manifests) {
			m["PodDisruptionBudget/"+name] = map[string]any{"apiVersion": "policy/v1", "kind": "PodDisruptionBudget", "metadata": metadata(),
				"spec": map[string]any{"maxUnavailable": 1, "selector": map[string]any{"matchLabels": own()}}}
			for _, doc := range m {
				at(doc, "metadata", "labels")["team"] = "platform"
			}
			at(pod(m), "metadata", "labels")["cost"] = "7"
		}},
		{"extraObjects", "labels: { team: platform }\nextraObjects:\n  - { apiVersion: v1, kind: ConfigMap, metadata: { name: first }, data: { text: '{{ .Values.x }}$(A)' } }\n  - { apiVersion: v1, kind: ConfigMap, metadata: { name: second } }", func(m manifests) {
			for _, doc := range m {
				at(doc, "metadata", "labels")["team"] = "platform"
			}
			m["ConfigMap/first"] = map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "first"}, "data": map[string]any{"text": "{{ .Values.x }}$(A)"}}
			m["ConfigMap/second"] = map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "second"}}
		}},
	}
	// The autoscaler needs a Gateway without replicas.
	scaler := func(lowest, highest, cpu int) func(manifests) {
		return func(m manifests) {
			m["HorizontalPodAutoscaler/"+name] = map[string]any{"apiVersion": "autoscaling/v2", "kind": "HorizontalPodAutoscaler", "metadata": metadata(), "spec": map[string]any{
				"scaleTargetRef": map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "name": name}, "minReplicas": lowest, "maxReplicas": highest,
				"metrics": []any{map[string]any{"type": "Resource", "resource": map[string]any{"name": "cpu", "target": map[string]any{"type": "Utilization", "averageUtilization": cpu}}}},
			}}
		}
	}
	scaled := []struct {
		option, values string
		change         func(manifests)
	}{
		{"autoscaling.create", "autoscaling: { create: true }", scaler(2, 10, 80)},
		{"autoscaling.minReplicas", "autoscaling: { create: true, minReplicas: 3 }", scaler(3, 10, 80)},
		{"autoscaling.maxReplicas", "autoscaling: { create: true, maxReplicas: 1000000 }", scaler(2, 1000000, 80)},
		{"autoscaling.targetCPUUtilizationPercentage", "autoscaling: { create: true, targetCPUUtilizationPercentage: 60 }", scaler(2, 10, 60)},
		{"labels with autoscaling.create", "labels: { team: platform }\nautoscaling: { create: true }", func(m manifests) {
			scaler(2, 10, 80)(m)
			for _, doc := range m {
				at(doc, "metadata", "labels")["team"] = "platform"
			}
		}},
	}

	tested := map[string]bool{}
	helms(t, func(h helm) {
		run := func(option, base, more string, change func(manifests)) {
			out, err := h.template(kubeVersion, base, more+"\n")
			if err != nil {
				h.Errorf("%s: %v", option, err)
				return
			}
			want := parse(h.T, read(h.T, golden+"/example/prod.kubernetes.yaml"))
			change(want)
			h.Run(option, func(t *testing.T) { compare(t, parse(t, out), want) })
			tested[option] = true
		}
		for _, tt := range tests {
			run(tt.option, values, tt.values, tt.change)
		}
		for _, tt := range scaled {
			run(tt.option, noReplicas, tt.values, func(m manifests) {
				delete(at(m[deployment], "spec"), "replicas")
				tt.change(m)
			})
		}
		// Every number of replicas is written as it is, also none.
		run("replicas: 0", values, "gatewright: { replicas: 0 }", func(m manifests) { at(m[deployment], "spec")["replicas"] = 0 })
		run("replicas: 1000000", values, "gatewright: { replicas: 1000000 }", func(m manifests) { at(m[deployment], "spec")["replicas"] = 1000000 })
		run("service.type: NodePort", values, "service: { type: NodePort }", func(m manifests) { at(m[service], "spec")["type"] = "NodePort" })
		// A later values file takes a port back with null.
		run("service.port: null", values, "service: { port: null }", func(manifests) {})
		// Another chart that includes this one hands it global.
		run("global", values, "global: { x: 1 }", func(manifests) {})
	})
	for _, option := range chartOptions(t) {
		if len(tested) > 0 && !tested[option] {
			t.Errorf("no test for the option %s", option)
		}
	}
}

// chartOptions returns the options of the platform in values.schema.json,
// such as service.port.
func chartOptions(t *testing.T) []string {
	t.Helper()
	type schema struct {
		Properties map[string]json.RawMessage
	}
	var out []string
	var walk func(prefix string, data []byte)
	walk = func(prefix string, data []byte) {
		var s schema
		if err := json.Unmarshal(data, &s); err != nil {
			t.Fatal(err)
		}
		for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
			switch {
			case prefix == "" && (name == "gatewright" || name == "global"):
			case strings.Contains(string(s.Properties[name]), `"properties"`):
				walk(prefix+name+".", s.Properties[name])
			default:
				out = append(out, prefix+name)
			}
		}
	}
	walk("", []byte(read(t, chartDir+"/values.schema.json")))
	if len(out) < 20 {
		t.Fatalf("the schema has only the options %q", out)
	}
	return out
}

// Spec 016, Schema: every map of options is closed, every option has a type,
// and one that has a default of its own cannot be left empty.
func TestChartSchema(t *testing.T) {
	type schema struct {
		Type, Enum, AnyOf, AdditionalProperties any
		Required                                []string
		Properties                              map[string]json.RawMessage
	}
	var defaults map[string]any
	if err := yaml.Unmarshal([]byte(read(t, chartDir+"/values.yaml")), &defaults); err != nil {
		t.Fatal(err)
	}
	var walk func(path string, data []byte, defaults map[string]any)
	walk = func(path string, data []byte, defaults map[string]any) {
		var s schema
		if err := json.Unmarshal(data, &s); err != nil {
			t.Fatal(err)
		}
		if s.Type == nil && s.Enum == nil && s.AnyOf == nil {
			t.Errorf("%q has no type", path)
		}
		if s.Properties == nil {
			return
		}
		// gwr may write more settings of the pod, which the API server checks.
		if s.AdditionalProperties != false && path != "gatewright.pod" {
			t.Errorf("%q takes keys that the chart does not know", path)
		}
		for name, data := range s.Properties {
			value, ok := defaults[name]
			empty := !ok || value == "" || reflect.DeepEqual(value, map[string]any{}) || reflect.DeepEqual(value, []any{})
			if !empty && !slices.Contains(s.Required, name) {
				t.Errorf("%s of %q has a default and may be left empty", name, path)
			}
			below, _ := value.(map[string]any)
			walk(strings.TrimPrefix(path+"."+name, "."), data, below)
		}
	}
	walk("", []byte(read(t, chartDir+"/values.schema.json")), defaults)
}

// toYaml gives nothing and no error for a value that it cannot write, so a map
// or a list goes through the helper gatewright.yaml, which fails then.
func TestChartWritesThroughHelper(t *testing.T) {
	files, err := filepath.Glob(chartDir + "/templates/*")
	if err != nil || len(files) < 8 {
		t.Fatalf("%d templates, %v", len(files), err)
	}
	for _, path := range files {
		for i, line := range strings.Split(read(t, path), "\n") {
			if strings.Contains(line, "toYaml") && strings.Contains(line, "indent") {
				t.Errorf("%s:%d writes a map or a list with toYaml: %s", filepath.Base(path), i+1, line)
			}
		}
	}
}

// The README of the chart, the page of the documentation site and values.yaml
// name every option of the schema, with the same default.
func TestChartDocumented(t *testing.T) {
	var defaults map[string]any
	if err := yaml.Unmarshal([]byte(read(t, chartDir+"/values.yaml")), &defaults); err != nil {
		t.Fatal(err)
	}
	for _, option := range chartOptions(t) {
		cell := "the port of the listener"
		if option != "service.port" {
			block, field, nested := strings.Cut(option, ".")
			value, ok := defaults[block]
			if nested && ok {
				value, ok = value.(map[string]any)[field]
			}
			if !ok {
				t.Errorf("values.yaml has no %s", option)
				continue
			}
			data, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			if cell = "`" + string(data) + "`"; value == "ClusterIP" {
				cell = "`ClusterIP`"
			}
		}
		row := "| `" + option + "` | " + cell + " | "
		for _, path := range []string{chartDir + "/README.md", chartPage} {
			if n := strings.Count(read(t, path), row); n != 1 {
				t.Errorf("%s has %d rows that begin with %q, want 1", path, n, row)
			}
		}
	}
}
