package render

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	rbacconfig "github.com/envoyproxy/go-control-plane/envoy/config/rbac/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	buffer "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/buffer/v3"
	filterchain "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/filter_chain/v3"
	ratelimit "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/local_ratelimit/v3"
	rbac "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/rbac/v3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// config reads a merged configuration.
func config(t *testing.T, text string) *resolve.Value {
	t.Helper()
	docs, problems := source.Parse("config", []byte(text))
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	var read func(n *source.Node) *resolve.Value
	read = func(n *source.Node) *resolve.Value {
		v := &resolve.Value{Written: resolve.Written{Node: n}, Props: map[string]*resolve.Value{}}
		switch n.Kind {
		case source.Mapping:
			for i := 0; i < len(n.Content); i += 2 {
				v.Props[n.Content[i].Value] = read(n.Content[i+1])
			}
		case source.Sequence:
			for _, item := range n.Content {
				v.Items = append(v.Items, read(item))
			}
		}
		return v
	}
	return read(docs[0].Root)
}

// policies returns the instances of a chain: "<id> <filter> <config>", in the
// same order in both directions of Envoy.
func policies(t *testing.T, name string, texts ...string) *resolve.Chain {
	t.Helper()
	c := &resolve.Chain{Key: resolve.RouteKey{Default: true}}
	if name != "" {
		c = &resolve.Chain{Route: &model.Route{RoutePath: value(name)}}
	}
	for _, text := range texts {
		parts := strings.SplitN(text, " ", 3)
		if !strings.HasPrefix(parts[1], "gwr.") {
			parts[1] = "envoy.filters.http." + parts[1]
		}
		if definitions[parts[1]] == nil {
			definitions[parts[1]] = &model.PolicyDefinition{}
		}
		adapter := schema.AdapterOf(model.TypeEnvoy, parts[1])
		i := &resolve.Instance{ID: parts[0], Definition: definitions[parts[1]], Adapter: adapter, Directions: adapter.Directions, Config: config(t, parts[2])}
		c.Instances = append(c.Instances, i)
		if slices.Contains(i.Directions, model.Request) {
			c.Request = append(c.Request, i)
		}
		if slices.Contains(i.Directions, model.Response) {
			c.Response = append([]*resolve.Instance{i}, c.Response...)
		}
	}
	return c
}

var definitions = map[string]*model.PolicyDefinition{}

