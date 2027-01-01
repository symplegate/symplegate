package workload

import (
	"fmt"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// composeFile is the format compose: the containers of the pod for one
// machine (spec 016, Docker Compose).
type composeFile struct {
	Name     string  `yaml:"name"`
	Services mapping `yaml:"services"`
	Networks mapping `yaml:"networks,omitempty"`
	Volumes  mapping `yaml:"volumes"`
}

// composeService is a service of the file.
type composeService struct {
	Image        string            `yaml:"image"`
	User         string            `yaml:"user"`
	Entrypoint   []string          `yaml:"entrypoint,omitempty"`
	Command      []string          `yaml:"command,omitempty"`
	NetworkMode  string            `yaml:"network_mode,omitempty"`
	ReadOnly     bool              `yaml:"read_only"`
	CapDrop      []string          `yaml:"cap_drop"`
	CapAdd       []string          `yaml:"cap_add,omitempty"`
	SecurityOpt  []string          `yaml:"security_opt"`
	Restart      string            `yaml:"restart"`
	MemLimit     string            `yaml:"mem_limit,omitempty"`
	MemswapLimit string            `yaml:"memswap_limit,omitempty"`
	Environment  map[string]string `yaml:"environment,omitempty"`
	EnvFile      []envFile         `yaml:"env_file,omitempty"`
	Networks     []string          `yaml:"networks,omitempty"`
	Ports        []string          `yaml:"ports,omitempty"`
	ExtraHosts   []string          `yaml:"extra_hosts,omitempty"`
	Volumes      []composeMount    `yaml:"volumes"`
	HealthCheck  *healthCheck      `yaml:"healthcheck,omitempty"`
	DependsOn    mapping           `yaml:"depends_on,omitempty"`
}

// envFile is a file with variables. The format raw passes a value on as it
// is written: the default one replaces $NAME in it.
type envFile struct {
	Path   string `yaml:"path"`
	Format string `yaml:"format"`
}

// composeMount is a mount in the long form of Compose, in which a path may
// hold a colon.
type composeMount struct {
	Type     string    `yaml:"type"`
	Source   string    `yaml:"source"`
	Target   string    `yaml:"target"`
	ReadOnly bool      `yaml:"read_only,omitempty"`
	Bind     *bindPath `yaml:"bind,omitempty"`
}

// bindPath stops Compose when the path is missing. Otherwise Docker would
// create an empty directory there, which belongs to root.
type bindPath struct {
	CreateHostPath bool `yaml:"create_host_path"`
}

// healthCheck holds the timing only: the image says what to run.
type healthCheck struct {
	Interval      string `yaml:"interval"`
	Timeout       string `yaml:"timeout"`
	Retries       int    `yaml:"retries"`
	StartPeriod   string `yaml:"start_period"`
	StartInterval string `yaml:"start_interval"`
}

type dependency struct {
	Condition string `yaml:"condition"`
}

type composeNetwork struct {
	Internal   bool              `yaml:"internal"`
	DriverOpts map[string]string `yaml:"driver_opts"`
}

// composeVolume is a named volume, on the disk without options.
type composeVolume struct {
	DriverOpts *tmpfsOptions `yaml:"driver_opts,omitempty"`
}

type tmpfsOptions struct {
	Type   string `yaml:"type"`
	Device string `yaml:"device"`
	O      string `yaml:"o"`
}

// mapping is a map of YAML that keeps its order.
type mapping []entry

type entry struct {
	key   string
	value any
}

// MarshalYAML implements yaml.Marshaler.
func (m mapping) MarshalYAML() (any, error) {
	out := &yaml.Node{Kind: yaml.MappingNode}
	for _, e := range m {
		var key, value yaml.Node
		if err := key.Encode(e.key); err != nil {
			return nil, err
		}
		if err := value.Encode(e.value); err != nil {
			return nil, err
		}
		out.Content = append(out.Content, &key, &value)
	}
	return out, nil
}

const (
	// ownerService prepares volumes for their users and ends.
	ownerService   = "spg-volumes"
	serviceNetwork = "spg-services"

	// machineOnly is where the ports are published: a listener without TLS
	// must not face a network by default.
	machineOnly = "127.0.0.1:"
)

// memoryOwners are the owner and the mode of the volumes in memory. In a pod
// the kubelet gives them to group 101; here the mount options do.
var memoryOwners = map[string]string{
	generatedVolume: fmt.Sprintf("uid=%d,gid=%d,mode=0750", agentUser, sharedGroup),
	adminVolume:     fmt.Sprintf("uid=%d,gid=%d,mode=0750", envoyUser, sharedGroup),
	procVolume:      fmt.Sprintf("gid=%d,mode=1770", sharedGroup),
}

// layout returns the directory of the machine that holds the layout of the
// bundle, and the name of the layout in it (spec 016, The bundle from a
// directory). The directory above is mounted, because a new bundle replaces
// the layout itself.
func layout(in Input) (dir, name string) {
	path := in.compose().Layout.V
	if in.Gateway.HasBundle {
		return path, in.Gateway.BundleName
	}
	i := strings.LastIndex(path, "/")
	switch dir, name = path[:max(i, 0)], path[i+1:]; {
	case i < 0:
		dir = "."
	case dir == "" || strings.HasSuffix(dir, ":"): // a root, also that of a drive such as C:/
		dir += "/"
	}
	return dir, name
}

// compose arranges the containers of the pod for Docker Compose. Compose
// replaces $NAME and turns $$ into $ in every value, as Kubernetes does in
// variables, so whatever may hold a $ is escaped.
func (w *Workload) compose() composeFile {
	out := composeFile{Name: w.Name}
	owned := dependency{"service_completed_successfully"}
	ready := dependency{"service_healthy"}

	last := len(w.InitContainers) - 1
	owner := w.composeService(Container{Image: w.Envoy.Image, VolumeMounts: []VolumeMount{
		{Name: filesVolume, MountPath: filesPath}, {Name: stateVolume, MountPath: statePath}, {Name: procVolume, MountPath: procPath},
	}})
	owner.Entrypoint = []string{"/bin/sh", "-c"}
	owner.Command = []string{fmt.Sprintf("chown %d:%d %s %s && %s", agentUser, sharedGroup, filesPath, statePath, socketOwners(w.InitContainers[:last]))}
	owner.NetworkMode, owner.CapAdd, owner.Restart = "none", []string{"CHOWN"}, "no"
	out.Services = append(out.Services, entry{ownerService, owner})

	agentNeeds := mapping{{ownerService, owned}}
	for _, c := range w.InitContainers[:last] {
		s := w.composeService(c)
		s.Networks = []string{serviceNetwork}
		s.HealthCheck = timing()
		s.DependsOn = mapping{{ownerService, owned}}
		out.Services = append(out.Services, entry{c.Name, s})
		agentNeeds = append(agentNeeds, entry{c.Name, ready})
	}
	if last > 0 {
		// Even in an internal network, Docker on Linux gives the machine an
		// address, at which a container reaches every port that the machine
		// opens to all. The mode isolated leaves this address out.
		out.Networks = mapping{{serviceNetwork, composeNetwork{true, map[string]string{
			"com.docker.network.bridge.gateway_mode_ipv4": "isolated", "com.docker.network.bridge.gateway_mode_ipv6": "isolated",
		}}}}
	}

	agent := w.composeService(w.InitContainers[last])
	if w.envFile != "" {
		agent.EnvFile = []envFile{{escape(w.envFile), "raw"}}
	}
	agent.Ports = []string{published(agentPort)}
	agent.HealthCheck = timing()
	agent.DependsOn = agentNeeds
	out.Services = append(out.Services, entry{agentContainer, agent})

	envoy := w.composeService(w.Envoy)
	envoy.Command = w.Envoy.Args
	envoy.Ports = []string{published(w.Port)}
	envoy.ExtraHosts = []string{"host.docker.internal:host-gateway"}
	envoy.DependsOn = mapping{{agentContainer, ready}}
	out.Services = append(out.Services, entry{envoyContainer, envoy})

	for _, v := range w.Volumes {
		if v.EmptyDir == nil {
			continue
		}
		var volume composeVolume
		if v.EmptyDir.Medium != "" {
			volume.DriverOpts = &tmpfsOptions{"tmpfs", "tmpfs", "size=" + composeSize(v.EmptyDir.SizeLimit) + "," + memoryOwners[v.Name]}
		}
		out.Volumes = append(out.Volumes, entry{v.Name, volume})
	}
	return out
}

// socketOwners is a command that gives each socket to the user of its service
// and removes those of other services. The volume with the sockets outlives a
// new list of services, which numbers the users anew, because the agent and
// Envoy keep it mounted. Only its user can remove a socket there, and a
// service has to at its start.
func socketOwners(services []Container) string {
	var b strings.Builder
	b.WriteString("find " + procPath + " -type s \\( ")
	for _, c := range services {
		// SPG_PROC_SERVICE, with the name of the service, comes first.
		fmt.Fprintf(&b, "-name %s.sock -exec chown -h %d {} + -o ", c.Env[0].Value, c.SecurityContext.RunAsUser)
	}
	b.WriteString("-delete \\)")
	return b.String()
}

// composeService holds what every container has: image, user, hardening,
// memory, variables and mounts.
func (w *Workload) composeService(c Container) composeService {
	out := composeService{
		Image: c.Image, User: fmt.Sprintf("%d:%d", c.SecurityContext.RunAsUser, c.SecurityContext.RunAsGroup),
		ReadOnly: true, CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges:true"},
		Restart: "unless-stopped",
	}
	if bytes := c.Resources.Limits.bytes; bytes > 0 {
		out.MemLimit = composeMemory(bytes)
		out.MemswapLimit = out.MemLimit // no swap
	}
	if len(c.Env) > 0 {
		out.Environment = map[string]string{}
		for _, v := range c.Env {
			out.Environment[v.Name] = v.Value
		}
	}
	machine := map[string]string{}
	for _, v := range w.Volumes {
		if v.Machine != "" {
			machine[v.Name] = v.Machine
		}
	}
	for _, m := range c.VolumeMounts {
		mount := composeMount{Type: "volume", Source: m.Name, Target: escape(m.MountPath), ReadOnly: m.ReadOnly}
		if path, ok := machine[m.Name]; ok {
			mount.Type, mount.Source, mount.Bind = "bind", escape(path), &bindPath{}
		}
		out.Volumes = append(out.Volumes, mount)
	}
	return out
}

func published(port int) string {
	p := strconv.Itoa(port)
	return machineOnly + p + ":" + p
}

// timing is that of the startup probes, and of a check every 30 seconds
// after the start.
func timing() *healthCheck {
	return &healthCheck{
		Interval: "30s", Timeout: "5s", Retries: 3,
		StartPeriod:   strconv.Itoa(startupThreshold*startupPeriod/60) + "m",
		StartInterval: strconv.Itoa(startupPeriod) + "s",
	}
}

// composeMemory writes a number of bytes in the largest unit of Compose that
// holds it exactly.
func composeMemory(bytes int64) string {
	for _, u := range []struct {
		suffix string
		shift  uint
	}{{"g", 30}, {"m", 20}, {"k", 10}} {
		if bytes%(1<<u.shift) == 0 {
			return strconv.FormatInt(bytes>>u.shift, 10) + u.suffix
		}
	}
	return strconv.FormatInt(bytes, 10) + "b"
}

// composeSize writes the size of a volume of the pod, such as 128Mi, in the
// form that tmpfs takes.
func composeSize(quantity string) string {
	return strings.ToLower(strings.TrimSuffix(quantity, "i"))
}
