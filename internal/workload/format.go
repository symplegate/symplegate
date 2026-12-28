package workload

import (
	"bytes"

	"go.yaml.in/yaml/v4"
)

// Formats are the names of the output formats, in the order of spec 011,
// Output formats.
var Formats = []string{"containers", "helm-values", "kustomize-patch", "kubernetes"}

// Write writes the workload in a format of Formats.
func (w *Workload) Write(format string) ([]byte, error) {
	switch format {
	case "containers":
		return dump(w.containers())
	case "helm-values":
		return dump(map[string]any{"gatewright": w.containers()})
	case "kustomize-patch":
		return dump(w.patch())
	case "kubernetes":
		return w.manifests()
	}
	panic("workload: unknown format " + format)
}

// yamlOptions write every value on one line, however long, so that a line
// break never stands inside a value of an environment variable.
var yamlOptions = []yaml.Option{yaml.WithIndent(2), yaml.WithLineWidth(-1), yaml.WithUniqueKeys(true)}

func dump(v any) ([]byte, error) { return yaml.Dump(v, yamlOptions...) }

// containers is the format containers: the pod settings, the sidecars, the
// Envoy container without its name, the volumes and the replicas.
func (w *Workload) containers() *Workload {
	out := *w
	out.Envoy.Name = ""
	return &out
}

// labels are those of every resource of the format kubernetes, and select
// the pods.
func (w *Workload) labels() map[string]string {
	return map[string]string{"app.kubernetes.io/name": "gatewright", "app.kubernetes.io/instance": w.Instance}
}

type metadata struct {
	Name   string            `yaml:"name,omitempty"`
	Labels map[string]string `yaml:"labels,omitempty"`
}

type podSpec struct {
	PodSettings    `yaml:",inline"`
	InitContainers []Container `yaml:"initContainers"`
	Containers     []Container `yaml:"containers"`
	Volumes        []Volume    `yaml:"volumes"`
}

type template struct {
	Metadata *metadata `yaml:"metadata,omitempty"`
	Spec     podSpec   `yaml:"spec"`
}

type deploymentSpec struct {
	Replicas *int64    `yaml:"replicas,omitempty"`
	Selector *selector `yaml:"selector,omitempty"`
	Strategy *strategy `yaml:"strategy,omitempty"`
	Template template  `yaml:"template"`
}

type selector struct {
	MatchLabels map[string]string `yaml:"matchLabels"`
}

type strategy struct {
	Type          string `yaml:"type"`
	RollingUpdate struct {
		MaxUnavailable int `yaml:"maxUnavailable"`
	} `yaml:"rollingUpdate"`
}

type resource struct {
	APIVersion string   `yaml:"apiVersion"`
	Kind       string   `yaml:"kind"`
	Metadata   metadata `yaml:"metadata"`
	Spec       any      `yaml:"spec,omitempty"`
}

func (w *Workload) podSpec() podSpec {
	return podSpec{PodSettings: w.Pod, InitContainers: w.InitContainers, Containers: []Container{w.Envoy}, Volumes: w.Volumes}
}

// patch is a strategic merge patch for a Deployment whose Envoy container is
// called envoy: lists with a merge key merge by name, args is replaced.
func (w *Workload) patch() resource {
	return resource{
		APIVersion: "apps/v1", Kind: "Deployment", Metadata: metadata{Name: w.Name},
		Spec: deploymentSpec{Replicas: w.Replicas, Template: template{Spec: w.podSpec()}},
	}
}

// manifests are ServiceAccount, Deployment, Service and NetworkPolicy, in
// one stream of YAML documents.
func (w *Workload) manifests() ([]byte, error) {
	meta := func(name string) metadata { return metadata{Name: name, Labels: w.labels()} }
	rolling := &strategy{Type: "RollingUpdate"}
	type servicePort struct {
		Port       int `yaml:"port"`
		TargetPort int `yaml:"targetPort"`
	}
	type serviceSpec struct {
		Type     string            `yaml:"type"`
		Selector map[string]string `yaml:"selector"`
		Ports    []servicePort     `yaml:"ports"`
	}
	type port struct {
		Port int `yaml:"port"`
	}
	type namespaceSelector struct {
		NamespaceSelector selector `yaml:"namespaceSelector"`
	}
	type ingress struct {
		From  []namespaceSelector `yaml:"from,omitempty"`
		Ports []port              `yaml:"ports"`
	}
	type policySpec struct {
		PodSelector selector  `yaml:"podSelector"`
		PolicyTypes []string  `yaml:"policyTypes"`
		Ingress     []ingress `yaml:"ingress"`
	}
	policy := policySpec{PodSelector: selector{w.labels()}, PolicyTypes: []string{"Ingress"}, Ingress: []ingress{{Ports: []port{{w.Port}}}}}
	if len(w.MonitoringNamespaces) > 0 {
		var from []namespaceSelector
		for _, ns := range w.MonitoringNamespaces {
			from = append(from, namespaceSelector{selector{map[string]string{"kubernetes.io/metadata.name": ns}}})
		}
		var ports []port
		for _, p := range w.Metrics {
			ports = append(ports, port{p})
		}
		policy.Ingress = append(policy.Ingress, ingress{From: from, Ports: ports})
	}
	docs := []resource{
		{APIVersion: "v1", Kind: "ServiceAccount", Metadata: meta(w.Pod.ServiceAccountName)},
		{APIVersion: "apps/v1", Kind: "Deployment", Metadata: meta(w.Name), Spec: deploymentSpec{
			Replicas: w.Replicas, Selector: &selector{w.labels()}, Strategy: rolling,
			Template: template{Metadata: &metadata{Labels: w.labels()}, Spec: w.podSpec()},
		}},
		{APIVersion: "v1", Kind: "Service", Metadata: meta(w.Name), Spec: serviceSpec{
			Type: "ClusterIP", Selector: w.labels(), Ports: []servicePort{{w.Port, w.Port}},
		}},
		{APIVersion: "networking.k8s.io/v1", Kind: "NetworkPolicy", Metadata: meta(w.Name), Spec: policy},
	}
	var out bytes.Buffer
	for i, d := range docs {
		data, err := dump(d)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			out.WriteString("---\n")
		}
		out.Write(data)
	}
	return out.Bytes(), nil
}
