---
title: "Run Wasm policies"
description: "Let the agent pull and check modules, from their registry or from a mirror."
weight: 11
---

Let the agent of each gateway pull the Wasm modules of your policies and check them before Envoy runs them. Here the gateway `main` runs `country-allow-list` and `response-stamp` from the registry of their author. Then it takes `country-allow-list` from a mirror, and in a new version.

## What you need

- A definition of type `wasm` for each module in your platform inputs. See [Adopt a policy from another repository](/docs/guides/platform/adopt-a-policy/).
- A gateway whose pods run. See [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/), or [Docker Compose](/reference/cli/spg-workload-render/#docker-compose) for one machine.
- A login for the registry of the modules, unless it lets anyone read.

## Steps

{{% steps %}}

### Pin each module

A definition names its module by `image` and `digest`:

{{< tabs >}}
{{< tab name="country-allow-list" >}}{{< example "policies/country-allow-list/definition/country-allow-list/1.0.0.yaml" >}}{{< /tab >}}
{{< tab name="response-stamp" >}}{{< example "policies/response-stamp/definition/response-stamp/1.0.0.yaml" >}}{{< /tab >}}
{{< /tabs >}}

- `digest` is the digest of the manifest of the artifact, which the push of the author prints. It is not the checksum of the file.
- The agent pulls `image@digest`, so the tag in `image` does not count. Another module has another digest and needs a new version of the definition.
- `country-allow-list` is built on the SDK. `response-stamp` keeps the contract by its own code. The gateway runs both the same way.

### Allow their repository

The agent loads modules only from the repository of its bundle and from `bundle.allowedSources` of the gateway:

{{< example "policies/configuration/platform/gateways/main.yaml" >}}

An entry is a repository, or a host with an optional port. It covers everything below it, so `registry.example.com/gateway/policies/` covers both modules:

{{< output "external-policies/validate" >}}

Without `allowedSources`, spg validate reports each module as [`GATEWAY_SOURCE`](/reference/findings/#GATEWAY_SOURCE):

{{< output "external-policies/validate-without-source" >}}

The agent gets the sources with its settings. A new source therefore needs new pods before the bundle that uses it, as [Workload and bundle together](/docs/guides/platform/deploy-kubernetes/#workload-and-bundle-together) says.

### Give the agent a login

On Kubernetes, name a Secret of type `kubernetes.io/dockerconfigjson` in `kubernetes.registrySecret` of the gateway, with one entry per host. The agent reads it for the bundles and the modules, and Kubernetes for the images of the pod. With Docker Compose, name a file in the form of Docker's `config.json` in `compose.registryAuthFile`. Without a login, the agent reads as an anonymous user.

With `compose.layout`, the agent reads the modules from that layout, like the bundle, and needs no login. Copy each module into the layout, as [Docker Compose](/reference/cli/spg-workload-render/#docker-compose) shows.

### Check the signatures

The agent checks no signature of a module. Check the signature of each new digest yourself, with the public key of its author, before you adopt it. See [Review the policy](/docs/guides/platform/adopt-a-policy/#review-the-policy).

A class `wasm` in the [trust](/docs/concepts/signing/#classes) of an environment has no effect. spg validate warns about it with `TRUST_CLASS_UNVERIFIED`, and the agent with `AGENT_CONFIG`.

### Deliver the bundle

Render, bundle and push as for any change. The agent then fetches each module that the bundle names, and checks:

1. that the sources of the gateway cover its repository, or it reports `AGENT_SOURCE`;
2. that the registry has the manifest with the digest of the definition, or it reports `AGENT_ARTIFACT`;
3. that the manifest has exactly one layer, of the type `application/wasm`, or it reports `AGENT_ARTIFACT`;
4. that the layer holds at most 32 MiB, the default of [`limits.wasmBytes`](/reference/agent/#settings), or it reports `AGENT_CONTENT`.

If a check fails, the agent refuses the whole bundle, and the gateway keeps the one that it runs. It tries a missing or damaged module again. [Status codes](/reference/agent/#status-codes) lists the codes.

Each module gets the JSON document of its instance as the configuration of the plugin. This is the document of `country-allow-list` on the API `invoices` in `test`:

{{< example "external-policies/documents/country-allow-list.json" >}}

A module gets no data files. With `needs: [contracts]`, it also gets the contracts of the API, and with `credentialHashes` the hashes of the client secrets. A setting with `x-type: credential` holds the value from the secret store. [Custom policy contract](/reference/custom-policy-contract/#the-document) lists the fields.

{{% /steps %}}

## Check that it works

A caller from `DE` passes. The answer carries the header `x-demo-stamp`, which `response-stamp` sets:

{{< example "external-policies/trial/answers/passes.http" >}}

A module writes its lines into the log of Envoy, on standard error of the container `envoy`, behind a prefix of Envoy. This is the line of `response-stamp` for that request, without the prefix:

{{< example "external-policies/trial/lines/response-stamp.json" >}}

`runtime` is the digest of the module. [Lines of a Wasm module](/reference/log-formats/#lines-of-a-wasm-module) explains the prefix.

## Load modules from a mirror

Copy each module into your own registry, with its signature:

{{< example "policies/configuration/mirror.sh" >}}

The digest stays. Give the definition the new `image`, and keep the rest:

{{< change "external-policies/validate-mirror/country-allow-list/definition/country-allow-list/1.0.0.yaml" >}}

Add the mirror to `allowedSources`. `response-stamp` still comes from the registry of its author, so that entry stays:

{{< change "external-policies/validate-mirror/configuration/platform/gateways/main.yaml" >}}

{{< output "external-policies/validate-mirror" >}}

Roll out the workload first, then deliver the bundle. It loads `country-allow-list` from the mirror, so the gateways no longer depend on the registry of the author for it.

## Run a new version

The author publishes version 1.1.0 with a new module. Review it, then copy its definition next to 1.0.0:

{{< change "external-policies/validate-new-version/country-allow-list/definition/country-allow-list/1.1.0.yaml" >}}

{{< output "external-policies/validate-new-version" >}}

An entry such as `country-allow-list@1` takes the highest version 1.x. So the next bundle moves every API with such an entry to 1.1.0, and the agent loads the new module. No pod changes.

Delete the file of 1.0.0 once no entry names that version exactly, as `country-allow-list@1.0.0`. Keep its module in the registry, so that a rollback to an older bundle finds it.

## When a module fails

- **It refuses its settings.** A module that cannot use its document does not start, and writes `config_failed`. Envoy then refuses the route file of the group. The agent reports [`AGENT_ENVOY_REJECTED`](/reference/agent/#envoy) and goes back to the previous files.
- **It fails on a request.** The client gets `503` with the code `policy_unavailable`, or `policy_overloaded` if its failure has this code. A Wasm policy has no `onFailure`.
- **It crashes.** Every request that the module handles at that moment ends, also those of other APIs: with `503`, or cut off if the response has begun. A later request starts the module again, but not before 0.1 seconds after its last start. Until then, every API that uses it gets `503`. Envoy writes the line `policy_failed` with the details `wasm_fail_stream`.

See [Failures](/reference/custom-policy-contract/#failures) and [When a policy cannot run](/reference/log-formats/#when-a-policy-cannot-run).

## Limits

- A module is one file, of at most 32 MiB by default.
- Its document has no limit. 500 contracts with one hash each take about 93 KB, in the document of each instance.
- The gateway does not hold a module to its capabilities. Review the code of every module.

## Related pages

{{< next-steps "docs/guides/platform/adopt-a-policy" "reference/agent" "reference/custom-policy-contract" "docs/concepts/signing" >}}
