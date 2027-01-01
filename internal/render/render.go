// Package render turns the resolved model of one time slice into the Envoy
// configuration of a gateway or of one of its bundles (spec 003).
package render

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	hcm "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"google.golang.org/protobuf/proto"

	"github.com/andreaseri/gatewright/internal/bundle"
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
	// the files of a group, @<digest>/<path>, "" for one that was not read, and
	// the content of it and of all that it refers to at their paths there (spec
	// 005, Validator data).
	File func(*resolve.Value) (at string, files map[string][]byte)
	// CA returns the certificates of the file that a value names, as PEM:
	// upstreamTls.ca of an API or tls.ca of a service.
	CA func(model.Value[string]) string
	// From is the instant at which the slice begins. Only the manifest says
	// it: no resource depends on it.
	From time.Time
}

// State holds the files of one slice by their path below envoy/, each with
// its resources sorted by name, and what the manifest says about them.
type State struct {
	Files map[string][]Resource
	// text holds every resource as it stands in its file.
	text map[Resource][]byte
	// data holds the files that configs name by their path below files/.
	data map[string][]byte
	// modules holds by its path the newest definition that uses a module,
	// services the containers by their name, and credentials what the
	// placeholders stand for by their id, without the files.
	modules     map[string]*model.PolicyDefinition
	services    map[string]bundle.Service
	credentials map[string]bundle.Credential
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
// means a bug in gwr, and that nothing may be written.
func Slice(m Model) (*State, error) { return new(slicer).slice(m) }

// group renders what a slice holds of the APIs of one group: its listener,
// its routes and every cluster and secret that they need. It depends on
// nothing else in the slice.
func group(m Model, apis []*resolve.API) (*State, error) {
	for _, a := range apis {
		if problem := faulty(m.Environment, a); problem != "" {
			return nil, fmt.Errorf("internal error: api %s cannot be rendered: %s", apiRef(a), problem)
		}
	}
	b := newBuilder(m)
	routes, slots, chains := b.groupRoutes(apis)
	l := b.groupListener(apis, routes.Name, slots)
	b.selfCheck(l, routes, chains)
	b.add(listenersFile, l)
	b.add(clustersFile, b.groupCluster(apis[0].Group.Path))
	b.add(routesFile(routes.Name), routes)
	for _, a := range apis {
		b.add(clustersFile, b.upstreamCluster(a))
		b.addClientCertificate(upstreamName(a), "upstream/"+a.Group.Path+"/"+a.API.Name, a.API.UpstreamTLS.V)
	}
	return b.finish(nil)
}

// compose adds the public listener and its routes to what the groups have.
func compose(m Model, groups []*State) (*State, error) {
	b := newBuilder(m)
	b.add(listenersFile, b.publicListener(gateway.Port(m.Gateway), gateway.TrustedProxies(m.Gateway)))
	b.add(routesFile(ingressName), b.ingressRoutes(m.APIs))
	return b.finish(groups)
}

// finish checks what was added, writes it as text and puts it together with
// the groups, which have been through this before.
func (b *builder) finish(groups []*State) (*State, error) {
	b.checkClusters(groups)
	for _, file := range slices.Sorted(maps.Keys(b.Files)) {
		for _, r := range b.Files[file] {
			b.checkPlaceholders(file, r)
			b.write(file, r)
		}
	}
	for _, g := range groups {
		b.join(g)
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
		State: State{
			Files: map[string][]Resource{listenersFile: {}, clustersFile: {}}, text: map[Resource][]byte{}, data: map[string][]byte{},
			modules: map[string]*model.PolicyDefinition{}, services: map[string]bundle.Service{}, credentials: map[string]bundle.Credential{},
		},
		gateway:     m.Gateway,
		environment: m.Environment,
		file:        m.File,
		ca:          m.CA,
		outside:     map[string]*core.GrpcService_EnvoyGrpc{},
	}
}

// faulty names the first part of an API that has an error in an environment, ""
// if there is none. Without it, a policy would be left out silently.
func faulty(env *model.Environment, a *resolve.API) string {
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
		if !c.OrderKnown() {
			return "the policies of route " + c.Name() + " are not known"
		}
		if len(directionClashes(c)) > 0 || len(fieldClashes(c)) > 0 {
			return "the policies of route " + c.Name() + " exclude each other"
		}
		for _, i := range c.Instances {
			if i.Adapter == nil || i.Config == nil || i.ConfigFault {
				// The errors of the configuration stop a run before this one.
				return "the policy " + i.ID + " of route " + c.Name() + " has an error"
			}
			if i.Adapter.Name == model.TypeExtProc && i.Definition.WithoutLocal() && !env.Services.V[i.Definition.Implementation.V.Service.V].Set() {
				return "the service of the policy " + i.ID + " of route " + c.Name() + " has no address"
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
	file        func(*resolve.Value) (string, map[string][]byte)
	ca          func(model.Value[string]) string
	// mappers are the same in every listener.
	mappers []*hcm.ResponseMapper
	// outside is how Envoy calls the services outside the pod whose clusters
	// are there, by their names.
	outside map[string]*core.GrpcService_EnvoyGrpc
}

// add adds a resource to a file, after it has checked itself. A second one
// with the same name is left out if it is equal, and an error if it is not.
func (b *builder) add(file string, r Resource) {
	if err := r.ValidateAll(); err != nil {
		b.fail(file, r.GetName(), "breaks a rule of Envoy's API at "+fieldOf(err))
	}
	b.put(file, r)
}

// put adds a resource that has checked itself.
func (b *builder) put(file string, r Resource) {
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

// join adds what a group of the slice has.
func (b *builder) join(g *State) {
	for _, file := range slices.Sorted(maps.Keys(g.Files)) {
		for _, r := range g.Files[file] {
			b.put(file, r)
		}
	}
	maps.Copy(b.text, g.text)
	b.need(g)
}

// need adds what the resources of a state need besides them.
func (b *builder) need(g *State) {
	for _, path := range slices.Sorted(maps.Keys(g.data)) {
		record(b, b.data, path, g.data[path], "files have the path")
	}
	for _, d := range g.modules {
		b.module(d)
	}
	for _, name := range slices.Sorted(maps.Keys(g.services)) {
		record(b, b.services, name, g.services[name], "containers have the name")
	}
	for _, id := range slices.Sorted(maps.Keys(g.credentials)) {
		record(b, b.credentials, id, g.credentials[id], "credentials have the id")
	}
}

// fail records an error that only a bug in gwr can cause.
func (b *builder) fail(file, name, problem string) {
	if b.err == nil {
		b.err = fmt.Errorf("internal error: envoy/%s: resource %s %s", file, name, problem)
	}
}

// record adds what the manifest says about something that has a key. Another
// value for the same key is an error: the last one must not win silently.
func record[T any](b *builder, to map[string]T, key string, v T, what string) {
	if other, ok := to[key]; ok && !reflect.DeepEqual(other, v) && b.err == nil {
		b.err = fmt.Errorf("internal error: two %s %s", what, key)
	}
	to[key] = v
}
