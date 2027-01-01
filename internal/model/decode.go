package model

import (
	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/source"
)

// Source is what Decode reads: a document of a known kind and where it
// comes from.
type Source struct {
	Kind  Kind
	ID    Identity
	Units []finding.Unit
	Root  *source.Node
	// Unknown reports whether a location, from the root of the document,
	// lies in a part that a SCHEMA finding leaves out; nil for none.
	Unknown func(location []string) bool
}

// Decode decodes a document best effort into the typed resource of its
// kind: *Group, *Contract, *Environment, *PolicyDefinition, *Policy,
// *PolicyBinding, *Exemption, *LabelDefinition, *Ruleset or *Gateway. A
// GroupOverride and a GatewayOverride are not decoded on their own; they
// are merged into their Group or Gateway.
// Fields that are missing or not of the expected type are left empty, and
// every field knows whether it is unknown.
func Decode(s Source) any {
	unknown := s.Unknown
	if unknown == nil {
		unknown = func([]string) bool { return false }
	}
	root := cursor{node: s.Root, unknown: unknown}
	h := header(s, root)
	spec := root.field("spec")
	switch s.Kind {
	case KindGroup:
		return decodeGroup(h, spec)
	case KindContract:
		return &Contract{
			Header:       h,
			Client:       str(spec.field("client")),
			API:          str(spec.field("api")),
			Plan:         str(spec.field("plan")),
			Environments: strs(spec.field("environments")),
			Expires:      str(spec.field("expires")),
			Suspended:    boolean(spec.field("suspended")),
			Reason:       str(spec.field("reason")),
			Overrides:    open(spec.field("overrides")),
			OverridesOut: keysOut(spec.field("overrides")),
		}
	case KindEnvironment:
		return &Environment{
			Header:      h,
			SecretStore: object(spec.field("secretStore"), secretStore),
			Trust:       object(spec.field("trust"), trust),
			Services: named(spec.field("services"), func(c cursor) Value[*Service] {
				return object(c, func(c cursor) *Service {
					return &Service{URL: str(c.field("url")), TLS: object(c.field("tls"), upstreamTLS)}
				})
			}),
		}
	case KindPolicyDefinition:
		return &PolicyDefinition{
			Header:         h,
			Version:        str(root.field("metadata").field("version")),
			Interface:      object(spec.field("interface"), iface),
			Implementation: object(spec.field("implementation"), implementation),
		}
	case KindPolicy:
		e := entry(spec)
		e.Name = h.Name.V
		return &Policy{Header: h, Spec: e}
	case KindPolicyBinding:
		b := binding(spec)
		b.Name = h.Name.V
		return &PolicyBinding{Header: h, Spec: b}
	case KindExemption:
		e := exemption(spec)
		e.Name = h.Name.V
		return &Exemption{Header: h, Spec: e}
	case KindLabelDefinition:
		return &LabelDefinition{
			Header:      h,
			Description: str(spec.field("description")),
			Values:      strs(spec.field("values")),
			Required:    boolean(spec.field("required")),
		}
	case KindRuleset:
		r := ruleset(spec)
		r.Name = h.Name.V
		return &Ruleset{Header: h, Spec: r}
	case KindGateway:
		return decodeGateway(h, spec)
	}
	return nil
}

func header(s Source, root cursor) Header {
	meta := root.field("metadata")
	return Header{
		Kind:   s.Kind,
		ID:     s.ID,
		Units:  s.Units,
		Root:   s.Root,
		Name:   str(meta.field("name")),
		Labels: named(meta.field("labels"), str),
	}
}

func decodeGroup(h Header, spec cursor) *Group {
	return &Group{
		Header:         h,
		Path:           h.ID.Name,
		Owner:          str(spec.field("owner")),
		Clients:        named(spec.field("clients"), client),
		APIs:           named(spec.field("apis"), api),
		Policies:       named(spec.field("policies"), entry),
		PolicyBindings: named(spec.field("policyBindings"), binding),
		Exemptions:     named(spec.field("exemptions"), exemption),
		Rulesets:       named(spec.field("rulesets"), ruleset),
	}
}

func client(c cursor) *Client {
	return &Client{
		Part:     c.part(),
		ClientID: str(c.field("clientId")),
		Credential: object(c.field("credential"), func(c cursor) *Credential {
			return &Credential{Path: str(c.field("path")), Version: integer(c.field("version"))}
		}),
	}
}

