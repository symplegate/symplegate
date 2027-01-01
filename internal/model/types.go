package model

import (
	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/source"
)

// The typed resources of spec 001, as Decode reads them from a document or
// from a group merged with an override. Every field keeps the nodes it came
// from, so that a finding points into the file that set it.

// Header is what every decoded resource carries.
type Header struct {
	Kind Kind
	ID   Identity
	// Units are the scope units of the resource, for its findings.
	Units []finding.Unit
	// Root is the root of the document, or of the merged document.
	Root   *source.Node
	Name   Value[string]
	Labels Value[map[string]Value[string]]
}

// Group is a Group, or a Group merged with the override of one environment.
type Group struct {
	Header
	// Path is the group path, metadata.name.
	Path           string
	Owner          Value[string]
	Clients        Value[map[string]*Client]
	APIs           Value[map[string]*API]
	Policies       Value[map[string]*Entry]
	PolicyBindings Value[map[string]*Binding]
	Exemptions     Value[map[string]*ExemptionSpec]
	Rulesets       Value[map[string]*RulesetSpec]
}

// Client is a client of a group.
type Client struct {
	Part
	ClientID   Value[string]
	Credential Value[*Credential]
}

// EffectiveID is the clientId, which defaults to the name.
func (c *Client) EffectiveID() string {
	if c.ClientID.Set() {
		return c.ClientID.V
	}
	return c.Name
}

// Credential locates a client's credential in the secret store.
type Credential struct {
	Path    Value[string]
	Version Value[int64]
}

// API is an API of a group.
type API struct {
	Part
	Description  Value[string]
	Docs         Value[string]
	OpenAPI      Value[string]
	WSDL         Value[string]
	WSDLVersion  Value[string]
	Environments Value[[]Value[string]]
	Lifecycle    Value[*Lifecycle]
	Host         Value[string]
	Upstream     Value[string]
	HostHeader   Value[string]
	UpstreamTLS  Value[*UpstreamTLS]
	Labels       Value[map[string]Value[string]]
	Plans        Value[map[string]*Plan]
	Policies     Value[[]*Entry]
	Routes       Value[[]*Route]
}

// In reports whether the API exists in an environment: without
// environments it exists in all.
func (a *API) In(env string) bool {
	if a.Environments.Node == nil {
		return true
	}
	for _, e := range a.Environments.V {
		if e.V == env {
			return true
		}
	}
	return false
}

// Lifecycle is the lifecycle of an API (spec 008).
type Lifecycle struct {
	Deprecated  Value[string]
	Sunset      Value[string]
	Successor   Value[string]
	AfterSunset Value[string]
}

// UpstreamTLS is how Envoy connects to an https backend (spec 004) or policy
// service (spec 019).
type UpstreamTLS struct {
	ClientCertificate Value[*ClientCertificate]
	CA                Value[string]
}

// ClientCertificate locates the certificate and key Envoy presents to the
// backend or service.
type ClientCertificate struct {
	Credential Value[string]
	Version    Value[int64]
}

// Plan is a plan of an API.
type Plan struct {
	Part
	RateLimit Value[any]
}

// Route is a route of an API.
type Route struct {
	Part
	RoutePath Value[string]
	Methods   Value[[]Value[string]]
	Policies  Value[[]*Entry]
	Drop      Value[[]Value[string]]
}

// Entry is a policy entry: in an API, a route, a Policy, a binding's
// require, an exemption's replacement, and a named policy of a group.
type Entry struct {
	Part
	Ref        Value[string]
	Policy     Value[string]
	Config     Value[any]
	Directions Value[[]Value[string]]
	ID         Value[string]
	// Phase is a phase name or a map from direction to phase.
	Phase    Value[any]
	Category Value[string]
	OneOf    Value[[]Value[string]]
}

// Binding is the spec of a PolicyBinding, on platform level or in a group.
type Binding struct {
	Part
	Environments Value[[]Value[string]]
	Selector     Value[map[string]Value[string]]
	Require      Value[[]*Entry]
	Forbid       Value[*Forbid]
	Place        Value[[]*Place]
	Exemptible   Value[bool]
	Reason       Value[string]
}

// Forbid lists what a binding forbids.
type Forbid struct {
	Capabilities Value[[]Value[string]]
	Definitions  Value[[]Value[string]]
}

// Place is an entry of a binding's place.
type Place struct {
	Part
	Ref   Value[string]
	Phase Value[any]
}

