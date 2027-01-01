---
title: "Project status"
description: "What works today, what is being built and what is planned."
weight: 4
---

Today spg checks a configuration, writes the files for Envoy and uploads them to a registry. An agent loads them into Envoy. spg workload render writes the pod of a gateway for Kubernetes, and a Helm chart installs it. It writes the same containers for Docker Compose. The first release is not out yet. You can try its [candidates](#candidates).

## Works today

### Commands

| Command | What it does |
| --- | --- |
| [spg validate](/reference/cli/spg-validate/) | Checks a configuration against the resource model and the rules of the platform, in every environment, today and on each later date when a contract or an exemption ends. It reports every finding in one run, as text, JSON or JUnit. |
| [spg explain](/reference/cli/spg-explain/) | Shows the policies of an API on each route and where each one comes from, or the APIs that a binding matches. |
| [spg render](/reference/cli/spg-render/) | Writes the configuration of one gateway in one environment as files for Envoy, without secrets. |
| [spg gateway list](/reference/cli/spg-gateway-list/) | Lists the gateways per environment, and with `--format json` the hosts they serve. |
| [spg bundle](/reference/cli/spg-bundle/) | Packs the files of spg render into a bundle, an OCI image layout. |
| [spg push](/reference/cli/spg-push/) | Uploads a bundle to an OCI registry and moves the tag of its environment to it. With `--existing`, it moves the tag to a bundle that is already there, such as an earlier one for a rollback, and first checks its signature if the environment asks for one. |
| [spg workload render](/reference/cli/spg-workload-render/) | Writes the workload of one bundle of a gateway for Kubernetes: its containers, as Helm values, as a Kustomize patch or as complete manifests. For one machine it writes a Compose file. |
| [spg catalog import](/reference/cli/spg-catalog-import/) | Copies the definitions of the standard policies into your configuration repository. |
| [spg schema export](/reference/cli/spg-schema-export/) | Writes the JSON Schemas of the kinds into a directory, for editors and other tools. |

No command needs Git. Only spg push needs network access.

### Agent

[The agent](/reference/agent/) runs next to Envoy. It loads the bundle of its environment from a registry, [checks its signature](/docs/concepts/signing/) if its settings require one, and inserts the secrets from Vault, from files or from environment variables. A new bundle or a new secret needs no restart of Envoy. If Envoy refuses a file, the agent goes back to the previous files. The agent also begins the next [time slice](/docs/overview/terms/#time-slice) by itself when a contract or an exemption has expired, or when an API with `afterSunset: gone` has passed its last day.

### Helm chart

[The chart](/reference/helm-chart/) installs a gateway in Kubernetes. It takes the containers from spg workload render and has options for what your cluster decides, such as the type of the Service.

### Resources

spg reads and checks these kinds: [Group](/reference/resources/group/), [GroupOverride](/reference/resources/group-override/), [Contract](/reference/resources/contract/), [Environment](/reference/resources/environment/), [PolicyDefinition](/reference/resources/policy-definition/), [Policy](/reference/resources/policy/), [PolicyBinding](/reference/resources/policy-binding/), [Exemption](/reference/resources/exemption/), [LabelDefinition](/reference/resources/label-definition/), and for the gateways [Gateway](/reference/resources/gateway/) and [GatewayOverride](/reference/resources/gateway-override/).

An API can announce its end. With [`lifecycle`](/reference/resources/group/#spec-apis-name-lifecycle), the gateway names its deprecation, its last day and its successor in [response headers](/reference/error-responses/#lifecycle-headers). With `afterSunset: gone`, it answers `410` after the last day.

### Policies

spg render renders these standard policies:

| Policy | What it does |
| --- | --- |
| [`spg-client-contract`](/policies/spg-client-contract/) | Identifies the calling client by its ID and secret and checks its contract. |
| [`spg-jwt`](/policies/spg-jwt/) | Checks a JSON Web Token: signature, issuer, audience and expiry. |
| [`spg-ip-allow-list`](/policies/spg-ip-allow-list/) | Lets only callers from the listed networks in. |
| [`spg-rate-limit`](/policies/spg-rate-limit/) | Limits the requests per time for an API or a route. |
| [`spg-contract-rate-limit`](/policies/spg-contract-rate-limit/) | Applies the limit of the plan that the client's contract names. |
| [`spg-size-limit`](/policies/spg-size-limit/) | Rejects requests whose body is too large. |
| [`spg-oas-validation`](/policies/spg-oas-validation/) | Checks requests against the OpenAPI document of the API. |
| [`spg-wsdl-validation`](/policies/spg-wsdl-validation/) | Checks SOAP messages against the WSDL of the API, also those with MTOM attachments. |
| [`spg-cors`](/policies/spg-cors/) | Answers the cross-origin requests of browsers. |
| [`spg-header-mutation`](/policies/spg-header-mutation/) | Sets, changes and removes headers. |
| [`spg-access-log`](/policies/spg-access-log/) | Writes one log line per request, with selected headers. |
| [`spg-soap-fault`](/policies/spg-soap-fault/) | Turns every error response into a valid SOAP fault. |

spg carries the definitions of these policies. [Import and adapt the policy catalog](/docs/guides/platform/policy-catalog/) brings them into your repository. The definitions of `spg-client-contract`, `spg-oas-validation` and `spg-wsdl-validation` name candidates of their Wasm module or image, `1.0.0-rc.1`. The first release changes these definitions under the same version. Delete your copies then and import again.

spg render also renders custom policies, built as a Wasm module, as a [local service](/docs/overview/terms/#local-service) or as a [service outside the pods](/docs/overview/terms/#service-outside-the-pods) (see [Choose how to build a policy](/docs/guides/custom-policies/choose/)). It renders timeouts, retries, rewrites and redirects as well, from a definition of your own. No standard policy offers them yet.

A custom policy can come from another repository, built by someone else. [Adopt a policy from another repository](/docs/guides/platform/adopt-a-policy/) shows how a platform team takes one over. The [SDK](/reference/sdk/), a Go module, helps its author keep the [contract](/reference/custom-policy-contract/).

## Candidates

These parts are published as candidates for the first release. Until then, their names, files and settings can still change.

| Part | Version | Where |
| --- | --- | --- |
| spg | `v0.1.0-rc.2` | [release on GitHub](https://github.com/symplegate/symplegate/releases/tag/v0.1.0-rc.2); see [Install spg](/docs/get-started/install/) |
| Agent | `0.1.0-rc.2` | `ghcr.io/symplegate/spg-agent` |
| Helm chart | `0.1.0-rc.2` | `ghcr.io/symplegate/charts/symplegate` |
| Wasm module of `spg-client-contract` | `1.0.0-rc.1` | `ghcr.io/symplegate/policies/spg-client-contract` |
| Image of `spg-oas-validation` | `1.0.0-rc.1` | `ghcr.io/symplegate/validators/spg-oas-validation` |
| Image of `spg-wsdl-validation` | `1.0.0-rc.1` | `ghcr.io/symplegate/validators/spg-wsdl-validation` |
| SDK | `v0.1.0-rc.1` | the Go module `github.com/symplegate/symplegate/sdk`; see [SDK](/reference/sdk/) |

Anyone can load them, without a login. spg and the agent share one version. Every other part counts its own, so the numbers differ. spg names the module and both images of the policies with their digests, and so do the notes of the release, which name the agent as well.

## Being built

- **Signatures without a key,** made with the identity of your pipeline.
- **The first release.**

## Planned

- **More policies:** API keys; access by the scopes, roles and claims of a token; access by client certificate; decisions of an external service such as OPA; rate limits shared by all replicas of a gateway; message logs with bodies (`spg-message-logging`); HMAC signatures, such as those of webhooks (`spg-hmac-signature`).
- **Rules for API definitions.** The platform team sets rules for how APIs are defined, documented, changed and retired. spg report shows which API meets which rule.
- **More commands.** spg diff compares two versions of a gateway's configuration. spg run starts a gateway on your machine. spg test sends sample requests to an API. spg access request writes the contract file for a request. spg ai helps you write a configuration with a language model that you choose.
- **Operations:** a check that the running gateway matches Git; signatures of Wasm modules; rules for the order of environments, such as `prod` only after `test`; pipeline templates for GitHub Actions and GitLab CI.
- **Documentation per release.**

## Related pages

{{< next-steps "docs/overview/what-is-symplegate" "docs/overview/how-it-works" "docs/get-started/install" >}}
