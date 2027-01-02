# API Gateway: Feature Wishlist and Specification Outline

As of: 2026-12-21

## Vision

An API gateway built on Envoy and controlled entirely by declarative, platform-independent YAML files in Git. Every policy has the same format, whether it is backed by a built-in Envoy filter, a Wasm module or an external service.

**Guardrails**

- **Git is the only source of truth.** Changes go through pull request, validation and merge.
- **Users never write Envoy YAML.** Only the renderer knows Envoy.
- **Filter chains are chosen per API.** Selection, order and configuration may differ per group.
- **Built-in Envoy filters first.** Custom code is written only where Envoy offers nothing suitable.
- **Fail closed.** If a security policy fails, the request is rejected.
- **No secrets in Git.** Git holds references only.

The phases in the tables below are a proposal: **MVP** (first usable version), **V1** (production use) and **Later**.

## Feature Wishlist: Policies

Most of it can be covered with built-in Envoy filters. Custom extensions are needed mainly for OAS and WSDL validation, payload logging, and client ID/secret in custom headers. The "Implementation" column is a first estimate and must be checked against the chosen Envoy version before building.

### Authentication and Authorization

| ID | Policy | Implementation | Phase |
| --- | --- | --- | --- |
| A-01 | Validate JWT: signature, issuer, audience, expiry, JWKS | Envoy `jwt_authn` | MVP |
| A-02 | Client ID and secret via HTTP Basic | Wasm (`spg-client-contract`); Envoy's `basic_auth` supports only SHA-1 hashes and no contracts (spec 003) | MVP |
| A-03 | Client ID and secret in custom headers | Wasm (`spg-client-contract`, the same module as A-02; spec 003) | MVP |
| A-04 | API key | Envoy `api_key_auth` | V1 |
| A-05 | IP allow list and deny list | Envoy `rbac` | MVP |
| A-06 | Access by scopes, roles and claims | Envoy `jwt_authn` + `rbac` | V1 |
| A-07 | mTLS with client certificate | validated at the load balancer, forwarded as a header (e.g. `x-forwarded-client-cert`) + `rbac`; to be clarified | V1 |
| A-08 | External decision, e.g. OPA | Envoy `ext_authz` | V1 |
| A-09 | OAuth2 token introspection (opaque tokens) | `ext_authz` service | Later |
| A-10 | OIDC login for browsers | Envoy `oauth2` | Later |
| A-11 | HMAC signature, e.g. for webhooks | Wasm | Later |
| A-12 | Inject credentials towards the backend | Envoy `credential_injector` | V1 |

### Validation and Protection

| ID | Policy | Implementation | Phase |
| --- | --- | --- | --- |
| V-01 | OAS validator: path, method, parameters, headers, body; report or reject | local service (`ext_proc`), [spec 010](../specs/010-validators/spec.md) | MVP (decided, open decision 3) |
| V-02 | WSDL validator: SOAP envelope, operation, XSD, incl. MTOM messages (required, Andreas, 2026-12-23; BiPRO norm 430) | local service (`ext_proc`), [spec 010](../specs/010-validators/spec.md) | MVP (decided, open decision 3) |
| V-03 | JSON Schema validation without a full OAS | external service (`ext_proc`) | Later |
| V-04 | Validate responses against OAS or WSDL, report only or block | external service (`ext_proc`) | Later |
| V-05 | Maximum size of body and headers | Envoy `buffer` + HCM limits | MVP |
| V-06 | Protection against overly deep or large JSON and XML, incl. XXE | Wasm or `ext_proc` | V1 |
| V-07 | Required headers, strip internal headers | Envoy `header_mutation` + `rbac` or Wasm | MVP |
| V-08 | CORS | Envoy `cors` | MVP |
| V-09 | CSRF protection | Envoy `csrf` | Later |
| V-10 | WAF with OWASP rules | Coraza as Wasm module | Later |
| V-11 | Size limit that only counts bytes while streaming, without holding the body; backends must cope with aborted requests (spec 003, "Request bodies") | custom policy (Wasm) | Later |

### Traffic Management

| ID | Policy | Implementation | Phase |
| --- | --- | --- | --- |
| T-01 | Rate limiting per gateway instance | Envoy `local_ratelimit` | MVP |
| T-02 | Rate limiting across all instances | Envoy `ratelimit` + service | V1 |
| T-03 | Limits per client, API or contract (SLA tiers) | Envoy `ratelimit` with descriptors | V1 |
| T-04 | Daily or monthly quotas | service with storage | Later |
| T-05 | Timeouts and retries | Envoy route | MVP |
| T-06 | Circuit breaker and outlier detection. Outlier detection never ejects the only host of a backend ([spec 021](../specs/021-backend-connections/spec.md)) | Envoy cluster | V1 |
| T-07 | Overload protection | Envoy `adaptive_concurrency` or `admission_control` | Later |
| T-08 | Canary and weighted routing | Envoy route | V1 |
| T-09 | Traffic mirroring | Envoy route | Later |
| T-10 | Response caching | Envoy `cache` | Later |
| T-11 | Fault and delay injection for testing | Envoy `fault` | Later |
| T-12 | Limit the age of the connections to a backend, so that an instance that Kubernetes removed loses its requests ([spec 021](../specs/021-backend-connections/spec.md)) | Envoy cluster | V1 (proposal) |

### Transformation and Protocols

| ID | Policy | Implementation | Phase |
| --- | --- | --- | --- |
| X-01 | Set, change, remove headers | Envoy `header_mutation` | MVP |
| X-02 | Rewrite path and host, redirects | Envoy route | MVP |
| X-03 | Transform JSON body | Wasm or `ext_proc` | Later |
| X-04 | SOAP to REST and back | external service (`ext_proc`) | Later |
| X-05 | REST to gRPC | Envoy `grpc_json_transcoder` | Later |
| X-06 | Compression | Envoy `compressor` | V1 |
| X-07 | Pass through WebSocket, SSE and gRPC | Envoy HCM and route | V1 |
| X-08 | AI traffic: token limits, MCP | open | Later |

### Logging and Observability

| ID | Policy | Implementation | Phase |
| --- | --- | --- | --- |
| O-01 | Message logging: metadata and selected headers as JSON | Envoy access log | MVP |
| O-02 | Message logging with body | external service (`ext_proc`) | V1 |
| O-03 | Mask sensitive fields before writing | together with O-02 | V1 |
| O-04 | Generate and propagate a correlation ID | Envoy HCM | MVP |
| O-05 | Metrics per API, client and policy | Envoy statistics | V1; Envoy's own statistics, read through the agent, in the MVP (decided, Andreas, 2026-12-23) |
| O-06 | Distributed tracing with OpenTelemetry | Envoy HCM | V1 |
| O-07 | Log targets: stdout, OTLP, Kafka | Envoy or collector | V1 |
| O-08 | Uniform error format for all policies | Envoy `local_reply_config` | MVP |
| O-09 | Turn every error response, of the gateway and of the backend, into a valid SOAP fault (decided as a policy of its own, open decision 28) | Envoy `local_reply_config` and `custom_response`, switched on per route | MVP (proposal) |

## Feature Wishlist: Platform

The platform makes sure definitions are validated, artifacts are loaded and changes take effect without downtime.

### Definitions and GitOps

| ID | Feature | Phase |
| --- | --- | --- |
| G-01 | Versioned YAML format for APIs, policies, artifacts and credentials | MVP |
| G-02 | JSON Schemas for editor autocompletion | MVP |
| G-03 | Environments (dev, test, prod) override values only, never structure | MVP |
| G-04 | Reusable policy sets, e.g. "partner-api" | V1 |
| G-05 | Mandatory platform policies that teams cannot remove | V1 |
| G-06 | Readable diff of changes in the pull request | V1 |
| G-07 | Detect drift between Git and the running gateway | V1 |
| G-08 | Rollback via Git revert | MVP |
| G-09 | Ownership per group and source | V1 |
| G-10 | Generate API scaffold from OAS or WSDL | Later |
| G-11 | Pipeline templates for configuration repositories (GitHub Actions, GitLab CI) | V1 |
| G-12 | Promotion rules between environments, e.g. prod only after the same revision was in test | V1 |
| G-13 | Version and stage of API documents: `development` or `stable`; stable versions never change, `prod` takes only stable ones; details in spec 009 (proposal) | V1; `spg validate` checks the form of the version from the MVP on (decided, Andreas, 2026-12-27) |
| G-14 | Take over API documents from the team's own repository, with all files they reference; details in spec 009 (proposal) | V1 |

### API Governance

Rules of the platform for how APIs are defined, documented, changed and retired. Required and forbidden policies are G-05. Proposal, details in [specs/008-api-governance](../specs/008-api-governance/spec.md).

| ID | Feature | Phase |
| --- | --- | --- |
| P-01 | Rulesets: the platform, or a group for its subtree, sets rules for API definitions; APIs are selected by label | V1 |
| P-02 | API metadata: description, documentation link, and the OpenAPI or WSDL document as fields of the API | MVP |
| P-03 | Rules as expressions over APIs, routes, plans, contracts and resolved policies | V1 |
| P-04 | Rules for OpenAPI documents in the Spectral ruleset format | V1 |
| P-05 | Detect incompatible changes of OpenAPI documents | V1 |
| P-06 | Introduce rules step by step: warn, then block new violations, then block all | V1 |
| P-07 | Time-limited exemptions from rules, approved by the level that issued the rule | V1 |
| P-08 | API lifecycle: deprecation, sunset and successor, announced to clients in response headers | V1 |
| P-09 | Governance report per API, group and rule | V1 |
| P-10 | Standard rulesets in the catalog as a starting point | V1 |
| P-11 | Rules for the content of WSDL documents | Later |
| P-12 | Switch an API off after its sunset date, configurable per API | V1 |
| P-13 | API versions: derived from the name, selectable in rulesets and bindings, rules between versions | V1 |
| P-14 | Rules for clients, e.g. a pinned credential version in prod (decided) | V1 |

### CLI for Pipelines

| ID | Command | Purpose | Phase |
| --- | --- | --- | --- |
| C-01 | `validate` | check schema, references and conflicts, without network access | MVP |
| C-02 | `render` | produce the Envoy configuration as files in a directory, with placeholders for credentials, without network access | MVP |
| C-03 | `diff` | difference to a version or to the running gateway | V1 |
| C-04 | `push` (formerly `apply`) | push the bundle to the OCI registry and move the environment's tag; with `--hold` the pipeline signs it with cosign first, and `push --existing` moves the tag after verifying (spec 007); `--wait` waits until the agents report the version as accepted (V1) | MVP |
| C-05 | `run` | start the gateway locally | V1 |
| C-06 | `test` | run sample requests against an API | V1 |
| C-07 | `policy new` | scaffold a custom policy | Later |
| C-08 | Output as JSON and JUnit, stable exit codes | for all commands | MVP |
| C-09 | `workload render` | produce the gateway workload: containers, Helm values, Kustomize patch, Deployment or Compose file | MVP (decided, open decision 3) |
| C-10 | `workload verify` | check a final manifest for required sidecars, digests and hardening | V1 |
| C-11 | `bundle` | pack rendered files, validator data and a manifest (bundle format version, source revision passed by the pipeline, artifact digests) into a bundle, without network access | MVP |
| C-12 | Scope selection | for all commands that read resources: `--group`, `--env` (both as comma-separated lists), `--changed-files` with paths from the pipeline, `-f <file>` or standard input, `--context` with `repository` or `platform`; details in spec 001. `gateway list` takes only `--env`, and `workload render` and `catalog import` none of them (specs 011 and 014) | MVP |
| C-13 | `explain` | show the resolved policy chain of an API or route and where each policy comes from, and which APIs a binding matches; details in spec 002 | MVP |
| C-14 | `report` | governance report: which API meets which rule, exemptions, lifecycle and affected clients; details in spec 008 | V1 |
| C-15 | `document import` | copy an API document into the configuration repository and set it at the API, without Git or network access; details in spec 009 (proposal) | V1 |
| C-16 | Explicit inputs | for all commands that read resources: `--platform <path>` and `--source [<group-path>=]<path>` name the files and what they may define; nothing is derived from directory or file names (decided, open decision 27; details in spec 001) | MVP |
| C-17 | `catalog import` | copy the standard definitions that `spg` carries into the configuration repository, one document per version, without changing existing versions; the result is committed (decided, open decision 12); details in spec 014 | MVP (decided, Andreas, 2026-12-29) |
| C-18 | `gateway list` | print the bundles of each gateway per environment, with their hosts, as input for the pipeline and the load balancer; details in spec 011 | MVP |
| C-19 | `ai` | help from a language model at the user's desk, not in pipelines: `ai new`, `ai fix`, `ai explain`; sends to a model the user chooses (decided, open decision 31; the rest is a proposal, see Writing Configurations with a Language Model); details in spec 017 | V1 |
| C-20 | `mcp` | local server for the Model Context Protocol that only reads: `validate`, `explain`, schemas and the policies of the catalog (proposal) | Later |
| C-21 | `lsp` | language server for editors that knows references, policy names and the options of a policy (proposal) | Later |

### Extensions and Artifacts

| ID | Feature | Phase |
| --- | --- | --- |
| E-01 | Custom policies as Wasm modules | MVP |
| E-02 | Custom policies as external services (`ext_proc`, `ext_authz`) | MVP for `ext_proc` services, in the gateway pod (E-11) and outside it (decided, Andreas, 2026-12-31; spec 019); V1 for `ext_authz` |
| E-03 | Policy catalog with version, schema, description and examples | V1; the definitions of the MVP policies with the MVP, because `catalog import` copies them (decided with C-17, spec 014), and their pages with them (decided, Andreas, 2026-12-31) |
| E-04 | Load artifacts: Wasm, OAS, WSDL, XSD, CA bundles | MVP for Wasm, OAS, WSDL and XSD, V1 for CA bundles |
| E-05 | Sources: OCI registry and local OCI image layout (narrowed, decided) | MVP |
| E-06 | Checksum is mandatory, a lockfile pins resolved versions | MVP |
| E-07 | Verify signatures, approved sources only; details in I-01 to I-15 | MVP for bundles, V1 for Wasm modules |
| E-08 | Swap at runtime without dropping connections | V1 |
| E-09 | Local state across agent restarts; new pods start from a registry mirror in the cluster (decided) | V1 |
| E-10 | SDK and test harness for custom Wasm policies | V1 for the harness; the helpers, the log test and the test of a built Go module in the MVP (E-14, E-16; spec 019) |
| E-11 | Local `ext_proc` services in the gateway pod, reachable only via Unix socket | MVP |
| E-12 | Load validator data (OAS, WSDL, XSD) at runtime without restarting the validator | MVP |
| E-13 | Generic `ext_proc` host that runs Wasm modules outside Envoy | Later |
| E-14 | Uniform, complete logs of all custom policies: identity, group, correlation and trace ID, result, reason, errors, four levels (decided as a ground rule, Andreas, 2026-12-23; spec 003) | MVP |
| E-15 | External policies: Wasm modules and `ext_proc` services that anyone builds in a repository of their own and that the platform team adopts (decided, Andreas, 2026-12-31; spec 019) | MVP |
| E-16 | Public, optional helpers for the authors of custom policies: the SDK (decided, Andreas, 2026-12-31; spec 019) | MVP |

### Credentials

| ID | Feature | Phase |
| --- | --- | --- |
| S-01 | References instead of values in all definitions | MVP |
| S-02 | Sources: file, and environment variable for local runs | MVP |
| S-03 | Sources: Vault (MVP, decided); cloud secret managers later. Kubernetes Secrets only as mounted files (S-02) | MVP for Vault |
| S-04 | Rotation without restart | MVP (built with spec 004) |
| S-05 | Client management with ID, secret hash and contract | MVP (specs 001 to 003) |
| S-06 | No secrets in logs, diffs and error messages | MVP |
| S-07 | Client certificates towards backends (mTLS), with rotation and expiry metric (spec 004) | V1 |

### Integrity and Signatures

Decided (Andreas, 2026-12-21): every artifact can be signed and verified, optionally. The IDs and phases are a proposal; details in [spec 007](../specs/007-artifact-signing/spec.md).

| ID | Feature | Phase |
| --- | --- | --- |
| I-01 | Every artifact class can be signed and verified, with one signature format | MVP |
| I-02 | Verification is opt-in per environment and artifact class: `enforce`, `warn`, `off` | MVP |
| I-03 | Trusted signers per environment: public keys or keyless identities, several at once for rotation | MVP for keys, V1 for keyless |
| I-04 | The pipeline signs the bundle with cosign between `push --hold` and `push --existing`; `spg` only verifies | MVP |
| I-05 | The agent verifies the bundle signature before reading content, also after a restart | MVP |
| I-06 | The agent verifies Wasm module signatures | V1 |
| I-07 | Signed release artifacts: binaries with the catalog they carry, images, Wasm modules, Helm chart | V1 |
| I-08 | Admission policy for container images, generated from the environment's trust | V1 |
| I-09 | Verification works offline: signatures travel with the artifact, trust roots with the configuration | MVP |
| I-10 | The signature of `spg` covers the catalog that it carries; catalog import verifies nothing of its own (decided, Andreas, 2026-12-29; spec 014) | V1, with I-07 |
| I-11 | Signed push receipts for promotion | Later |
| I-12 | Build provenance and SBOM as signed attestations | Later |
| I-13 | Protection against moving the environment tag back to an older, validly signed bundle | Later |
| I-14 | The agent can sign its status records; `push --wait` verifies them | V1 |
| I-15 | The pipeline can sign the workload output; the deploy step verifies it | V1 |

### Runtime and Deployment

| ID | Feature | Phase |
| --- | --- | --- |
| R-01 | Separate filter chain per group | MVP |
| R-02 | Container image with pinned Envoy version | MVP |
| R-03 | Deployment via Docker Compose and Kubernetes (Helm): a reference chart and a Compose file from `workload render` | MVP (decided, open decision 3) |
| R-04 | Deployment on VMs (systemd) and cloud container services | V1 |
| R-05 | Last valid configuration stays active on errors | MVP |
| R-06 | Changes without restart and with graceful connection draining | MVP |
| R-07 | Dropped: TLS terminates at the load balancer, certificates are managed there (see Open Decisions, item 1) | – |
| R-08 | Correct client IP behind load balancers | MVP |
| R-09 | Health and readiness only after configuration is loaded | MVP |
| R-10 | Admin interface reachable only via Unix socket | MVP |
| R-11 | Serve multiple gateways from one repository | MVP (decided, Andreas, 2026-12-23) |
| R-12 | Operation without internet access | Later |
| R-13 | Central xDS control plane instead of files | Later |
| R-14 | Hardened gateway pod: ServiceAccount token only for the agent, read-only root file systems, one UID per container | MVP (decided, open decision 3) |
| R-15 | Releases of the tool repository: the `spg` binaries, the images of the agent and the validators, the Wasm modules of the standard policies and the Helm chart, built and published by one workflow, and the SDK, whose tag is its release ([spec 015](../specs/015-release/spec.md)) | MVP (proposal: `catalog import`, C-17, needs published artifacts) |
| R-16 | Envoy settings without a field of their own: the platform writes them in the `Gateway`, in Envoy's field names, and `spg` merges them into what it renders ([spec 020](../specs/020-envoy-settings/spec.md)) | V1 (decided, Andreas, 2027-01-01) |

### Documentation

A website for the users of Symplegate, published with GitHub Pages (requested by Andreas, 2026-12-27). The IDs and phases are a proposal; structure, pages and build are in [spec 012](../specs/012-documentation-site/spec.md). Decided (Andreas, 2026-12-27): documentation and other prose follow the principles of William Zinsser's *On Writing Well*.

| ID | Feature | Phase |
| --- | --- | --- |
| D-01 | Documentation website for users, written in the tool repository and published with GitHub Pages | MVP |
| D-02 | One fixed form per type of page: tutorial, guide, concept, reference, policy page | MVP |
| D-03 | Reference pages generated from the sources: commands, JSON Schemas, finding codes, policy definitions | MVP for commands, kinds and findings; with E-03 for policies |
| D-04 | The site describes what exists; planned pages are outlines and are not published | MVP |
| D-05 | Checks in CI: build, links, generated data, and examples whose commands and outputs are run | MVP |
| D-06 | Search without an external service, and a text index for language models | MVP |
| D-07 | Documentation per release | V1 |
| D-08 | Prose follows the principles of *On Writing Well* (decided) | MVP |

### Language Model Assistance

Language models help users write configurations (requested by Andreas, 2026-12-27). Decided (open decision 31): `spg ai` is a command of `spg`, it sends to a model the user chooses, and no model is built into `spg`. The IDs, the phases and the other features are a proposal; the design is under Writing Configurations with a Language Model. [Spec 017](../specs/017-ai-command/spec.md) defines `spg ai` and the task set (L-04 to L-07).