// ExemptionSpec is the spec of an Exemption, on platform level or in a
// group.
type ExemptionSpec struct {
	Part
	Ref          Value[string]
	Rule         Value[string]
	Binding      Value[string]
	Scope        Value[*Scope]
	Environments Value[[]Value[string]]
	Mode         Value[string]
	Replacement  Value[*Entry]
	Reason       Value[string]
	Ticket       Value[string]
	Expires      Value[string]
}

// Scope is what an exemption applies to.
type Scope struct {
	API    Value[string]
	Client Value[string]
	Routes Value[[]*ScopeRoute]
}

// ScopeRoute is a route an exemption is limited to.
type ScopeRoute struct {
	Part
	RoutePath Value[string]
	Methods   Value[[]Value[string]]
}

// RulesetSpec is the spec of a Ruleset, on platform level or in a group
// (spec 008).
type RulesetSpec struct {
	Part
	Description  Value[string]
	Docs         Value[string]
	Selector     Value[map[string]Value[string]]
	Environments Value[[]Value[string]]
	Enforce      Value[string]
	Exemptible   Value[bool]
	Rules        Value[map[string]*Rule]
}

// Rule is a rule of a ruleset.
type Rule struct {
	Part
	Check      Value[string]
	OpenAPI    Value[string]
	Builtin    Value[string]
	Target     Value[string]
	Message    Value[string]
	Enforce    Value[string]
	Exemptible Value[bool]
}

// Contract is a Contract.
type Contract struct {
	Header
	Client       Value[string]
	API          Value[string]
	Plan         Value[string]
	Environments Value[[]Value[string]]
	Expires      Value[string]
	Suspended    Value[bool]
	Reason       Value[string]
	// Overrides is known unless a SCHEMA finding leaves out the field; a
	// value inside it that JSON cannot represent is a placeholder.
	Overrides Value[any]
	// OverridesOut holds the keys of Overrides at or below which a SCHEMA
	// finding lies, with true if it is about the key or its whole value. No
	// rule uses their values.
	OverridesOut map[string]bool
}

// Environment is an Environment.
type Environment struct {
	Header
	SecretStore Value[*SecretStore]
	Trust       Value[*Trust]
	// Services are the policy services outside the pods, by the service of
	// their definition.
	Services Value[map[string]Value[*Service]]
}

// Service is where a policy service outside the pods listens (spec 019).
type Service struct {
	URL Value[string]
	TLS Value[*UpstreamTLS]
}

// SecretStore is where an environment's secrets are.
type SecretStore struct {
	Type       Value[string]
	Address    Value[string]
	Auth       Value[*Auth]
	PathPrefix Value[string]
}

// Auth is how the agent logs in to Vault.
type Auth struct {
	Method   Value[string]
	Role     Value[string]
	Audience Value[string]
	Mount    Value[string]
}

// Trust is the trust configuration of an environment (spec 007).
type Trust struct {
	Signers Value[[]*Signer]
	Verify  Value[map[string]*VerifyClass]
}

// Signer is a signer an environment trusts.
type Signer struct {
	Part
	SignerName Value[string]
	PublicKey  Value[string]
	Keyless    Value[*Keyless]
}

// Keyless is a keyless signer's identity.
type Keyless struct {
	Issuer        Value[string]
	Subject       Value[string]
	SubjectRegexp Value[string]
	TrustedRoot   Value[string]
}

// VerifyClass is what an environment verifies for one class of artifacts.
type VerifyClass struct {
	Part
	Signers Value[[]Value[string]]
	Mode    Value[string]
}

// PolicyDefinition is a PolicyDefinition.
type PolicyDefinition struct {
	Header
	Version        Value[string]
	Interface      Value[*Interface]
	Implementation Value[*Implementation]
}

// Interface is what a definition offers to policies.
type Interface struct {
	Category     Value[string]
	Directions   Value[[]Value[string]]
	DefaultPhase Value[*DefaultPhase]
	Capabilities Value[[]*Capability]
	ConfigSchema Value[any]
	Provides     Value[[]Value[string]]
	Requires     Value[[]Value[string]]
}

// DefaultPhase is a definition's phase per direction.
type DefaultPhase struct {
	Request  Value[string]
	Response Value[string]
}

// Capability is a capability of a definition, written as its name or as a
// map.
type Capability struct {
	Part
	CapabilityName Value[string]
	When           Value[string]
	Directions     Value[[]Value[string]]
}

