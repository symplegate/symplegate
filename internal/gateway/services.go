package gateway

import (
	"maps"
	"math"
	"slices"

	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
)

// The defaults of spec 011, Memory and CPU.
const (
	serviceMemory = 512 * mebi
	// envoyMemory is what Envoy needs itself, next to the budgets.
	envoyMemory = 256 * mebi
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
		if item.Set() {
			names[item.V] = true
		}
	}
	services := map[string]bool{}
	for name, versions := range ix.Definitions {
		if g.PolicyContainers.Node != nil && !names[name] {
			continue
		}
		for _, d := range versions {
			if s, ok := service(d); ok {
				services[s] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(services))
}

// service returns the name of the local service of a definition, false if it
// has none or it is not known.
func service(d *model.PolicyDefinition) (string, bool) {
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
			if s, ok := service(d); ok {
				services[s] = true
			} else if LocalUnknown(d) || d.Implementation.V.Local.Set() {
				all = false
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

// MinimumEnvoyMemory returns the least memory in bytes that Envoy needs in
// the pods of a bundle: its own and the budgets of the local services (spec
// 011, Memory and CPU). A service whose memory is not known is not counted,
// so the result is never too large.
func MinimumEnvoyMemory(ix *index.Index, g *model.Gateway) int64 {
	sum := int64(envoyMemory)
	for _, s := range Services(ix, g) {
		if m, ok := memory(ix, g, s); ok {
			sum = add(sum, m/4)
		}
	}
	return sum
}

func add(a, b int64) int64 {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

// memory returns the memory of a local service in bytes: that of the
// gateway, else the largest that a definition with the service states, else
// the default. It returns false if a finding leaves it open.
func memory(ix *index.Index, g *model.Gateway, name string) (int64, bool) {
	services := g.Resources.V.Services
	own := services.V[name]
	switch {
	case g.Resources.Unknown, services.Unknown, own.Unknown:
		return 0, false
	case own.Node != nil && own.V.Memory.Unknown:
		return 0, false
	case own.Node != nil && own.V.Memory.Node != nil:
		return Bytes(own.V.Memory.V)
	}
	largest := int64(0)
	for _, versions := range ix.Definitions {
		for _, d := range versions {
			if s, ok := service(d); !ok || s != name {
				continue
			}
			r := d.Implementation.V.Local.V.Resources
			switch {
			case r.Unknown || r.V.Memory.Unknown:
				return 0, false
			case r.V.Memory.Node != nil:
				m, _ := Bytes(r.V.Memory.V)
				largest = max(largest, m)
			}
		}
	}
	if largest > 0 {
		return largest, true
	}
	// A definition that is not known might state less than the default.
	_, all := AllServices(ix)
	return serviceMemory, all
}
