---
title: "Custom policy contract"
description: "What every Wasm module and service receives and returns."
weight: 6
---

Every [custom policy](/docs/overview/terms/#custom-policy) receives one JSON document from the gateway and answers each message with a result. This holds alike for a Wasm module, a [local service](/docs/overview/terms/#local-service) and a [service outside the pods](/docs/overview/terms/#service-outside-the-pods). This page lists the fields of the document, the answers that the gateway accepts, and the limits. The SDK of Gatewright, a Go module in the directory `sdk` of its repository, implements the side of the policy for all three. Its package `wasmpolicy` serves a Wasm module, and its package `extproc` a local service or a service outside the pods.

## The document

The gateway gives each [instance](/docs/overview/terms/#instance) of a custom policy its own document. A standard policy built as a Wasm module gets the same. This is the document of [`gwr-client-contract`](/policies/gwr-client-contract/) on the API `invoices` in `prod`, shown indented. The policy gets it on one line, in the [form](#form) below:

```json
{
  "config": { "idHeader": "x-client-id" },
  "context": {
    "api": "billing:invoices",
    "definition": "gwr-client-contract@1.0.0",
    "directions": ["request"],
    "environment": "prod",
    "gateway": "main",
    "group": "billing",
    "id": "gwr-client-contract",
    "logLevel": "info"
  },
  "contracts": [
    {
      "client": "sales/orders:orders-app",
      "clientId": "orders-app",
      "plan": "gold",
      "secretHashes": ["<64 characters>"],
      "status": "active"
    }
  ]
}
```

| Field | Present | Meaning |
| --- | --- | --- |
| `config` | always | The settings of the instance on this route: the entries of every level merged, with the defaults of `configSchema` filled in. `{}` if the definition takes no settings. |
| `context` | always | What the instance is and where it runs. |
| `contracts` | with `needs: [contracts]` | The contracts of the API. |

No other field stands at the top. A policy ignores fields that it does not know, because gwr can be newer than the policy. A policy has to start with every document that its `configSchema` allows.

A route with other settings gets a document of its own. So a policy needs no logic for routes.

### Context

| Field | Meaning |
| --- | --- |
| `gateway` | The gateway, such as `main`. |
| `environment` | The environment, such as `prod`. |
| `group` | The [group path](/docs/overview/terms/#group-path) of the API, such as `billing`. |
| `api` | The API, as `<group-path>:<name>`. |
| `definition` | The policy definition, as `<name>@<version>` with the exact version. |
| `id` | The id of the instance. |
| `directions` | The directions in which this instance acts, `request` first. Act only in these. |
| `logLevel` | The [log level](/reference/log-formats/#log-level) of the instance: `error`, `warning`, `info` or `debug`. Always present. |
| `timeoutMs` | Only for a service: `timeout` of the definition, in milliseconds. |
| `onFailure` | Only for a service: `deny` or `allow`. |
| `maxRequestBytes` | Only for a service that acts on requests and needs `requestBody`: the largest body that the route lets through. It is the smallest `maxRequestBytes` of all size limits in the chain of the route, such as [`gwr-size-limit`](/policies/gwr-size-limit/), or 1048576 without one. |
| `maxResponseBytes` | Only for a service that acts on responses and needs `responseBody`: 1048576. |

The gateway calls a Wasm module in both directions, also in one where the instance does not act. To keep the order of the chain, gwr can split an instance that acts in both directions in two. Each part then has a document of its own, with one direction.

### Contracts

The list holds the contracts of the API that apply in this environment and [time slice](/docs/overview/terms/#time-slice). An expired contract and one for other environments are missing.

| Field | Meaning |
| --- | --- |
| `client` | The client, as `<group-path>:<name>`. |
| `clientId` | The [client ID](/docs/overview/terms/#client-id) that the client sends. |
| `plan` | The plan of the contract. |
| `status` | `active` or `suspended`. |
| `secretHashes` | Only with `needs: [credentialHashes]`: the SHA-256 hash of the client's secret, as 64 lower-case hexadecimal characters, and the previous one while the secret changes. An empty list if the secret store has no value for the client. Deny such a client. |

A suspended contract keeps its hashes. Check the secret before the status, so that only the client itself learns that its contract is suspended. `expires`, `reason` and limits are not in the document.

In the bundle, `secretHashes` holds a [placeholder](/reference/bundle/#placeholders). The agent puts the list in its place before Envoy gets the file.

### Settings

| `x-type` of a setting | In `config` |
| --- | --- |
| `credential` | Wasm: the value from the secret store, as a string. A service gets no credentials: gwr reports [`RENDER_CREDENTIAL_TARGET`](/reference/findings/#RENDER_CREDENTIAL_TARGET). |
| `file` | Service: the absolute path of the file on the gateway, `/etc/gwr/files/<group-path>/@<digest>/<path>`. See [Rendered directory](/reference/bundle/#rendered-directory). A module reads no files, and neither does a service without `local`: gwr reports [`DEF_ADAPTER_SCHEMA`](/reference/findings/#DEF_ADAPTER_SCHEMA). |
| `duration`, `cidr` | The value as a string, such as `5s` or `10.0.0.0/8`. |

### Form

- The document is compact JSON on one line.
- The keys of every object are sorted by their bytes. Lists keep their order.
- Numbers have all their digits and no exponent.
- The document holds only printable ASCII. Backspace, form feed, line feed, carriage return and tab are written as `\b`, `\f`, `\n`, `\r` and `\t`. Every other character outside printable ASCII is written as `\u` with four lower-case hexadecimal digits, above U+FFFF as a pair. `<`, `>` and `&` stay as they are.

## Needs

`needs` in the `implementation` of the definition says what a policy receives besides its settings:

| Value | Types | Gives |
| --- | --- | --- |
| `contracts` | `wasm`, `extProc` | `contracts` in the document |
| `credentialHashes` | `wasm`, only together with `contracts` | `secretHashes` in each contract |
| `requestHeaders`, `requestBody`, `responseHeaders`, `responseBody` | `extProc` | the parts of the message that the gateway sends to the service |

gwr reports any other value as [`DEF_NEEDS`](/reference/findings/#DEF_NEEDS). So does `requestBody` or `responseBody` without the capability `reads-body`, a part of a direction that the definition lacks, and a service definition without the headers of one of its directions.

## Where a policy finds what it needs

| | Wasm module | Service |
| --- | --- | --- |
| The document | the plugin configuration, a string | the gRPC metadata `x-gwr-config` of each stream |
| The route | the property `xds.route_name` | the attribute `xds.route_name` |
| The request ID | the property `request.id` | the attribute `request.id` |
| Correlation and trace | the request headers `x-correlation-id` and `traceparent` | the attributes `request.headers['x-correlation-id']` and `request.headers['traceparent']` |
| The client | the properties `client_id` and `plan` | the attributes `filter_state['wasm.client_id']` and `filter_state['wasm.plan']` |

A module can read the request ID and the request headers only while the headers of the request pass, and again at the end of the request. The package `wasmpolicy` keeps the IDs for the response. A service gets the attributes with each direction in which it acts.

### Identify the client

A policy that provides the [fact](/docs/overview/terms/#fact) `client-identity` sets the properties `client_id` and `plan`. Later policies, [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/) and the [access line](/reference/log-formats/#access-line) read them.

- Only a Wasm policy can provide `client-identity`. If a policy of another type provides it, `gwr-contract-rate-limit` rejects every request.
- The module declares both properties read-only when it starts, so that the first value stays.
- If one of them already has a value or cannot be set, the policy answers `503 policy_unavailable`. So no policy in front of it can choose the client.
- With the package `wasmpolicy`, set `Identifies: true` and call `Message.Identify` with the client ID and the plan.

## Answers

A policy answers each message with one of five results. [Results](/reference/log-formats/#results) gives the level of the log line for each.

| Result | What happens |
| --- | --- |
| `passed` | The message goes on. |
| `reported` | The message goes on. The policy found a violation and only logs it, with the code that a rejection would have had. |
| `unchecked` | The message goes on without the check of the policy. |
| `rejected` | The gateway answers the client with the status and the code of the policy. |
| `failed` | The policy could not check the message. See [Failures](#failures). |

When a policy rejects a request, the Wasm policies behind it in the chain see neither the request nor the answer. Those in front of it see the answer as the response.

### Rejections

- The status lies between 400 and 599.
- The code has the form `[a-z][a-z0-9_]{0,63}`: a lower-case letter, then up to 63 lower-case letters, digits and `_`.
- The packages `wasmpolicy` and `extproc` turn any other rejection into a failure.
- The client gets the code in the [form of the gateway's errors](/reference/error-responses/#form), as JSON or, on a route with [`gwr-soap-fault`](/policies/gwr-soap-fault/), as a SOAP fault.
- A service can add `detail`: one line that says what is wrong with the request, such as `body /amount/currency: enum`. It has at most 512 characters, no control characters, none of `<`, `>` and `&`, none of U+FFFD, U+FFFE and U+FFFF, and never a value of the request. The package `extproc` leaves out any other detail. A Wasm module sends no `detail`.

| | Wasm module | Service |
| --- | --- | --- |
| Reject | a local reply with the status, and the code as its body | `ImmediateResponse` with the status, the code as its body, and `details` set to `gwr.<code>` |
| Detail | – | the dynamic metadata `detail` in the namespace `gatewright` |

### Failures

| | Wasm module | Service |
| --- | --- | --- |
| The policy fails | The client gets `503 policy_unavailable`, or `503 policy_overloaded` if the failure has this code. A Wasm policy has no `onFailure`. | With `onFailure: deny`, the client gets `503 policy_unavailable`. With `allow`, the message goes on unchecked, unless part of a body has already reached the service. |
| A panic | The package `wasmpolicy` catches it in `configure` and in a handler, and logs only the type of the error. | The package `extproc` catches it. |
| A crash that nothing catches | Every request that the module handles at that moment ends, also those of other APIs: with `503`, or cut off if the response has begun. A later request starts the module again, but not before 0.1 seconds since its last start. Until then, every API that uses the module gets `503`. | The service gives no answer, and `onFailure` decides. |

A module that refuses its document does not start. Envoy then refuses the new routes of the group and keeps the previous ones. The agent reports [`AGENT_ENVOY_REJECTED`](/reference/agent/#envoy).

A module starts no goroutine, because the package cannot catch a panic in another one. It never calls `os.Exit` or `log.Fatal`: the gateway ignores the call, and the request goes on unchecked.

## Capabilities

The gateway does not hold a Wasm module to its `capabilities`. Review the code of every module before you use it.

It holds a service to its capabilities as far as it can:

- Without `can-reject`, a rejection of the service counts as its failure.
- Without `modifies-headers`, the gateway drops every change of a header except `retry-after`, which a service with `can-reject` may set.
- With `modifies-headers`, the gateway still drops changes to the path, the status, `host`, the names that start with `x-envoy-`, and `connection`, `content-length`, `keep-alive`, `proxy-connection`, `te`, `trailer`, `transfer-encoding`, `upgrade`, `x-forwarded-host` and `x-request-id`. The message goes on without them.
- A change with an invalid name or value, or too many or too large changes, give `503 policy_unavailable`, with or without `modifies-headers`.
- The gateway cannot enforce `modifies-body`. Without it, the gateway keeps the `Content-Length` of a body, so the service must return the body unchanged. A longer body would become the start of the next request to the backend.

### Rules for a service

The package `extproc` follows these rules. A service without it has to follow them too, and its review checks them.

- For a service that reads no bodies, the gateway waits at most `timeout` for each answer. A service that reads bodies enforces `context.timeoutMs` itself, also for a message without a body.
- End a stream before the last answer only with an error status. Otherwise keep it open until the gateway closes it. Never answer the trailers before the headers and the body. Otherwise a message passes unchecked or hangs.
- Never answer with `StreamedImmediateResponse`. The client gets such an answer as it is, without the form of the gateway's errors, also without `can-reject`.
- Never put a value of the request into the text of a gRPC status.

## Limits

| What | Limit |
| --- | --- |
| The document of a service | 16 KiB, with every `%` counted twice. gwr reports a longer one as [`RENDER_CONFIG_SIZE`](/reference/findings/#RENDER_CONFIG_SIZE). |
| The document of a Wasm module | None. 500 contracts, each with one hash, take about 93 KB, in the document of each instance. |
| A module | [`limits.wasmBytes`](/reference/agent/#settings) of the agent, 32 MiB by default. |
| A body that a service reads | `context.maxRequestBytes`, or 1 MiB for a response. |
| A code | 64 characters. |
| A `detail` | 512 characters. |

## Logs

Every custom policy writes one line for each message that it handles, with its result and the reason. The packages `wasmpolicy` and `extproc` write these lines, so a policy cannot leave out a field. [Lines of policies](/reference/log-formats/#lines-of-policies) lists the fields.

| | Wasm module | Service |
| --- | --- | --- |
| Where the lines go | the log of Envoy, on standard error of the container `envoy` | standard output of the service's container |
| If the policy cannot write | Envoy writes [`policy_failed`](/reference/log-formats/#when-a-policy-cannot-run). | the same |

## Related pages

{{< next-steps "docs/guides/custom-policies/choose" "reference/resources/policy-definition" "reference/error-responses" "reference/log-formats" >}}