func api(c cursor) *API {
	return &API{
		Part:         c.part(),
		Description:  str(c.field("description")),
		Docs:         str(c.field("docs")),
		OpenAPI:      str(c.field("openapi")),
		WSDL:         str(c.field("wsdl")),
		WSDLVersion:  str(c.field("wsdlVersion")),
		Environments: strs(c.field("environments")),
		Lifecycle: object(c.field("lifecycle"), func(c cursor) *Lifecycle {
			return &Lifecycle{
				Deprecated:  str(c.field("deprecated")),
				Sunset:      str(c.field("sunset")),
				Successor:   str(c.field("successor")),
				AfterSunset: str(c.field("afterSunset")),
			}
		}),
		Host:        str(c.field("host")),
		Upstream:    str(c.field("upstream")),
		HostHeader:  str(c.field("hostHeader")),
		UpstreamTLS: object(c.field("upstreamTls"), upstreamTLS),
		Labels:      named(c.field("labels"), str),
		Plans: named(c.field("plans"), func(c cursor) *Plan {
			return &Plan{Part: c.part(), RateLimit: raw(c.field("rateLimit"))}
		}),
		Policies: list(c.field("policies"), entry),
		Routes: list(c.field("routes"), func(c cursor) *Route {
			return &Route{
				Part:      c.part(),
				RoutePath: str(c.field("path")),
				Methods:   strs(c.field("methods")),
				Policies:  list(c.field("policies"), entry),
				Drop:      strs(c.field("drop")),
			}
		}),
	}
}

func upstreamTLS(c cursor) *UpstreamTLS {
	return &UpstreamTLS{
		ClientCertificate: object(c.field("clientCertificate"), func(c cursor) *ClientCertificate {
			return &ClientCertificate{Credential: str(c.field("credential")), Version: integer(c.field("version"))}
		}),
		CA: str(c.field("ca")),
	}
}

func entry(c cursor) *Entry {
	return &Entry{
		Part:       c.part(),
		Ref:        str(c.field("ref")),
		Policy:     str(c.field("policy")),
		Config:     raw(c.field("config")),
		Directions: strs(c.field("directions")),
		ID:         str(c.field("id")),
		Phase:      raw(c.field("phase")),
		Category:   str(c.field("category")),
		OneOf:      strs(c.field("oneOf")),
	}
}

func binding(c cursor) *Binding {
	return &Binding{
		Part:         c.part(),
		Environments: strs(c.field("environments")),
		Selector:     named(c.field("selector"), str),
		Require:      list(c.field("require"), entry),
		Forbid: object(c.field("forbid"), func(c cursor) *Forbid {
			return &Forbid{Capabilities: strs(c.field("capabilities")), Definitions: strs(c.field("definitions"))}
		}),
		Place: list(c.field("place"), func(c cursor) *Place {
			return &Place{Part: c.part(), Ref: str(c.field("ref")), Phase: raw(c.field("phase"))}
		}),
		Exemptible: boolean(c.field("exemptible")),
		Reason:     str(c.field("reason")),
	}
}

func exemption(c cursor) *ExemptionSpec {
	return &ExemptionSpec{
		Part:    c.part(),
		Ref:     str(c.field("ref")),
		Rule:    str(c.field("rule")),
		Binding: str(c.field("binding")),
		Scope: object(c.field("scope"), func(c cursor) *Scope {
			return &Scope{
				API:    str(c.field("api")),
				Client: str(c.field("client")),
				Routes: list(c.field("routes"), func(c cursor) *ScopeRoute {
					return &ScopeRoute{Part: c.part(), RoutePath: str(c.field("path")), Methods: strs(c.field("methods"))}
				}),
			}
		}),
		Environments: strs(c.field("environments")),
		Mode:         str(c.field("mode")),
		Replacement:  object(c.field("replacement"), entry),
		Reason:       str(c.field("reason")),
		Ticket:       str(c.field("ticket")),
		Expires:      str(c.field("expires")),
	}
}

func ruleset(c cursor) *RulesetSpec {
	return &RulesetSpec{
		Part:         c.part(),
		Description:  str(c.field("description")),
		Docs:         str(c.field("docs")),
		Selector:     named(c.field("selector"), str),
		Environments: strs(c.field("environments")),
		Enforce:      str(c.field("enforce")),
		Exemptible:   boolean(c.field("exemptible")),
		Rules: named(c.field("rules"), func(c cursor) *Rule {
			return &Rule{
				Part:       c.part(),
				Check:      str(c.field("check")),
				OpenAPI:    str(c.field("openapi")),
				Builtin:    str(c.field("builtin")),
				Target:     str(c.field("target")),
				Message:    str(c.field("message")),
				Enforce:    str(c.field("enforce")),
				Exemptible: boolean(c.field("exemptible")),
			}
		}),
	}
}

func secretStore(c cursor) *SecretStore {
	return &SecretStore{
		Type:    str(c.field("type")),
		Address: str(c.field("address")),
		Auth: object(c.field("auth"), func(c cursor) *Auth {
			return &Auth{Method: str(c.field("method")), Role: str(c.field("role")), Audience: str(c.field("audience")), Mount: str(c.field("mount"))}
		}),
		PathPrefix: str(c.field("pathPrefix")),
	}
}

func trust(c cursor) *Trust {
	return &Trust{
		Signers: list(c.field("signers"), func(c cursor) *Signer {
			return &Signer{
				Part:       c.part(),
				SignerName: str(c.field("name")),
				PublicKey:  str(c.field("publicKey")),
				Keyless: object(c.field("keyless"), func(c cursor) *Keyless {
					return &Keyless{
						Issuer:        str(c.field("issuer")),
						Subject:       str(c.field("subject")),
						SubjectRegexp: str(c.field("subjectRegexp")),
						TrustedRoot:   str(c.field("trustedRoot")),
					}
				}),
			}
		}),
		Verify: named(c.field("verify"), func(c cursor) *VerifyClass {
			return &VerifyClass{Part: c.part(), Signers: strs(c.field("signers")), Mode: str(c.field("mode"))}
		}),
	}
}