// The routes state what differs from the default route, and nothing else.
func TestFill(t *testing.T) {
	a := api(func(a *resolve.API) {
		limit := "limit local_ratelimit { requests: 100, per: 1m }"
		size := "size buffer { maxRequestBytes: 10 }"
		a.Chains = []*resolve.Chain{
			policies(t, "/same", "limit local_ratelimit { requests: 100, per: 60s, burst: 100 }", size),
			policies(t, "/stricter", "limit local_ratelimit { requests: 50, per: 1m }", size),
			policies(t, "/without", limit),
			policies(t, "/more", limit, "ip rbac { deny: [10.0.0.0/8] }", size),
			policies(t, "", limit, size),
		}
	})
	b := testBuilder()
	rc, slots, want := b.groupRoutes([]*resolve.API{a})
	b.selfCheck(b.groupListener([]*resolve.API{a}, rc.Name, slots), rc, want)
	if b.err != nil || rc.Name != "g" || slots != 32 {
		t.Fatalf("%v, routes %s with %d slots", b.err, rc.Name, slots)
	}
	state := func(configs map[string]*anypb.Any) string {
		var out []string
		for name, config := range configs {
			filters, off, ok := filtersOf(config)
			switch {
			case !ok || !off && len(filters) != 1:
				t.Errorf("%s holds %v", name, config)
			case off:
				out = append(out, name+" off")
			default:
				out = append(out, name+" "+filters[0].Name)
			}
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	host := rc.VirtualHosts[0]
	got := []string{state(host.TypedPerFilterConfig)}
	for _, r := range host.Routes {
		got = append(got, r.Name+": "+state(r.TypedPerFilterConfig))
	}
	if expected := []string{
		"slot-01 limit, slot-03 size",
		": ",
		"g:a /same: ",
		"g:a /stricter: slot-01 limit",
		"g:a /without: slot-03 off",
		"g:a /more: slot-02 ip",
		"g:a default: ",
	}; !slices.Equal(got, expected) {
		t.Errorf("got  %q\nwant %q", got, expected)
	}
}

// The limit of the clients stands at the virtual host, also if only other
// routes than the default one have it, so that a client has one quota.
func TestFillContractLimit(t *testing.T) {
	const (
		limit = "clients gwr.contract_rate_limit {}"
		cors  = "cors cors { allowOrigins: [https://a.example.com] }"
	)
	a := api(func(a *resolve.API) {
		a.Chains = []*resolve.Chain{policies(t, "/a", cors, limit), policies(t, "/b", limit), policies(t, "/c", cors), policies(t, "", cors)}
	})
	b := testBuilder()
	rc, slots, want := b.groupRoutes([]*resolve.API{a})
	b.selfCheck(b.groupListener([]*resolve.API{a}, rc.Name, slots), rc, want)
	if b.err != nil {
		t.Fatal(b.err)
	}
	host := rc.VirtualHosts[0]
	if filters, _, _ := filtersOf(host.TypedPerFilterConfig["slot-02"]); len(filters) != 1 || filters[0].Name != "clients" {
		t.Errorf("the virtual host has %v in slot-02", filters)
	}
	off := map[string]bool{}
	for _, r := range host.Routes {
		config := r.TypedPerFilterConfig["slot-02"]
		_, disabled, ok := filtersOf(config)
		if off[r.Name] = disabled; !ok || !disabled && config != nil {
			t.Errorf("route %q states a limit of its own", r.Name)
		}
	}
	if expected := map[string]bool{
		"": true, "g:a /a": false, "g:a /b": false, "g:a /c": true, "g:a default": true,
		"g:a /a preflight": false, "g:a /b preflight": false, "g:a /c preflight": true, "g:a default preflight": true,
	}; !maps.Equal(off, expected) {
		t.Errorf("disabled: got %v, want %v", off, expected)
	}
}

// Envoy keeps two counters per contract if that is more than 1024, and a
// client that a preview does not know has no bucket of its own.
func TestContractLimit(t *testing.T) {
	overrides := func(text string) model.Value[any] {
		docs, _ := source.Parse("overrides", []byte(text))
		return model.Value[any]{Node: docs[0].Root}
	}
	limit := &resolve.Limit{Value: config(t, "{ requests: 5, per: 1m }")}
	for contracts, want := range map[int]uint32{0: 1024, 512: 1024, 513: 1026} {
		a := api(func(a *resolve.API) {
			for i := range contracts {
				a.Contracts = append(a.Contracts, &resolve.Contract{Contract: &model.Contract{Plan: value("p"), Overrides: overrides("{ requests: 5 }")}, ClientKnown: i == 1, ClientID: "x", Limit: limit})
			}
		})
		b := &builder{}
		m := buildContractLimit(input{api: a, pack: func(m message) *anypb.Any { return b.pack("", "", m) }}).(*ratelimit.LocalRateLimit)
		if m.MaxDynamicDescriptors.Value != want || len(m.Descriptors) != min(contracts, 1) || b.err != nil {
			t.Errorf("%d contracts: %d counters and %d buckets, %v", contracts, m.MaxDynamicDescriptors.Value, len(m.Descriptors), b.err)
		}
	}
}

// The self-check finds every way in which Envoy would run something else.
func TestSelfCheck(t *testing.T) {
	off := func(b *builder) *anypb.Any { return b.pack("f", "r", &route.FilterConfig{Disabled: true}) }
	slot := func(b *builder, filters ...*core.TypedExtensionConfig) *anypb.Any {
		return b.pack("f", "r", &filterchain.FilterChainConfigPerRoute{FilterChain: &filterchain.FilterChain{Filters: filters}})
	}
	filter := func(b *builder, name string, bytes int) *core.TypedExtensionConfig {
		return &core.TypedExtensionConfig{Name: name, TypedConfig: b.pack("f", "r", buildBuffer(input{config: config(t, "{ maxRequestBytes: "+strings.Repeat("1", bytes)+" }")}))}
	}
	const problem = "internal error: envoy/rds/g.yaml: resource g does not run the policies of the route g:a /x of g---a as resolved"
	for name, c := range map[string]struct {
		change func(b *builder, rc *route.RouteConfiguration, host, x map[string]*anypb.Any)
		want   string
	}{
		"nothing": {func(*builder, *route.RouteConfiguration, map[string]*anypb.Any, map[string]*anypb.Any) {}, ""},
		"the same again on the route": {func(b *builder, _ *route.RouteConfiguration, host, x map[string]*anypb.Any) {
			x["slot-01"] = host["slot-01"]
		}, ""},
		"swapped on the route": {func(b *builder, _ *route.RouteConfiguration, host, x map[string]*anypb.Any) {
			x["slot-01"], x["slot-02"] = off(b), off(b)
			x["slot-03"], x["slot-04"] = host["slot-02"], host["slot-01"]
		}, problem},
		"disabled": {func(b *builder, _ *route.RouteConfiguration, _, x map[string]*anypb.Any) {
			x["slot-02"] = off(b)
		}, problem},
		"a slot that is stated, but not disabled": {func(b *builder, _ *route.RouteConfiguration, _, x map[string]*anypb.Any) {
			x["slot-05"] = b.pack("f", "r", &route.FilterConfig{})
		}, problem},
		"one too many": {func(b *builder, _ *route.RouteConfiguration, _, x map[string]*anypb.Any) {
			x["slot-03"] = slot(b, filter(b, "c", 1))
		}, problem},
		"another configuration": {func(b *builder, _ *route.RouteConfiguration, _, x map[string]*anypb.Any) {
			x["slot-02"] = slot(b, filter(b, "b", 3))
		}, problem},
		"another name in a slot": {func(b *builder, _ *route.RouteConfiguration, _, x map[string]*anypb.Any) {
			x["slot-02"] = slot(b, filter(b, "c", 2))
		}, problem},
		"twice": {func(b *builder, _ *route.RouteConfiguration, host, x map[string]*anypb.Any) {
			x["slot-03"] = host["slot-02"]
		}, problem},
		"one twice and one missing": {func(b *builder, _ *route.RouteConfiguration, host, x map[string]*anypb.Any) {
			x["slot-01"], x["slot-03"] = off(b), host["slot-02"]
		}, problem},
		"a slot that the listener lacks": {func(b *builder, _ *route.RouteConfiguration, host, x map[string]*anypb.Any) {
			x["slot-33"] = off(b)
		}, problem},
		"a message of another type": {func(b *builder, _ *route.RouteConfiguration, _, x map[string]*anypb.Any) {
			x["slot-02"] = b.pack("f", "r", &core.Address{Address: &core.Address_Pipe{Pipe: &core.Pipe{Path: "x"}}})
		}, problem},
		"disabled for the API": {func(b *builder, _ *route.RouteConfiguration, host, x map[string]*anypb.Any) {
			x["slot-02"] = host["slot-02"]
			host["slot-02"] = off(b)
		}, strings.Replace(problem, "g:a /x", "", 1)},
		"no route": {func(_ *builder, rc *route.RouteConfiguration, _, _ map[string]*anypb.Any) {
			rc.VirtualHosts[0].Routes = rc.VirtualHosts[0].Routes[1:]
		}, "internal error: envoy/rds/g.yaml: resource g does not hold every route of g---a once"},
		"an unknown route": {func(_ *builder, rc *route.RouteConfiguration, _, _ map[string]*anypb.Any) {
			rc.VirtualHosts[0].Routes[2].Name = "other"
		}, strings.Replace(problem, "g:a /x", "other", 1)},
		"no API": {func(_ *builder, rc *route.RouteConfiguration, _, _ map[string]*anypb.Any) {
			rc.VirtualHosts = nil
		}, "internal error: envoy/rds/g.yaml: resource g does not hold every API once"},
		"other routes": {func(_ *builder, rc *route.RouteConfiguration, _, _ map[string]*anypb.Any) {
			rc.Name = "h"
		}, "internal error: envoy/lds.yaml: resource g does not use the routes h"},
	} {
		b := testBuilder()
		a := api(func(a *resolve.API) {
			both := []string{"a buffer { maxRequestBytes: 1 }", "b buffer { maxRequestBytes: 11 }"}
			a.Chains = []*resolve.Chain{policies(t, "/x", both...), policies(t, "", both...)}
		})
		rc, slots, want := b.groupRoutes([]*resolve.API{a})
		l := b.groupListener([]*resolve.API{a}, rc.Name, slots)
		host := rc.VirtualHosts[0]
		x := map[string]*anypb.Any{}
		host.Routes[1].TypedPerFilterConfig = x
		c.change(b, rc, host.TypedPerFilterConfig, x)
		b.selfCheck(l, rc, want)
		if got := errorText(b.err); got != c.want {
			t.Errorf("%s:\ngot  %q\nwant %q", name, got, c.want)
		}
	}
}

// A slice is checked before it is returned.
func TestSliceChecks(t *testing.T) {
	gateway := &model.Gateway{Listener: value(&model.Listener{Port: value(int64(8080))})}
	a := api(func(a *resolve.API) { a.Chains = append(a.Chains, a.Chains[0]) })
	if _, err := Slice(Model{Gateway: gateway, Environment: &model.Environment{}, APIs: []*resolve.API{a}}); errorText(err) != "internal error: envoy/rds/g.yaml: resource g does not hold every route of g---a once" {
		t.Errorf("a route twice: %v", err)
	}
}

// The filters that act on the response run in the reversed order of the list.
func TestSelfCheckDirections(t *testing.T) {
	c := readChains("log b | log")[0]
	filters := map[string]*core.TypedExtensionConfig{}
	run := chain{Chain: c, parts: sequence(c)}
	for _, p := range run.parts {
		filters[p.name()] = &core.TypedExtensionConfig{Name: p.name()}
		run.filters = append(run.filters, filters[p.name()])
	}
	b := &builder{}
	order := func(names ...string) map[string]*anypb.Any {
		out := map[string]*anypb.Any{}
		for i, name := range names {
			out[slotName(i)] = b.pack("f", "r", &filterchain.FilterChainConfigPerRoute{FilterChain: &filterchain.FilterChain{Filters: []*core.TypedExtensionConfig{filters[name]}}})
		}
		return out
	}
	slots := []string{"slot-01", "slot-02"}
	if !runs(slots, order("log", "b"), nil, run) || runs(slots, order("b", "log"), nil, run) {
		t.Error("wrong order on the request")
	}
	c = readChains("| log b")[0]
	run = chain{Chain: c, parts: sequence(c), filters: []*core.TypedExtensionConfig{filters["b"], filters["log"]}}
	if !runs(slots, order("b", "log"), nil, run) || runs(slots, order("log", "b"), nil, run) {
		t.Error("wrong order on the response")
	}
}

// The filter of a service has the name of its slot, under which the line of a
// policy that fails looks for it.
func TestSelfCheckServiceName(t *testing.T) {
	c := readChains("a |")[0]
	c.Instances[0].Adapter = schema.AdapterOf(model.TypeExtProc, "")
	for name, want := range map[string]bool{"slot-01": true, "slot-02": false, "a": false} {
		f := &core.TypedExtensionConfig{Name: name}
		run := chain{Chain: c, parts: sequence(c), filters: []*core.TypedExtensionConfig{f}}
		host := map[string]*anypb.Any{"slot-01": (&builder{}).pack("f", "r", &filterchain.FilterChainConfigPerRoute{FilterChain: &filterchain.FilterChain{Filters: run.filters}})}
		if got := runs([]string{"slot-01", "slot-02"}, host, nil, run); got != want {
			t.Errorf("a filter with the name %s in slot-01: %v", name, got)
		}
	}
}

// A policy without its filter, or without one half of it, is noticed also
// where the chain has no part for it.
func TestSelfCheckMissingFilter(t *testing.T) {
	for text, missing := range map[string][]string{
		"a b |":         {"a", "b"},
		"a b | b a":     {"a", "b"},
		"log b | log b": {"log", "b/request", "b/response"},
		"a r~ b | b a":  {"a", "b"},
	} {
		c := readChains(text)[0]
		for _, left := range append(missing, "") {
			b := &builder{}
			host := map[string]*anypb.Any{}
			run := chain{Chain: c}
			var slots []string
			all := sequence(c)
			for i, p := range without(all, func(p part) bool { return p.name() == left }) {
				f := &core.TypedExtensionConfig{Name: p.name()}
				run.parts, run.filters = append(run.parts, p), append(run.filters, f)
				slots = append(slots, slotName(i))
				host[slotName(i)] = b.pack("f", "r", &filterchain.FilterChainConfigPerRoute{FilterChain: &filterchain.FilterChain{Filters: []*core.TypedExtensionConfig{f}}})
			}
			if left != "" && len(run.parts) != len(all)-1 {
				t.Fatalf("%s has no part %s", text, left)
			}
			if got := runs(slots, host, nil, run); got != (left == "") {
				t.Errorf("%s without %q: %v", text, left, got)
			}
		}
	}
}

// An internal error names the file that a group with many slots has.
func TestFileOfManySlots(t *testing.T) {
	build := builds["envoy.filters.http.buffer"]
	defer func() { builds["envoy.filters.http.buffer"] = build }()
	builds["envoy.filters.http.buffer"] = func(input) message { return &buffer.Buffer{} }
	for count, file := range map[int]string{32: "g", 33: "g---40"} {
		var list []string
		for i := range count {
			list = append(list, fmt.Sprintf("p%d buffer { maxRequestBytes: 1 }", i))
		}
		_, err := Slice(Model{
			Gateway:     &model.Gateway{Listener: value(&model.Listener{Port: value(int64(8080))})},
			Environment: &model.Environment{},
			APIs:        []*resolve.API{api(func(a *resolve.API) { a.Chains = []*resolve.Chain{policies(t, "", list...)} })},
		})
		if want := "internal error: envoy/rds/" + file + ".yaml: resource g:a breaks a rule of Envoy's API at Buffer.MaxRequestBytes"; errorText(err) != want {
			t.Errorf("got %q, want %q", errorText(err), want)
		}
	}
}

func TestRateLimit(t *testing.T) {
	for text, want := range map[string][4]int64{ // tokens, per fill, seconds, retry-after
		"{ requests: 100, per: 1m }":            {100, 100, 60, 1},
		"{ requests: 2, per: 60s, burst: 5 }":   {5, 2, 60, 30},
		"{ requests: 7, per: 1h, burst: 1 }":    {1, 7, 3600, 515},
		"{ requests: 4294967295.0, per: 007s }": {4294967295, 4294967295, 7, 1},
	} {
		m := buildRateLimit(input{api: api(func(*resolve.API) {}), config: config(t, text)}).(*ratelimit.LocalRateLimit)
		b := m.TokenBucket
		if got := [4]int64{int64(b.MaxTokens), int64(b.TokensPerFill.Value), b.FillInterval.Seconds, 0}; got[0] != want[0] || got[1] != want[1] || got[2] != want[2] ||
			m.ResponseHeadersToAdd[0].Header.Value != strconv.FormatInt(want[3], 10) || m.StatPrefix != "g---a" {
			t.Errorf("%s: %v", text, m)
		}
	}
}

// An IPv4 address is in the same networks in both of its forms.
func TestNetworks(t *testing.T) {
	var fits func(p *rbacconfig.Principal, a netip.Addr) bool
	fits = func(p *rbacconfig.Principal, a netip.Addr) bool {
		some := func(p *rbacconfig.Principal) bool { return fits(p, a) }
		switch {
		case p.GetAndIds() != nil:
			return !slices.ContainsFunc(p.GetAndIds().Ids, func(p *rbacconfig.Principal) bool { return !some(p) })
		case p.GetOrIds() != nil:
			return slices.ContainsFunc(p.GetOrIds().Ids, some)
		case p.GetNotId() != nil:
			return !some(p.GetNotId())
		}
		n := p.GetRemoteIp()
		return netip.PrefixFrom(netip.MustParseAddr(n.AddressPrefix), int(n.PrefixLen.Value)).Contains(a)
	}
	for cidr, want := range map[string]string{
		"::/0": "2001:db8::1", "::/80": "", "::fffe:0:0/95": "", "2001:db8::/32": "2001:db8::1", "0.0.0.0/0": "192.0.2.1 ::ffff:192.0.2.1", "192.0.2.0/24": "192.0.2.1 ::ffff:192.0.2.1", "10.0.0.0/8": "",
	} {
		var got []string
		for _, address := range []string{"192.0.2.1", "::ffff:192.0.2.1", "2001:db8::1"} {
			if slices.ContainsFunc(networks([]string{cidr}), func(p *rbacconfig.Principal) bool { return fits(p, netip.MustParseAddr(address)) }) {
				got = append(got, address)
			}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s holds %q, want %q", cidr, got, want)
		}
	}
}

func TestBuffer(t *testing.T) {
	m := buildBuffer(input{config: config(t, "{ maxRequestBytes: 1e6 }")}).(*buffer.Buffer)
	if m.MaxRequestBytes.Value != 1000000 {
		t.Error(m)
	}
}

func TestRBAC(t *testing.T) {
	m := buildRBAC(input{id: "ip", config: config(t, "{ allow: [10.0.0.0/8, '2001:db8::/32'], requireHeaders: [X-Tenant, x-tenant, X-B] }")}).(*rbac.RBAC)
	if m.Rules.Action != rbacconfig.RBAC_DENY || len(m.Rules.Policies) != 2 {
		t.Fatal(m)
	}
	var headers, addresses []string
	for _, p := range m.Rules.Policies["ip/requireHeaders"].Permissions {
		headers = append(headers, p.GetHeader().Name)
	}
	for _, p := range m.Rules.Policies["ip/allow"].Principals[0].GetNotId().GetOrIds().Ids {
		addresses = append(addresses, p.GetRemoteIp().AddressPrefix+"/"+strconv.FormatInt(int64(p.GetRemoteIp().PrefixLen.Value), 10))
	}
	if !slices.Equal(headers, []string{"x-tenant", "x-b"}) || !slices.Equal(addresses, []string{"10.0.0.0/8", "::ffff:10.0.0.0/104", "2001:db8::/32"}) {
		t.Error(headers, addresses)
	}
	if err := m.ValidateAll(); err != nil {
		t.Error(err)
	}
}

// For random chains Envoy runs on every route what was resolved, and nothing
// depends on the run.
func TestRandomRoutes(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	differences := 0
	for range 3000 {
		var chains []chain
		for _, c := range randomAPI(r) {
			if len(orderClashes(c)) > 0 {
				continue
			}
			b, next := &builder{}, chain{Chain: c, parts: sequence(c)}
			for _, p := range next.parts {
				config := &buffer.Buffer{MaxRequestBytes: wrapperspb.UInt32(1 + r.Uint32N(2))}
				next.filters = append(next.filters, &core.TypedExtensionConfig{Name: p.name(), TypedConfig: b.pack("f", "r", config)})
			}
			chains = append(chains, next)
		}
		if len(chains) == 0 {
			continue
		}
		var hosts []*route.VirtualHost
		var count int
		b := &builder{}
		for range 2 {
			host := &route.VirtualHost{Name: "a", Domains: []string{"a"}}
			for i := range chains {
				host.Routes = append(host.Routes, &route.Route{Name: strconv.Itoa(i)})
			}
			count = b.fill("f", host, host.Routes, chains)
			hosts = append(hosts, host)
		}
		if b.err != nil || !proto.Equal(hosts[0], hosts[1]) {
			t.Fatalf("two runs differ (%v)", b.err)
		}
		var slots []string
		for i := range slotCount(count) {
			slots = append(slots, slotName(i))
		}
		for i, c := range chains {
			own := hosts[0].Routes[i].TypedPerFilterConfig
			differences += len(own)
			if !runs(slots, hosts[0].TypedPerFilterConfig, own, c) {
				t.Fatalf("%s does not run as resolved: %v below %v", describe(c.Chain), own, hosts[0].TypedPerFilterConfig)
			}
		}
	}
	if differences < 5000 {
		t.Errorf("only %d differences", differences)
	}
}

// corsAPI has a policy for CORS on every route, and only the default route
// asks for a token.
func corsAPI(t *testing.T) *resolve.API {
	return api(func(a *resolve.API) {
		cors := "cors cors { allowOrigins: ['https://a.example.com'] }"
		log := "log gwr.access_log {}"
		x := policies(t, "/x", cors, log, "slow gwr.route { timeout: 60s }")
		x.Route.Methods = value([]model.Value[string]{value("POST")})
		a.Chains = []*resolve.Chain{x, policies(t, "", cors, "jwt jwt_authn { issuer: a, audiences: [b], jwksUri: 'https://idp.example.com/keys' }", log)}
	})
}

// The self-check also covers what a filter reads from the route, and the
// copies of the routes for a preflight.
func TestSelfCheckCors(t *testing.T) {
	const problem = "internal error: envoy/rds/g.yaml: resource g "
	other := func(name string) string {
		return problem + "does not run the policies of the route " + name + " of g---a as resolved"
	}
	for name, c := range map[string]struct {
		change func(host *route.VirtualHost, preflight, x *route.Route)
		want   string
	}{
		"nothing": {func(*route.VirtualHost, *route.Route, *route.Route) {}, ""},
		"no settings on the route": {func(_ *route.VirtualHost, _, x *route.Route) {
			delete(x.TypedPerFilterConfig, "cors/cors")
		}, other("g:a POST /x")},
		"settings on the virtual host as well": {func(h *route.VirtualHost, _, x *route.Route) {
			h.TypedPerFilterConfig["cors/cors"] = x.TypedPerFilterConfig["cors/cors"]
		}, other("")},
		"a message of another type for the API": {func(h *route.VirtualHost, _, x *route.Route) {
			h.TypedPerFilterConfig["slot-01"] = x.TypedPerFilterConfig["cors/cors"]
		}, other("")},
		"a preflight with the policies of another route": {func(h *route.VirtualHost, preflight, _ *route.Route) {
			preflight.TypedPerFilterConfig = h.Routes[len(h.Routes)-1].TypedPerFilterConfig
		}, other("g:a POST /x preflight")},
		"a preflight twice": {func(h *route.VirtualHost, preflight, _ *route.Route) {
			h.Routes = slices.Insert(h.Routes, 1, preflight)
		}, problem + "does not hold every route of g---a once"},
		"no preflight": {func(h *route.VirtualHost, _, _ *route.Route) {
			h.Routes = slices.Delete(h.Routes, 1, 2)
		}, problem + "does not hold every route of g---a once"},
		"a preflight behind a route": {func(h *route.VirtualHost, _, _ *route.Route) {
			h.Routes[2], h.Routes[3] = h.Routes[3], h.Routes[2]
		}, problem + "holds the route g:a default preflight of g---a behind another one that could fit"},
	} {
		b := testBuilder()
		apis := []*resolve.API{corsAPI(t)}
		rc, slots, want := b.groupRoutes(apis)
		l := b.groupListener(apis, rc.Name, slots)
		host := rc.VirtualHosts[0]
		c.change(host, host.Routes[1], host.Routes[3])
		b.selfCheck(l, rc, want)
		if got := errorText(b.err); got != c.want {
			t.Errorf("%s:\ngot  %q\nwant %q", name, got, c.want)
		}
	}
}

// Envoy accepts a filter that names a cluster that does not exist, so Slice
// looks for it, also inside the message of a filter.
func TestMissingCluster(t *testing.T) {
	const jwt = "envoy.filters.http.jwt_authn"
	slice := func() error {
		_, err := Slice(Model{Gateway: &model.Gateway{Listener: value(&model.Listener{})}, Environment: &model.Environment{}, APIs: []*resolve.API{corsAPI(t)}})
		return err
	}
	if err := slice(); err != nil {
		t.Fatal(err)
	}
	build := builds[jwt]
	defer func() { builds[jwt] = build }()
	builds[jwt] = func(in input) message {
		in.remote = func(upstream) {}
		return build(in)
	}
	if got := errorText(slice()); !strings.HasPrefix(got, "internal error: envoy/rds/g.yaml: resource g names the missing cluster remote---idp-example-com---") {
		t.Errorf("got %q", got)
	}
}

// A preflight never uses a route that is not for the method it asks for,
// whatever other route fits OPTIONS.
func TestPreflightOrder(t *testing.T) {
	cors := "cors cors { allowOrigins: ['*'] }"
	on := func(path, method string, texts ...string) *resolve.Chain {
		c := policies(t, path, texts...)
		if method != "" {
			c.Route.Methods = value([]model.Value[string]{value(method)})
		}
		return c
	}
	names := func(chains ...*resolve.Chain) []string {
		rc, _, _ := testBuilder().groupRoutes([]*resolve.API{api(func(a *resolve.API) { a.Chains = chains })})
		var out []string
		for _, r := range rc.VirtualHosts[0].Routes[1:] {
			out = append(out, strings.TrimPrefix(r.Name, "g:a "))
		}
		return out
	}
	if got, want := names(on("/a", "OPTIONS", cors), on("/a", "POST"), on("/a", ""), policies(t, "")), []string{
		"OPTIONS /a preflight", "POST /a preflight", "/a preflight", "default preflight", "OPTIONS /a", "POST /a", "/a", "default",
	}; !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got, want := names(on("/a", "OPTIONS"), policies(t, "")), []string{"OPTIONS /a", "default"}; !slices.Equal(got, want) {
		t.Errorf("without a policy for CORS: got %q, want %q", got, want)
	}
}

// Envoy removes path parameters and merges slashes before it compares a path
// with the expression.
func TestEmptySegment(t *testing.T) {
	fits := regexp.MustCompile("^(?:" + emptySegment(&route.Route{}).Match.GetSafeRegex().Regex + ")$")
	for path, want := range map[string]bool{
		"/": false, "//": false, "/admin": false, "/admin/": false, "/x/y": false,
		"//admin": true, "/x//y": true, "/x//": true, "//x/": true, "///": true,
	} {
		if fits.MatchString(path) != want {
			t.Errorf("%s: want %t", path, want)
		}
	}
}