| ID | Feature | Phase |
| --- | --- | --- |
| L-01 | Every field of the JSON Schemas has a description and an example, for editors, the documentation and language models | MVP |
| L-02 | Every finding carries a hint on how to fix it, in the text and the JSON output | V1 |
| L-03 | Agent skill and `AGENTS.md` that teach an agent the tasks in a configuration repository; a command copies them in, and the result is committed | V1 |
| L-04 | `spg ai`: write an API entry from a sentence or an API document, fix findings, explain a finding or a policy chain; every answer passes `validate`, and the result is a diff | V1 |
| L-05 | `spg ai` sends to a model the user chooses, also one on the user's machine; no model is built into `spg` (decided, open decision 31) | V1 |
| L-06 | `spg ai` prints what it would send, for a program that `spg` does not reach | V1 |
| L-07 | A set of tasks with expected results that measures whether a model writes valid configurations | V1 |
| L-08 | `spg mcp`: local server for the Model Context Protocol that only reads | Later |
| L-09 | Optional step in the pipeline templates: a summary of the change and a proposed fix per finding in the pull request; it never blocks | Later |
| L-10 | `spg lsp`: language server that knows references, policy names and the options of a policy | Later |

### Open-Source Project

What must be in place before the repository becomes public (open decision 8; requested by Andreas, 2026-12-27). Decided (Andreas, 2026-12-27): the license is the Apache License 2.0. Decided (Andreas, 2026-12-29): every commit is signed off. Decided (Andreas, 2027-01-01): the project gets the name Symplegate before the release, the short name `spg`, and the organization `symplegate` as owner; the Git history stays. The IDs, the phases and the features are a proposal; the reasons for the license, the check of the name and the rules are in [spec 013](../specs/013-open-source-release/spec.md).

| ID | Feature | Phase |
| --- | --- | --- |
| F-01 | One open-source license for the whole repository, the Apache License 2.0 (decided), with `LICENSE` and `NOTICE` in its root | MVP |
| F-02 | Every release artifact carries the licenses of the third-party code it contains | MVP |
| F-03 | CI fails if a dependency has a license that is not on the allowed list | MVP |
| F-04 | Rules for contributions in `CONTRIBUTING.md`; every commit is signed off (decided) | MVP |
| F-05 | Security reports through a private channel; `SECURITY.md` states the channel, the answer times and the supported versions | MVP |
| F-06 | A code of conduct | MVP |
| F-07 | Forms for issues and a template for pull requests | MVP |
| F-08 | The tree and the history hold no secret; CI scans every pull request | MVP |
| F-09 | Name (Symplegate), owner (the organization `symplegate`), module path, image names (`ghcr.io/symplegate/...`) and site address (`https://symplegate.org/`) are final before the first public release (all decided) | MVP |
| F-10 | A statement of who decides and how someone becomes a maintainer | Later |

## Draft: Standard Policy Format

The format separates **what** a policy offers from **how** Envoy implements it. Teams see only the name and the configuration. The implementation can be swapped later without changing API definitions.

### Using Policies in an API

The order of the list is the execution order.

```yaml
# excerpt from groups/sales/orders/group.yaml
apis:
  orders:
    host: orders.example.com
    upstream: https://orders.internal
    policies:
      - ref: spg-ip-allow-list@1
        config:
          allow: [10.0.0.0/8]
      - ref: spg-jwt@1
        config:
          issuer: https://login.example.com
          audiences: [orders]
          jwksUri: https://login.example.com/jwks
      - ref: spg-rate-limit@1
        config:
          requests: 100
          per: 1m
      - ref: spg-oas-validation@1
        config:
          spec: files/api-specs/orders/openapi.yaml
      - ref: spg-message-logging@1
        config:
          headers: [x-request-id]
```

### Defining a Policy

A definition has two sections. Teams see and use `interface`. `implementation` belongs to the platform only and may change as long as the interface stays the same; such a change is only a new minor or patch version. Example for a built-in Envoy filter:

```yaml
# platform/policy-definitions/spg-rate-limit/1.0.0.yaml, shortened
apiVersion: symplegate.org/v1alpha1
kind: PolicyDefinition
metadata:
  name: spg-rate-limit
  version: 1.0.0
spec:
  interface:                        # visible to teams
    category: traffic
    directions: [request]
    capabilities: [can-reject]
    configSchema:
      type: object
      required: [requests, per]
      properties:
        requests: { type: integer, minimum: 1, x-merge: min }
        per: { type: string, x-type: duration }
        burst: { type: integer, minimum: 1, x-merge: min }
  implementation:                   # platform only
    type: envoy
    filter: envoy.filters.http.local_ratelimit
```

For custom policies only the `implementation` block changes; one that reads the body also declares it, for the `extProc` example with `capabilities: [reads-body, can-reject]` (`DEF_NEEDS`, spec 003):

```yaml
# Wasm module in the gateway
implementation:
  type: wasm
  image: registry.internal/gateway/policies/header-guard:1.0.0
  digest: sha256:4b1e...

# external service
implementation:
  type: extProc
  service: oas-validator
  needs: [requestHeaders, requestBody]
  timeout: 200ms
  onFailure: deny
```

### Choosing an Implementation Type

| Type | Suited for | Drawback |
| --- | --- | --- |
| `envoy` | everything Envoy already does | limited to the filter's options |
| `wasm` | small, fast logic on headers | limited libraries, a crash affects the gateway |
| `extProc` | body validation, OAS, WSDL, large libraries | extra network call and separate operations |
| `extAuthz` | pure yes/no decisions | no general body transformation |

Envoy rates the security posture of its Wasm extension as unknown and recommends it only when clients and backends are trusted ([Envoy documentation](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/wasm/v3/wasm.proto)). Decided: clients are not trusted, and the first Wasm policies are still part of the MVP (E-01). The risk is accepted and reduced as follows:

- **Only modules that the platform adopts.** The platform team pins every Wasm module by digest in a definition among the platform inputs, whoever built it: Symplegate, the organization or someone else (decided, Andreas, 2026-12-31; spec 019). It reviews a foreign module first, because Envoy does not hold a module to its capabilities. Teams can propose modules but cannot load their own (E-06, E-07).
- **No measure rests on secrecy.** The modules of Symplegate and their source are public (open decision 8). An organization can keep its own modules in a private registry, but a binary can still be analyzed.
- **Fail closed.** If a Wasm policy fails, the request is denied; there is no option to let it pass (specs 001 and 003).
- **Isolation from secrets.** The Vault token stays in the agent container, not in Envoy (see Agent as Sidecar).
- **Untrusted bodies go to `ext_proc`.** Decided: parsing untrusted bodies (V-01 to V-04, V-06, X-03) runs in a separate process via `ext_proc`, not in Envoy, so a parser flaw cannot affect Envoy or other APIs (see Local ext_proc Services). Wasm stays for small logic on headers.
- **Proposal:** the test harness (E-10) includes fuzzing with malformed input.

Decided (Andreas, 2026-12-31; [spec 019](../specs/019-external-policies/spec.md)): a policy comes from Symplegate, from the organization or from someone else, and the platform team decides which ones it adopts. The author chooses between a Wasm module and an `extProc` service. The platform team chooses where a service runs: in the pod of the gateway, or on its own.

### Names of Policies

Decided (Andreas, 2026-12-23, open decision 29). The standard definitions are copied into the configuration repository of the platform (C-17) and stand there next to the platform's own definitions. Without a rule, a later release could bring a policy whose name the platform already uses.

- **`spg-` marks what Symplegate ships.** Every standard policy has this prefix, e.g. `spg-jwt`. It is reserved: own policies of an organization must not use it. `spg validate` checks this (`POLICY_NAME_RESERVED` in [spec 002](../specs/002-policy-resolution/spec.md)). For everything else own names stay free, e.g. `geo-block` or `audit-log`.
- **The name says what a policy does, not how it is built**, so it contains no `wasm`, `ext-proc` or `envoy`. The implementation can then change without a change in any API definition.
- **Lower case with hyphens**, at most 63 characters, as for every name (spec 001).
- **No version in the name.** The version stands behind the `@`. Only the name of a local service contains the version of its image, because two releases run side by side during an update (spec 010).
- **The same name everywhere**, so that a log line, an image and a definition can be matched without a table:

| Where | Form | Why the name is valid there |
| --- | --- | --- |
| definition, references, `id` of an instance, fields `policy` and `id` of a log line | `spg-oas-validation` | name pattern of spec 001; the log is JSON |
| last part of a container image or Wasm artifact | `…/spg-oas-validation:1.0.0` | repository names consist of lower case letters and digits, separated by hyphens, among others (documented, [OCI distribution specification](https://github.com/opencontainers/distribution-spec/blob/v1.1.1/spec.md)) |
| local service, its socket and container | `spg-oas-validation-1-0-0`, `service-spg-oas-validation-1-0-0` | also a valid DNS label, which Kubernetes requires for container names (documented in the source, [types.go](https://github.com/kubernetes/api/blob/master/core/v1/types.go), `Container.Name`); names that are too long are shortened (spec 011) |
| metrics | label value, e.g. `policy="spg-oas-validation"`, never a part of the metric's name | label values may contain any character, while names should consist of letters, digits, `_` and `:` (documented, [Prometheus data model](https://github.com/prometheus/docs/blob/main/docs/concepts/data_model.md)). Envoy itself replaces a hyphen in the names of its statistics by `_` in the Prometheus format (documented in the source, `prometheus_stats.cc` in v1.40.2) |
| release tags and directories of the tool repository | `validators/spg-oas-validation/v1.0.0`, `wasm/policies/spg-client-contract/` | – |

The rule does not cover the renderer's own adapters such as `spg.access_log`, which are written like Envoy's filter names in `implementation.filter`, nor error codes and facts.

**Standard policies.** `spg-size-limit` and `spg-cors` are new names (proposal); the others are the names used so far, with the prefix. Policies without a definition yet, e.g. for timeouts and rewrites, get their name by the same rules.

| Name | Feature | Phase |
| --- | --- | --- |
| `spg-client-contract` | A-02, A-03 | MVP |
| `spg-jwt` | A-01 | MVP |
| `spg-ip-allow-list` | A-05 | MVP |
| `spg-contract-rate-limit`, `spg-rate-limit` | T-01 | MVP |
| `spg-size-limit` | V-05 | MVP |
| `spg-oas-validation`, `spg-wsdl-validation` | V-01, V-02 | MVP |
| `spg-cors` | V-08 | MVP |
| `spg-header-mutation` | X-01, V-07 | MVP |
| `spg-access-log` | O-01 | MVP |
| `spg-soap-fault` | O-09 | MVP |
| `spg-message-logging` | O-02 | V1 |
| `spg-hmac-signature` | A-11 | Later |

- **Adapting a standard policy** (proposal). A platform that needs other options, defaults or limits writes a definition with a name of its own and the same `implementation`. If it changed the copy of `spg-size-limit` instead, the next import would add a newer version, `@1` would select it, and the change would no longer apply. The import warns about a changed copy (`CATALOG_MODIFIED`, spec 014). Only `image` may differ in the copy, for a registry mirror; the import writes it with `--mirror`, and the digest stays the same. Plans always use `spg-rate-limit` (spec 001); the platform bounds them with a rule for plans (P-03).
- **Rulesets of the catalog** (P-10) have no prefix (proposal): they are templates that the platform adapts after copying, so they belong to the platform from then on.

## Resource Model

A team maintains one file per group, `group.yaml`, for everything the group owns: its clients as a consumer and its APIs with plans and policies as a provider. Contracts are separate files because the providing team approves them and they have their own lifecycle. Every resource states explicitly what it is, and the command line names the files to read; `spg` derives nothing from the name or place of a file (decided, see Explicit Inputs Instead of a Fixed Layout). Secrets are located by convention, and defaults come from definitions and the platform. The exact format and validation rules are in [specs/001-resource-model](../specs/001-resource-model/spec.md).

### Example Arrangement of a Configuration Repository

`spg` prescribes no layout (decided, Andreas, 2026-12-22, C-16). The arrangement below is the one that the examples in this document and in the specs use. An organization can arrange and name its files and directories in any other way and tells `spg` with `--platform` and `--source` where they are.

```text
platform/
├── environments/<env>.yaml                    # incl. secret store
├── policy-definitions/<name>/<version>.yaml   # incl. Wasm image and digest
├── policies/  policy-bindings/  exemptions/  label-definitions/   # optional
├── rulesets/                                  # optional, proposal: rules for API definitions (spec 008)
└── files/                                     # optional: api-rules/ (spec 008), policy-data/, trusted-roots/ (spec 007)
groups/<path>/                                 # nested, e.g. groups/sales/orders/
├── group.yaml                                 # owner, clients, APIs with plans and policies
├── group.<env>.yaml                           # optional: values for one environment
├── contracts/<client-group-path>/<client>.<api>.yaml
├── files/                                     # optional: api-specs/ (OAS, WSDL, XSD), api-rules/, ca-certificates/ (spec 004), policy-data/
└── <subgroup>/                                # optional, same arrangement
```

| Team | Writes |
| --- | --- |
| Consuming team | one entry under `clients` in its group's `group.yaml`; an access request via `spg access request`, which creates a contract file |
| Providing team | its APIs with plans and policies in its group's `group.yaml`; approves contract pull requests |
| Platform team | environments, policy definitions, platform policies, bindings and exemptions |

### Resources

| Resource | Location in the example | Maintained by | Purpose |
| --- | --- | --- | --- |
| `Group` | `groups/<path>/group.yaml` | owning team | owner, clients, APIs with plans, policies and routes; optional group policies, bindings, exemptions |
| `GroupOverride` | `groups/<path>/group.<env>.yaml` | owning team | values for one environment, never structure; refers to its group with `metadata.group` and has no name of its own (decided, Andreas, 2026-12-23) |
| `Contract` | `groups/<provider-path>/contracts/` | requested by consumer, approved by provider | grants a client one API with one plan |
| `Environment` | `platform/environments/` | platform team | environment name, secret store, trusted signers, addresses of the policy services outside the pods (specs 007 and 019) |
| `PolicyDefinition` | `platform/policy-definitions/` | platform team | template of a policy: interface and implementation, incl. Wasm module |
| `Policy` | `platform/policies/` or `policies` in `group.yaml` | platform or owning team | configured use of a definition, when several APIs or bindings share it (from V1) |
| `PolicyBinding` | `platform/policy-bindings/` or `policyBindings` in `group.yaml` | platform or owning team | required and forbidden policies for many APIs |
| `Exemption` | `platform/exemptions/` or `exemptions` in `group.yaml`, at the level of the rule | requested by the owning team, approved by the level of the rule | time-limited exemption from a rule |
| `LabelDefinition` | `platform/label-definitions/` | platform team | optional: allowed values of a label and whether every API must set it (spec 002) |
| `Ruleset` | `platform/rulesets/` or `rulesets` in `group.yaml` | platform or owning team | proposal: rules for the definition of APIs, checked by `spg validate` (spec 008) |
| `Gateway` | `platform/gateways/` | platform team | one gateway: which APIs it serves, images of Envoy and agent, bundle repository, resources (specs 003 and 011) |
| `GatewayOverride` | `platform/gateways/` | platform team | values of a gateway for one environment, one bundle or both (spec 011) |

`Client` always means the registered API consumer, not the sender of a request in Envoy's sense, such as the load balancer. Clients and APIs are entries in `group.yaml`, not separate files.

### Relationships

- **Contract to plan:** exactly one plan per contract, one plan in many contracts. A plan is the configuration of a rate limit per client: the `rateLimit` field is validated against the `configSchema` of the `spg-rate-limit` definition. The limit applies only where a policy applies it, such as `spg-contract-rate-limit`; `spg validate` warns about an API whose plans limit nothing (decided, Andreas, 2026-12-31; [spec 002](../specs/002-policy-resolution/spec.md)). Further limits such as a daily quota get their own field later.
- **Plan to API:** a plan always belongs to one API. `gold` at Orders and `gold` at Invoices are different plans.
- **Client to API:** at most one contract per pair: a contract's identity is its `client` and `api`, so a second contract for the same pair is `LOAD_DUPLICATE` (spec 001). Environments are listed in the contract.
- **Client to secret:** the secret hash is found at `<pathPrefix>/<group-path>/<client>` in the environment's secret store, with up to two hashes for rotation.

```mermaid
flowchart LR
    subgraph orders["groups/sales/orders (consumer)"]
        CL["group.yaml<br/>clients: orders-app"]
    end
    subgraph billing["groups/billing (provider)"]
        API["group.yaml<br/>apis: invoices<br/>plans: basic, gold"]
        CO["contracts/sales/orders/<br/>orders-app.invoices.yaml"]
    end
    subgraph platform["platform/"]
        ENV["environments/prod.yaml<br/>secret store"]
        PD["policy-definitions/"]
    end
    CO -->|client| CL
    CO -->|api, plan| API
    API -->|policies ref| PD
    CL -. secret by convention .-> ENV
```

*The contract connects one client with one API and one plan. Arrow = references.*

```yaml
# groups/sales/orders/group.yaml
apiVersion: symplegate.org/v1alpha1
kind: Group
metadata:
  name: sales/orders
spec:
  owner: team-orders@example.com
  clients:
    orders-app: {}
---
# groups/billing/group.yaml
apiVersion: symplegate.org/v1alpha1
kind: Group
metadata:
  name: billing
spec:
  owner: team-billing@example.com
  apis:
    invoices:
      host: invoices.example.com
      upstream: https://invoices.internal
      plans:
        basic: { rateLimit: { requests: 10, per: 1s } }
        gold:  { rateLimit: { requests: 100, per: 1s } }
      policies:
        - ref: spg-jwt@1
          config: { issuer: https://login.example.com, audiences: [invoices], jwksUri: https://login.example.com/jwks }
---
# groups/billing/contracts/sales/orders/orders-app.invoices.yaml
apiVersion: symplegate.org/v1alpha1
kind: Contract
spec:
  client: sales/orders:orders-app
  api: billing:invoices
  plan: gold
  environments: [test, prod]
  reason: Create invoices for orders
  expires: 2027-12-31
```

The consuming team requests access with `spg access request`, which only writes the contract file, to `-o <file>` or standard output (spec 006, not written); the pipeline opens the pull request. Per `CODEOWNERS`, the providing team must approve. Changing the plan is also a change to the contract. `overrides` allows exceptions for individual contracts, for example `requests: 250`.

### Suspending, Revoking and Expiring Contracts

| Action | How | When |
| --- | --- | --- |
| Suspend | `suspended: true` with `reason` | temporarily, e.g. abuse or an incident; lifted by resetting the value |
| Revoke | delete the contract file | permanently; history stays in Git, new access needs a new request |
| Expire | `expires` | automatically at the end of that day (UTC), without a new push |

Revoking and expiring remove the client from the document of `spg-client-contract`; a suspended contract stays there with its status, so the client gets `403 contract_suspended` and not `403 no_contract` (decided, Andreas, 2026-12-27). For urgent cases the agent can be triggered to apply the update immediately. Expiry is only a warning in `spg validate`; the renderer leaves expired contracts out, so without `--strict` time passing never blocks unrelated pull requests.

Expiry takes effect on the gateway without a pipeline run, so a failed pipeline cannot keep access open. Decided: the bundle carries, for every upcoming expiry, the files that change and the instant, and the agent replaces them at that instant. The agent needs no knowledge of contracts or policies, and every future state is validated in the pull request (spec 002, "Time slices"; bundle and agent in specs 005 and 004).

### Groups and References

Decided (open decision 13). An organization is a tree, e.g. a division with departments and teams. Resources are therefore owned by groups, which can be nested. A group defines where a name is unique and who owns a resource, like a Kubernetes namespace; unlike a namespace, it inherits from the groups above it. Platform resources belong to no group, like `ClusterRole` in Kubernetes.

```text
groups/
├── sales/
│   ├── group.yaml                       # kind: Group, metadata.name: sales
│   └── orders/
│       ├── group.yaml                   # metadata.name: sales/orders
│       ├── group.prod.yaml              # optional: values for prod
│       ├── contracts/billing/billing-app.orders.yaml   # billing-app uses the API orders
│       └── files/
└── billing/
    ├── group.yaml
    └── contracts/sales/orders/orders-app.invoices.yaml   # orders-app uses the API invoices
```

- **Exactly one owning group per resource.** A client or API belongs to the group whose `group.yaml` lists it. Cross-cutting categories stay labels. With several owning groups, bindings of groups that are not ancestors of each other would have no order, locked fields would conflict, and it would be unclear who approves an exemption. Several groups can be selected at once only in the CLI.
- **Identity is the group path.** `metadata.name` holds the full path (`sales/orders`); where the file lies plays no part. Segments follow the name pattern and must not contain `--`. At most four levels. Every group above a group has a `Group` of its own, also when it only structures.
- **Inheritance down the tree.** The cascade runs from the platform and the environment through every group from the root down to the owning group, then to API and route. Lower levels may only tighten. `owner` is required at the top level and inherited below. Named policies are looked up from the group where the entry is written up to the platform, not from the group of the API it applies to (spec 002). An exemption lives with the group that issued the rule. `CODEOWNERS` assigns the paths of a group's source to its team, and `--source <group-path>=<path>` makes sure that these paths define nothing but this group and the groups below it.
- **Within the own group** the name is enough, e.g. `policy: audit-log` in an API.
- **Across groups** the form is `<group-path>:<name>`, because the path itself contains `/`: `client: sales/orders:orders-app`, `api: billing:invoices`. This is allowed only in the contract, the one resource that grants access, and in `scope.api` and `scope.client` of an exemption (spec 001). It corresponds to `ReferenceGrant` in the Kubernetes Gateway API, which also lives with the referenced side.
- **Platform resources** can be referenced anywhere without prefix, e.g. `ref: spg-jwt@1`.
- **Contracts** belong to the providing group, the group of their `api`, and must come from an input that may define it. In the example they lie under `contracts/<client-group-path>/<client>.<api>.yaml`.
- **Selectors** get the built-in label `symplegate.org/group` with the path and an operator for subtrees, e.g. `symplegate.org/group: Under [sales]`.
- **Envoy:** one HCM per group that has APIs, named by its path with `--` between segments (`sales--orders`), so names stay within `a-z`, `0-9` and `-` (spec 005).

Access is always referenced explicitly, never via label selectors. The consuming team sets the labels on its own resources and could otherwise grant itself access. Selectors exist only in `PolicyBinding`, `Ruleset` and `Gateway`; none of them grants access.

**CLI.** `--group` and `--env` take comma-separated lists and can be repeated. A group selects its whole subtree, and a leading `/` is optional. Every command that reads resources also takes the inputs `--platform` and `--source` (C-16); shorter examples elsewhere in this document leave them out.

```text
spg validate --platform platform/ --source groups/ --group sales/orders,billing --env test,vprod,prod
spg render --platform platform/ --source groups/ --gateway external --env prod --group sales -o out/   # preview of the subtree
```

### Environments and Secrets

```yaml
# platform/environments/prod.yaml
apiVersion: symplegate.org/v1alpha1
kind: Environment
metadata:
  name: prod
spec:
  secretStore:
    type: vault
    address: https://vault.internal:8200
    auth: { method: kubernetes, role: gateway-agent }
    pathPrefix: kv/gateway
```

- **No credential configuration for clients.** The hash of `billing/billing-app` is at `kv/gateway/billing/billing-app`. A client may override the path with `credential.path` if needed.
- **Vault stores only the hash.** Decided: secrets and their hashes are created outside Symplegate, by the organization's existing secret management. Symplegate only expects the SHA-256 hash at the client's path.
- **`spg` never connects to Vault and never sees values.** It knows only the reference: it validates the `secretStore` of the `Environment` and passes it on to the agent via the workload, and the renderer writes placeholders with the client's path into the bundle.
- **Only the agent on the gateway resolves them**, see Delivery.
- **Envoy's `config_dump` contains the hash, not the secret.** The admin interface is therefore available only via a Unix socket.

Environment-specific values of a group go into `group.<env>.yaml`. It can change the values that `group.yaml` sets, and set the secret-store values `credential.path`, `credential.version` and `upstreamTls.clientCertificate.version`, but never add or remove clients, APIs or plans. A list keeps its length and replaces the list of `group.yaml` as a whole, so an API keeps its number of routes and policy entries, while a route, with its policies, or a policy entry can be replaced (spec 001, GroupOverride).

### Explicit Inputs Instead of a Fixed Layout

Decided (Andreas, 2026-12-22, open decision 27, C-16): `spg` prescribes no repository layout, because organizations differ in their structure and in their terms. The pipeline of an organization knows its arrangement and passes the files to `spg`. Spec 001 works this out as variant C below with an optional binding, so that B is C without `<group-path>=`. Andreas ruled out the fixed layout (A); the choice between B and C and the details in spec 001 (which files are read, several resources per file, `FILE_UNUSED`, paths in output) are proposals.

This section keeps the analysis behind the decision. Until then `spg` derived meaning from where a file lies, and the question was whether options that name the files can replace the layout completely. "Today" below means the state before the decision.

**Short answer.** Yes, with one part that can only move, not disappear. Every resource file already says what it is (`kind`, `metadata.name`, `client` and `api` of a contract), and spec 001 already defines a loader that ignores paths: the one behind `-f`. What the layout adds is partly a repetition of the content and partly replaceable by options. The part that stays is approval. Git hosting assigns reviewers by path only (GitHub: documented, [about code owners](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/about-code-owners); other hosts: assessed), so something must state what the files below a path may define. Today the layout does that silently; without it, an option does.

**What the layout does today.**

| Job | How | Exists only for this |
| --- | --- | --- |
| 1. Find the files | `spg` walks `platform/` and `groups/` and expects one path pattern per kind | `LOAD_UNKNOWN_FILE`, the rules for which files are read |
| 2. State the identity a second time | directory and file name repeat `kind`, `metadata.name`, version, environment and a contract's `client` and `api` | `PATH_MISMATCH`, `GROUP_MISSING`, the reserved names `files` and `contracts` in `GROUP_SEGMENT`, the form of contract paths |
| 3. Anchor everything relative | file references start at the group or platform directory; `files/` has one directory per purpose; the version of a WSDL document is a directory name (spec 009); `--changed-files` maps path patterns to a scope; `--base` reads `groups/`; `spg access request` and `spg document import` know where to write | `FILE_LOCATION`, `FILE_UNUSED`, the path table of `--changed-files` |
| 4. Bind identity to approval | platform kinds are accepted only below `platform/`, a group's resources only below `groups/<path>/`, a contract only in the directory of the providing group; `CODEOWNERS` names these paths | the guarantee behind `PATH_MISMATCH` and `LOAD_UNKNOWN_FILE` |

Jobs 1 to 3 can go. Job 4 is the reason the layout is more than a convenience: without it a team could put a contract for another group's API, an override for another group, a platform binding or a top-level group that escapes its parent's bindings into a file that only the team itself approves.

**Principle.** The content says what a resource is. The command line says which files are read and with which authority. Nothing is derived from the name of a directory or file.

**Variants.**

| | A: fixed layout (today) | B: free files | C: free files, bound sources | D: lists in files |
| --- | --- | --- | --- | --- |
| Files lie | in `platform/` and `groups/<path>/` | anywhere | anywhere | anywhere |
| `spg` finds them | by walking both directories | `--platform <path>`, `--source <path>` | `--platform <path>`, `--source <group>=<path>` | root files on the command line; each resource lists its files |
| Who may define what | the path equals the identity | platform kinds only via `--platform`; any other file may define any group | as B, and a source defines only its group and the groups below | a file defines what the file above it lists |
| Options per call | none | two | one per owner | one per top-level group |
| Approval by path is guaranteed | yes | only for the platform | yes | yes |

A is the layout above. B and C use the same options and differ only in `<group>=`:

```text
platform/                                    # any structure, e.g. as today
teams/
├── sales/
│   ├── sales.yaml                           # kind: Group, metadata.name: sales
│   └── orders/
│       ├── orders.yaml                      # kind: Group, metadata.name: sales/orders
│       ├── orders.prod.yaml                 # kind: GroupOverride, group sales/orders, environment prod
│       ├── access/billing-app.yaml          # kind: Contract, api: sales/orders:orders
│       └── openapi/orders-1.4.2.yaml        # data, named in orders.yaml as openapi/orders-1.4.2.yaml
└── finance/billing-gateway/
    ├── billing.yaml                         # kind: Group, metadata.name: billing
    └── granted/orders-app.invoices.yaml     # kind: Contract, api: billing:invoices
```

```text
# B: everything below teams/ may define any group
spg validate --platform platform/ --source teams/

# C: one source per owner
spg validate --platform platform/ \
             --source sales=teams/sales/ \
             --source sales/orders=teams/sales/orders/ \
             --source billing=teams/finance/billing-gateway/
```

```text
# CODEOWNERS for C: one line per source
/platform/                        @acme/platform
/teams/sales/                     @acme/sales
/teams/sales/orders/              @acme/orders
/teams/finance/billing-gateway/   @acme/billing
```

- **`--platform <path>`** names a file or directory, can be repeated, and is the only place from which platform kinds are accepted (`Environment`, `PolicyDefinition`, `Policy`, `PolicyBinding`, `Exemption`, `LabelDefinition`, `Ruleset`, `Gateway`, `GatewayOverride`).
- **`--source [<group>=]<path>`** names a file or directory with `Group`, `GroupOverride` and `Contract` resources. With `<group>=`, every resource read from it must belong to that group or a group below it: a `Group` by `metadata.name`, a `GroupOverride` by `metadata.group`, a `Contract` by the group of its `api`. The longest matching path decides.
- **Directories are read recursively.** A YAML file whose first document has the key `apiVersion` is a resource file; every other file is data and is read only when a resource names it.
- **In C, the team `orders` cannot grant itself access.** A contract for `billing:invoices` in its own directory is refused, where B would accept it:

```text
teams/sales/orders/access/self-service.yaml:5:8: error SOURCE_GROUP api billing:invoices belongs to group billing, but this file is read from the source of sales/orders
```

D follows Kustomize: only root files are passed, and every resource lists the files that belong to it.

```yaml
# teams/sales/orders/orders.yaml, variant D, excerpt
kind: Group
metadata: { name: sales/orders }
spec:
  include: [orders.prod.yaml, access/billing-app.yaml]
```

Not pursued: D, because every new contract and override also changes a list in `group.yaml`, which removes the separate lifecycle of contracts, or the list uses patterns, which is a layout under another name. One option per kind (`--environment <file>`, `--policy-definition <file>`), because it states the kind a second time and brings `PATH_MISMATCH` back as an option mismatch. Authority from the nearest `Group` file above a file, because it needs no options but again derives meaning from position.

**What replaces what in B and C.**

| Today, from the path | Explicit |
| --- | --- |
| `spg validate [path]` walks `platform/` and `groups/` | `--platform` and `--source` name files and directories |
| the directory states the kind, the file name the identity | `kind`, `metadata` and a contract's `client` and `api` only; two files with the same identity are `LOAD_DUPLICATE` |
| a group's directory path is its name | `metadata.name` only; `sales/orders` lies below `sales` by its name; `GROUP_MISSING` means that the `Group` above is not among the inputs |
| platform level means below `platform/` | passed with `--platform`; a platform kind in a source is `SOURCE_KIND` |
| a contract lies in the providing group's directory | the group of `api` must match the source (`SOURCE_GROUP`, only C) |
| file references start at the group or platform directory | they start at the file that names them, as `$ref` does in OpenAPI; a file outside the source of that resource is refused |
| `files/api-specs/`, `files/policy-data/` and the other purpose directories | none; the field already decides the type |
| the directory name is the version of a WSDL document | a field next to `wsdl` (spec 009) |
| `--changed-files` matches path patterns | a changed path is looked up among the files read: a resource file selects by its kind, as the table of spec 001 does by path, and a data file selects the resources that name it |
| `--base <dir>` reads `groups/` of the base | the same sources, read below `<dir>` |
| `spg access request` and `spg document import` write to a known place | they write to `-o <file>`, `--to <dir>` or standard output |
| `CODEOWNERS` on `platform/` and `groups/<path>/` | one line per `--platform` and `--source` (C) |

`-f` stays as it is: resources from a file or standard input that replace loaded ones by identity, for previews and editor buffers. Scope selection with `--group` and `--env` stays as well; both already work on names.

**What is lost.**

- **The call without options.** Every command needs the inputs, and every pipeline job must pass the same ones. A new group with owners of its own needs a new `--source`, in addition to the `CODEOWNERS` line it needs today as well.
- **Completeness by construction.** Today everything below `groups/` is the repository. A list can miss an entry, and because the agent replaces the whole configuration, a bundle rendered without one source removes its APIs from the gateway. Passing directories, keeping the list in one place and `diff` (C-03) before `push` reduce the risk.
- **A known place for every resource.** People, documentation and writing commands can no longer derive a path. With bound sources `validate` still reports a contract that lies outside the provider's source.
- **Checks on data files.** `FILE_LOCATION` no longer checks the purpose of a directory, only that a named file lies inside the input of its resource. `FILE_UNUSED` covers only YAML files below a directory input (spec 001).
- **Fewer suppressed findings.** Without the path, `spg` cannot tell what an unreadable file was meant to define, so findings that only follow from the missing resource are reported as well (spec 001, Follow-up findings).
- **Finer approval inside a group.** A separate owner for `contracts/` works today because a contract can lie nowhere else. Inside a source, any file may hold one.
- **Deleted files and changed identities.** `--changed-files` cannot tell what a deleted path was or what identity a changed file had; spec 001 does not read the file in `--base`. A deleted path selects everything the path's source may define, and a changed file selects by what it holds now, so a run without `--changed-files` reports the resources that reference an identity renamed in place.
- **The same look of every configuration repository,** unless teams follow a recommended layout voluntarily.

**What is gained.**

- **One loader instead of two.** The repository loader with its path pattern per kind goes; what remains is the loader behind `-f`.
- **Fewer rules.** `PATH_MISMATCH`, `LOAD_UNKNOWN_FILE`, `LOAD_MULTI_DOC`, the purpose directories below `files/`, the reserved group names, the form of contract paths, the path table of `--changed-files` and the rules for which files are read go. New are `LOAD_DUPLICATE`, `SOURCE_KIND` and `SOURCE_GROUP`.
- **Identity is stated once,** so it cannot disagree with itself.
- **Other arrangements become possible:** configuration next to the service code, one repository per team, the platform in a repository of its own, without rebuilding `groups/<path>/` in each.
- **The approval boundary is visible** as one line per owner instead of a property of path patterns.
- **It fits the later step to CRDs** (spec 001). A cluster has no directories, so whatever the layout carries would have to move into the content then.
- **Test cases are a few files,** not directory trees.

Other tools work the same way. Kong's decK takes state files, directories and standard input as arguments and has no layout (documented, [deck gateway sync](https://developer.konghq.com/deck/gateway/sync/)). MuleSoft Flex Gateway in local mode takes a resource's kind from `kind` and links a `PolicyBinding` to its API with `targetRef` (documented, [configuration reference](https://docs.mulesoft.com/gateway/1.12/flex-local-configuration-reference-guide)). Neither states which path may define what (assessed); that is what C adds for several teams in one repository.

**Not covered.** The proposal removes what is derived from paths. Conventions inside the content stay: inheritance through the group tree by name, the secret location `<pathPrefix>/<group-path>/<client>`, the API version in the name, plans that use the `spg-rate-limit` definition, and defaults from definitions.

**Outcome.** `spg` stops knowing any layout. The layout that spec 001 had until then stays as the arrangement of the examples, of the example repository and of the pipeline templates (G-11), which carry the options. A repository in that arrangement stays valid: `spg validate --platform platform/ --source billing=groups/billing/ --source sales=groups/sales/` reads it unchanged, except that file references in platform resources start at their own file (`../files/trusted-roots/github.json` in `platform/environments/prod.yaml`). A source without `<group-path>=` is unbound, as in B, which fits a repository with a single owner.

**Changes in the specs.**

| Where | Change |
| --- | --- |
| Spec 001 | the layout is an example; loading by `--platform` and `--source`; findings as listed above; file references relative to the naming file; `--changed-files` by kind; `[path]` and `--platform <dir>` are gone, and `--context platform` only declares the inputs incomplete; `plan.md` and `tasks.md` follow with the implementation |
| Spec 002 | an exemption from a platform rule is a platform resource from a platform input instead of a file below `platform/exemptions/`; `spg explain` takes the inputs |
| Spec 005 | `<path>` in `files/<group-path>/@<digest>/<path>` is relative to the lowest directory that holds the document and every file it refers to |
| Spec 007 | `keyless.trustedRoot` is relative to the environment's file |
| Spec 008 | `--base` reads the same inputs below `<dir>`; `$ref` must stay inside the input instead of the group's `files/`; `spg report` takes the inputs |
| Spec 009 | field `wsdlVersion` for WSDL (proposal); `DOCUMENT_VERSION` no longer compares a directory name; `spg document import --to <dir>` |
| Spec 006 (not written) | `spg access request` and `spg client create` write to `-o <file>` or standard output |
| This document | Example Arrangement of a Configuration Repository, Resources, Groups and References, G-09, C-12, C-16 |
| Tool repository | test cases and the example repository |

**Open points,** each with the proposal that spec 001 now holds.

1. Where do the options live, since every command and every pipeline job needs the same ones? Proposal: in the pipeline templates; a file passed with one option can follow if the lists grow.
2. May a source stay unbound (variant B) in a pipeline that pushes? Proposal: yes, the platform team decides.
3. How does `spg` tell a resource from a data file that is YAML as well? Proposal: by the key `apiVersion` in the first document.
4. Does "one resource per file" (`LOAD_MULTI_DOC`) stay? Proposal: no, a file may hold several resources, since paths carry no identity.
5. Which files below an input count for `FILE_UNUSED`? Proposal: only YAML files that are not resources, which also finds a resource whose `apiVersion` is missing.
6. The option names `--source` and `<group-path>=<path>` and the codes `SOURCE_KIND`, `SOURCE_GROUP` and `LOAD_DUPLICATE` are working names.

## Enforcing Policies

The platform can require or forbid policies for many APIs without the owning team naming them in its API. `PolicyBinding` with `require` and `forbid` does this. What a policy does is described by its definition through category, capabilities and directions. The exact rules of resolution are in [specs/002-policy-resolution](../specs/002-policy-resolution/spec.md).

### Template, Category and Policy

| Level | What | Example | Kubernetes analogy |
| --- | --- | --- | --- |
| Category | what a policy does functionally, fixed list of the platform | `logging`, `authentication` | – |
| `PolicyDefinition` | template: implementation, schema, capabilities, version | `kafka-log`, `spg-access-log` | `IngressClass` |
| `Policy` | configured use of a definition, inline in `spec.policies` or as a separate file | `audit-log` with `includeHeaders: true` | `Ingress` |

A definition's name is unique at platform level. Different kinds of logging come from another definition in the same category or from a different configuration. A policy does not copy its definition, it references it. `@1` in `spg-client-contract@1` means the latest version 1.x. Bug fixes thus reach all policies; incompatible changes only come with `@2`.

### Capabilities

Capabilities describe what a policy does with the request. Every definition must declare them, including custom Wasm policies proposed by teams. The pipeline checks prohibitions against capabilities, not against names.

| Capability | Meaning |
| --- | --- |
| `reads-body` | reads the body |
| `modifies-headers` | changes, sets or removes headers |
| `modifies-body` | changes the body |
| `logs-metadata` | its purpose is to log status, duration, route, `client_id`. The log that every custom policy writes about itself (E-14) is not meant |
| `logs-headers` | logs header values |
| `logs-body` | logs the body |
| `reads-secrets` | receives values from a credential |
| `calls-external` | calls another service |
| `can-reject` | can reject the request |

Capabilities can depend on the configuration (`when`) and be limited to one direction. They are a declaration by the author, not a technical barrier. New definitions with `reads-secrets` or `modifies-body` therefore need a security team review before they are allowed in prod.

### Directions and Phases

Envoy runs the same filter chain top to bottom for the request and in reverse for the response. Without separate phases, logging would see the response before `pii-masking` masks it. Each direction therefore has its own phases.

| Request | Response |
| --- | --- |
| `pre-auth` | `post-upstream` |
| `auth` | `custom` |
| `post-auth` | `pre-client` |
| `custom` |  |
| `pre-upstream` |  |

Teams cannot choose a phase: a policy a team adds goes to the default phase of its definition, which the platform maintains. Only platform bindings set a phase, with `phase` in `require` or with `place` for selected APIs (decided, spec 002). If a policy needs different positions on the two sides, the renderer generates two Envoy filters. The plan-based rate limit always comes after `spg-client-contract`, so nobody can use up someone else's quota with a foreign `client_id`.

```yaml
# platform/policy-definitions/spg-message-logging/1.0.0.yaml
kind: PolicyDefinition
metadata: { name: spg-message-logging, version: 1.0.0 }
spec:
  interface:
    category: logging
    directions: [request, response]
    defaultPhase: { request: pre-upstream, response: pre-client }
    capabilities:
      - logs-metadata
      - { name: logs-headers, when: config.includeHeaders }
      - { name: reads-body, when: config.includeBody }
      - { name: logs-body, when: config.includeBody }
    configSchema: { ... }
  implementation:
    type: wasm
    image: registry.internal/gateway/policies/spg-message-logging:1.0.0
    digest: sha256:9c2f...
```

In the API, a policy can select a subset with `directions: [response]`. Without it, all directions of the definition apply.

### Bindings

```yaml
# platform/policy-bindings/prod-baseline.yaml
kind: PolicyBinding
metadata: { name: prod-baseline }
spec:
  environments: [prod]
  selector:
    exposure: NotIn [internal]       # {} = all APIs
  require:
    - ref: spg-client-contract@1         # definition with configuration
      phase: auth
      config: { idHeader: x-client-id }
    - ref: spg-contract-rate-limit@1     # limits per contract
      phase: post-auth
    - policy: audit-log              # named platform policy
    - category: authentication       # team chooses how
      oneOf: [spg-client-contract@1, spg-jwt@1]
  forbid:
    capabilities: [logs-headers, logs-body]
  exemptible: true                   # false: no exemption possible
  reason: Baseline for APIs reachable from outside
```

- **`require`** inserts policies into every matching API. An entry has the same form as in the API's `spec.policies`: `ref` to a definition with `config`, or `policy` with the name of a named policy, looked up from the binding's level up to the platform (spec 002). The owning team can neither remove nor reorder them. Decided: listing a required policy again creates no second policy and can only tighten fields marked with `x-merge`; with an `id`, a team adds its own instance of the same definition next to the required one, where the policy allows a second instance (spec 002, A second instance of a definition). A route can leave out a policy of its own API with `drop`, e.g. `spg-jwt` on a health check, but never a required one (spec 002).
- **`forbid`** prohibits capabilities or individual definitions. `spg-message-logging` with `includeBody: false` stays allowed in prod, with `includeBody: true` it does not.
- **Conflicts** between `require` and `forbid` fail the pipeline; the renderer never resolves them silently.
- **Selectors** are written fail-closed, e.g. `exposure NotIn [internal]` instead of `In [external]`. Decided: labels are free, as in Kubernetes, and a selector can also be written as `team: payments`, like `matchLabels`. For labels that platform rules rely on, the platform can restrict the values and make the label required with a `LabelDefinition`, so typos fail validation instead of silently bypassing a binding (spec 002).

### Cascade

| Level | Resource | Example |
| --- | --- | --- |
| Platform | `PolicyBinding` | `spg-client-contract` for all APIs |
| Environment | `PolicyBinding` with `environments` | no logging of body and headers in prod |
| Group | `PolicyBinding` in a group, for its whole subtree, applied from the root down | IP allow list for all APIs under `sales` |
| API | `spec.policies` | plans, own policies |
| Route | `routes[].policies` | stricter limit for `POST /orders` |

Lower levels may only tighten. The definition sets how a field is merged with `x-merge`: `intersect` (list can only narrow), `min` or `max` (value can only decrease or shorten), `override` (freely changeable). Without it, a field is locked. Prohibitions apply to all levels below and cannot be lifted there; only an exemption approved by the level that issued them lifts them, for a limited time. A team can tighten a required policy by listing it again, or add its own instance of the same definition with an `id`, where the policy allows a second instance. A platform binding can move a policy to another phase for selected APIs with `place`, e.g. `spg-jwt` after `spg-client-contract` for one group. Same-level conflicts, ordering within a phase and the exact merge rules are in spec 002.

### Exemptions

```yaml
# platform/exemptions/orders-webhook.yaml (exemption from a platform rule)
kind: Exemption
metadata: { name: orders-webhook }
spec:
  ref: spg-client-contract
  scope:
    api: sales/orders:orders
    routes: [{ path: /webhooks/payment, methods: [POST] }]   # empty = whole API
  environments: [test, prod]
  mode: replace                      # skip, replace or allow
  replacement: { ref: spg-hmac-signature@1 }
  reason: The payment provider's webhook cannot send a client_id
  ticket: SEC-1234
  expires: 2027-06-30
```

- **Scope:** one policy definition, by its name without a version (`ref`), or one rule of a ruleset (`rule`, spec 008), for one API (`scope.api`) or, for a rule with `target: client`, one client (`scope.client`); optionally individual environments and, with `ref`, individual routes. Wildcards such as `api: "*"` are not allowed (spec 001).
- **`skip` or `replace`** exempt from a requirement: `replace` substitutes the policy with another one of the same phase and is usually better because the route stays protected. **`allow`** lifts a prohibition, e.g. body logging for one API during an incident; after expiry the policy is left out again (decided, spec 002).
- **Approval:** by the level that issued the rule. An exemption from a platform rule is a platform resource of kind `Exemption` and is accepted only from a platform input (spec 001); in the example arrangement it is a file under `platform/exemptions/`. One from a group rule is an entry under `exemptions` in the `group.yaml` of the group that issued it.
- **Expiry:** mandatory, at most 180 days. `spg` warns 30 days in advance. After expiry the exemption no longer applies and `spg validate` reports a warning, not an error. For an exemption with `ref`, the gateway switches at the expiry instant by itself, as for contracts, and `spg validate` already checks the state after expiry when the exemption is written (spec 002). After an exemption with `rule` expires, the violation stays a warning until someone changes the target (spec 008).
- **Not exemptible** is anything marked `exemptible: false`.

In Envoy, `skip` is implemented per route via `typed_per_filter_config` with `disabled: true` (tested, spec 003).

### Traceability

`spg explain` shows what finally applies to a route and where it comes from. The same output belongs in every pull request that changes policies, together with the number of APIs a selector matches.

```text
$ spg explain sales/orders:orders POST /webhooks/payment --env prod --now 2027-01-15
sales/orders:orders in prod from 2027-01-15
route POST /webhooks/payment
request
  auth        spg-hmac-signature@1.0.0       ← exemption orders-webhook, replaces spg-client-contract (until 2027-06-30)
  post-auth   spg-contract-rate-limit@1.0.0  ← platform binding prod-baseline
  custom      spg-ip-allow-list@1.2.0        ← group binding sales:sales-networks; allow narrowed from platform binding internal-networks
response
  pre-client  audit-log                      ← platform binding prod-baseline (spg-message-logging@1.1.0)
changes
  2027-07-01  auth  spg-client-contract@1.3.0 replaces spg-hmac-signature@1.0.0  ← exemption orders-webhook expires
```

## Governing API Definitions

Proposal. Bindings govern what runs on the gateway. The platform also wants to govern how APIs are defined: that each one is documented, follows the naming scheme, keeps its clients working and is retired in an orderly way. The exact rules are in [specs/008-api-governance](../specs/008-api-governance/spec.md).

| Means | Governs | Example |
| --- | --- | --- |
| `PolicyBinding` | what runs on the gateway | external APIs need authentication, no body logging in prod |
| `LabelDefinition` | labels and their values | every API states its `exposure` |
| `Ruleset` | how an API is defined and may change | description and OpenAPI document required, hosts end with `.example.com`, no incompatible changes |
| `lifecycle` of an API | how an API is retired | deprecated from 2027-04-01, available until 2027-12-31 |

Whatever must hold for a request on the gateway is a binding; whatever must hold for the definition is a ruleset. `spg validate` checks rulesets in the pull request, `spg render` ignores them, so a new rule never blocks a rollback.

```yaml
# platform/rulesets/external-apis.yaml
kind: Ruleset
metadata: { name: external-apis }
spec:
  description: Definition standards for APIs that partners or customers use
  selector:
    exposure: NotIn [internal]
  enforce: all                       # warn, new or all
  rules:
    documented:
      check: api.description.size() >= 20 && (api.openapi != "" || api.wsdl != "")
      message: Set a description of at least 20 characters and an OpenAPI or WSDL document
    openapi-style:
      openapi: ../files/api-rules/openapi/style.yaml  # Spectral format, relative to this file
    compatible:
      builtin: openapi-breaking
      message: Publish incompatible changes as a new API, e.g. invoices-v2
```

- **Three rule forms** (languages decided, open decision 21)**:** an expression in CEL over the API with its routes, plans, contracts and resolved policies, or over a client; a ruleset in the Spectral format for the OpenAPI document; built-in checks such as incompatible changes.
- **Step-by-step introduction:** `enforce: warn` only reports, `new` blocks new violations and leaves existing ones as warnings, `all` blocks every violation. For `new` and for rules about changes, the pipeline passes the state before the change as a directory (`spg validate --base`); `spg` still reads no Git.
- **Where rules apply:** the platform decides per ruleset with a selector on labels, group, API or version, and with a list of environments. `selector: {}` covers everything.
- **Versions:** an incompatible version is an API of its own. `spg` derives the version from the name (`invoices-v2` is version 2 of `invoices`), so rules can select versions (`symplegate.org/version: NotIn [v1]`) and compare them, e.g. "the previous version must be deprecated" (version in the name decided, open decision 23).
- **Clients:** a rule with `target: client` checks the clients, e.g. that every client in `prod` pins its credential version, so that a rotation is a commit (decided, Andreas, 2026-12-22; spec 008, Client rules).
- **Levels:** groups can add rulesets for their subtree. Rules only add up; nobody can switch off a rule from above. Exemptions use `Exemption` with the field `rule`, with expiry and approval as for policies.
- **The OpenAPI or WSDL document becomes a field of the API.** Rules, reports and validator policies use the same document, and a platform binding can require `spg-oas-validation` for all external APIs without knowing their files.
- **Lifecycle:** the gateway announces deprecation and sunset with the standard headers `Deprecation` ([RFC 9745](https://datatracker.ietf.org/doc/html/rfc9745)) and `Sunset` ([RFC 8594](https://datatracker.ietf.org/doc/html/rfc8594)); `spg report` lists the clients that still have to migrate. What happens after the sunset is configurable per API (decided): with `afterSunset: keep` it keeps running, with `gone` the gateway answers `410 Gone` from that date on.

### Versions of API Documents

Proposal, details in [specs/009-api-documents](../specs/009-api-documents/spec.md). The OpenAPI or WSDL document of an API lies in the configuration repository, inside the input of the `group.yaml` or `group.<env>.yaml` that names it; where exactly is up to the organization (spec 001, Files; spec 009). Teams name it once, in the field `openapi` or `wsdl` of the API; validator policies take it from there. Three things have a version: the policy (`spg-oas-validation@1`), the API (`invoices-v2`) and the document (`1.5.0`).

- **Import:** the pipeline of the team's own repository calls `spg document import`, which copies the document with all files it references and sets the field. The pipeline opens the pull request. A link to a registry instead of the content would need network access in `validate` and hide the change from the review.
- **Stage from the version** (decided, open decision 24): `1.5.0-dev.3` in `info.version` is in development and may change at any time, `1.5.0` is stable and never changes. WSDL has no version field; the API states the version next to the document, `wsdlVersion: 2.1.0` (proposal, spec 009). No version is taken from a directory name: one directory per version, e.g. `files/api-specs/ledger/2.1.0/`, is optional, and its name need not match the version. `spg validate` requires a semantic version from the MVP on, although stages come with V1 (decided, Andreas, 2026-12-27).
- **Per environment:** `group.yaml` names the stable document, `group.test.yaml` can override it with a development version. A ruleset keeps development versions out of `prod`.
- **New API:** `environments: [test]` at the API keeps it out of `prod` until its first stable version.
- **On the gateway,** every document lies with its referenced files in a directory named by its digest, so a request never sees a mix of old and new files (assessed).

## Delivery

The YAML resources become Envoy configuration in two steps. The renderer in the pipeline produces a versioned bundle without secrets. An agent running as a sidecar next to Envoy loads the bundle and Wasm artifacts, inserts the values from Vault and writes the files that Envoy reads via file-based xDS.

### Flow

| Step | Does | Result |
| --- | --- | --- |
| Pipeline | check schema, references, contracts, prohibitions and required policies | errors in the pull request |
| `spg render` | resolve bindings and cascade, order filter chains by phase and direction, turn contracts into rate-limit entries | LDS, CDS, RDS and SDS with placeholders for credentials |
| Pipeline | `envoy --mode validate` against a self-contained copy of the result, one per time slice (spec 003) | Envoy confirms the configuration |
| `spg bundle` | pack the rendered files, validator data and manifest | bundle as a local OCI artifact |
| `spg push` | push the bundle to the OCI registry, move the environment's tag; cosign signs in between if required (spec 007) | versioned bundle, rollback by moving the tag back to the previous one |
| Agent | load bundle and artifacts, insert credentials, write files via atomic rename | final files for Envoy |
| Envoy | watch files and reload | new configuration without restart |

Decided. The three steps are separate commands. `render` and `bundle` need neither network nor credentials and run in every pull request, so `diff` (C-03) can compare two bundles. Only `push` needs registry credentials, and it runs only after the merge. Signing is done by cosign in the pipeline; `spg` holds no private key (spec 007). Each bundle is pushed with an immutable version tag; the environment's tag, e.g. `prod`, points to the current version and is what the agent follows. A rollback moves this tag back without rendering again; the Git revert (G-08) follows as the permanent fix. Decided: `push --wait` reads optional status records that the agents write to a separate repository of the same registry (spec 004, open decision 14).

Decided. `render` accepts the same scope options as `validate` (C-12), but works on exactly one gateway and one environment, because a bundle belongs to one of each. `--gateway` can be left out if there is only one `Gateway`. With `--group`, `--changed-files`, `-f` or `--context platform` the result is a preview: the manifest marks it as partial, and `push` refuses it. The agent replaces the whole configuration, so a partial bundle would remove all other groups from the gateway, and a piped platform resource could weaken a binding. `push` therefore accepts only complete bundles.

Decided. `spg` does not read Git: no branches, no history. The pipeline checks out the state to process and passes what `spg` cannot see as options: changed paths (`--changed-files`) and the source revision for the manifest (`spg bundle --revision`, stored as the OCI annotation `org.opencontainers.image.revision`). `diff` compares two rendered bundles, e.g. from the target branch and the pull request. In pull requests the pipeline should validate the whole repository anyway: it takes under 2 seconds and also finds errors a change causes in other groups. No command touches Git hosting or Vault: `spg access request` and the other team commands (spec 006) only write files, the pipeline opens pull requests, and secrets are created outside Symplegate (decided).

Proposal (G-12). Promotion between environments is checked on the file system as well, neither against Git nor against the registry. An `Environment` can require that a revision went through another environment first, e.g. `promotion: { after: [test] }` in `prod`. `spg render` copies the rule into the bundle manifest once `push --promoted-from` exists (spec 005). The pipeline provides the bundle of the earlier stage as a file, usually an artifact of the same pipeline run, and `spg push --promoted-from <test bundle>` checks the receipt that `push` wrote next to the test bundle: environment `test`, same gateway, same revision (details in spec 005). `push` thus stays the only command with network access, and only for uploading.

`envoy --mode validate` does not load files referenced via `path_config_source`: it reports success even with a broken `lds.yaml` (tested with 1.36.2 and 1.40.2). `spg render --validation-dir` therefore also writes one self-contained configuration per time slice for this check, with everything inline and test values instead of placeholders (spec 003).

In the pipeline Envoy validates with test values instead of the credentials (spec 003). An error caused by real values shows up on the gateway. Envoy then rejects the update and keeps the previous configuration; the agent reports it.

### Agent as Sidecar

Decided: the agent runs as a native sidecar in the same pod as the official Envoy image. No custom Envoy image is needed. The agent is not a controller: it reads no resources such as `Client` or `Contract`, does not talk to the Kubernetes API and is not an xDS server.

1. **Startup:** it writes the bootstrap, loads bundle and artifacts, verifies signatures and digests, reads the credentials of the bundle from Vault with the pod's ServiceAccount, and writes all files. Only then does Envoy start.
2. **Running:** it checks the environment tag every 30 seconds and the credential values every 15 minutes by default; both can be set per gateway and environment (decided). It rewrites only affected files. At every time slice boundary of the bundle it switches to the next slice, so contracts and exemptions expire on time without a pipeline run (decided, spec 002).
3. **After every change:** it writes in stages: clusters before the routes that use them, route files before the listeners that reference them, the public route file after the listeners. Clusters that the new state no longer has go last, once requests that began with them have ended (spec 004). After each stage it checks via the Unix socket that Envoy reports the version it wrote for every file (`version_text`, set from `version_info`; documented in the source), and waits until Envoy uses it. If Envoy rejects `cds.yaml` or `lds.yaml`, it has already applied a part of it. The agent writes back the previous files, so disk and running configuration match again. The way back has the same order as the way there, and so has everything the agent does after a restart (decided, Andreas, 2026-12-28). It reports version and result as metrics and in a status endpoint.
4. **On demand:** an endpoint triggers an immediate update, e.g. to suspend a client.
5. **Shutdown:** Envoy's `preStop` hook calls the agent's `/envoy/drain`. The agent starts Envoy's graceful drain via the admin socket, stops writing files and answers once the drain time has passed; only then does Kubernetes send `SIGTERM` to Envoy (decided, Andreas, 2026-12-22). A NetworkPolicy keeps other pods away from the drain port.

Details, defaults and status codes are in [spec 004](../specs/004-agent/spec.md).

```yaml
spec:
  terminationGracePeriodSeconds: 45  # above the drain time of 30 seconds
  initContainers:                    # local services stand before the agent (spec 011)
    - name: gateway-agent
      image: registry.internal/gateway-agent:1.0
      restartPolicy: Always          # native sidecar, keeps running
      startupProbe:
        httpGet: { path: /ready, port: 8081 }
      volumeMounts:
        - { name: generated, mountPath: /etc/envoy/generated }
        - { name: admin, mountPath: /var/run/envoy }
  containers:
    - name: envoy
      image: envoyproxy/envoy:v1.40.2
      args: ["--drain-time-s", "30", ...]
      readinessProbe:                # served by the agent (spec 004)
        httpGet: { path: /envoy/ready, port: 8081 }
      lifecycle:
        preStop:                     # drain before SIGTERM (spec 004)
          httpGet: { path: /envoy/drain, port: 8082 }
      volumeMounts:
        - { name: generated, mountPath: /etc/envoy/generated, readOnly: true }
        - { name: admin, mountPath: /var/run/envoy }
  volumes:
    - { name: generated, emptyDir: { medium: Memory } }
    - { name: admin, emptyDir: { medium: Memory } }
```

Native sidecars are enabled by default from Kubernetes 1.29. Separate containers keep the Vault token away from Envoy: whoever executes code in Envoy through a flaw in a Wasm filter cannot reach the token.

Envoy's readiness is checked through the agent (decided, Andreas, 2026-12-28). The kubelet cannot reach the admin socket, and Envoy reports itself ready even if it refused the listeners or the public routes at its start (tested). The agent's `/envoy/ready` returns 200 only if Envoy is ready, has both, and has once confirmed a bundle. Registry and Vault do not count, so their outage never takes pods out of service.

Envoy's metrics take the same way (decided, Andreas, 2026-12-23): the agent's `/envoy/metrics` passes on the statistics of the admin interface in Prometheus format, per group and per backend. Without it nobody outside the pod could read them.

**Status of the agents.** Decided (Andreas, 2026-12-22; spec 004). Each agent compares the digest of the environment tag with the bundle it runs and reports this as a metric, which covers drift per gateway (G-07). For `push --wait` (C-04) and promotion (G-12), agents can write a small status record per result into a separate repository of the same registry; `push --wait` lists these, so `push` still contacts only the registry and the hosts that it names (spec 005, Registry access). Status records are optional (`status.repository`), and so is their signature (`status.signingKey`, spec 007). A Prometheus query and the Kubernetes API were rejected (open decision 14).

### Wasm Artifacts

Decided: the agent loads the artifacts. Wasm modules are stored as OCI artifacts in a registry and pinned by digest in the `implementation` of their `PolicyDefinition`. There is no separate artifact resource. An artifact holds only the compiled module. Those of Symplegate are public (spec 015), and an organization can keep its own in a private registry. A module that someone else built comes from its author's registry or from a mirror of the platform. `bundle.allowedSources` of the gateway names the repositories that may hold modules (specs 011 and 019).

```yaml
implementation:
  type: wasm
  image: registry.internal/gateway/policies/spg-client-contract:1.3.0
  digest: sha256:4b1e...
```

The agent puts the module into the shared volume and only then writes the route file whose policies point to it via `vm_config.code.local`. Envoy thus never sees a reference to a missing module. The agent deletes a module only once the applied bundle no longer lists it, so one that only a later time slice uses stays (spec 004).

### Local ext_proc Services

Decided: validators that parse untrusted bodies run as separate containers in the gateway pod and talk to Envoy via gRPC over a Unix socket in a shared volume. They are never in the agent container, which holds the Vault token, and they receive no secrets.

- **Unix socket:** Envoy supports Unix domain socket addresses (`pipe`, [address.proto](https://github.com/envoyproxy/envoy/blob/v1.36.2/api/envoy/config/core/v3/address.proto)). `ext_proc` references a cluster via `envoy_grpc`; that cluster gets a `pipe` endpoint and HTTP/2. The combination works (tested, spec 003).
- **Fail closed:** `failure_mode_allow` defaults to `false` ([ext_proc.proto](https://github.com/envoyproxy/envoy/blob/v1.36.2/api/envoy/extensions/filters/http/ext_proc/v3/ext_proc.proto)). If the validator crashes, only the affected requests are rejected.
- **The service keeps its own limits** (decided, Andreas, 2026-12-23; spec 003). Envoy streams the body to it and applies no `message_timeout` in this mode (documented, spec 003). The service therefore ends a check after the definition's `timeout` and stops collecting at the size limit of the route (V-05), or at 1 MiB if the route has none. The renderer passes both values to it.

**Rule (decided): dynamic code only as Wasm, native code only as a container image.**

- **Native `ext_proc` code** is a container image. A `PolicyDefinition` with `implementation.type: extProc` names it in the optional `local` block. Without `local`, `service` names a service that the platform runs on its own, in a pod of its own or elsewhere; `Environment.spec.services` gives it its address (decided, Andreas, 2026-12-31; spec 019). Such a service gets no data files. `spg workload render` turns a service with `local` into a container of the gateway pod (see Integrating Local Services). A new or changed validator image means a pod rollout with connection draining.
- **The agent does not run native binaries.** A runner that starts binaries fetched at runtime would bypass image scanning, signature checks at admission (e.g. Kyverno with cosign) and per-container permissions, would have no sandbox, and would make all binaries share one container. With untrusted clients this is the part that must stay hardened.
- **Code changes rarely, data often.** The agent loads only data (OAS, WSDL, XSD) at runtime, so frequent changes need no rollout.

```yaml
kind: PolicyDefinition
metadata: { name: spg-oas-validation, version: 1.0.0 }
spec:
  interface:
    category: validation
    directions: [request]
    capabilities: [reads-body, can-reject]
  implementation:
    type: extProc
    service: spg-oas-validation-1-0-0   # socket /var/run/spg/proc/spg-oas-validation-1-0-0.sock
    local:                              # optional: runs in the gateway pod
      image: registry.internal/gateway/validators/spg-oas-validation:1.0.0
      digest: sha256:9c2f...
      resources: { cpu: "1", memory: 512Mi }
    needs: [requestHeaders, requestBody]
    timeout: 5s
    onFailure: deny
```

Containers of a pod are fixed at deployment, so the agent cannot add a new service at runtime. Two levels follow from this:

| Level | What is deployed | What the agent loads at runtime | Change of the validator code |
| --- | --- | --- | --- |
| Native validators (E-11, E-12) | one container per validator type (OAS, WSDL), image and digest from the `PolicyDefinition`, rendered into the pod spec | the OpenAPI and WSDL documents that the gateway's APIs name, with the files they refer to, e.g. XSD, delivered with the bundle | rollout of the pod |
| Generic host (E-13) | one `ext_proc` host container | Wasm modules, run outside Envoy in a standalone runtime, one socket per policy | none, like Wasm in Envoy |

The first level covers V-01 and V-02, where the specs change often and the validator engine rarely. The second level lets the same Wasm module run inside Envoy (`type: wasm`) or isolated (`type: extProc`) by changing only the `implementation` block.

```text
/var/run/spg/proc/spg-oas-validation-1-0-0.sock   # OAS validator
/var/run/spg/proc/spg-wsdl-validation-1-0-0.sock  # WSDL validator
/etc/spg/files/<group-path>/@<digest>/...          # validator data, written by the agent
```

As with Wasm, the agent writes the data first and only then the configuration that points to it. The validator looks for new directories every 2 seconds and loads their documents in advance. It never switches: the configuration of the route contains the path with the digest, so the route decides which version applies ([spec 010](../specs/010-validators/spec.md)).

`local` is used instead of `sidecar` because the same definition applies to Docker Compose and VMs. If two definitions use the same `service`, they must point to the same image and digest; otherwise validation fails. The service name therefore contains the version of the image, e.g. `spg-oas-validation-1-0-0`, so that an old and a new release run side by side during an update (proposal, spec 010). A candidate leaves out the pre-release part: `1.0.0-rc.1` runs as `spg-oas-validation-1-0-0`, so a gateway runs one candidate of a version at a time (decided, Andreas, 2026-12-30).

### Candidates for XSD Validation

The WSDL validator (V-02) needs a library that checks XML against XSD 1.0. Go's standard library has none. Three candidates were tried on 2026-12-23 with throwaway programs outside the repository, before open decision 10 was made. All statements in this section are tested unless marked otherwise.

**W3C test suite for XSD 1.0:** 39,224 tests that apply to XSD 1.0 and whose files are all present in the copy used. The percentage is the share of tests whose result matches the expected one.

| Candidate | Schema tests (14,359) | Instance tests (24,865) | Notes |
| --- | --- | --- | --- |
| Java, validation API of JDK 21 | 99.55 % | 99.80 % | one `OutOfMemoryError` with 2 GB of heap and the processing limits switched off |
| Go, `github.com/jacoelho/xsd` v0.7.8 | 98.66 % | 99.60 % | refuses 162 schemas as unsupported, nearly all because of `xs:redefine`; without them 99.78 % and 99.97 %; no crash, no timeout |
| libxml2 2.9.14 through `xmllint` | 96.81 % | 99.60 % | accepts 415 invalid schemas; 3 schemas take more than 30 seconds; the 77 tests with several schema documents are left out |

The copy used is the one the Go library ships; it lacks some tests of the official suite. On the official suite, `github.com/w3c/xsdtests` at commit 3d686a51, v0.7.8 matches 14,190 of 14,393 schema tests and 24,788 of 25,068 instance tests (tested, 2026-12-28). Acceptance criterion 17 of spec 010 sets these counts as its floor (decided, Andreas, 2026-12-28).

**SOAP messages:** a SOAP 1.2 envelope and two schemas as they appear inline in a WSDL (import without `schemaLocation`, abstract types with `xsi:type`, enumerations, patterns, an extension point with `xs:any`), with 20 messages.

- The Go library and Java give the expected verdict, with one difference: Java accepted a `DOCTYPE` with an internal entity although `disallow-doctype-decl` was set on the `Validator`. The Go library refuses every `DOCTYPE`.
- Without hardening Java reads a local file through an external entity; with `accessExternalDTD` set to an empty value it refuses.
- Java resolves an import without `schemaLocation` only if the imported schema was passed first; the Go library accepts any order.
- libxml2 accepts an invalid `base64Binary` value.
- All three reject a body with `xop:Include`. MTOM therefore has to be handled by the validator itself, in any language. MTOM support is required (Andreas, 2026-12-23); the validator replaces every `xop:Include` by the base64 text of its part while the schema check reads the message (tested, [spec 010](../specs/010-validators/spec.md)).
- The Go library refuses a schema with `xs:redefine` when it is compiled, so such a document fails in the pipeline and not at runtime.

**Large messages:** 37 MB with 260,000 elements take the Go library 0.46 s with a peak of 5 MB of memory, Java 1.0 s with 204 MB (`-Xmx512m`). 50 MB with one base64 value of 48 MB take the Go library 0.68 s with 222 MB and Java 0.39 s with 324 MB. The Go library limits one value to 4 MiB by default; the limit was raised for this test.

**What the tests do not show:**

- The Go library ships the W3C suite as its own test corpus, so it was developed against it. It is young and has one author: first release in January 2026, 98 releases until v0.7.8 of 2026-12-22, 3 stars on GitHub, 4 public modules import it (documented, Go module proxy, GitHub and [pkg.go.dev](https://pkg.go.dev/github.com/jacoelho/xsd)). Its interface may change before version 1.0, and it requires the newest Go release. It was chosen with these safeguards (decided, open decision 10): the version is pinned, the W3C suite and our own samples run in CI on every update, and XSD validation stays behind a narrow internal interface, so the library can be maintained here (MIT) or replaced by a Java service. It supports no `xs:redefine`, no DTDs and no XML 1.1 (documented).
- libxml2 was tried in the installed version, not the current one, and not through a Go binding. Its maintainer stepped down in 2025 and the project was marked as unmaintained in December 2025 ([Linuxiac](https://linuxiac.com/libxml2-becomes-officially-unmaintained/)); new maintainers took over since (reported, not verified).
- BiPRO messages are a main use of WSDL validation (Andreas, 2026-12-23). Their schemas are available to members only and were not tested. BiPRO norm 430 uses MTOM (documented by a provider's [interface description](https://www.conceptif.de/bipro/BiPRO-Webservice-Schnittstellenbeschreibung-ConceptIF-NORM-430.4.pdf)).
- A Java service is a second tool chain and needs its own implementation of what the Go `ext_proc` library provides (assessed).

### Integrating Local Services

Decided. The bundle and the workload are rendered by separate commands, because they have different consumers and change at a different pace:

| Output | Command | Goes to | Changes with |
| --- | --- | --- | --- |
| Bundle | `spg render`, `spg bundle`, `spg push` | OCI registry, loaded by the agent at runtime | group and platform pull requests, often |
| Workload | `spg workload render` | cluster via Helm, Argo CD or Flux, or one machine via Docker Compose | platform pull requests, rarely |

`spg workload render` reads only platform resources: the `Gateway`, the `Environment` and all `PolicyDefinition`s with `local`. It renders every local service, or those the `Gateway` lists, not only those used by an API right now. Otherwise the first OAS policy in a group pull request would trigger a pod rollout. Group files are not needed, so the two pipelines stay separate.

**Pod layout.** Agent and validators run as native sidecars (`initContainers` with `restartPolicy: Always`), each with a `startupProbe`. Kubernetes starts native sidecars in order and starts the next one only after the startup probe of the previous one has succeeded ([Kubernetes documentation](https://kubernetes.io/docs/concepts/workloads/pods/sidecar-containers/)). The order is validators, agent, Envoy, so Envoy only accepts traffic once configuration and all sockets are there (R-09). An earlier version had the agent first. That pod never starts: the agent becomes ready only after its first apply, which requires the sockets of the validators, and Kubernetes starts the validators only when the agent is ready (tested, spec 011). Validators therefore start without documents and load them when the agent writes them, as they do for every later bundle.

**Hardening (R-14).** Part of the MVP (decided, Andreas, 2026-12-23), tested in a throwaway cluster (spec 011):

- `automountServiceAccountToken: false` on the pod. Only the agent container gets the ServiceAccount token, as a projected volume. Otherwise a compromised validator could log in to Vault.
- Every container: `readOnlyRootFilesystem`, `runAsNonRoot`, no capabilities, its own UID. All share Envoy's group, which gives access to files and sockets. Validators mount neither the xDS files nor the admin socket, and cannot replace each other's sockets.
- Limitation: all containers share the pod's network. A `NetworkPolicy` applies to the whole pod, not per container.

**Gateway parameters.** A new platform kind `Gateway` holds what the workload needs and the bundle does not. It also allows several gateways from one repository (R-11). Values such as `replicas` can differ per environment (G-03): a `GatewayOverride` for an environment, a bundle or both, which works like `GroupOverride` but cannot change which APIs the gateway serves (decided, Andreas, 2026-12-23). All fields, their defaults and how memory limits follow from each other are in [spec 011](../specs/011-workload/spec.md).

```yaml
apiVersion: symplegate.org/v1alpha1
kind: Gateway
metadata:
  name: main
spec:
  envoy: { image: envoyproxy/envoy:v1.40.2, digest: sha256:... }
  agent: { image: registry.internal/gateway-agent:0.1.0, digest: sha256:... }   # tag = version of the agent (spec 004)
  apis: { selector: {} }                                                       # every API, see below
  bundle: { repository: registry.internal/symplegate/bundles/main }
  replicas: 3
  resources:
    envoy: { cpu: "1", memory: 1Gi }
```

**Which APIs a gateway serves.** Decided. A gateway selects APIs by their labels, with the same selector form as `PolicyBinding` (spec 002). An optional `groups` list, maintained by the platform, limits which groups may appear on the gateway at all; each entry includes its subgroups.

```yaml
kind: Gateway
metadata:
  name: external
spec:
  apis:
    selector:                       # same form as in PolicyBinding
      exposure: In [external, partner]
    groups: [billing, sales/orders] # optional, with subgroups
```

- **One gateway, no configuration.** An empty selector `{}` selects all APIs; teams configure nothing.
- **Whether one set of pods serves all APIs** is up to the organization: one for everything, one per group or one per area. The `Gateway` stays the definition for all and prescribes no structure (Andreas, 2026-12-23). It can split its APIs into named bundles, each with its own pods, and `--bundle` selects one (decided, Andreas, 2026-12-23). Which groups a bundle contains is stated in the `Gateway` under `bundles`, not in the pipeline, so that it is in Git and `spg validate` can check it (decided, Andreas, 2026-12-23, spec 011).
- **The team decides per API, the platform per group.** The providing team sets `labels.exposure` on its API; the platform decides with `groups` which groups may be exposed. A matching API of a group that is not listed is an error, not silently left out.
- **Fail closed, in the other direction than bindings.** A binding selects broadly (`NotIn [internal]`), so an unlabeled API gets the stricter policies. A gateway selects narrowly (`In [external]`), so an unlabeled API is never exposed by accident.
- **Several gateways per API** are allowed, e.g. internal and external. Hosts are unique anyway (`API_HOST_DUPLICATE`). An API that needs another host name or other policies inside than outside is defined twice with the same `upstream`.
- **Not served anywhere** is a warning, so a forgotten label shows up in the pull request.
- **Rendering:** `spg render --gateway external` renders one HCM per group with at least one selected API that is not gone, containing only the selected APIs and their contracts, and the public one, which also answers `410` after a sunset.

Rejected alternatives: a list of groups alone puts all APIs of a group on the same gateway, so an internal API of an exposed group would be exposed as well. A `gateways` field in the API couples group files to gateway names, which may differ by region or environment; labels describe the API, the gateway decides.

**Output formats.** The container fragment is the core; a complete Deployment is the same fragment with a wrapper.

```text
spg workload render --gateway main --env prod --format <format>
  containers        initContainers (validators, agent), volumes, the Envoy container, settings of the pod,
                    and the names, labels, port and network rules around it
  helm-values       the same fragment as a values file, for the reference chart or a chart of your own
  kustomize-patch   patch for an existing Deployment
  kubernetes        ServiceAccount, Deployment, Service and NetworkPolicy
  compose           a Compose file with the same containers, for one machine (spec 016)
spg workload verify <manifest.yaml | ->
```

**Where the Envoy configuration lives in Kubernetes.** Decided. No ConfigMap is needed: the agent writes every file Envoy reads, including the bootstrap.

| Part | Rendered by | Reaches the pod via | Changes take effect |
| --- | --- | --- | --- |
| Bootstrap: node, admin socket, internal listeners, runtime value for regular expressions, `path_config_source` for `lds.yaml` and `cds.yaml`, overload manager | `spg workload render` | environment variable `SPG_ENVOY_BOOTSTRAP` of the agent container; the agent writes it to `/etc/envoy/generated/bootstrap.yaml` before Envoy starts | by a rollout: a changed bootstrap changes the pod spec, and Envoy reads the bootstrap only at startup |
| LDS, CDS, RDS, SDS | `spg render` | bundle in the OCI registry, written by the agent into the `generated` volume | at runtime, without restart |

Both parts hold what `spg` writes and nothing else. A platform that needs a setting of Envoy without a field writes a fragment in the `Gateway`, and `spg` merges it into the part it belongs to (R-16, V1; [spec 020](../specs/020-envoy-settings/spec.md)). The agent and Helm values carry the result. Neither is a source of settings.

The bootstrap does not go into a ConfigMap, because a changed ConfigMap alone does not restart the pod and would need a hash annotation, the fragment and the Kustomize patch would need one more resource, and Compose and VMs would need a different path. With the agent, the same mechanism works everywhere.

The xDS files do not go into a ConfigMap either, because:

- a ConfigMap holds at most 1 MiB and is meant for non-confidential data, while the agent inserts credential hashes into the files ([Kubernetes documentation](https://kubernetes.io/docs/concepts/configuration/configmap/));
- a mounted ConfigMap is updated only after the kubelet sync period plus the cache delay (documented in the same place), too slow for suspending a client;
- the pipeline would need write access to the cluster, contrary to the decided pull model.

Envoy could read files from a ConfigMap: `watched_directory` in `path_config_source` exists for the symlink swap Kubernetes uses on ConfigMap updates (documented, [config_source.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/config_source.proto)).

The Helm values from `spg workload render --format helm-values` therefore contain only container fragments, and the names, labels, port and network rules that belong to them:

```yaml
# symplegate-values.yaml
symplegate:
  name: symplegate-main    # and labels, service.port, networkPolicy.ingress (spec 011)
  pod: {...}               # grace period, ServiceAccount, imagePullSecrets
  initContainers: [...]    # validators, agent (incl. SPG_ENVOY_BOOTSTRAP)
  volumes: [...]           # generated, admin, sockets, validator data
  envoy:                   # the rest of the Envoy container: image, ports, probe, hook, resources
    args: ["-c", "/etc/envoy/generated/bootstrap.yaml", ...]
    volumeMounts: [...]    # generated (read-only), admin, sockets
```

**No chart yet.** The reference chart (`deploy/helm/symplegate`, released as `oci://<prefix>/charts/symplegate`) takes the values file and gives the resources of the format `kubernetes`. Its own values hold only what the cluster decides, such as the type of the Service, scheduling and a disruption budget, and none of them changes a container ([spec 016](../specs/016-helm-and-compose/spec.md)).

**Existing Helm chart.**

1. **Chart you maintain:** the template takes over `.Values.symplegate.pod`, `.initContainers`, `.volumes` and, for the Envoy container, `.envoy` once; the lines are in spec 011 (tested with Helm 3 and 4). The pipeline then runs `helm upgrade -f values.yaml -f symplegate-values.yaml`.
2. **Chart you cannot change:** `helm upgrade --post-renderer` with the `kustomize-patch` from `spg`. The chart stays as it is. Helm 4 expects a plugin there instead of a program (documented, spec 011); rendering with `helm template` and applying Kustomize works with every version.

A chart can ignore parts of the fragment, e.g. pod-level settings such as `automountServiceAccountToken: false`. `spg workload verify` therefore checks the final manifest, e.g. `helm template … | spg workload verify -`: required sidecars, digests, startup order and hardening. The pipeline fails if anything is missing. The same check can detect drift against the running cluster (G-07).

### Files on the Gateway

```text
/etc/envoy/generated/      # tmpfs, readable only by Envoy
├── bootstrap.yaml         # written once at startup
├── lds.yaml               # listeners, filter chains
├── cds.yaml               # upstreams
├── rds/<route-config>.yaml  # routes with their policies and hashes, one file per HCM
├── sds/<secret>.yaml      # mTLS to a backend or to a policy service outside the pod
└── wasm/<artifact>.wasm   # modules loaded by the agent
/var/run/envoy/admin.sock  # admin interface
```

A new contract, a new policy or a different order normally changes only the route file of the group (the exceptions, e.g. more than 32 policies in a chain, are in spec 003); Envoy does not replace a listener for it, and long-lived streams continue. The listeners contain only empty placeholders for policies, which the routes fill (decided, open decision 25).

The previous plan was one ECDS file per filter. It does not scale: Envoy opens one inotify instance per watched file, Linux allows 128 per user and node by default, and Envoy aborts when the limit is exceeded, also while running (tested, spec 003).

### Later Stage

Later, the agent can speak xDS via gRPC over the Unix socket instead of writing files. Envoy then acknowledges every update directly, and the one-resource-per-file rule goes away. Bundle, renderer and YAML resources stay the same; only Envoy's bootstrap configuration changes.

## Signatures

Decided (Andreas, 2026-12-21): every artifact Symplegate produces or loads can be signed, and every component that uses it can verify the signature. Both are optional. The rest of this section is a proposal; the details are in [spec 007](../specs/007-artifact-signing/spec.md).

**Where signatures are checked.** Digests (E-06) remain the basis: they pin exact content. A signature adds who produced it.

| Artifact | Signed by | Verified by |
| --- | --- | --- |
| Bundle, incl. xDS files, validator data and time slices | pipeline of the configuration repository, with cosign between `spg push --hold` and `spg push --existing` | agent, before reading any content; `spg push --existing` |
| Wasm modules | release pipeline | agent, before writing the module |
| Container images: agent, validators, `spg`, Envoy (mirrored and signed by the platform) | release pipeline or platform | admission controller in the cluster; deploy step elsewhere |
| `spg` binaries with the catalog they carry, Helm chart | release pipeline | pipeline templates, deploy step |
| Push receipts (Later) | pipeline, with cosign | `spg push --promoted-from` |
| Status records (V1) | agent, with a key per environment from the secret store | `spg push --wait` |
| Workload output: bootstrap, Helm values, manifests (V1) | pipeline, with cosign | deploy step, or Flux itself |

Files inside the bundle need no signature of their own: the signed manifest lists the SHA-256 of each. No artifact is exempt. Status records, optional like their signature (decided, Andreas, 2026-12-22), are signed by the agent, because a forged record could otherwise promote a bundle that never ran in `test`; this is the only place where a Symplegate binary signs.

**Optional per environment.** `Environment` gets a `trust` block with signers (public keys or keyless CI identities) and a mode per artifact class: `enforce`, `warn` or `off`. Decided (Andreas, 2026-12-21): everything is opt-in, the bundle included. An environment without `trust` verifies nothing, as in `dev` or local runs; the platform team's review of `platform/` has to make sure production has the block.

```yaml
# platform/environments/prod.yaml (excerpt)
spec:
  trust:
    signers:
      - name: config-pipeline-prod
        publicKey: "-----BEGIN PUBLIC KEY-----\n..."
      - name: symplegate-release
        keyless:
          issuer: https://token.actions.githubusercontent.com
          subjectRegexp: ^https://github\.com/symplegate/symplegate/\.github/workflows/release\.yml@refs/tags/.+$
          trustedRoot: ../files/trusted-roots/github.json   # relative to this file (spec 001)
    verify:
      bundle: { signers: [config-pipeline-prod] }    # mode enforce by default
      wasm:   { signers: [symplegate-release], mode: warn }   # verified from V1 on
```

Decided (Andreas, 2026-12-27), three rules for `trust`:

- **No Ed25519 keys.** A signer's key is ECDSA P-256 or P-384, or RSA. cosign 3.1.7 cannot verify the signatures it writes with an Ed25519 key (tested, spec 007), so `spg validate` rejects the key.
- **A class that nothing verifies gets a warning.** The MVP verifies only bundles. `spg validate` warns about every other class listed with `enforce` or `warn`, until the release verifies it. There is no class for the `spg` binaries and the Helm chart: what verifies them reads no `Environment`.
- **Status records need a key.** An agent signs only with a key, so a keyless signer listed for status records never counts. From V1 on, `spg validate` reports it.

**Trust never comes from the artifact it protects.** The agent gets `trust` through the workload, not through the bundle, so changing it is a platform pull request and a rollout. Private keys never appear in Git or in a resource, and `spg` never handles them.

**Format.** Decided (Andreas, 2026-12-21): Sigstore bundles as written by cosign 3, stored as OCI 1.1 referrers next to OCI artifacts and as `.sigstore.json` files next to other files. cosign writes every signature, so the agent, `spg` and admission controllers such as Kyverno verify the same format. Notation was the alternative for organizations with their own PKI (open decision 18). No Symplegate component contacts a Sigstore service; the pipeline configures cosign so that private artifacts do not end up in the public log.

**Envoy does not check signatures.** Files read via `path_config_source` are not verified at all (documented: `PathConfigSource` has only `path`, `watched_directory` and `poll_interval`, [config_source.proto](https://github.com/envoyproxy/envoy/blob/v1.40.2/api/envoy/config/core/v3/config_source.proto) in v1.40.2), and remote Wasm code is checked only by SHA-256 (documented: `RemoteDataSource` in [base.proto](https://github.com/envoyproxy/envoy/blob/v1.40.2/api/envoy/config/core/v3/base.proto)). The agent is therefore the last point where signatures are verified; after that, only the volume's permissions protect the files.

## Writing Configurations with a Language Model

Proposal, except where marked as decided. A language model helps a user write configurations. It never decides whether a configuration is valid.

**The model proposes, `spg validate` decides.** No model knows the format, and a model may invent a field, a policy or a reference. A schema catches an invented field; only the rules of `spg` catch the rest (see "Schemas check structure, rules check meaning" under Layout of the Tool Repository). So everything a model writes passes `spg validate`, like everything a person writes. `validate`, `render`, `bundle` and `push` never call a model.

### What Every Model Needs

The help starts without a model in `spg`. What a model needs, an editor and a new user need too.

- **Descriptions and examples in the JSON Schemas (L-01).** Each field says what it is for and shows one value. Every field of the schemas of the twelve kinds has a description since the first pages of the documentation site; none has an example yet (2026-12-27). The reference pages of the documentation are generated from the same schemas (D-03).
- **A hint in every finding (L-02).** A finding names its code, its position and its message. A hint adds how to fix it.
- **Examples and a text index.** The documentation site plans both: examples whose commands run in CI (D-05) and `llms.txt` (D-06).

### The User's Own Agent

Many users have an agent with a shell, in the editor or in the terminal. It can run `spg` already. It has to learn the tasks.

- **Agent skill and `AGENTS.md` (L-03).** A skill in the open format [`SKILL.md`](https://agentskills.io/) describes the tasks of a configuration repository step by step: add an API from an OpenAPI document, attach a policy, add a contract, fix a finding. A command copies the skill and an `AGENTS.md` into the repository, and the result is committed, like the catalog (open decision 12). Open: which command.
- **`spg mcp` (L-08).** A local server for the [Model Context Protocol](https://modelcontextprotocol.io/specification/2026-07-28) that only reads: `validate`, `explain`, the schema of a kind, and the policies of the catalog with their `configSchema`. It serves programs that have no shell.

### `spg ai`

Decided (Andreas, 2026-12-27, open decision 31): `spg ai` is a command of `spg`, in the same code base and the same binary. It sends to a model the user chooses. No model is built into `spg`. [Spec 017](../specs/017-ai-command/spec.md) defines the command: what it sends, how it checks an answer, and what it prints and writes.

- **Tasks (L-04).** `spg ai new` writes an API entry from a sentence or from an OpenAPI or WSDL document; G-10 is the same without a model. `spg ai fix` repairs findings. `spg ai explain` explains a finding or a policy chain in prose.
- **Loop.** The command collects the context: schemas, the policy definitions of the platform, the names that a reference can use, the files of the task and the findings. The definitions come from the platform inputs and not from the catalog that `spg` carries, because `validate` reads only those (spec 014). It asks the model and runs `validate` on the answer in memory; no file changes. While the answer adds an error or leaves one that it was to fix, it asks again with the findings, at most as often as `--rounds` says, by default three times (proposal, spec 017).
- **Result.** `spg ai new` and `spg ai fix` print the diff once, after the last round, on standard output. Below it stands a line with the rounds, the findings and the tokens that the calls used, as the API of the model reports them. No diff appears between rounds. Without `--write` the command ends there. With `--write` it prints the same diff and then writes the files. `spg ai explain` changes nothing and prints only text.
- **No result is thrown away (decided, Andreas, 2026-12-27).** A call may cost money, and a result with errors can be the input of the next step. If errors remain after the last round, `--write` leaves the files as they are and writes each changed or new file next to its target, as `<file>.invalid`. `spg` does not load such a draft from a directory, because it reads only `.yaml` and `.yml` there (spec 001), so the configuration stays what it was. `-f` reads the draft in place of the file (spec 001): `spg validate -f` shows its findings again without a call, and `spg ai fix -f` goes on from the draft instead of starting over, with another model if the user names one. Once the result has no errors, `spg` writes it to the file whose name the draft has without `.invalid`, and removes the draft. A run that ends with errors has the exit code of `validate`. Rejected: writing nothing, which loses an answer that was paid for; and writing a result with errors into the files themselves, which needs no second name but replaces a valid file by an invalid one, while `spg` reads no Git and cannot tell whether the old content is saved.
- **Any model (L-05, decided).** Two interfaces reach most models (assessed): the Claude API and the OpenAI-compatible interface. Ollama and LM Studio serve the second on the user's machine, and the Gemini API serves it too, in beta (documented: [Ollama](https://docs.ollama.com/capabilities/structured-outputs), [LM Studio](https://lmstudio.ai/docs/developer/openai-compat/structured-output), [Gemini API](https://ai.google.dev/gemini-api/docs/openai)). The user names the endpoint and the model with options or environment variables. The API key comes from the environment and is never stored in the configuration repository. It belongs to the endpoint that the environment names, and `spg` sends it to no other (proposal, spec 017).
- **Without internet.** A model on the user's machine, served by a local runtime, is one such choice. `spg` neither ships nor starts it.
- **Printing instead of sending (L-06).** `spg ai` can print what it would send. A user pipes that into a program that `spg` does not reach.
- **The other commands stay offline.** The code that calls a model is a package of its own. `make guard-imports` keeps the packages behind `validate`, `render` and `bundle` from importing it. The guard already checks this for the registry client.
- **Measuring (L-07).** A set of tasks with expected results, such as "add JWT validation to the orders API", runs against a model on demand. It shows whether the context is good enough and which models are. The first version sends the context with the request, and the model looks nothing up (decided, Andreas, 2026-12-31). The count of runs in which a model lacked context decides whether it gets tools, or whether `spg ai` starts an agent on the user's machine.

### Later

- **A step in the pipeline templates (L-09, G-11).** It writes a summary of the change into the pull request, such as "opens `orders` to partners without a rate limit", and proposes a fix for each finding. It never blocks; only `spg validate` does.
- **A language server (L-10).** `spg lsp` knows references, policy names and the options of a policy from its `configSchema`. It needs no model and helps people and models alike.

### Examples

Proposal: the names of the subcommands, options and variables. [Spec 017](../specs/017-ai-command/spec.md) defines them and the exact form of the output; the diffs here are shortened. Every call also names its inputs as `validate` does, with `--platform` and `--source`; the examples leave them out. The model names are those of December 2026.

**Choosing a model.** The part before the slash names the provider or the local runtime, the rest the model. `openai` stands for any OpenAI-compatible endpoint, which `SPG_AI_URL` names.

```sh
# Claude
export SPG_AI_MODEL=claude/claude-opus-5-6
export SPG_AI_KEY=...        # never in the configuration repository

# Gemini, through its OpenAI-compatible interface
export SPG_AI_MODEL=gemini/gemini-3.8-flash

# on the user's machine, without internet: Ollama with Gemma 4, no key
export SPG_AI_MODEL=ollama/gemma4:e4b

# on the user's machine: LM Studio
export SPG_AI_MODEL=lmstudio/<model>

# any other OpenAI-compatible endpoint, such as one inside the organization
export SPG_AI_MODEL=openai/<model>
export SPG_AI_URL=https://llm.example.internal/v1

# for one call
spg ai fix --model ollama/gemma4:e4b
```

`SPG_AI_KEY` goes only to the endpoint that `SPG_AI_MODEL` and `SPG_AI_URL` name. A runtime on the user's machine gets no key. A call with another provider sets both variables for that call.

**`spg ai new` adds something.**

```sh
# from a sentence
spg ai new --group billing \
  "API invoices on invoices.example.com, backend https://invoices.internal, JWT from login.example.com, plans basic 10/s and gold 100/s"

# from an OpenAPI or WSDL document
spg ai new --group billing --from files/invoices.openapi.yaml
spg ai new --group billing --from files/invoices.wsdl

# a new file, here a contract
spg ai new "Contract: client orders-app of sales/orders uses billing:invoices with plan gold in test and prod" \
  -o groups/billing/contracts/sales/orders/orders-app.invoices.yaml
```

After the last round the command prints the diff once, and below it the rounds, the findings and the tokens:

```diff
--- groups/billing/group.yaml
+++ groups/billing/group.yaml
+    invoices:
+      host: invoices.example.com
+      upstream: https://invoices.internal
+      plans:
+        basic: { rateLimit: { requests: 10, per: 1s } }
+        gold:  { rateLimit: { requests: 100, per: 1s } }
+      policies:
+        - ref: spg-jwt@1
+          config: { issuer: https://login.example.com, audiences: [invoices], jwksUri: https://login.example.com/jwks }
2 rounds, 0 errors, 0 warnings, 9800 tokens in, 700 out
```

Only `--write` changes files. It prints the same diff first:

```sh
spg ai new --group billing --from files/invoices.openapi.yaml --write
```

If an error remains after the last round, `--write` leaves the files as they are and keeps the result as a draft. Here the model invented the field `jwks`:

```diff
--- groups/billing/group.yaml
+++ groups/billing/group.yaml.invalid
+    invoices:
+      host: invoices.example.com
+      upstream: https://invoices.internal
+      policies:
+        - ref: spg-jwt@1
+          config: { issuer: https://login.example.com, audiences: [invoices], jwks: https://login.example.com/jwks }
groups/billing/group.yaml.invalid:18:74: error POLICY_CONFIG apis.invoices.policies[0].config.jwks: unknown field
3 rounds, 1 error, 0 warnings, 14200 tokens in, 1100 out
kept as groups/billing/group.yaml.invalid
```

The draft is the input of the next step:

```sh
spg validate -f groups/billing/group.yaml.invalid          # its findings again, without a call
spg ai fix -f groups/billing/group.yaml.invalid --write    # goes on from the draft
spg ai fix -f groups/billing/group.yaml.invalid --write \
  --model claude/claude-opus-5-6                           # with another model
```

A draft can also be corrected by hand and renamed. A configuration repository lists `*.invalid` in `.gitignore`.

**`spg ai fix` repairs findings.** It selects them like `validate`.

```sh
spg ai fix                               # every error; with --strict the warnings too
spg ai fix --group billing --env prod    # one group, one environment
spg ai fix --changed-files changed.txt   # changed files only
spg ai fix --code CONTRACT_PLAN          # one code only
spg ai fix --rounds 3 --write            # three rounds at most, then write
```

```diff
groups/billing/contracts/sales/orders/orders-app.invoices.yaml:6:9: error CONTRACT_PLAN plan "platinum" does not exist in api invoices
--- groups/billing/contracts/sales/orders/orders-app.invoices.yaml
+++ groups/billing/contracts/sales/orders/orders-app.invoices.yaml
-  plan: platinum
+  plan: gold
1 round, 0 errors, 0 warnings, 5200 tokens in, 60 out
```

Here the model guesses the plan. That is why the command shows a diff before it writes.

**`spg ai explain` explains.** It takes the arguments of `spg explain`.

```sh
spg ai explain billing:invoices --env prod                   # the policy chain of an API
spg ai explain billing:invoices GET /invoices/42 --env prod  # of a route
spg ai explain --code CONTRACT_PLAN                          # a finding
```

```text
billing:invoices runs four policies in prod.
1. spg-client-contract comes from the platform binding prod-baseline. A team can leave it out only with an exemption.
2. spg-jwt is set in groups/billing/group.yaml. It meets the binding's demand for authentication.
3. spg-contract-rate-limit comes from prod-baseline. It applies the plan of each contract, for orders-app the plan gold.
4. audit-log is a platform policy that prod-baseline requires.
```

**Printing instead of sending.** `--print` asks no model, so no diff follows. `spg` does not see the answer, so the user runs `spg validate` afterwards.

```sh
spg ai fix --print                 # shows what spg would send
spg ai fix --print > request.md    # to paste into a chat window
spg ai fix --print | <program>     # into a program that spg does not reach
```

**`spg mcp` and `spg lsp`.** The agent or the editor starts the server. For an agent that reads `.mcp.json` at the root of the repository, such as Claude Code (documented, [Claude Code](https://code.claude.com/docs/en/mcp)), one file is enough:

```json
{ "mcpServers": { "spg": { "command": "spg",
  "args": ["mcp", "--platform", "platform/", "--source", "groups/"] } } }
```

### Risks

- **Content leaves the organization.** OpenAPI documents and internal host names go to the provider of the model. So `spg ai` runs only when a user calls it and has named a model, and a model on the user's machine stays possible. Secrets are not in the repository in the first place.
- **Small models.** Whether a small model on a laptop writes configurations well enough is not known. The task set (L-07) measures it.
- Spec 017 lists further risks: text in a document that steers a model, a result that is valid and wrong, large files, and cost.

## Components and Repository Structure

Proposal. Symplegate consists of components that are built in this project, components that are only used and configured, and contracts between them. All code lives in one tool repository (this one, as a mono-repo); teams maintain their resources in separate configuration repositories.

The validators of spec 010 live in this repository, in the root module next to `spg` (decided, Andreas, 2026-12-27). Their library is part of the SDK (spec 019). `spg validate` loads documents with the same packages as the validators, so one module gives both the same versions in every commit. `spg` imports `internal/wsdl` and `internal/oasload`, the load of `internal/oas`, which builds the router but checks no request (decided, Andreas, 2026-12-30). `internal/oas` and `internal/oasload` build on one copy of `kin-openapi` without its HTTP reader, so `spg` without `push` still opens no socket (decided, Andreas, 2026-12-30). The validators link neither `spg` nor the agent nor the renderer, and they are released with images and tags of their own.

The OpenAPI validator finds the operation with a router of its own instead of `gorilla/mux` (spec 010, Finding the operation; 2026-12-30). `gorilla/mux` ordered paths by their text, names of variables included, so `/reports/{reportId}` hid `/reports/{id}.pdf`, and it tried the pattern of each path on a request without a bound: one path of 200 variables took 3.7 s on a path of 60 KB. The own router ranks paths segment by segment, as ASP.NET Core does, and counts its work, so a costly request is `request_too_complex` on every machine. Where Spring, Jakarta REST or find-my-way could run another path, only the request is refused (`pathOrder`), not the document: a rule at the load would have refused 36 of the 1,170 documents of the APIs.guru directory that the validator loads. The lookup searches for such paths at request time and counts that work too, so the load compares no pair of paths. The load looks up one request for each operation with this router and refuses an operation that no request reaches.

### Components Built Here

| Component | Language | Delivered as | Feature IDs | Spec |
| --- | --- | --- | --- | --- |
| CLI `spg` | Go | binary, container image for pipelines | C-01 to C-10, G-02, G-06 | 001, 002, 003, 006 |
| Core libraries: model, loader, merge, validation, policy resolution, renderer | Go | packages used by `spg` | G-01, G-03, G-05, R-01 | 001, 002, 003 |
| Implementation adapters | Go | part of the renderer: one generic adapter each for `wasm`, `extProc` and `extAuthz`, one adapter per built-in Envoy filter for `type: envoy` | all policies | 003 |
| Agent `spg-agent` | Go | container image, native sidecar | E-04 to E-09, S-02 to S-04, R-05, R-06, R-09 | 004 |
| Bundle format | Go package and spec | signed OCI artifact | G-08, E-06, E-07 | [005](../specs/005-bundle-format/spec.md), draft |
| JSON Schemas per kind | JSON | embedded in `spg`, published for editors | G-01, G-02 | 001 |
| Standard policy catalog | YAML, Markdown | `PolicyDefinition` files, carried by `spg` for `spg catalog import`, and one page per policy | E-03, C-17, chapter 4 | [014](../specs/014-catalog-import/spec.md) for the directory and the import; the content per policy |
| Standard rulesets | YAML, Markdown | `Ruleset` and Spectral files in the catalog | P-10 | 008 |
| Wasm policy modules, e.g. `spg-client-contract`, `spg-message-logging` | Go first, Rust if needed (open decision 9) | OCI artifacts, pinned by digest | E-01, A-03, A-11 | per module |
| Wasm SDK helpers and test harness | same as the modules | library in the SDK, test tool with fuzzing | E-10, E-14, E-16 | [019](../specs/019-external-policies/spec.md), implemented, for the helpers; the harness is open |
| ext_proc library | Go | package: gRPC over Unix socket, data reload, memory budgets, logs, startup probe | E-11, E-12, E-14, E-16 | [010](../specs/010-validators/spec.md), draft; public and with a TCP listener in [019](../specs/019-external-policies/spec.md), implemented |
| Example policies | Go | five small policies in `examples/policies/`, which the pages show and the tests run | E-15 | [019](../specs/019-external-policies/spec.md), implemented |
| Local validators `spg-oas-validation` and `spg-wsdl-validation` | Go (open decision 10) | container images | V-01, V-02; V-04 later | [010](../specs/010-validators/spec.md), draft |
| Generic ext_proc host | Go | container image | E-13 | later |
| Workload rendering incl. Envoy bootstrap | Go | part of `spg` | C-09, C-10, R-09, R-10, R-14 | [011](../specs/011-workload/spec.md), draft |
| Reference Helm chart and Compose file | YAML, Go | chart as OCI artifact; the Compose file is an output of `spg workload render` | R-03 | [016](../specs/016-helm-and-compose/spec.md) |
| Help from a language model, `spg ai` | Go | part of `spg`; the model is the user's choice and no part of it | C-19, L-04 to L-07 | [017](../specs/017-ai-command/spec.md), draft |
| Pipeline templates | YAML | GitHub Action, GitLab CI template | G-11 | open |
| Example configuration repository | YAML | examples and test fixture | – | – |
| Agent skill for configuration repositories | Markdown | `SKILL.md` and `AGENTS.md`, copied into the configuration repository | L-03 | open |
| Documentation site | Markdown, Hugo | static site on GitHub Pages; serves the JSON Schemas for editors | D-01 to D-08, G-02, E-03 | [012](../specs/012-documentation-site/spec.md), draft |
| Project files: license, notice, rules for contributions and security reports, code of conduct | text, Markdown | files in the root of the repository and in `.github/` | F-01 to F-10 | [013](../specs/013-open-source-release/spec.md), draft |
| End-to-end tests | Go, Docker | CI job against the pinned Envoy | chapter 12 | – |

**Used, not built:** Envoy (official image, R-02), `envoyproxy/ratelimit` (T-02, T-03), Vault and cloud secret managers (S-03), an OCI registry, the OpenTelemetry Collector (O-06, O-07), OPA (A-08).

**Envoy configuration is never maintained by hand.** In the tool repository it appears only as the bootstrap template of workload rendering, as golden files of renderer tests and as examples in [runtime/](runtime/). Generated LDS, CDS, RDS and SDS files exist only in the bundle and on the gateway. The one exception is a fragment in the `Gateway` (R-16): a few fields in Envoy's names, never a whole file.

### Contracts Between Components

| Contract | Between | Defined in |
| --- | --- | --- |
| Resource schemas | teams → `spg` | `schemas/`, spec 001 |
| Bundle format: manifest, file layout, placeholder syntax, signature, format version | renderer → agent | [spec 005](../specs/005-bundle-format/spec.md), draft |
| Signature format and trust configuration | `spg push` and release pipeline → agent, admission controller, pipelines | proposal: spec 007 |
| Files on the gateway and socket paths | agent → Envoy, agent → validators, Envoy → validators | Delivery, spec 004 |
| Custom policy contract: what every `wasm`, `extProc` and `extAuthz` policy receives and returns | renderer → Wasm modules and local services | own spec, see below |
| ext_proc protocol | Envoy → validators | Envoy's ext_proc API plus the custom policy contract |
| Workload: containers, variables, volumes and ports of the pod | `spg workload render` → cluster, agent, validators | [spec 011](../specs/011-workload/spec.md), draft |

These contracts are the main reason for one tool repository: a change to the bundle format changes renderer, agent and their tests in one pull request.

### Custom Policy Contract

Decided. All custom policies share one format, so the renderer needs one generic adapter per implementation type, not one per policy. A new Wasm module or local service then needs only a `PolicyDefinition` and an image, no `spg` release. The Wasm SDK helpers and the ext_proc library implement the module side, so every custom policy reads its input the same way. They are optional: a policy may keep the contract by its own code, in any language (decided, Andreas, 2026-12-31; spec 019).

| Part | Wasm | ext_proc |
| --- | --- | --- |
| Configuration | one JSON document with `config`, `context` and, on request, `contracts`, as `StringValue` in the plugin `configuration` | the same document in the gRPC `initial_metadata` |
| Configuration of a route | an own variant of the filter on that route with the merged configuration; the module needs no logic for routes | the same |
| Client context | `client_id` and `plan` from the filter state that `spg-client-contract` sets as Wasm properties | the same filter state, sent with `request_attributes` and, for responses, `response_attributes` |
| Data files | – | path under `/etc/spg/files/<group-path>/@<digest>/` in the configuration; none for a service outside the pod (spec 019) |
| Rejection | status and error code, formatted uniformly by `local_reply_config` (O-08) | the same, optionally with a line `detail` that names place and rule (proposal, specs 003 and 010) |
| Failure | always denied | `onFailure: deny` or `allow` |
| Logging | JSON lines through the helper of the SDK, in Envoy's log | JSON lines through the library, on standard output |

- **Logging is part of the contract** (decided, Andreas, 2026-12-23): it is a ground rule for developing custom policies that each of them logs completely, at the levels `error`, `warning`, `info` and `debug`. Every line names the policy, group, API, client, correlation ID and trace ID, says whether the policy could be applied, what it decided and why, and otherwise what the error was. Contents of messages and credentials are never logged. If a policy cannot run at all, Envoy writes the line. Format and levels are in [spec 003](../specs/003-renderer/spec.md), section Logging of custom policies.
- **Changed by spec 003** (proposal): the first version of this table used route metadata, `ExtProcPerRoute` and dynamic metadata. Every route now has its own policy chain (open decision 25, decided), so per-route overrides are no longer needed. A Wasm module written in Go stores its results as filter state, not as dynamic metadata (tested).
- **Documented:** Wasm extensions read attributes such as `xds.route_name` and `xds.route_metadata` via `get_property` ([attributes](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/advanced/attributes)).
- **Tested:** reading the client identity in a later Wasm module, in `ext_proc`, in the rate limit and in the access log. **Assessed:** size limits for configuration passed as gRPC metadata; spec 003 allows 16 KiB.
- **Built-in Envoy filters stay outside this contract.** Each has its own configuration and its own per-route configuration (e.g. `jwt_authn` names a requirement per route, `local_ratelimit` sets its own token bucket), and some policies produce several Envoy resources, such as `jwt_authn` plus `rbac` for A-06 or a cluster for `ext_authz`. See open decision 11.

### Repositories

| Repository | Content | Maintained by |
| --- | --- | --- |
| `symplegate` (this one, mono-repo) | code of all components, schemas, standard catalog, Wasm modules, validators, deployment templates, docs, specs | gateway developers |
| configuration repository, one or more per organization | platform and group resources and the files they name, in any arrangement, e.g. `platform/` and `groups/` as in the example arrangement of spec 001 | platform team and owning teams |
| repository of a policy, any number | the code of a Wasm module or an `ext_proc` service, its definition as a file, its tests (spec 019) | its author: the organization or someone else |

The split between tool and configuration is already set in spec 001. Within the tool, one repository is proposed because:

- renderer and agent share the bundle format, the custom policy contract binds renderer, Wasm SDK helpers and ext_proc library, and catalog definitions belong to their filter adapters;
- schemas, specs and code change in the same pull request;
- `spg` and `spg-agent` are released together under one version;
- one CI is enough; path filters keep build times low.

A split becomes useful when:

- Symplegate is published (open decision 8) while some Wasm modules or validators stay internal; their sources then move to a private repository;
- a component gets its own team or tool chain with its own release cycle, e.g. a WSDL validator in Java;
- teams create new configuration repositories regularly; a template repository then replaces `examples/config-repo/`.

### Layout of the Tool Repository

```text
symplegate/
├── cmd/
│   ├── spg/                      # CLI for pipelines and teams
│   ├── spg-agent/                # sidecar next to Envoy
│   ├── spg-oas-validation/       # local ext_proc service (V-01)
│   └── spg-wsdl-validation/      # local ext_proc service (V-02)
├── internal/
│   ├── finding/ source/ load/ schema/ merge/ model/ index/ validate/ report/   # spec 001
│   ├── document/                 # files a document refers to (spec 001, extended by 009)
│   ├── trust/                    # trust configuration and its checks (spec 001, extended by 007)
│   ├── resolve/                  # effective policy chain (spec 002)
│   ├── render/                   # Envoy xDS from the resolved model, a file per adapter (spec 003)
│   ├── outdir/                   # writes new files into a directory and removes them again (specs 003 and 014)
│   ├── bundle/                   # bundle format, OCI push and pull, signatures
│   ├── agent/                    # sync loop, file writer, admin socket (spec 004)
│   ├── imageref/                 # names of images and the sources that cover them, for spg and the agent
│   ├── secrets/                  # secret store clients: file, environment, Vault
│   ├── workload/                 # workload render and verify, Envoy bootstrap template
│   ├── catalog/ catalogimport/   # names of the standard policies (spec 002), catalog import (spec 014)
│   └── ai/                       # spg ai: request, check, drafts, and the two interfaces to a model (spec 017)
├── schemas/
│   ├── v1alpha1/<kind>.json      # one JSON Schema per kind (source of truth)
│   ├── adapters/<filter>.json    # configuration of each built-in adapter (spec 003)
│   └── schemas.go                # embeds the files for spg
├── catalog/
│   ├── catalog.go                                 # embeds the definitions for spg catalog import (spec 014)
│   ├── policy-definitions/<name>/<version>.yaml   # standard definitions, docs per policy
│   └── rulesets/<name>.yaml                       # standard rulesets (spec 008, proposal)
├── sdk/                          # Go module of its own: optional helpers for the authors of custom policies (spec 019)
│   ├── policylog/                # document, verdicts and the common test
│   ├── wasmpolicy/               # frame of a Wasm policy
│   └── extproc/                  # server for ext_proc services, in the pod or on their own
├── wasm/                         # Go module of its own
│   ├── policies/<name>/          # platform Wasm modules
│   ├── probe/                    # module for tests
│   └── harness/                  # test harness and fuzzing (E-10)
├── deploy/
│   └── helm/symplegate/          # reference chart (R-03); the Compose file is an output of spg (spec 016)
├── ci/
│   ├── github/action.yml         # pipeline template for configuration repositories
│   └── gitlab/symplegate.yml
├── scripts/                      # checks of CI and the steps of a release (spec 015)
├── examples/config-repo/         # example configuration repository: platform/, groups/
├── examples/policies/            # five example policies, built as an author outside the repository builds them (spec 019)
├── test/e2e/                     # pinned Envoy, agent and validators, real requests
├── testdata/                     # golden tests (spec 001 plan)
├── site/                         # documentation site for users: pages, examples, generated data (spec 012)
├── docs/                         # concept with all decisions, runtime
├── specs/                        # one directory per feature
├── third_party/jsonschema/       # JSON Schema library with changes of ours (specs 001 and 010)
├── third_party/kin-openapi/      # the OpenAPI library without its HTTP reader (spec 010)
├── third_party/regexp/           # the matching part of Go's regexp, which counts its steps (spec 010)
├── third_party/licenses.txt      # license texts of linked modules that a person has read (spec 013)
├── go.mod                        # one Go module for everything except sdk/, wasm/, site/ and examples/policies/
├── .github/                      # CI, the forms for issues, the template for pull requests
├── LICENSE, NOTICE               # Apache License 2.0 (spec 013)
├── CONTRIBUTING.md, SECURITY.md, CODE_OF_CONDUCT.md   # rules for contributors (spec 013)
└── Makefile
```

- **Three Go modules.** `github.com/symplegate/symplegate` holds all other code of the product. `wasm/` is the module `github.com/symplegate/symplegate/wasm`, because it builds for a different target (`GOOS=wasip1`) and `spg` must not depend on the proxy-wasm SDK (decided, Andreas, 2026-12-27). `sdk/` is the module `github.com/symplegate/symplegate/sdk` with the helpers for custom policies (decided with its name, Andreas, 2026-12-31; spec 019). The other two require it with a `replace`, and an author outside the repository requires it by a version. `wasm/` does not need the root module. Two more places have a `go.mod` of their own: each of the five examples in `examples/policies/`, like the policy of an author outside (spec 019), and `site/`, which holds no Go code (spec 012).
- **Tool chain:** decided (Andreas, 2026-12-22): `go 1.26.0` in `go.mod`, the oldest Go release supported upstream in December 2026. Since spec 010 it is `go 1.27.0`, because the XSD library of open decision 10 requires it (documented, its `go.mod`). The module in `wasm/` has the same line. `sdk/` keeps `go 1.26.0`, because the line binds every author who uses it (spec 019). The exact tool chain is pinned in `.tool-versions` for local runs and CI. YAML is read with `go.yaml.in/yaml/v4`, because it reports the column of syntax errors; `go.yaml.in/yaml/v3`, the continuation of the archived `gopkg.in/yaml.v3`, receives security fixes only and is the fallback.
- **Changed copy of the JSON Schema library:** decided (Andreas, 2026-12-24). `third_party/jsonschema/` holds `github.com/santhosh-tekuri/jsonschema/v6` v6.0.3, the latest release, and `go.mod` replaces the module with it. The one change: the location of a `propertyNames` error, and of a `contentSchema` error, is a copy, as for every other error. In the release it is the validator's own slice, which validating later properties overwrites, so the error can name another map. `spg` cannot rebuild the location from outside for every schema: with an `if`, `then` or `else` that tests the same key, or the same schema reached twice, a finding was lost, reported twice, or dropped below a credential. A fork was rejected because it lives outside the repository. An update of the library means copying the new release and applying the change again; a test fails if the change is missing. `third_party/README.md` describes the change. Because `go.mod` holds a `replace`, `go install github.com/symplegate/symplegate/cmd/spg@<version>` does not work; `spg` is built from a checkout or taken from a release (spec 007).
- **`internal/`** because the SDK in `sdk/` is the only public Go API (spec 019).
- **`schemas/` at the top level:** editors and the non-Go parts reference the files directly, and `spg schema export` writes the same files. A small package in `schemas/` embeds them, because `go:embed` cannot reach parent directories.
- **Schemas check structure, rules check meaning:** decided (Andreas, 2026-12-22). The schemas check field names, types, fixed sets of values, required fields and value forms without a code of their own, such as a digest, a URL or a date. Every constraint with a finding code of its own, in any spec, is a rule in `spg`, so a problem is reported once. Editors therefore see the structure but not those constraints.
- **Spec 001 writes the schemas of the ten kinds it validates:** decided (Andreas, 2026-12-22). They include the structural `Ruleset` schema and the fields that specs 002, 004, 007, 008 and 009 add, because unknown fields are errors; the rules of those specs stay with them. `promotion` in an `Environment` (spec 005) is not accepted until its spec adds it to spec 001. The kinds `Gateway` and `GatewayOverride` were added with spec 011 (2026-12-26).
- **`catalog/`** holds the standard definitions. When a Wasm module or validator is released, a pull request writes its new digest into the catalog, as a new version: a released version never changes. `spg` embeds the definitions, and `spg catalog import` copies them into a configuration repository, where they are committed (decided, open decision 12; spec 014).
- **Releases** come from one workflow, `.github/workflows/release.yml`, which calls scripts in `scripts/`. They build the images without Docker, from an empty base, so that two builds of one commit give the same image. A module or validator is published first, then a pull request writes its digest into the catalog, then `spg` is tagged ([spec 015](../specs/015-release/spec.md), proposal).
- **Separate binaries for CLI and agent:** the agent holds the Vault token and needs neither the renderer nor the Envoy API types, so its image stays small and has fewer dependencies (assessed).
- **End-to-end tests** run the gateway with the pinned Envoy and repeat everything that specs mark as tested with throwaway configurations, and close the remaining gaps such as `STRICT_DNS`.

### Versions and Releases

| What | Version | Tag |
| --- | --- | --- |
| `spg`, `spg-agent`, bundle format | shared | `v0.1.0` |
| Wasm module | own, per module | `wasm/<name>/v1.0.0` |
| validator | own, per validator | `validators/<name>/v1.0.0` |
| catalog definition | in the file name `<name>/<version>.yaml` | – |
| Helm chart | own | `chart/v0.1.0` |
| SDK (spec 019) | own | `sdk/v0.1.0` |

`<name>` is the name of the policy including its prefix, e.g. `wasm/spg-client-contract/v1.3.0` (see Names of Policies).

One workflow builds and publishes a release for each of these tags. A maintainer checks each tag in the clone before the push. The SDK is the exception: for a Go module the tag is the release, so the workflow only repeats the checks and publishes nothing. [Spec 015](../specs/015-release/spec.md) defines the artifacts, the order and the checks. An image carries the version without the `v` as its tag, e.g. `spg-agent:0.1.0`. A version with a pre-release part, such as `v0.1.0-rc.1`, is a candidate: it is published like a release, but it does not fix the definitions of the catalog. The Helm chart is published as `<prefix>/charts/symplegate` ([spec 016](../specs/016-helm-and-compose/spec.md)).

- The repository becomes public with `v0.1.0-rc.2`. The first release comes later, without a date. The project keeps no changelog: the notes of a release on GitHub say what it changes. Decided (Andreas, 2027-01-01; spec 015, Candidates and The release of `spg`).
- The renderer writes the bundle format version into the manifest, and the agent states which versions it reads. Mixed versions during a rollout are thus detected, not misread. Decided (Andreas, 2026-12-22; spec 004, Upgrades and versions): agents are upgraded first, gateway by gateway and at different times, so they may run different versions but never one older than the central pipeline's `spg`; the pipeline moves to a new `spg` once the oldest agent runs that release; the newest agent therefore reads every older bundle; Decided (Andreas, 2026-12-22): the manifest names the lowest agent version it needs (`agent.minVersion`); `spg render` checks it against the agent of `Gateway.spec.agent` in the environment, so an incompatibility fails in the pull request. Decided (Andreas, 2026-12-29): a release in `agent.minVersion` stands for its candidates too, so the agent `0.4.0-rc.1` applies a bundle that needs `0.4.0`, and a `Gateway` may name its image. An older agent refuses the whole bundle, ignores unknown fields with a warning otherwise, and keeps running with its applied configuration in every case. `formatVersion` stays at 1 unless the manifest structure itself breaks. Optionally, `push --check-agents` also checks the agents that actually run, from their presence records.
- The Envoy version is pinned in one place and used by `envoy --mode validate` in CI, and by the end-to-end tests. A `Gateway` has no default for it: `envoy.image` and `envoy.digest` are required (spec 011), so an update of `spg` never changes the Envoy that runs. The Go types of the Envoy API from `go-control-plane` are updated with it. Its `envoy` module has its own tags such as `envoy/v1.32.2` (documented in the release list); whether they follow Envoy releases exactly is assessed only.

## Specification Outline

The specification is split into separate chapters so that format, runtime and policies can mature independently. The existing [runtime/TECHNICAL_SPECIFICATION.md](runtime/TECHNICAL_SPECIFICATION.md) mainly covers chapter 5.

| No. | Chapter | Content | Status |
| --- | --- | --- | --- |
| 0 | Overview | goals, non-goals, terms, audiences | open |
| 1 | Requirements | this feature list with IDs and phases | draft |
| 2 | Resource model | Group with clients and APIs, GroupOverride, Contract, Environment, PolicyDefinition, Policy, PolicyBinding, Exemption, Gateway, GatewayOverride; proposal: Ruleset | draft, see specs 001, 008 and 011 |
| 3 | Policy format | configuration schema, implementation types, order, versioning, failure behavior | draft |
| 4 | Policy catalog | one page per policy: options, example, error codes | open; the directory and the import in spec 014 |
| 5 | Runtime | listeners, HCMs, filter chains, xDS files, updates | draft, see spec 003, and spec 021 for the connections to a backend; the older runtime document needs revision |
| 6 | Artifacts | sources, checksums, signatures, cache, swapping | draft: loading, cache and swapping in spec 004, signatures in spec 007 |
| 7 | Credentials | sources, resolution, rotation, protection against disclosure | draft, see spec 004 (agent) and spec 001 (references) |
| 8 | CLI and GitOps | commands, exit codes, pipeline flow, rollback | open |
| 9 | Deployment | container, Compose, Kubernetes, VM, cloud | draft: Kubernetes in spec 011, the reference chart and Compose in spec 016 |
| 10 | Security | threat model, tenant isolation, Wasm approval | open |
| 11 | Operations | logs, metrics, alerts, failure behavior | open |
| 12 | Testing and acceptance | test levels and acceptance criteria per feature ID | partly exists |

Decisions are recorded in this document, under Open Decisions and in the section they concern. There are no separate decision records (ADRs).

### Revisions to Chapter 5

- **Rate limit:** `filter_enabled` and `filter_enforced` must be set. Otherwise both are at 0% and the limit does not apply ([source](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/local_ratelimit/v3/local_rate_limit.proto)).
- **Client IP:** the public HCM needs `use_remote_address: true`. Otherwise Envoy takes the address from the incoming `X-Forwarded-For`, and an IP allow list can be bypassed. Behind the load balancer, `xff_num_trusted_hops` must additionally be set there to the number of upstream proxies; the HCMs of the groups get the address from the public one (spec 003) ([source](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_conn_man/headers)).
- **File source:** `path` is deprecated, its successor is `path_config_source` ([source](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/config_source.proto)).
- **Admin interface:** only via a Unix socket, e.g. `pipe: { path: /var/run/envoy/admin.sock, mode: 0660 }`, so that only Envoy and the agent, which shares its group, can use it (tested, spec 011). It allows changing log levels and shutting Envoy down, and `config_dump` shows Wasm configurations unredacted.
- **Backends with hostnames:** `STRICT_DNS` instead of `STATIC` (spec 003, Clusters). What Envoy does when an instance behind the name goes away is tested in [spec 021](../specs/021-backend-connections/spec.md).
- **RDS files:** one file per RouteConfiguration instead of a shared `rds.yaml`. Envoy rejects RDS, ECDS and SDS files with more than one resource (checked in the source code of version 1.36.2).

## Open Decisions

The first three items affect architecture and MVP the most.

1. **Where does TLS terminate?** Decided: at the upstream load balancer, not in Envoy. The hairpin architecture therefore stays.
2. **How trustworthy are the clients?** Decided: not trusted. The first Wasm policies are still part of the MVP; the measures are listed under Choosing an Implementation Type.
3. **What belongs in the MVP?** Decided (Andreas, 2026-12-23): OAS and WSDL validation (V-01, V-02) must be in the MVP, like the policy for client ID and secret (A-02, A-03). What they need moves with them: local `ext_proc` services (E-11 and that part of E-02), validator data in the bundle (E-04) and its reload at runtime (E-12), because otherwise every changed OAS or WSDL file would need a rollout. `ext_authz`, services outside the pod, response validation (V-04) and the generic host (E-13) keep their phases. Services outside the pod moved to the MVP on 2026-12-31 (open decision 33). Open decision 10 (language of the WSDL validator), which this made part of the MVP, is decided as well. The validators parse untrusted JSON and XML from their first version, so they refuse external entities and limit depth and size themselves; V-06 as a policy of its own stays in V1 (decided, Andreas, 2026-12-23). The pod needs the validator containers, so `workload render` (C-09) moves into the MVP as well (decided, Andreas, 2026-12-23): local services are configured in YAML like everything else (`PolicyDefinition` with `local`) and reach the pod through the command, not by hand. This holds for custom policies too, which were in the MVP as Wasm modules already (E-01) and are now also as local `ext_proc` services (E-11). The workload spec is therefore needed for the MVP. The hardening of the pod (R-14) is in the MVP as well (decided, Andreas, 2026-12-23): it was planned for V1 while it was untested, works in a test cluster, and without it namespaces that enforce the Pod Security Standard `restricted` refuse the pod. `workload verify` (C-10) stays in V1 (decided, Andreas, 2026-12-23). `spg catalog import` (C-17) and the catalog that it copies are in the MVP as well (decided, Andreas, 2026-12-29; spec 014): without the command, the standard policies have no way into a configuration repository but a copy by hand. The reference Helm chart and Docker Compose (R-03) stay in the MVP (decided, Andreas, 2026-12-29; spec 016), because they are the shortest way to a running gateway: the chart turns the values of `spg workload render` into a release, and the format `compose` runs the same containers on one machine.
4. **How do changes reach the gateway?** Decided: pull. An agent running as a sidecar fetches the bundle from the OCI registry and also loads the Wasm artifacts (see Delivery).
5. **Where are clients managed?** Decided: in Git as entries in `group.yaml` with contract files, hashes in Vault (see Resource Model). With 100 to 200 clients per gateway this works without a separate service.
6. **May the policy order be free?** Decided: fixed phases per direction; teams cannot choose a phase, their policies go to the definition's default phase. Only platform bindings set a phase, with `phase` in `require` or with `place` (see Enforcing Policies, spec 002).
7. **What happens on OAS or WSDL violations?** Decided: both must be possible. The validator policies (V-01, V-02, V-04) get a `mode` option: `reject` blocks the request, `report` only logs the violation and lets it pass. Decided: `mode` is merged so that lower levels can only tighten from `report` to `reject`, and a `PolicyBinding` can require `reject`, e.g. in prod. Spec 002 supports this with `x-merge: max` over the order of an `enum`.
8. **Is the gateway used internally or published?** Decided (Andreas, 2026-12-23): it becomes an open-source project as soon as the first runnable version with policies exists. Until then the repository stays private. Decided (Andreas, 2026-12-27): the license is the Apache License 2.0, which is Envoy's license and grants patent rights. Rejected: MIT, which has no patent grant; MPL 2.0 and AGPL 3.0, whose duties to publish changes would raise questions about own policies and keep companies away; and licenses such as the Business Source License, which are not open source. No employer or client holds rights to the code, and the domain `gatewright.org`, which named the API group until the rename, belongs to Andreas (both Andreas, 2026-12-27). Decided (Andreas, 2026-12-29): every commit of a contribution carries a sign-off, which certifies the Developer Certificate of Origin. Rejected: no proof that the author may contribute the code, and a contributor license agreement, which keeps contributors away. Decided (Andreas, 2026-12-30): reports about the code of conduct go to `conduct@gatewright.org`, since the rename `conduct@symplegate.org`, an address of the project and not of one person. Decided (Andreas, 2027-01-01): the project is renamed to Symplegate before the first public release. A check on 2026-12-27 had found 20 public repositories named Gatewright, two API gateways among them, and the GitHub organization, the npm package and the `.com` domain in other hands. The new name joins the Symplegades, the Clashing Rocks of the Argonaut saga, with "gate", and reads as "simple gate". No account, repository, package or mark carries it, and Andreas registered `symplegate.org` and `symplegate.com` and created the GitHub organization `symplegate`. Accepted drawback: who only hears the name writes "simplegate", which belongs to others. Rejected: to keep Gatewright, and the names that keep the letters of `gwr`, such as Gatewrap and Gatewyrm. Decided (Andreas, 2027-01-01): the short name becomes `spg`, one letter from each syllable, so the command is `spg`, the prefix of the shipped policies `spg-` (decision 29) and the variables `SPG_*`. Rejected: `sym`, which reads as symbol, symlink or symmetric and which three small tools already use as their command; `syg`; and to keep `gwr`. Until the rename this document said Gatewright and `gwr`. Decided (Andreas, 2027-01-01): the repository moves to the GitHub organization `symplegate` as `symplegate/symplegate`, because the module path, the image names and the identity that signs releases contain the owner, and a user account would tie them to one person. He transfers it before the rename. Decided (Andreas, 2027-01-01): the Git history stays, because it shows how each decision led to a spec and to code, and a scan of all commits found no secret. The images lie directly below `ghcr.io/symplegate/`, the site has the address `https://symplegate.org/`, and the SDK keeps an import path at GitHub. Rejected: a new repository with one first commit, the prefix `ghcr.io/symplegate/symplegate/`, and an import path at the domain of the project. Decided (Andreas, 2027-01-01): the repository becomes public once the candidate `v0.1.0-rc.2`, the demo and the pages of spec 019 are done, and before the tags of the first release. GitHub can protect those tags only then, and only then can everyone try an installation without a login. Before the switch, the candidates with the old name and the merged branches are deleted. On the same day the packages become public, which is for good. From `v0.1.0-rc.2` on, a published release is immutable. Rejected: to switch after `v0.1.0`, and to keep the old candidates. Decided (Andreas, 2027-01-01): the repository becomes public with `v0.1.0-rc.2`, the site goes online with it, and both say that Symplegate is in development. `v0.1.0` comes later, without a date. [Spec 013](../specs/013-open-source-release/spec.md) has the order of the steps. Still a proposal there: security reports through GitHub's private vulnerability reporting.
9. **Which language for Wasm modules?** Go with `proxy-wasm-go-sdk` (upstream Go 1.24 or later, `GOOS=wasip1`; per its README the host must be Envoy 1.33 or later) or Rust with `proxy-wasm-rust-sdk`. Decided (Andreas, 2026-12-23): try Go first, one tool chain for the whole project. Rust stays the alternative if Go proves unsuitable for a module. The choice can be made per module and is invisible to teams, because `implementation` names only image and digest.
10. **Which language for the WSDL validator?** Decided (Andreas, 2026-12-23): Go, with the pure Go library `github.com/jacoelho/xsd` for XSD validation, for the MVP and with safeguards. The library has one author and is younger than a year, so: its version is pinned, the W3C suite for XSD 1.0 and our own samples run in CI on every update, and XSD validation stays behind a narrow internal interface. A Java service remains the way out, because `spg` and Envoy know a validator only by image, digest and socket. Rejected: Go with libxml2 via cgo. Tests and facts are in "Candidates for XSD Validation". Not checked: whether the BiPRO files in use contain `xs:redefine`, which the library does not support. This is not relevant for now (Andreas, 2026-12-23); such a file would fail in the pipeline when the schema is compiled, not at runtime.
11. **How are `type: envoy` definitions mapped to Envoy?** Decided: custom policies use the generic custom policy contract. Built-in filters get one Go adapter per filter in the renderer, type-checked against the `go-control-plane` types and testable with golden files; the number of built-in filters is limited. Rejected: a template of the Envoy configuration in the definition. It would need no `spg` release for a new filter, but it moves Envoy configuration into platform YAML and covers per-route configuration and policies with several Envoy resources only with extra template logic.
12. **How does the standard catalog get into a configuration repository?** Decided (Andreas, 2026-12-23): a command copies the definitions of a release into the platform's configuration repository, and the result is committed; definitions always arrive via Git. The configuration repository stays the only source of truth, an update is a pull request with a visible diff, and a rollback of the repository restores the definitions too. Every version is a `PolicyDefinition` document of its own (`metadata.name` plus `metadata.version`, by convention `<name>/<version>.yaml`, spec 001), so the command adds new versions next to the existing ones and never changes a version that is already there (decided). Rejected: `spg` using definitions built into it, because an update of `spg` would then change policies without a commit in the configuration repository; a reference to a catalog version with a lock file, because the content would not be in the repository and adapted definitions would need a second mechanism. The command is `spg catalog import` (C-17, [spec 014](../specs/014-catalog-import/spec.md)). Decided (Andreas, 2026-12-29): `spg` carries the catalog of its release, and the command copies from it without a download. `spg` uses these definitions for nothing else; every other command reads the configuration repository. Whoever verifies `spg` has verified the catalog, so the command verifies no signature of its own (I-10). Rejected: a catalog archive that the pipeline downloads and passes as a file, because it needs a second download and a second signature and can differ from the adapters in `spg`; the same with an option for another catalog, because nothing needs it yet. Decided (Andreas, 2026-12-29): the command and the catalog belong to the MVP. Proposal (spec 014): the options `--to`, `--policy` and `--mirror`, only the highest version of each major, and a warning for a changed copy.
13. **Flat domains or nested groups?** Decided: nested groups named `Group`, see Groups and References. One HCM per group with APIs replaces one HCM per domain.
14. **Where do agents report their status?** Decided (Andreas, 2026-12-22): optional status records in a separate repository of the registry, written by the agents and read by `push --wait`; optionally signed (spec 007, I-14). Rejected: `push --wait` queries the agents' metrics in Prometheus, where the agents would need no write access but every installation would need a Prometheus-compatible system. See spec 004.
15. **What happens if a client's hash is missing in the secret store?** Decided (Andreas, 2026-12-22): the agent denies only that client and applies the rest, because refusing the whole bundle would let one client without a hash block every change on the gateway. An unreachable store never counts as missing, and neither does one that knows none of several paths: a wrong prefix looks the same (2026-12-28). See specs 004 and 005.
16. **Which secret stores, and when?** Decided (Andreas, 2026-12-22): `file` and `vault` in the MVP, `env` for local runs; `kubernetes` is removed, because the agent does not talk to the Kubernetes API and a mounted Secret works with `file`.
17. **How does a new pod start while the registry is down (E-09)?** Decided (Andreas, 2026-12-22): a registry mirror or pull-through cache in the cluster, no change to the agent. Rejected: a persistent cache volume for the agent, which would not help a new pod on another node. Running pods and restarted containers are not affected either way.
18. **Which signature format?** Decided (Andreas, 2026-12-21): Sigstore, cosign 3 bundles as OCI 1.1 referrers and `.sigstore.json` files: keys, KMS and keyless CI identities in one format and one Go library, verified by Kyverno (documented) and the Sigstore policy-controller (assessed). Rejected: Notation. See spec 007.
19. **Is the bundle signature required?** Decided (Andreas, 2026-12-21): no, everything is opt-in. An environment without `trust` verifies nothing, the bundle included, and `spg validate` does not warn about it. Rejected: every environment must state the bundle mode explicitly, and the bundle signature always required. See spec 007.
20. **Does `spg` sign the bundle?** Decided (Andreas, 2026-12-21): no. The pipeline signs with cosign between `spg push --hold`, which sets only the immutable tag, and `spg push --existing`, which verifies the signature against the environment's trust before it moves the environment tag. `spg` thus holds no private key, contacts only the registry and the hosts that it names, never Vault, and every cosign method (key file, KMS, Vault Transit, keyless) works without an `spg` release. Rejected: signing options in `spg`. See spec 007.
21. **Which language for governance rules?** Decided: CEL for rules about API definitions and the Spectral format for OpenAPI documents, both embedded in `spg`. Rejected: Rego (OPA). It could replace CEL, but not the Spectral format, needs longer rules for simple conditions, and there is no existing OPA installation to build on. Examples and figures on adoption and maintenance are in [rule-languages.md](../specs/008-api-governance/rule-languages.md).
22. **What happens after the sunset date of an API?** Decided: configurable per API with `afterSunset`. `keep` only announces the date and leaves the API running, `gone` makes the gateway answer `410 Gone` from that date on, switched by a time slice. Proposal: `keep` is the default; the platform can prescribe a value with a ruleset. See spec 008.
23. **How does `spg` know the version of an API?** Decided: from the name. `invoices-v2` is version 2 of `invoices`, and a name without suffix is version 1. Rejected: `invoices@2`, a field `version`, a list of versions without names, and several versions inside one API entry; the reasons are in spec 008.
24. **How is an API document marked as in development or stable?** Decided: by its semantic version, `1.5.0-dev.3` is in development and `1.5.0` is stable. Rejected: a field `stage` in `group.yaml`, which could contradict the document, and the place, i.e. a document in `group.<env>.yaml` is in development and one in `group.yaml` is stable, which cannot express a new API without a stable version. Decided as well (Andreas, 2026-12-27): `spg validate` checks the form of the version from the MVP on (`DOCUMENT_VERSION`), with the validators of spec 010. Stages, the label and the rules stay in V1. Otherwise a document with `info.version: "1.0"`, or a WSDL without `wsdlVersion`, would pass in the MVP and fail in V1, although nobody changed it. See spec 009.
25. **How do policies reach Envoy?** Decided (Andreas, 2026-12-23): the listener of every group contains 32 fixed, empty slots, and the routes fill them through Envoy's `filter_chain` filter (spec 003). All policy and contract changes are then route changes that interrupt no connection, and few files are watched. An empty slot passes the request on unchanged, and a group that needs more than 32 slots gets more in steps of 8. Accepted drawbacks: it needs Envoy 1.39 or later, so the renderer targets 1.40 (1.36 is out of support since October 2026); the oldest version is 1.40.0, because older ones have a race when the policies of a route change and cannot tell a replaced error of a backend from an answer of a policy (decided, Andreas, 2026-12-27), the filter is new, and Envoy recommends it, like Wasm, only for trusted clients and backends. Rejected: one ECDS file per filter (needs a raised kernel limit on every node), and all filters in the listener (every policy change ends long-lived streams of the group).
26. **How does the public listener reach the HCM of a group?** Decided (Andreas, 2026-12-23): through Envoy's internal listeners (spec 003). They are addressed by the name of the group, so no port has to be assigned and kept stable per group, and other containers of the pod cannot reach them, so nobody can bypass the public listener. The bootstrap must enable the extension `envoy.bootstrap.internal_listener`. Rejected, although they also work in tests: a loopback port per group and a Unix socket per group.
27. **Fixed repository layout or explicit inputs?** Decided (Andreas, 2026-12-22): explicit inputs. `spg` prescribes no layout, because organizations differ in their structure and in their terms; the pipeline passes the files. Worked out in spec 001: `spg` reads the files named with `--platform` and `--source [<group-path>=]<path>`, the content alone says what a resource is, and a bound source may define only its group and the groups below it, which keeps approval by `CODEOWNERS`. Still proposals: whether a source may stay unbound, and the details listed under Explicit Inputs Instead of a Fixed Layout. Rejected: the fixed layout of spec 001. Not pursued: lists of files inside the resources.
28. **In which format do SOAP APIs get errors?** Decided (Andreas, 2026-12-23): the gateway always answers in the same format, JSON, also after WSDL validation (V-02). A policy of its own turns every error response into a valid SOAP fault (O-09), because SOAP clients do not read `application/problem+json`. It makes no difference between errors of policies and of the backend. Rejected: SOAP faults automatically with WSDL validation or for every API that names a `wsdl` document. See [spec 003](../specs/003-renderer/spec.md), section SOAP faults.
29. **How are policies named?** Decided (Andreas, 2026-12-23): every policy that Symplegate ships has a reserved prefix, e.g. `spg-jwt`, which own policies of an organization must not use. The name says what a policy does and not how it is built, is written in lower case with hyphens, contains no version, and is the same in definition, image, logs and metrics. Reason: standard and own definitions stand next to each other in the configuration repository (open decision 12), and `spg` knows some of them by name, e.g. `spg-rate-limit` for plans. Accepted drawback: longer names. Decided (Andreas, 2027-01-01): the prefix is `spg-`, as the short name is `spg` (decision 8). Until the rename to Symplegate it was `gwr-`. Still proposals: the check in `spg validate` and the names `spg-size-limit` and `spg-cors`. See Names of Policies.
30. **How is the documentation site built, and when is it published?** The generator is decided (Andreas, 2026-12-27): Hugo with the theme Hextra, because the pair needs no Node or Python tool chain, the theme is pinned like a Go dependency, and search, dark mode and the parts of a home page come with it. Not chosen: Astro Starlight, Docusaurus, Material for MkDocs and Jekyll; the reasons and what a preview showed are in spec 012. Decided (Andreas, 2027-01-01): the site is published with GitHub Pages when the repository becomes public, before the first release (open decision 8). A banner on every page says that Symplegate is in development. The site has an Impressum and a privacy page, with as little data about the provider as the law allows, and `info@symplegate.org` as the address for mail (decided, Andreas, 2027-01-01). Proposal: name and address come from a secret of the repository, not from Git (spec 012, Legal pages). A Pages site is public also if its repository is private, and a private repository needs a paid plan for it (documented, GitHub Docs). Until then every pull request builds and checks the site without deploying it.
31. **How do language models help users write configurations?** Decided (Andreas, 2026-12-27): `spg ai` is a command of `spg`, in the same code base and the same binary, and it sends to a model the user chooses. No model is built into `spg`, also not in a later stage. A model on the user's machine stays possible as one such choice: a local runtime such as Ollama serves it, and `spg` neither ships nor starts it. Rejected: a binary of its own, which would add a second release artifact although `push` needs the network in the same binary anyway. Rejected: a model built into `spg`. The weights of a small open model take several gigabytes and llama.cpp is a native library, so neither fits into the binary; `spg` would have to download both and maintain the library per platform (assessed; the Go binding [yzma](https://github.com/hybridgroup/yzma) loads llama.cpp as shared libraries that are installed apart, documented). Decided as well (Andreas, 2026-12-27): a result that still has errors after the last round is not dropped. `--write` leaves the files as they are and keeps it next to its target as `<file>.invalid`, which `-f` reads again. Decided as well (Andreas, 2026-12-31): the first version of `spg ai` sends the context with the request, and the model looks nothing up. The task set (L-07) measures how often a model lacks context. Whether the model then gets tools, or `spg ai` starts an agent on the user's machine such as `claude -p`, is decided after that. Still proposals: the rule that the model proposes and `spg validate` decides, the features L-01 to L-10 with their phases, and the names of the subcommands, options and variables. See Writing Configurations with a Language Model, and [spec 017](../specs/017-ai-command/spec.md) for the command.
32. **How does a gateway run with Helm and with Docker Compose?** Decided (Andreas, 2026-12-29; [spec 016](../specs/016-helm-and-compose/spec.md)): the reference chart has a version of its own (`chart/v0.1.0`), and its options hold only what the cluster decides, with no resource of a monitoring system. Under Compose the listener is published on `127.0.0.1` only, a stop does not drain Envoy in the MVP, because the hook would need a shell in the Envoy image and a failing hook blocks the stop, and Wasm modules reach a local bundle with `oras cp`. Draining returns with VMs (R-04). The names are `--probe` for the option with which an image checks its own health, and `compose` for the block of the `Gateway` with the fields `layout`, `credentialsEnvFile`, `credentialsDirectory` and `registryAuthFile`. Still proposals: the rest of spec 016, e.g. that the Compose file is an output of `spg workload render`, that each image declares its health check, and the four new keys in the Helm values.
33. **Who builds custom policies, and where do they run?** Decided (Andreas, 2026-12-31; [spec 019](../specs/019-external-policies/spec.md)): anyone builds Wasm modules and `ext_proc` services in a repository of their own, and the platform team decides which ones it adopts. The modules and validators of Symplegate stay in the tool repository. The helpers for authors are optional: a policy must keep the contract, by whatever means. An `ext_proc` service runs in the pod of the gateway or on its own, as the platform team chooses, so services outside the pod move from V1 to the MVP; `ext_authz` stays V1. All of this belongs to the MVP. The session that builds it proves every way with a demo. The documentation says how to run each type and tests itself against the examples. `v0.1.0` waits for spec 019. Also decided that day: the helpers are the Go module `sdk` with the packages `policylog`, `wasmpolicy` and `extproc`; its line writer stays internal for the first tag, and it tests the built file of a Wasm policy; from `v0.1.0` on the contract only grows; five examples lie in `examples/policies/`, two of them without the SDK; a service of its own gets its address and `tls` from `Environment.spec.services.<name>`, and plain `http` to it is allowed. Decided (Andreas, 2027-01-01): how a service on the library behaves outside the pod (spec 019, A service of its own on the library). Still proposals: what spec 019 does not mark as decided, e.g. the tags `sdk/v…` with their checks, that the modules and validators of Symplegate use the SDK like any author, the trial and the demo as the spec describes them, and the pages. With the SDK, the rule of 2026-12-27 that `internal/` serves both Go modules ends.
34. **How does a platform set a setting of Envoy that Symplegate has no field for?** Direction agreed and the phase V1 decided (Andreas, 2027-01-01; [spec 020](../specs/020-envoy-settings/spec.md)): named fields stay the rule, in the `Gateway` for the pod and the listeners and as a policy for a route and a backend. For the rest the platform, and never a group, writes fragments in Envoy's own field names in the `Gateway`. `spg` merges them when it renders, so the pipeline checks with Envoy what will run, and the agent and Helm values only carry the result. Still proposals: everything else of spec 020, e.g. the field `envoy.raw` with its keys, the fields that no fragment may name, and the finding of the severity `info` for every gateway with a fragment. Rejected: an option of the chart in Helm values, which reaches only the bootstrap and passes by the review of the configuration repository; a patch by the agent, after which Envoy in the pipeline would check another configuration than the one that runs; a fragment in a group, which could switch off what the platform requires; JSON Patch, which names an entry of a list by its position.
35. **What happens to requests when Kubernetes removes an instance of a backend?** Asked (Andreas, 2027-01-02; [spec 021](../specs/021-backend-connections/spec.md)): he had seen a gateway on Envoy answer with errors for 30 or 60 seconds whenever a backend was scaled down. He asked for the spec with three parts: a guide for the teams that run backends, a field that limits the age of a connection to a backend, and a rule for T-06. Tested with Envoy 1.40.2 and stand-ins for Kubernetes: Envoy keeps its connections, so behind a Service address a removed instance gets requests for as long as it lives, and a backend that closes its connections on SIGTERM loses none. Still proposals: everything else of spec 021, e.g. the adapter `spg.upstream` with `connection.maxAge` (T-12), that a route cannot change a setting of the cluster, that outlier detection never ejects the only host of a backend, and the phases: the guide with its cluster test in the MVP, the adapter in V1. Not proposed: an age for every cluster without a policy, which every gateway would pay for with new connections; instances read from the Kubernetes API, which only Kubernetes has and which would give the agent a second source of configuration; retries, which can run a request twice.
