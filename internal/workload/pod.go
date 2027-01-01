// Package workload builds what a cluster or a machine with Docker Compose
// needs to run a gateway: the containers of its pod with their
// configuration, volumes and probes, the Envoy bootstrap and the
// configuration of the agent (specs 011 and 016). It has its own types for
// the fields of Kubernetes and Compose that it writes, in a fixed order, and
// leaves the arrangement to the output formats.
package workload

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/symplegate/symplegate/internal/agent/config"
	"github.com/symplegate/symplegate/internal/gateway"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/source"
	"go.yaml.in/yaml/v4"
)

// Input is what a workload is built from: a gateway merged for an
// environment and one of its bundles, and the platform resources that it
// reads. No finding may leave a value of them out.
type Input struct {
	Gateway *index.GatewayVariant
	// Index is the variant of the environment, for the definitions.
	Index       *index.Index
	Environment *model.Environment
	// File returns the content of the file that a value names (spec 001,
	// Files), false if it cannot be read.
	File func(*source.Node) ([]byte, bool)
	// Compose builds for the format compose instead of a pod: the block
	// compose of the gateway counts, and kubernetes and replicas do not.
	Compose bool
}

// kubernetes returns the block kubernetes, empty without one or for Compose.
func (in Input) kubernetes() *model.Kubernetes {
	if k := in.Gateway.Kubernetes.V; k != nil && !in.Compose {
		return k
	}
	return &model.Kubernetes{}
}

// compose returns the block compose, empty without one or for a pod.
func (in Input) compose() *model.Compose {
	if c := in.Gateway.Compose.V; c != nil && in.Compose {
		return c
	}
	return &model.Compose{}
}

// Workload is the pod of a gateway and what the formats need besides.
type Workload struct {
	Pod            PodSettings
	InitContainers []Container
	// Envoy is the main container, called envoy.
	Envoy    Container
	Volumes  []Volume
	Replicas *int64

	// Name is that of the Kubernetes resources, Instance the same without
	// symplegate- (spec 011, Output formats).
	Name     string
	Instance string
	// Port is the port of the listener, Metrics those of the agent and the
	// local services, which the monitoring namespaces may reach.
	Port                 int
	Metrics              []int
	MonitoringNamespaces []string
	// Bootstrap and AgentConfig are the values of SPG_ENVOY_BOOTSTRAP and
	// SPG_AGENT_CONFIG before every $ is doubled.
	Bootstrap   string
	AgentConfig string
	// parts are the values whose text or file goes into AgentConfig.
	parts []part
	// forCompose says that the workload was built for the format compose,
	// envFile is compose.credentialsEnvFile.
	forCompose bool
	envFile    string
}

// Largest returns the value that adds the most bytes to SPG_AGENT_CONFIG,
// with its path: agent.ca, a public key or a trusted root, the first of
// them if several add as many; nil if there is none.
func (w *Workload) Largest() (*source.Node, string) {
	var most *part
	for i, p := range w.parts {
		if most == nil || p.bytes > most.bytes {
			most = &w.parts[i]
		}
	}
	if most == nil {
		return nil, ""
	}
	return most.node, most.path
}

// PodSettings are the settings of the whole pod.
type PodSettings struct {
	TerminationGracePeriodSeconds int64       `yaml:"terminationGracePeriodSeconds"`
	ServiceAccountName            string      `yaml:"serviceAccountName"`
	AutomountServiceAccountToken  bool        `yaml:"automountServiceAccountToken"`
	ImagePullSecrets              []Reference `yaml:"imagePullSecrets,omitempty"`
}

// Reference names a Secret.
type Reference struct {
	Name string `yaml:"name"`
}

