---
title: "Choose how to build a policy"
description: "Built-in filter, Wasm module or service, and where a service runs: what fits when, and who chooses."
weight: 1
---

A policy runs as a built-in filter of the gateway, or as code of its own. That code runs in one of three ways: as a Wasm module inside the gateway, as a [local service](/docs/overview/terms/#local-service) in the pod of the gateway, or as a [service outside the pods](/docs/overview/terms/#service-outside-the-pods). The author of the code chooses between a module and a service. The platform team chooses where a service runs.

## The implementation

The `implementation` of a policy definition tells the gateway how to carry out the policy. Its field `type` names the way. Teams never see it: they name the policy and give its settings. So you can change the implementation in a new minor or patch version, and no API changes.

```mermaid
flowchart LR
  client([Client]) --> gateway
  subgraph pod[Pod of the gateway]
    gateway["Gateway (Envoy)<br/>built-in filters: envoy<br/>Wasm modules: wasm"]
    service["Local service: extProc"]
    gateway <--> service
  end
  outside["Service outside the pods: extProc"]
  gateway <--> outside
  gateway --> backend([Backend])
```

| | Built-in filter | Wasm module | Local service | Service outside the pods |
| --- | --- | --- | --- | --- |
| `type` | `envoy` | `wasm` | `extProc` with `local` | `extProc` without `local` |
| Fits | what a filter of the gateway already does | small, fast logic on headers | bodies, large libraries | bodies, large libraries |
| Runs | inside the gateway | inside the gateway | in a container of the gateway's pod | wherever the platform team deploys it |
| Reads bodies | depends on the filter | no | yes | yes |
| Reads data files | – | no | yes | no |
| Gets credentials | no | yes | no | no |
| You build | nothing | a module | a container image | a container image |
| A new version needs | a bundle | a bundle | new pods, then a bundle | a deployment of the service, then a bundle |

[Three ways to run a policy](/reference/custom-policy-contract/#three-ways-to-run-a-policy) lists what each way of running code needs and gets.

## Who chooses

- **The platform team decides what runs.** Definitions are [platform resources](/docs/overview/terms/#platform-resource). spg reads them only from `--platform`, so no team and no author can add a policy on their own.
- **A policy can come from anywhere.** Symplegate ships the standard policies, whose names start with `spg-`. Your organization builds its own, and other authors publish theirs in repositories of their own. spg treats a policy of another author like one of yours: it is a definition among the platform inputs. [Adopt a policy from another repository](/docs/guides/platform/adopt-a-policy/) shows the steps.
- **The author chooses between a module and a service,** by what the policy has to do.
- **The platform team chooses where a service runs.** The author writes the definition with `local`. The platform team keeps the block, and the pods of the gateway run the service. Or it removes the block, deploys the service itself, and names its address in each environment. An image built with the package `extproc` of the SDK runs both ways, unless its policy reads data files.
- **The SDK is optional.** Its packages help with each way, in Go. Code in any language works if it keeps the [contract](/reference/custom-policy-contract/). See [Build a policy without the SDK](/docs/guides/custom-policies/without-sdk/).

## Built-in filter

The gateway has its own filters, such as for tokens, rate limits, CORS and headers. Standard policies such as [`spg-rate-limit`](/policies/spg-rate-limit/) use them. To offer such a policy with other defaults or limits, write a definition with a name of your own and the same implementation.

You build nothing, but you get only what the filter offers. spg knows a fixed set of filters. It checks that the `configSchema` of a definition fits what its filter accepts. spg reports a setting that the filter does not know as `DEF_ADAPTER_SCHEMA`, and a filter that it does not know as `DEF_ADAPTER_UNKNOWN`. [spg schema export](/reference/cli/spg-schema-export/) writes the settings of every filter that spg knows.

## Wasm module

The definition names the module by its image in an OCI registry, with `image` and `digest`. The agent of each gateway pulls the module when it loads a bundle, from a repository that the gateway allows in `bundle.allowedSources`. The gateway runs it inside its own process. A module suits small, fast checks of headers.

- **It gets** its settings and, with `needs`, the contracts of the API and the hashes of the client secrets. It gets no body and no data file.
- **It fails closed.** If the module fails, the gateway answers the request with `503`. A Wasm policy has no `onFailure`.
- **A crash reaches beyond the request.** All APIs that use a module share it. If the module crashes, the requests that it handles at that moment end, including those of other APIs. The next ones get `503` until the module has started again.
- **Its capabilities are a promise.** The gateway does not stop a module from doing more than its definition declares. Review the code of every module before you use it.

[Build a Wasm policy](/docs/guides/custom-policies/wasm/) shows the steps.

## Service

A service runs in its own container. The gateway calls it for each message. It suits checks and changes of bodies, such as checking a request against its OpenAPI document, and logic that needs large libraries. [`spg-oas-validation`](/policies/spg-oas-validation/) runs this way.

- **It gets** its settings and what `needs` lists: `requestHeaders`, `requestBody`, `responseHeaders`, `responseBody`, `contracts`. It gets no credentials. spg reports a setting with `x-type: credential` as `RENDER_CREDENTIAL_TARGET`.
- **A flaw stays in the service.** A parser that fails on a malformed body cannot harm the gateway or other APIs. Bodies from clients therefore go to a service, not to a module.
- **It costs** one more call per message and a container to build and run.
- **It has a time limit.** `timeout` bounds its answer. `onFailure` decides what happens when it fails or exceeds the time. `deny` answers `503`, and `allow` lets the message pass unchecked. If the service cannot be reached or breaks off after part of a body that it reads has arrived at the gateway, the client gets `503` either way.
- **The gateway holds it to its capabilities** as far as it can. Without `can-reject`, a rejection by the service counts as its failure. Without `modifies-headers`, the gateway drops its changes to headers.

A service that only decides whether a request may pass is an `extProc` with `needs: [requestHeaders]` and the capability `can-reject`. [Build a policy as a service](/docs/guides/custom-policies/local-service/) shows the steps.

### In the pod of the gateway

With `local`, the pods of the gateway start the service from the image and digest named there. The gateway reaches it over a Unix socket in the pod. Only a local service reads [data files](/docs/overview/terms/#data-file), so a policy that reads one, such as `spg-oas-validation`, needs `local`. A new image needs new pods before the bundle that uses it. See [Add a service to the pod of the gateway](/docs/guides/platform/services-in-the-pod/).

### Outside the pods

Without `local`, the platform team runs the service where it wants. Each [environment](/reference/resources/environment/#fields) that uses it names its address under `services`. spg reports a use in an environment without the address as `RENDER_SERVICE_ADDRESS`. The gateway calls the address over HTTP/2, with or without TLS. spg reports `x-type: file` in the definition of such a service as `DEF_ADAPTER_SCHEMA`.

A new address needs only a bundle. A service that moves into the pod or out of it needs new pods. See [Run a policy service of its own](/docs/guides/platform/services-of-their-own/).

## Related pages

{{< next-steps "docs/guides/custom-policies/policy-definition" "reference/custom-policy-contract" "docs/concepts/policies" "reference/resources/policy-definition" >}}
