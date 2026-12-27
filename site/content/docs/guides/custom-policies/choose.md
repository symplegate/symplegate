---
title: "Choose how to build a policy"
description: "Built-in filter, Wasm module or service: what each way can do, what it costs, and what fits when."
weight: 1
---

A policy runs in one of three ways: as a built-in filter of the gateway, as a Wasm module inside the gateway, or as a service next to it. This page explains what each way can do and what it costs, so that you can choose before you build.

## The implementation

The `implementation` of a policy definition tells the gateway how to carry out the policy; its field `type` names the way. Teams never see it: they name the policy and give its settings. So you can change the implementation in a new minor or patch version, and no API changes. Definitions are [platform resources](/docs/overview/terms/#platform-resource): gwr reads them only from `--platform`, so the platform team approves every definition.

```mermaid
flowchart LR
  client([Client]) --> gateway
  subgraph pod[Pod of the gateway]
    gateway["Gateway (Envoy)<br/>built-in filters: envoy<br/>Wasm modules: wasm"]
    service["Service: extProc"]
    gateway <--> service
  end
  gateway --> backend([Backend])
```

| | Built-in filter | Wasm module | Service |
| --- | --- | --- | --- |
| `type` | `envoy` | `wasm` | `extProc` |
| Fits | what a filter of the gateway already does | small, fast logic on headers | bodies, large libraries |
| Runs | inside the gateway | inside the gateway | in a container of its own, in the pod of the gateway |
| Reads bodies | depends on the filter | no | yes |
| You build | nothing | a module | a container image |

## Built-in filter

The gateway has filters of its own, such as for tokens, rate limits, CORS and headers, and standard policies such as `gwr-rate-limit` use them. To offer such a policy with other defaults or limits, write a definition with a name of your own and the same implementation.

You build nothing, but you get only what the filter offers. gwr knows a fixed set of filters and checks that the `configSchema` of a definition fits what its filter accepts: a setting that the filter does not know is `DEF_ADAPTER_SCHEMA`, a filter that gwr does not know `DEF_ADAPTER_UNKNOWN`. [gwr schema export](/reference/cli/gwr-schema-export/) writes the settings of every filter that gwr knows.

## Wasm module

The definition names the module by its image in an OCI registry, with `image` and `digest`, and the gateway runs it inside its own process. A module suits small, fast checks of headers.

- **It gets** its settings and, with `needs`, the contracts of the API and the hashes of the client secrets. It gets no body and no data file.
- **It fails closed.** If the module fails, the gateway answers the request with `503`. A Wasm policy has no `onFailure`.
- **A crash reaches beyond the request.** All APIs that use a module share it. If the module crashes, the requests that it handles at that moment end, also those of other APIs, and the next ones get `503` until the module has started again.
- **Its capabilities are a promise.** The gateway does not stop a module from doing more than its definition declares, so review the code of every module before you use it.

## Service

A service runs in a container of its own, next to the gateway, and the gateway calls it for each message. It suits checks and changes of bodies, such as checking a request against its OpenAPI document, and logic that needs large libraries.

- **It gets** its settings and what `needs` lists: `requestHeaders`, `requestBody`, `responseHeaders`, `responseBody`, `contracts`.
- **A flaw stays in the service.** A parser that fails on a malformed body cannot harm the gateway or other APIs. Bodies from clients therefore go to a service, not to a module.
- **It costs** one more call per message and a container to build and run.
- **It has a time limit.** `timeout` bounds its answer. `onFailure` decides what happens when it fails or exceeds the time: `deny` answers `503`, `allow` lets the message pass unchecked. Once part of a body has reached the service, its failure gives `503` either way.
- **The gateway holds it to its capabilities** as far as it can: without `can-reject`, a rejection by the service counts as its failure, and without `modifies-headers`, the gateway drops its changes to headers.
- **It runs in the pod of the gateway,** from the image and digest under `local`. gwr reports each use of a service without `local` as `RENDER_SERVICE_ADDRESS`, because no environment gives it an address.

A service that only decides whether a request may pass has the type `extAuthz` in the schema, but gwr reports such a definition as `DEF_ADAPTER_UNKNOWN`. Write it as `extProc` with `needs: [requestHeaders]` and the capability `can-reject`.

## Related pages

{{< next-steps "docs/guides/custom-policies/policy-definition" "docs/concepts/policies" "reference/resources/policy-definition" >}}
