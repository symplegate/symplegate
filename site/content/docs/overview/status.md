---
title: "Project status"
description: "What works today, what is being built and what is planned."
weight: 4
---

This page lists what Gatewright does today, what is being built and what is planned. Today gwr checks a configuration, writes the files for Envoy and uploads them to a registry, but nothing loads them into a gateway yet. There is no release: you build gwr from its source, as [Install gwr](/docs/get-started/install/) shows.

## Works today

### Commands

| Command | What it does |
| --- | --- |
| [gwr validate](/reference/cli/gwr-validate/) | Checks a configuration against the resource model and the rules of the platform, in every environment, today and on each later date when a contract or an exemption ends. It reports every finding in one run, as text, JSON or JUnit. |
| [gwr explain](/reference/cli/gwr-explain/) | Shows the policies of an API on each route and where each one comes from, or the APIs that a binding matches. |
| gwr render | Writes the configuration of one gateway in one environment as files for Envoy, without secrets. |
| [gwr gateway list](/reference/cli/gwr-gateway-list/) | Lists the gateways per environment, and with `--format json` the hosts they serve. |
| gwr bundle | Packs the files of gwr render into a bundle, an OCI image layout. |
| gwr push | Uploads a bundle to an OCI registry and moves the tag of its environment to it. With `--existing`, it moves the tag to a bundle that is already there, after a check of its signature. |
| [gwr schema export](/reference/cli/gwr-schema-export/) | Writes the JSON Schemas of the kinds into a directory, for editors and other tools. |

No command needs Git. Only gwr push needs network access.

### Resources

gwr reads and checks these kinds: [Group](/reference/resources/group/), [GroupOverride](/reference/resources/group-override/), [Contract](/reference/resources/contract/), [Environment](/reference/resources/environment/), [PolicyDefinition](/reference/resources/policy-definition/), [Policy](/reference/resources/policy/), [PolicyBinding](/reference/resources/policy-binding/), [Exemption](/reference/resources/exemption/), [LabelDefinition](/reference/resources/label-definition/), and for the gateways `Gateway` and `GatewayOverride`.

### Policies

gwr render renders these standard policies:

| Policy | What it does |
| --- | --- |
| `gwr-client-contract` | Identifies the calling client by its ID and secret and checks its contract. |
| `gwr-jwt` | Checks a JSON Web Token: signature, issuer, audience and expiry. |
| `gwr-ip-allow-list` | Lets only callers from the listed networks in. |
| `gwr-rate-limit` | Limits the requests per time for an API or a route. |
| `gwr-contract-rate-limit` | Applies the limit of the plan that the client's contract names. |
| `gwr-size-limit` | Rejects requests whose body is too large. |
| `gwr-cors` | Answers the cross-origin requests of browsers. |
| `gwr-header-mutation` | Sets, changes and removes headers. |
| `gwr-access-log` | Writes one log line per request, with selected headers. |
| `gwr-soap-fault` | Turns every error response into a valid SOAP fault. |

Gatewright ships no definitions of these policies yet. Your platform team writes the definition of each policy it uses; [Write a policy definition](/docs/guides/custom-policies/policy-definition/) shows how.

gwr render also renders custom policies, built as a Wasm module or as a service next to Envoy (see [Choose how to build a policy](/docs/guides/custom-policies/choose/)). It renders timeouts, retries, rewrites and redirects as well, from a definition of your own: no standard policy offers them yet.

## Being built

- **Delivery.** An agent next to Envoy loads a bundle from the registry, inserts the secrets from the secret store and lets Envoy take them over without a restart. A rollback returns a gateway to the previous files without rendering again.
- **Gateways in Kubernetes.** gwr workload render writes what a cluster needs to run a gateway: its containers, as Helm values, as a Kustomize patch or as complete manifests.
- **Signatures at the gateway.** The gateway checks the signature of a bundle before it loads it, in every environment that requires it.
- **Request validation.** `gwr-oas-validation` checks requests against the OpenAPI document of an API, and `gwr-wsdl-validation` checks SOAP messages against its WSDL, also those with MTOM attachments. Each runs as a service next to Envoy.
- **The policy catalog.** The definitions of the standard policies with a page for each, and gwr catalog import, which copies the definitions into your configuration repository.
- **The life of an API.** An API announces its deprecation, its last day and its successor to clients in response headers.
- **A first release** of gwr.

## Planned

- **More policies:** API keys; access by the scopes, roles and claims of a token; access by client certificate; decisions of an external service such as OPA; rate limits shared by all replicas of a gateway; message logs with bodies (`gwr-message-logging`); HMAC signatures, such as those of webhooks (`gwr-hmac-signature`).
- **Rules for API definitions:** the platform team sets rules for how APIs are defined, documented, changed and retired, and gwr report shows which API meets which rule.
- **More commands:** gwr diff compares two versions of a gateway's configuration, gwr run starts a gateway on your machine, gwr test sends sample requests to an API, gwr access request writes the contract file for a request, and gwr ai helps you write a configuration with a language model that you choose.
- **Operations:** secrets that change without a restart, a check that the running gateway matches Git, rules for the order of environments, such as `prod` only after `test`, and pipeline templates for GitHub Actions and GitLab CI.
- **Documentation per release.**

## Related pages

{{< next-steps "docs/overview/what-is-gatewright" "docs/overview/how-it-works" "docs/get-started/install" >}}
