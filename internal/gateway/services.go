package gateway

import (
	"maps"
	"math"
	"slices"

	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
)

// The defaults of spec 011, Memory and CPU: CPU in thousandths of a CPU,
// memory in bytes.
const (
	envoyCPU    = 1000
	envoyMemory = 512 * mebi
	agentCPU    = 100
	agentMemory = 320 * mebi
	serviceCPU  = 250
	// serviceMemory gives a budget of 128 MiB.
	serviceMemory = 512 * mebi
	// envoyOwnMemory is the least that Envoy needs itself, next to the
	// budgets (GATEWAY_ENVOY_MEMORY).
	envoyOwnMemory = 256 * mebi
)

// Services returns the names of the local services that run in the pods of a
// bundle, sorted: the service of every definition with local that the
// policyContainers of the merged gateway name, in any version, or of every
// one without the field (spec 011, Several bundles). A service that is not
// known because of a finding is not among them.
func Services(ix *index.Index, g *model.Gateway) []string {
	if g.PolicyContainers.Unknown {
		return nil
	}
	names := map[string]bool{}
	for _, item := range g.PolicyContainers.V {
		names[item.V] = true
	}
	services := map[string]bool{}
	for name, versions := range ix.Definitions {
		if g.PolicyContainers.Node != nil && !names[name] {
			continue
		}
		for _, d := range versions {
			if s, ok := Service(d); ok {
				services[s] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(services))
}

// Service returns the name of the local service of a definition, false if it
// has none or it is not known.
func Service(d *model.PolicyDefinition) (string, bool) {
	i := d.Implementation
	return i.V.Service.V, i.Set() && i.V.Local.Set() && i.V.Service.Set()
}

// AllServices returns the names of the local services of every definition,
// and whether these are all: no definition is left out, and none has a
// service or a local block that is not known.
func AllServices(ix *index.Index) (map[string]bool, bool) {
	services, all := map[string]bool{}, !ix.DefinitionLeftOut()
	for _, versions := range ix.Definitions {
		for _, d := range versions {
			if s, ok := Service(d); ok {
				services[s] = true
			}
			all = all && !ServiceUnknown(d)
		}
	}
	return services, all
}

// ExternalServices returns the names of the services that run outside the pods,
// which are those of the definitions without a local block, and whether these
// are all: no definition is left out, and an error leaves open of none whether
// it has such a service, or which one.
func ExternalServices(ix *index.Index) (map[string]bool, bool) {
	services, all := map[string]bool{}, !ix.DefinitionLeftOut()
	for _, versions := range ix.Definitions {
		for _, d := range versions {
			i := d.Implementation.V
			switch {
			case LocalUnknown(d):
				all = false
			case !d.WithoutLocal():
			case i.Service.Set():
				services[i.Service.V] = true
			case i.Service.Unknown || i.Type.V != model.TypeEnvoy && i.Type.V != model.TypeWasm:
				all = false // its service is not known or missing
			}
		}
	}
	return services, all
}

// LocalUnknown reports whether a SCHEMA finding leaves open whether a
// definition has a local block.
func LocalUnknown(d *model.PolicyDefinition) bool {
	return d.Implementation.Unknown || d.Implementation.V.Local.Unknown
}

// ServiceUnknown reports whether a SCHEMA finding leaves open whether a
// definition has a local service, or which one.
func ServiceUnknown(d *model.PolicyDefinition) bool {
	_, ok := Service(d)
	return LocalUnknown(d) || d.Implementation.V.Local.Node != nil && !ok
}

// MinimumEnvoyMemory returns the least memory in bytes that Envoy needs in
// the pods of a bundle: its own and the budgets of the local services (spec
// 011, Memory and CPU). A service whose memory is not known is not counted,
// so the result is never too large.
func MinimumEnvoyMemory(ix *index.Index, g *model.Gateway) int64 {
	return add(envoyOwnMemory, budgets(ix, g))
}

// budgets returns the sum of the budgets of the local services of a bundle,
// without those whose memory is not known.
func budgets(ix *index.Index, g *model.Gateway) int64 {
	sum := int64(0)
	stated := statedResources(ix)
	for _, s := range Services(ix, g) {
		memory, _ := stated.of(g, s, memoryQuantity)
		sum = add(sum, memory/4)
	}
	return sum
}

func add(a, b int64) int64 {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

// Quantities are the CPU of a container in thousandths of a CPU and its
// memory in bytes.
type Quantities struct{ CPU, Memory int64 }

// EnvoyResources returns the CPU and memory of Envoy in the pods of a bundle:
// those of the gateway, else 1 CPU and 512 MiB plus the budgets of the local
// services (spec 011, Memory and CPU). The values must be known.
func EnvoyResources(ix *index.Index, g *model.Gateway) Quantities {
	out := Quantities{envoyCPU, add(envoyMemory, budgets(ix, g))}
	if r := g.Resources.V; r != nil {
		out = own(r.Envoy.V, out)
	}
	return out
}

// AgentResources returns the CPU and memory of the agent: those of the
// gateway, else 100m and 320 MiB.
func AgentResources(g *model.Gateway) Quantities {
	out := Quantities{agentCPU, agentMemory}
	if r := g.Resources.V; r != nil {
		out = own(r.Agent.V, out)
	}
	return out
}

// own returns the values that resources state, and the defaults for the
// others.
func own(r *model.Resources, defaults Quantities) Quantities {
	if r == nil {
		return defaults
	}
	if r.CPU.Node != nil {
		defaults.CPU, _ = Millicores(r.CPU.V)
	}
	if r.Memory.Node != nil {
		defaults.Memory, _ = Bytes(r.Memory.V)
	}
	return defaults
}

// ServiceResources returns the CPU and memory of a local service in the pods
// of a gateway. Each comes from the gateway, else is the largest that a
// definition with the service states, else the default. The values must be
// known.
func ServiceResources(ix *index.Index, g *model.Gateway, service string) Quantities {
	stated := statedResources(ix)
	cpu, _ := stated.of(g, service, cpuQuantity)
	memory, _ := stated.of(g, service, memoryQuantity)
	return Quantities{cpu, memory}
}

// resource is one of the two quantities of a container.
type resource struct {
	field    func(*model.Resources) model.Value[any]
	parse    func(any) (int64, bool)
	fallback int64
}

var (
	cpuQuantity    = resource{func(r *model.Resources) model.Value[any] { return r.CPU }, Millicores, serviceCPU}
	memoryQuantity = resource{func(r *model.Resources) model.Value[any] { return r.Memory }, Bytes, serviceMemory}
)

// definitionResources is what the definitions say about the resources of
// their local services.
type definitionResources struct {
	// stated holds the resources of every definition with a service.
	stated map[string][]model.Value[*model.Resources]
	// all is true if every service of every definition is known.
	all bool
}

func statedResources(ix *index.Index) definitionResources {
	out := definitionResources{stated: map[string][]model.Value[*model.Resources]{}}
	for _, versions := range ix.Definitions {
		for _, d := range versions {
			if s, ok := Service(d); ok {
				out.stated[s] = append(out.stated[s], d.Implementation.V.Local.V.Resources)
			}
		}
	}
	_, out.all = AllServices(ix)
	return out
}

// of returns a quantity of a local service: that of the gateway, else the
// largest that a definition with the service states, else the default. It
// returns false if a finding leaves it open, with the least that it can be.
func (d definitionResources) of(g *model.Gateway, name string, q resource) (int64, bool) {
	services := g.Resources.V.Services
	own := services.V[name]
	if g.Resources.Unknown || services.Unknown || own.Unknown {
		return 0, false
	}
	if own.V != nil {
		switch v := q.field(own.V); {
		case v.Unknown:
			return 0, false
		case v.Node != nil:
			n, _ := q.parse(v.V)
			return n, true
		}
	}
	largest := int64(0)
	for _, r := range d.stated[name] {
		v := model.Value[any]{Unknown: r.Unknown}
		if r.V != nil {
			v = q.field(r.V)
			v.Unknown = v.Unknown || r.Unknown
		}
		if v.Unknown {
			return 0, false
		}
		n, _ := q.parse(v.V)
		largest = max(largest, n)
	}
	if largest == 0 && d.all { // one that is not known might state less than the default
		return q.fallback, true
	}
	return largest, d.all
}

// Budget returns how many bytes of bodies a local service of a gateway may
// hold at the same time: a quarter of its memory (spec 003, Request bodies).
// It returns false if a finding leaves that open.
func Budget(ix *index.Index, g *model.Gateway, service string) (int64, bool) {
	memory, known := statedResources(ix).of(g, service, memoryQuantity)
	return memory / 4, known
}
