---
title: "Project status"
description: "What works today, what is being built and what is planned."
weight: 4
---

Today gwr checks a configuration, writes the files for Envoy and uploads them to a registry. An agent loads them into Envoy. gwr workload render writes the pod of a gateway for Kubernetes, and a Helm chart installs it. It writes the same containers for Docker Compose. The first release is not out yet. You can try its [candidates](#candidates).

## Works today

### Commands

| Command | What it does |
| --- | --- |
| [gwr validate](/reference/cli/gwr-validate/) | Checks a configuration against the resource model and the rules of the platform, in every environment, today and on each later date when a contract or an exemption ends. It reports every finding in one run, as text, JSON or JUnit. |
| [gwr explain](/reference/cli/gwr-explain/) | Shows the policies of an API on each route and where each one comes from, or the APIs that a binding matches. |
| [gwr render](/reference/cli/gwr-render/) | Writes the configuration of one gateway in one environment as files for Envoy, without secrets. |
| [gwr gateway list](/reference/cli/gwr-gateway-list/) | Lists the gateways per environment, and with `--format json` the hosts they serve. |
| [gwr bundle](/reference/cli/gwr-bundle/) | Packs the files of gwr render into a bundle, an OCI image layout. |
| [gwr push](/reference/cli/gwr-push/) | Uploads a bundle to an OCI registry and moves the tag of its environment to it. With `--existing`, it moves the tag to a bundle that is already there, such as an earlier one for a rollback, and first checks its signature if the environment asks for one. |
| [gwr workload render](/reference/cli/gwr-workload-render/) | Writes the workload of one bundle of a gateway for Kubernetes: its containers, as Helm values, as a Kustomize patch or as complete manifests. For one machine it writes a Compose file. |
| [gwr catalog import](/reference/cli/gwr-catalog-import/) | Copies the definitions of the standard policies into your configuration repository. |
| [gwr schema export](/reference/cli/gwr-schema-export/) | Writes the JSON Schemas of the kinds into a directory, for editors and other tools. |

No command needs Git. Only gwr push needs network access.

### Agent

[The agent](/reference/agent/) runs next to Envoy. It loads the bundle of its environment from a registry, [checks its signature](/docs/concepts/signing/) if its settings require one, and inserts the secrets from Vault, from files or from environment variables. A new bundle or a new secret needs no restart of Envoy. If Envoy refuses a file, the agent goes back to the previous files. The agent also begins the next [time slice](/docs/overview/terms/#time-slice) by itself when a contract or an exemption has expired, or when an API with `afterSunset: gone` has passed its last day.

### Helm chart

[The chart](/reference/helm-chart/) installs a gateway in Kubernetes. It takes the containers from gwr workload render and has options for what your cluster decides, such as the type of the Service.

### Resources

gwr reads and checks these kinds: [Group](/reference/resources/group/), [GroupOverride](/reference/resources/group-override/), [Contract](/reference/resources/contract/), [Environment](/reference/resources/environment/), [PolicyDefinition](/reference/resources/policy-definition/), [Policy](/reference/resources/policy/), [PolicyBinding](/reference/resources/policy-binding/), [Exemption](/reference/resources/exemption/), [LabelDefinition](/reference/resources/label-definition/), and for the gateways [Gateway](/reference/resources/gateway/) and [GatewayOverride](/reference/resources/gateway-override/).

An API can announce its end. With [`lifecycle`](/reference/resources/group/#spec-apis-name-lifecycle), the gateway names its deprecation, its last day and its successor in [response headers](/reference/error-responses/#lifecycle-headers). With `afterSunset: gone`, it answers `410` after the last day.

### Policies

gwr render renders these standard policies:

| Policy | What it does |
| --- | --- |
| [`gwr-client-contract`](/policies/gwr-client-contract/) | Identifies the calling client by its ID and secret and checks its contract. |
| [`gwr-jwt`](/policies/gwr-jwt/) | Checks a JSON Web Token: signature, issuer, audience and expiry. |
| [`gwr-ip-allow-list`](/policies/gwr-ip-allow-list/) | Lets only callers from the listed networks in. |
| [`gwr-rate-limit`](/policies/gwr-rate-limit/) | Limits the requests per time for an API or a route. |
| [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/) | Applies the limit of the plan that the client's contract names. |
| [`gwr-size-limit`](/policies/gwr-size-limit/) | Rejects requests whose body is too large. |
| [`gwr-oas-validation`](/policies/gwr-oas-validation/) | Checks requests against the OpenAPI document of the API. |
| [`gwr-wsdl-validation`](/policies/gwr-wsdl-validation/) | Checks SOAP messages against the WSDL of the API, also those with MTOM attachments. |
| [`gwr-cors`](/policies/gwr-cors/) | Answers the cross-origin requests of browsers. |
| [`gwr-header-mutation`](/policies/gwr-header-mutation/) | Sets, changes and removes headers. |
| [`gwr-access-log`](/policies/gwr-access-log/) | Writes one log line per request, with selected headers. |
| [`gwr-soap-fault`](/policies/gwr-soap-fault/) | Turns every error response into a valid SOAP fault. |

gwr carries the definitions of these policies. [Import and adapt the policy catalog](/docs/guides/platform/policy-catalog/) brings them into your repository. The definitions of `gwr-client-contract`, `gwr-oas-validation` and `gwr-wsdl-validation` name candidates of their Wasm module or image, `1.0.0-rc.1`. None is public yet, so a gateway needs a login for their registry. The first release changes these definitions under the same version. Delete your copies then and import again.

gwr render also renders custom policies, built as a Wasm module, as a [local service](/docs/overview/terms/#local-service) or as a [service outside the pods](/docs/overview/terms/#service-outside-the-pods) (see [Choose how to build a policy](/docs/guides/custom-policies/choose/)). It renders timeouts, retries, rewrites and redirects as well, from a definition of your own. No standard policy offers them yet.

## Candidates

These parts are published as candidates for the first release. Until then, their names, files and settings can still change.

| Part | Version | Where |
| --- | --- | --- |
| gwr | `v0.1.0-rc.1` | [release on GitHub](https://github.com/andreaseri/gatewright/releases/tag/v0.1.0-rc.1); see [Install gwr](/docs/get-started/install/) |
| Agent | `0.1.0-rc.1` | `ghcr.io/andreaseri/gatewright/gwr-agent` |
| Helm chart | `0.1.0-rc.1` | `ghcr.io/andreaseri/gatewright/charts/gatewright` |
| Wasm module of `gwr-client-contract` | `1.0.0-rc.1` | `ghcr.io/andreaseri/gatewright/policies/gwr-client-contract` |
| Image of `gwr-oas-validation` | `1.0.0-rc.1` | `ghcr.io/andreaseri/gatewright/validators/gwr-oas-validation` |
| Image of `gwr-wsdl-validation` | `1.0.0-rc.1` | `ghcr.io/andreaseri/gatewright/validators/gwr-wsdl-validation` |

All of them are private. You need a login with an account that can read the repository. The notes of the release name the agent, the module and both images of the policies with their digests.

## Being built

- **Signatures without a key,** made with the identity of your pipeline.
- **The first release.**

## Planned

- **More policies:** API keys; access by the scopes, roles and claims of a token; access by client certificate; decisions of an external service such as OPA; rate limits shared by all replicas of a gateway; message logs with bodies (`gwr-message-logging`); HMAC signatures, such as those of webhooks (`gwr-hmac-signature`).
- **Rules for API definitions.** The platform team sets rules for how APIs are defined, documented, changed and retired. gwr report shows which API meets which rule.
- **More commands.** gwr diff compares two versions of a gateway's configuration. gwr run starts a gateway on your machine. gwr test sends sample requests to an API. gwr access request writes the contract file for a request. gwr ai helps you write a configuration with a language model that you choose.
- **Operations:** a check that the running gateway matches Git; signatures of Wasm modules; rules for the order of environments, such as `prod` only after `test`; pipeline templates for GitHub Actions and GitLab CI.
- **Documentation per release.**

## Related pages

{{< next-steps "docs/overview/what-is-gatewright" "docs/overview/how-it-works" "docs/get-started/install" >}}
