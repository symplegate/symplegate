// Package render turns the resolved model of one time slice into the Envoy
// configuration of a gateway or of one of its bundles (spec 003).
package render

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	hcm "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"google.golang.org/protobuf/proto"

	"github.com/andreaseri/gatewright/internal/gateway"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// The files of every slice, below envoy/. A group with APIs has a route file
// of its own next to that of the public listener.
const (
	listenersFile = "lds.yaml"
	clustersFile  = "cds.yaml"
)

func routesFile(name string) string { return "rds/" + name + ".yaml" }

// secretsFile is the file for the client certificate of a cluster.
func secretsFile(cluster string) string { return "sds/" + cluster + ".yaml" }

// Model is what one slice of a bundle is rendered from.
type Model struct {
	// Gateway is merged for the environment and the bundle.
	Gateway *model.Gateway
	// Environment is the one the gateway stands in.
	Environment *model.Environment
	// APIs are those that the bundle contains, resolved for the slice and
	// sorted by group path and name.
	APIs []*resolve.API
	// File returns where the file that a value of a config names lies below
	// the files of a group, @<digest>/<path> (spec 005, Validator data), "" for
	// one that was not read.
	File func(*resolve.Value) string
	// CA returns the certificates of the file that upstreamTls.ca of an API
	// names, as PEM.
	CA func(*model.API) string
}

// State holds the files of one slice by their path below envoy/, each with
// its resources sorted by name.
type State struct {
	Files map[string][]Resource
}

// Resource is an Envoy message with a name that can check itself.
type Resource interface {
	message
	GetName() string
}

type message interface {
	proto.Message
	ValidateAll() error
}

// Slice renders one slice. The result depends on nothing but m. An error
// means that nothing may be written: a bug in gwr, or a part of an API that
// is not implemented yet.
func Slice(m Model) (*State, error) {
	for _, a := range m.APIs {
		if missing := unsupported(a); missing != "" {
			return nil, fmt.Errorf("api %s cannot be rendered yet: %s", apiRef(a), missing)
		}
	}
	b := newBuilder(m)
	b.add(listenersFile, b.publicListener(gateway.Port(m.Gateway), gateway.TrustedProxies(m.Gateway)))
	b.add(routesFile(ingressName), ingressRoutes(m.APIs))
	for _, apis := range byGroup(m.APIs) {
		routes, slots, chains := b.groupRoutes(apis)
		l := b.groupListener(apis, routes.Name, slots)
		b.selfCheck(l, routes, chains)
		b.add(listenersFile, l)
		b.add(clustersFile, b.groupCluster(apis[0].Group.Path))
		b.add(routesFile(routes.Name), routes)
		for _, a := range apis {
			b.add(clustersFile, b.upstreamCluster(a))
			if secret := b.clientCertificate(a); secret != nil {
				b.add(secretsFile(secret.Name), secret)
			}
		}
	}
	b.checkClusters()
	for _, file := range slices.Sorted(maps.Keys(b.Files)) {
		for _, r := range b.Files[file] {
			b.checkPlaceholders(file, r)
		}
	}
	if b.err != nil {
		return nil, b.err
	}
	for _, rs := range b.Files {
		slices.SortFunc(rs, func(x, y Resource) int { return cmp.Compare(x.GetName(), y.GetName()) })
	}
	return &b.State, nil
}

func newBuilder(m Model) *builder {
	return &builder{
		State:       State{Files: map[string][]Resource{listenersFile: {}, clustersFile: {}}},
		gateway:     m.Gateway,
		environment: m.Environment,
		file:        m.File,
		ca:          m.CA,
	}
}

// unsupported names the first part of an API that no code turns into Envoy
// configuration yet, "" if there is none. Without it, a policy would be left
// out silently.
func unsupported(a *resolve.API) string {
	switch {
	case a.Gone:
		return "it is after its sunset"
	case a.API.Lifecycle.Node != nil:
		return "it has a lifecycle"
	}
	for _, p := range a.Plans {
		if p.Limit == nil {
			return "the plan " + p.Name + " has an error"
		}
	}
	for _, c := range a.Contracts {
		if c.Limit == nil {
			return "the contract of " + c.Client.V + " has an error"
		}
	}
	for _, c := range a.Chains {
		if len(orderClashes(c)) > 0 || len(fieldClashes(c)) > 0 {
			return "the policies of route " + c.Name() + " exclude each other"
		}
		for _, i := range c.Instances {
			if i.Adapter == nil || i.Config == nil {
				// The errors of the configuration stop a run before this one.
				return "the policy " + i.ID + " of route " + c.Name() + " has an error"
			}
		}
	}
	return ""
}

// byGroup splits APIs that are sorted by group.
func byGroup(apis []*resolve.API) [][]*resolve.API {
	var out [][]*resolve.API
	for i, a := range apis {
		if i == 0 || a.Group.Path != apis[i-1].Group.Path {
			out = append(out, nil)
		}
		out[len(out)-1] = append(out[len(out)-1], a)
	}
	return out
}

// builder collects the resources of a slice and the first error.
type builder struct {
	State
	err         error
	gateway     *model.Gateway
	environment *model.Environment
	file        func(*resolve.Value) string
	ca          func(*model.API) string
	// credentials holds, by the id of every placeholder that was written, the
	// path or the client it stands for.
	credentials map[string]string
	// mappers are the same in every listener.
	mappers []*hcm.ResponseMapper
}

// add adds a resource to a file, after it has checked itself. A second one
// with the same name is left out if it is equal, and an error if it is not.
func (b *builder) add(file string, r Resource) {
	if err := r.ValidateAll(); err != nil {
		b.fail(file, r.GetName(), "breaks a rule of Envoy's API at "+fieldOf(err))
	}
	for _, other := range b.Files[file] {
		if other.GetName() != r.GetName() {
			continue
		}
		if !proto.Equal(other, r) {
			b.fail(file, r.GetName(), "occurs twice with different content")
		}
		return
	}
	b.Files[file] = append(b.Files[file], r)
}

// fail records an error that only a bug in gwr can cause.
func (b *builder) fail(file, name, problem string) {
	if b.err == nil {
		b.err = fmt.Errorf("internal error: envoy/%s: resource %s %s", file, name, problem)
	}
}