// Container is a container of the pod.
type Container struct {
	Name string `yaml:"name,omitempty"`
	// RestartPolicy is Always for a native sidecar.
	Image           string          `yaml:"image"`
	RestartPolicy   string          `yaml:"restartPolicy,omitempty"`
	Args            []string        `yaml:"args,omitempty"`
	Env             []EnvVar        `yaml:"env,omitempty"`
	Ports           []Port          `yaml:"ports"`
	Resources       Resources       `yaml:"resources"`
	VolumeMounts    []VolumeMount   `yaml:"volumeMounts"`
	StartupProbe    *Probe          `yaml:"startupProbe,omitempty"`
	LivenessProbe   *Probe          `yaml:"livenessProbe,omitempty"`
	ReadinessProbe  *Probe          `yaml:"readinessProbe,omitempty"`
	Lifecycle       *Lifecycle      `yaml:"lifecycle,omitempty"`
	SecurityContext SecurityContext `yaml:"securityContext"`
}

// EnvVar is an environment variable. Its value has every $ doubled, because
// Kubernetes expands $(NAME) and $$.
type EnvVar struct {
	Name  string `yaml:"name"`
	Value string `yaml:"value"`
}

// Port is a port that a container listens on.
type Port struct {
	ContainerPort int `yaml:"containerPort"`
}

// Resources are the requests and limits of a container: CPU is only
// requested, memory is both (spec 011, Memory and CPU).
type Resources struct {
	Requests Quantities `yaml:"requests"`
	Limits   Limits     `yaml:"limits"`
}

// Quantities are CPU and memory as Kubernetes writes them.
type Quantities struct {
	CPU    string `yaml:"cpu"`
	Memory string `yaml:"memory"`
}

// Limits hold the memory only.
type Limits struct {
	Memory string `yaml:"memory"`
	// bytes is the same number for Compose, which has other units.
	bytes int64
}

// VolumeMount mounts a volume into a container.
type VolumeMount struct {
	Name      string `yaml:"name"`
	MountPath string `yaml:"mountPath"`
	ReadOnly  bool   `yaml:"readOnly,omitempty"`
}

// Probe asks a container over HTTP. A value of 0 is the default of
// Kubernetes.
type Probe struct {
	HTTPGet          HTTPGet `yaml:"httpGet"`
	PeriodSeconds    int     `yaml:"periodSeconds,omitempty"`
	TimeoutSeconds   int     `yaml:"timeoutSeconds,omitempty"`
	FailureThreshold int     `yaml:"failureThreshold,omitempty"`
}

// HTTPGet is a request to a port of the pod.
type HTTPGet struct {
	Path string `yaml:"path"`
	Port int    `yaml:"port"`
}

// Lifecycle holds the hook before a container stops.
type Lifecycle struct {
	PreStop Handler `yaml:"preStop"`
}

// Handler is what a hook does.
type Handler struct {
	HTTPGet HTTPGet `yaml:"httpGet"`
}

// SecurityContext holds the settings of R-14 for one container (spec 011,
// Hardening).
type SecurityContext struct {
	RunAsNonRoot             bool           `yaml:"runAsNonRoot"`
	RunAsUser                int64          `yaml:"runAsUser"`
	RunAsGroup               int64          `yaml:"runAsGroup"`
	ReadOnlyRootFilesystem   bool           `yaml:"readOnlyRootFilesystem"`
	AllowPrivilegeEscalation bool           `yaml:"allowPrivilegeEscalation"`
	Capabilities             Capabilities   `yaml:"capabilities"`
	SeccompProfile           SeccompProfile `yaml:"seccompProfile"`
}

// Capabilities are dropped, all of them.
type Capabilities struct {
	Drop []string `yaml:"drop"`
}

// SeccompProfile is the profile of the container runtime.
type SeccompProfile struct {
	Type string `yaml:"type"`
}

// Volume is a volume of the pod. Exactly one of its sources is set.
type Volume struct {
	Name      string        `yaml:"name"`
	EmptyDir  *EmptyDir     `yaml:"emptyDir,omitempty"`
	Projected *Projected    `yaml:"projected,omitempty"`
	Secret    *SecretVolume `yaml:"secret,omitempty"`
	// Source is kubernetes.credentialsVolume, passed on as it is written.
	Source map[string]any `yaml:",inline"`
	// Machine is a path on the machine, only for the format compose.
	Machine string `yaml:"-"`
}