// The types of an implementation.
const (
	TypeEnvoy    = "envoy"
	TypeWasm     = "wasm"
	TypeExtProc  = "extProc"
	TypeExtAuthz = "extAuthz"
)

// Implementation is how a definition is implemented.
type Implementation struct {
	Type      Value[string]
	Filter    Value[string]
	Image     Value[string]
	Digest    Value[string]
	Service   Value[string]
	Timeout   Value[string]
	OnFailure Value[string]
	Needs     Value[[]Value[string]]
	Local     Value[*Local]
}

// WithoutLocal reports whether a definition surely has no local block, so that
// its service, if it has one, runs outside the pods.
func (d *PolicyDefinition) WithoutLocal() bool {
	i := d.Implementation
	return i.Set() && !i.V.Local.Unknown && i.V.Local.Node == nil
}

// Local is a service that runs next to the gateway.
type Local struct {
	Image     Value[string]
	Digest    Value[string]
	Resources Value[*Resources]
}

// Resources are the CPU and memory of a container.
type Resources struct {
	CPU    Value[any]
	Memory Value[any]
}

// Policy is a Policy on platform level.
type Policy struct {
	Header
	Spec *Entry
}

// PolicyBinding is a PolicyBinding on platform level.
type PolicyBinding struct {
	Header
	Spec *Binding
}

// Exemption is an Exemption on platform level.
type Exemption struct {
	Header
	Spec *ExemptionSpec
}

// LabelDefinition is a LabelDefinition (spec 002).
type LabelDefinition struct {
	Header
	Description Value[string]
	Values      Value[[]Value[string]]
	Required    Value[bool]
}

// Ruleset is a Ruleset on platform level (spec 008).
type Ruleset struct {
	Header
	Spec *RulesetSpec
}

// Gateway is a Gateway, or a Gateway merged with its overrides for one
// environment and one bundle (spec 011).
type Gateway struct {
	Header
	APIs             Value[*GatewayAPIs]
	Bundles          Value[map[string]*Bundle]
	PolicyContainers Value[[]Value[string]]
	Logging          Value[*Logging]
	Listener         Value[*Listener]
	Bundle           Value[*BundleSource]
	Envoy            Value[*Envoy]
	Agent            Value[*Agent]
	DrainTime        Value[string]
	Replicas         Value[int64]
	Resources        Value[*GatewayResources]
	Kubernetes       Value[*Kubernetes]
	Compose          Value[*Compose]
}

// GatewayAPIs says which APIs a gateway serves.
type GatewayAPIs struct {
	Selector Value[map[string]Value[string]]
	Groups   Value[[]Value[string]]
}

// Bundle is an entry of a gateway's bundles.
type Bundle struct {
	Part
	Groups Value[[]Value[string]]
	Except Value[[]Value[string]]
}

// Logging holds the levels of the log lines of custom policies.
type Logging struct {
	Level    Value[string]
	Policies Value[map[string]Value[string]]
}

// Listener is the public listener of a gateway.
type Listener struct {
	Port           Value[int64]
	TrustedProxies Value[int64]
	MaxConnections Value[int64]
}

// BundleSource is where the agent finds the bundle of a gateway and what it
// may load besides it.
type BundleSource struct {
	Repository     Value[string]
	AllowedSources Value[[]Value[string]]
}

// Envoy is the Envoy container of a gateway.
type Envoy struct {
	Image            Value[string]
	Digest           Value[string]
	MaxSubscriptions Value[int64]
}

// Agent is the agent container of a gateway.
type Agent struct {
	Image                     Value[string]
	Digest                    Value[string]
	PollInterval              Value[string]
	CredentialRefreshInterval Value[string]
	CA                        Value[string]
}

// GatewayResources holds the resources of the containers of a gateway,
// those of the local services by the name of the service.
type GatewayResources struct {
	Envoy    Value[*Resources]
	Agent    Value[*Resources]
	Services Value[map[string]Value[*Resources]]
}

// Kubernetes holds what only the workload on Kubernetes needs.
type Kubernetes struct {
	ServiceAccount       Value[string]
	RegistrySecret       Value[string]
	CredentialsVolume    Value[any]
	MonitoringNamespaces Value[[]Value[string]]
}

// Compose holds the settings that only the format compose reads: paths on
// the machine that runs the containers.
type Compose struct {
	Layout               Value[string]
	CredentialsEnvFile   Value[string]
	CredentialsDirectory Value[string]
	RegistryAuthFile     Value[string]
}