func iface(c cursor) *Interface {
	return &Interface{
		Category:   str(c.field("category")),
		Directions: strs(c.field("directions")),
		DefaultPhase: object(c.field("defaultPhase"), func(c cursor) *DefaultPhase {
			return &DefaultPhase{Request: str(c.field("request")), Response: str(c.field("response"))}
		}),
		Capabilities: list(c.field("capabilities"), capability),
		ConfigSchema: raw(c.field("configSchema")),
		Provides:     strs(c.field("provides")),
		Requires:     strs(c.field("requires")),
	}
}

// capability decodes a capability written as its name or as a map.
func capability(c cursor) *Capability {
	if name, ok := c.node.Text(); ok {
		p := c.part()
		p.Unknown = c.isUnknown()
		return &Capability{Part: p, CapabilityName: value(c, name, true)}
	}
	return &Capability{
		Part:           c.part(),
		CapabilityName: str(c.field("name")),
		When:           str(c.field("when")),
		Directions:     strs(c.field("directions")),
	}
}

func implementation(c cursor) *Implementation {
	return &Implementation{
		Type:      str(c.field("type")),
		Filter:    str(c.field("filter")),
		Image:     str(c.field("image")),
		Digest:    str(c.field("digest")),
		Service:   str(c.field("service")),
		Timeout:   str(c.field("timeout")),
		OnFailure: str(c.field("onFailure")),
		Needs:     strs(c.field("needs")),
		Local: object(c.field("local"), func(c cursor) *Local {
			return &Local{
				Image:     str(c.field("image")),
				Digest:    str(c.field("digest")),
				Resources: object(c.field("resources"), resources),
			}
		}),
	}
}

func resources(c cursor) *Resources {
	return &Resources{CPU: raw(c.field("cpu")), Memory: raw(c.field("memory"))}
}

func decodeGateway(h Header, spec cursor) *Gateway {
	return &Gateway{
		Header: h,
		APIs: object(spec.field("apis"), func(c cursor) *GatewayAPIs {
			return &GatewayAPIs{Selector: named(c.field("selector"), str), Groups: strs(c.field("groups"))}
		}),
		Bundles: named(spec.field("bundles"), func(c cursor) *Bundle {
			return &Bundle{Part: c.part(), Groups: strs(c.field("groups")), Except: strs(c.field("except"))}
		}),
		PolicyContainers: strs(spec.field("policyContainers")),
		Logging: object(spec.field("logging"), func(c cursor) *Logging {
			return &Logging{Level: str(c.field("level")), Policies: named(c.field("policies"), str)}
		}),
		Listener: object(spec.field("listener"), func(c cursor) *Listener {
			return &Listener{
				Port:           integer(c.field("port")),
				TrustedProxies: integer(c.field("trustedProxies")),
				MaxConnections: integer(c.field("maxConnections")),
			}
		}),
		Bundle: object(spec.field("bundle"), func(c cursor) *BundleSource {
			return &BundleSource{Repository: str(c.field("repository")), AllowedSources: strs(c.field("allowedSources"))}
		}),
		Envoy: object(spec.field("envoy"), func(c cursor) *Envoy {
			return &Envoy{Image: str(c.field("image")), Digest: str(c.field("digest")), MaxSubscriptions: integer(c.field("maxSubscriptions"))}
		}),
		Agent: object(spec.field("agent"), func(c cursor) *Agent {
			return &Agent{
				Image:                     str(c.field("image")),
				Digest:                    str(c.field("digest")),
				PollInterval:              str(c.field("pollInterval")),
				CredentialRefreshInterval: str(c.field("credentialRefreshInterval")),
				CA:                        str(c.field("ca")),
			}
		}),
		DrainTime: str(spec.field("drainTime")),
		Replicas:  integer(spec.field("replicas")),
		Resources: object(spec.field("resources"), func(c cursor) *GatewayResources {
			return &GatewayResources{
				Envoy:    object(c.field("envoy"), resources),
				Agent:    object(c.field("agent"), resources),
				Services: named(c.field("services"), func(c cursor) Value[*Resources] { return object(c, resources) }),
			}
		}),
		Kubernetes: object(spec.field("kubernetes"), func(c cursor) *Kubernetes {
			return &Kubernetes{
				ServiceAccount:       str(c.field("serviceAccount")),
				RegistrySecret:       str(c.field("registrySecret")),
				CredentialsVolume:    raw(c.field("credentialsVolume")),
				MonitoringNamespaces: strs(c.field("monitoringNamespaces")),
			}
		}),
		Compose: object(spec.field("compose"), func(c cursor) *Compose {
			return &Compose{
				Layout:               str(c.field("layout")),
				CredentialsEnvFile:   str(c.field("credentialsEnvFile")),
				CredentialsDirectory: str(c.field("credentialsDirectory")),
				RegistryAuthFile:     str(c.field("registryAuthFile")),
			}
		}),
	}
}
