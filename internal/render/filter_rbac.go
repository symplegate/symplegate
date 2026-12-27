package render

import (
	"net/netip"
	"slices"
	"strings"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	rbacconfig "github.com/envoyproxy/go-control-plane/envoy/config/rbac/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	rbac "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/rbac/v3"
	matcher "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// buildRBAC returns a filter that rejects what one of its policies fits, so
// that a request has to satisfy every option.
func buildRBAC(in input) message {
	config := decode[struct{ Allow, Deny, RequireHeaders []string }](in.config)
	policies := map[string]*rbacconfig.Policy{}
	if len(config.Allow) > 0 {
		policies[in.id+"/allow"] = &rbacconfig.Policy{
			Permissions: []*rbacconfig.Permission{anyPermission()},
			Principals:  []*rbacconfig.Principal{outside(networks(config.Allow))},
		}
	}
	if len(config.Deny) > 0 {
		policies[in.id+"/deny"] = &rbacconfig.Policy{
			Permissions: []*rbacconfig.Permission{anyPermission()},
			// A client without a known address must not pass either.
			Principals: append(networks(config.Deny), outside([]*rbacconfig.Principal{network("0.0.0.0", 0), network("::", 0)})),
		}
	}
	if len(config.RequireHeaders) > 0 {
		var missing []*rbacconfig.Permission
		var names []string
		for _, name := range config.RequireHeaders {
			if name = strings.ToLower(name); slices.Contains(names, name) {
				continue
			}
			names = append(names, name)
			missing = append(missing, &rbacconfig.Permission{Rule: &rbacconfig.Permission_Header{Header: &route.HeaderMatcher{
				Name: name,
				HeaderMatchSpecifier: &route.HeaderMatcher_StringMatch{StringMatch: &matcher.StringMatcher{
					MatchPattern: &matcher.StringMatcher_Exact{Exact: ""},
				}},
				TreatMissingHeaderAsEmpty: true,
			}}})
		}
		policies[in.id+"/requireHeaders"] = &rbacconfig.Policy{
			Permissions: missing,
			Principals:  []*rbacconfig.Principal{{Identifier: &rbacconfig.Principal_Any{Any: true}}},
		}
	}
	return &rbac.RBAC{Rules: &rbacconfig.RBAC{Action: rbacconfig.RBAC_DENY, Policies: policies}}
}

func anyPermission() *rbacconfig.Permission {
	return &rbacconfig.Permission{Rule: &rbacconfig.Permission_Any{Any: true}}
}

// outside fits every client whose address is in none of the networks.
func outside(list []*rbacconfig.Principal) *rbacconfig.Principal {
	return &rbacconfig.Principal{Identifier: &rbacconfig.Principal_NotId{NotId: &rbacconfig.Principal{
		Identifier: &rbacconfig.Principal_OrIds{OrIds: &rbacconfig.Principal_Set{Ids: list}},
	}}}
}

// mapped holds every IPv4 address in the form of IPv6.
var mapped = netip.MustParsePrefix("::ffff:0:0/96")

// networks fits the clients in the networks. A load balancer may write an
// IPv4 address in the form of IPv6, which Envoy compares as another one.
func networks(cidrs []string) []*rbacconfig.Principal {
	var out []*rbacconfig.Principal
	for _, cidr := range cidrs {
		p := netip.MustParsePrefix(cidr)
		n := network(p.Addr().String(), p.Bits())
		if p.Overlaps(mapped) {
			// An IPv6 network fits IPv6 clients only.
			n = &rbacconfig.Principal{Identifier: &rbacconfig.Principal_AndIds{AndIds: &rbacconfig.Principal_Set{
				Ids: []*rbacconfig.Principal{n, outside([]*rbacconfig.Principal{network(mapped.Addr().String(), mapped.Bits())})},
			}}}
		}
		out = append(out, n)
		if p.Addr().Is4() {
			out = append(out, network("::ffff:"+p.Addr().String(), 96+p.Bits()))
		}
	}
	return out
}

func network(address string, bits int) *rbacconfig.Principal {
	return &rbacconfig.Principal{Identifier: &rbacconfig.Principal_RemoteIp{RemoteIp: &core.CidrRange{
		AddressPrefix: address, PrefixLen: wrapperspb.UInt32(uint32(bits)),
	}}}
}