// volume is a Volume without its MarshalYAML.
type volume Volume

// MarshalYAML writes the name and then the keys of Source, sorted.
// The encoder refuses a key of an inlined map that a field of the struct
// has, also an empty one, and the source of a credentials volume is most
// often secret.
func (v Volume) MarshalYAML() (any, error) {
	if v.Source == nil {
		return volume(v), nil
	}
	out := &yaml.Node{Kind: yaml.MappingNode}
	add := func(key string, value any) error {
		var k, val yaml.Node
		if err := k.Encode(key); err != nil {
			return err
		}
		if err := val.Encode(value); err != nil {
			return err
		}
		out.Content = append(out.Content, &k, &val)
		return nil
	}
	if err := add("name", v.Name); err != nil {
		return nil, err
	}
	for _, key := range slices.Sorted(maps.Keys(v.Source)) {
		if err := add(key, v.Source[key]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// EmptyDir is a volume of the pod's own, in memory or on disk.
type EmptyDir struct {
	Medium    string `yaml:"medium,omitempty"`
	SizeLimit string `yaml:"sizeLimit,omitempty"`
}

// Projected holds the ServiceAccount token for Vault.
type Projected struct {
	Sources []Projection `yaml:"sources"`
}

// Projection is one source of a projected volume.
type Projection struct {
	ServiceAccountToken TokenProjection `yaml:"serviceAccountToken"`
}

// TokenProjection is a ServiceAccount token for one purpose.
type TokenProjection struct {
	Path              string `yaml:"path"`
	ExpirationSeconds int64  `yaml:"expirationSeconds"`
	Audience          string `yaml:"audience,omitempty"`
}

// SecretVolume is a Secret with the files that it names.
type SecretVolume struct {
	SecretName string    `yaml:"secretName"`
	Items      []KeyPath `yaml:"items"`
}

// KeyPath puts a key of a Secret into a file.
type KeyPath struct {
	Key  string `yaml:"key"`
	Path string `yaml:"path"`
}

// The fixed parts of the pod (spec 011, Pod layout; spec 004, Configuration).
const (
	agentPort   = 8081
	drainPort   = 8082
	firstPort   = 8091 // of the local services
	envoyUser   = 101
	agentUser   = 10001
	firstUser   = 10101 // of the local services
	sharedGroup = 101

	// The startup probes ask every 2 seconds for 30 minutes.
	startupPeriod    = 2
	startupThreshold = 30 * 60 / startupPeriod

	// graceAfterDrain is how much longer than the drain the pod may take.
	graceAfterDrain = 15

	tokenSeconds = 3600

	agentContainer = "gateway-agent"
	envoyContainer = "envoy"
	sidecar        = "Always"
)

// The volumes, in the order of spec 011, Volumes.
const (
	generatedVolume   = "spg-generated"
	adminVolume       = "spg-admin"
	procVolume        = "spg-proc"
	filesVolume       = "spg-files"
	stateVolume       = "spg-state"
	tokenVolume       = "spg-vault-token"
	registryVolume    = "spg-registry"
	credentialsVolume = "spg-credentials"
	bundleVolume      = "spg-bundle"
)

// The paths of the volumes.
const (
	generatedPath = "/etc/envoy/generated"
	adminPath     = "/var/run/envoy"
	procPath      = "/var/run/spg/proc"
	filesPath     = "/etc/spg/files"
	statePath     = "/var/lib/spg"
	tokenPath     = "/var/run/secrets/spg/vault"
	registryPath  = "/var/run/secrets/spg/registry"
	bundlePath    = "/etc/spg/bundle"
	bootstrapFile = generatedPath + "/bootstrap.yaml"
)

// Build builds the workload of a gateway. An error means that something
// went wrong that no finding explains.
func Build(in Input) (*Workload, error) {
	g := in.Gateway
	if g == nil || in.Index == nil || in.Environment == nil || in.Index.Env == "" {
		return nil, errors.New("a gateway, an environment and its index are needed")
	}
	store := in.Environment.SecretStore.V
	if store == nil {
		return nil, errors.New("the environment has no secret store")
	}
	k := in.kubernetes()
	switch kind := store.Type.V; {
	case kind == "vault" && !in.Compose, kind == "env" && in.Compose:
	case kind == "file" && !in.Compose:
		if !k.CredentialsVolume.Set() {
			return nil, errors.New("a secret store of type file needs kubernetes.credentialsVolume")
		}
	case kind == "file":
		if !in.compose().CredentialsDirectory.Set() {
			return nil, errors.New("a secret store of type file needs compose.credentialsDirectory")
		}
	default:
		return nil, fmt.Errorf("the workload cannot use a secret store of type %q", kind)
	}
	drain, err := drainSeconds(g.Gateway)
	if err != nil {
		return nil, err
	}
	name := resourceName(g)
	w := &Workload{
		Name: name, Instance: strings.TrimPrefix(name, "symplegate-"),
		Port: int(gateway.Port(g.Gateway)), Metrics: []int{agentPort},
		forCompose: in.Compose,
	}
	if store.Type.V == "env" {
		w.envFile = in.compose().CredentialsEnvFile.V
	}
	for _, ns := range k.MonitoringNamespaces.V {
		w.MonitoringNamespaces = append(w.MonitoringNamespaces, ns.V)
	}
	w.MonitoringNamespaces = unique(w.MonitoringNamespaces)
	if g.Replicas.Set() && !in.Compose {
		r := g.Replicas.V
		w.Replicas = &r
	}
	w.Pod = PodSettings{
		TerminationGracePeriodSeconds: drain + graceAfterDrain,
		ServiceAccountName:            cmp.Or(k.ServiceAccount.V, name),
	}
	if k.RegistrySecret.Set() {
		w.Pod.ImagePullSecrets = []Reference{{k.RegistrySecret.V}}
	}

	services := localServices(in.Index, g.Gateway)
	for _, s := range services {
		w.InitContainers = append(w.InitContainers, s.container())
		w.Metrics = append(w.Metrics, s.Port)
	}
	envoyResources := gateway.EnvoyResources(in.Index, g.Gateway)
	if w.Bootstrap, err = bootstrap(in, envoyResources.Memory); err != nil {
		return nil, err
	}
	if w.AgentConfig, w.parts, err = agentConfig(in, drain); err != nil {
		return nil, err
	}
	own := agentVolumes(in)
	w.InitContainers = append(w.InitContainers, agent(in, w, own))
	w.Envoy = envoy(g.Gateway, envoyResources, drain, w.Port)
	w.Volumes = volumes(own)
	return w, nil
}

// drainSeconds reads drainTime, 30 seconds by default.
func drainSeconds(g *model.Gateway) (int64, error) {
	text := cmp.Or(g.DrainTime.V, "30s")
	var d config.Duration
	if err := d.UnmarshalText([]byte(text)); err != nil {
		return 0, fmt.Errorf("drainTime %q cannot be read", text)
	}
	return int64(time.Duration(d) / time.Second), nil
}

// resourceName returns the name of the Kubernetes resources of a gateway:
// symplegate-<gateway>, or symplegate-<gateway>--<bundle> with bundles.
func resourceName(g *index.GatewayVariant) string {
	full := "symplegate-" + g.ID.Name
	if g.HasBundle {
		full += "--" + g.BundleName
	}
	return shortened(full)
}

// service is a local service in the pod.
type service struct {
	Name  string
	Image string
	// Port and User are numbered in the order of the names.
	Port      int
	User      int64
	Resources gateway.Quantities
}

// localServices returns the local services of a bundle, sorted by name.
func localServices(ix *index.Index, g *model.Gateway) []service {
	var out []service
	for i, name := range gateway.Services(ix, g) {
		out = append(out, service{
			Name: name, Image: serviceImage(ix, name),
			Port: firstPort + i, User: firstUser + int64(i),
			Resources: gateway.ServiceResources(ix, g, name),
		})
	}
	return out
}

// serviceImage returns the image of a local service: that of the first
// definition with it, by name and version. All of them have the same one
// (DEF_SERVICE_IMAGE_CONFLICT).
func serviceImage(ix *index.Index, name string) string {
	for _, def := range sortedDefinitions(ix) {
		if s, ok := gateway.Service(def); ok && s == name {
			l := def.Implementation.V.Local.V
			return pinned(l.Image.V, l.Digest.V)
		}
	}
	return ""
}

func (s service) container() Container {
	memory := s.Resources.Memory
	return Container{
		Name:          shortened("service-" + s.Name),
		Image:         s.Image,
		RestartPolicy: sidecar,
		Env: []EnvVar{
			{"SPG_PROC_SERVICE", escape(s.Name)},
			{"SPG_PROC_MEMORY_LIMIT", strconv.FormatInt(memory, 10)},
			{"SPG_PROC_LISTEN", ":" + strconv.Itoa(s.Port)},
		},
		Ports:     []Port{{s.Port}},
		Resources: resources(s.Resources),
		VolumeMounts: []VolumeMount{
			{Name: procVolume, MountPath: procPath},
			{Name: filesVolume, MountPath: filesPath, ReadOnly: true},
		},
		StartupProbe:    startup(s.Port),
		LivenessProbe:   &Probe{HTTPGet: HTTPGet{"/healthz", s.Port}},
		SecurityContext: hardened(s.User),
	}
}

func agent(in Input, w *Workload, own []agentVolume) Container {
	g := in.Gateway
	mounts := []VolumeMount{
		{Name: generatedVolume, MountPath: generatedPath},
		{Name: adminVolume, MountPath: adminPath, ReadOnly: true},
		{Name: procVolume, MountPath: procPath, ReadOnly: true},
		{Name: filesVolume, MountPath: filesPath},
		{Name: stateVolume, MountPath: statePath},
	}
	for _, v := range own {
		mounts = append(mounts, VolumeMount{Name: v.Name, MountPath: v.path, ReadOnly: true})
	}
	a := g.Agent.V
	return Container{
		Name:          agentContainer,
		Image:         pinned(a.Image.V, a.Digest.V),
		RestartPolicy: sidecar,
		Env: []EnvVar{
			{"SPG_ENVOY_BOOTSTRAP", escape(w.Bootstrap)},
			{"SPG_AGENT_CONFIG", escape(w.AgentConfig)},
		},
		Ports:           []Port{{agentPort}, {drainPort}},
		Resources:       resources(gateway.AgentResources(g.Gateway)),
		VolumeMounts:    mounts,
		StartupProbe:    startup(agentPort),
		LivenessProbe:   &Probe{HTTPGet: HTTPGet{"/healthz", agentPort}},
		SecurityContext: hardened(agentUser),
	}
}

func envoy(g *model.Gateway, r gateway.Quantities, drain int64, port int) Container {
	e := g.Envoy.V
	sc := hardened(envoyUser)
	return Container{
		Name:  envoyContainer,
		Image: pinned(e.Image.V, e.Digest.V),
		Args: []string{
			"-c", bootstrapFile,
			"--concurrency", strconv.FormatInt(concurrency(r.CPU), 10),
			"--drain-time-s", strconv.FormatInt(drain, 10),
			"--file-flush-interval-msec", "1000",
			"--disable-hot-restart",
		},
		Ports:     []Port{{port}},
		Resources: resources(r),
		VolumeMounts: []VolumeMount{
			{Name: generatedVolume, MountPath: generatedPath, ReadOnly: true},
			{Name: adminVolume, MountPath: adminPath},
			{Name: procVolume, MountPath: procPath, ReadOnly: true},
		},
		ReadinessProbe:  &Probe{HTTPGet: HTTPGet{"/envoy/ready", agentPort}, PeriodSeconds: 10, TimeoutSeconds: 1, FailureThreshold: 3},
		Lifecycle:       &Lifecycle{PreStop: Handler{HTTPGet{"/envoy/drain", drainPort}}},
		SecurityContext: sc,
	}
}

// concurrency is the number of Envoy's workers: its CPU rounded up.
func concurrency(millicores int64) int64 { return max(1, millicores/1000+min(1, millicores%1000)) }

func startup(port int) *Probe {
	return &Probe{HTTPGet: HTTPGet{"/ready", port}, PeriodSeconds: startupPeriod, FailureThreshold: startupThreshold}
}

func hardened(user int64) SecurityContext {
	return SecurityContext{
		RunAsNonRoot: true, RunAsUser: user, RunAsGroup: sharedGroup,
		ReadOnlyRootFilesystem: true, AllowPrivilegeEscalation: false,
		Capabilities:   Capabilities{Drop: []string{"ALL"}},
		SeccompProfile: SeccompProfile{Type: "RuntimeDefault"},
	}
}

func resources(q gateway.Quantities) Resources {
	memory := Memory(q.Memory)
	return Resources{Requests: Quantities{CPU: CPU(q.CPU), Memory: memory}, Limits: Limits{Memory: memory, bytes: q.Memory}}
}

func volumes(own []agentVolume) []Volume {
	out := []Volume{
		{Name: generatedVolume, EmptyDir: &EmptyDir{Medium: "Memory", SizeLimit: "128Mi"}},
		{Name: adminVolume, EmptyDir: &EmptyDir{Medium: "Memory", SizeLimit: "1Mi"}},
		{Name: procVolume, EmptyDir: &EmptyDir{Medium: "Memory", SizeLimit: "1Mi"}},
		{Name: filesVolume, EmptyDir: &EmptyDir{}},
		{Name: stateVolume, EmptyDir: &EmptyDir{}},
	}
	for _, v := range own {
		out = append(out, v.Volume)
	}
	return out
}

// agentVolume is a volume that only the agent reads, at a path.
type agentVolume struct {
	Volume
	path string
}

// agentVolumes returns what the agent reads besides the volumes that every
// pod has: the token for Vault, the login to the registry, the credentials
// of a file store and, under Compose, the bundle.
func agentVolumes(in Input) []agentVolume {
	var out []agentVolume
	add := func(path string, v Volume) { out = append(out, agentVolume{v, path}) }
	store, k, c := in.Environment.SecretStore.V, in.kubernetes(), in.compose()
	if store.Type.V == "vault" {
		token := TokenProjection{Path: "token", ExpirationSeconds: tokenSeconds}
		if a := store.Auth.V; store.Auth.Set() {
			token.Audience = a.Audience.V
		}
		add(tokenPath, Volume{Name: tokenVolume, Projected: &Projected{Sources: []Projection{{token}}}})
	}
	if c.Layout.Set() {
		dir, _ := layout(in)
		add(bundlePath, Volume{Name: bundleVolume, Machine: dir})
	}
	if k.RegistrySecret.Set() {
		add(registryPath, Volume{Name: registryVolume, Secret: &SecretVolume{
			SecretName: k.RegistrySecret.V, Items: []KeyPath{{".dockerconfigjson", "config.json"}},
		}})
	}
	if c.RegistryAuthFile.Set() {
		add(authFile, Volume{Name: registryVolume, Machine: c.RegistryAuthFile.V})
	}
	if store.Type.V == "file" {
		if in.Compose {
			add(store.PathPrefix.V, Volume{Name: credentialsVolume, Machine: c.CredentialsDirectory.V})
		} else {
			source, _ := k.CredentialsVolume.Node.Plain()
			if m, ok := numbers(source).(map[string]any); ok {
				add(store.PathPrefix.V, Volume{Name: credentialsVolume, Source: m})
			}
		}
	}
	return out
}

// pinned writes an image with its digest.
func pinned(image, digest string) string { return image + "@" + digest }

// unique returns the values in their order, each once.
func unique(values []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
