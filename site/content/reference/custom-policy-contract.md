---
title: "Custom policy contract"
description: "What every Wasm module and service receives and returns."
weight: 6
---

Every [custom policy](/docs/overview/terms/#custom-policy) receives one JSON document from the gateway and answers each message with a result. This holds for a Wasm module, a [local service](/docs/overview/terms/#local-service) and a [service outside the pods](/docs/overview/terms/#service-outside-the-pods), whoever built it. This page lists what each way of running a policy needs and gets, the fields of the document, the answers that the gateway accepts, and the limits.

The contract is the only requirement. A policy can keep it in any language and by any means. The [SDK](/reference/sdk/) of Symplegate keeps much of it for a policy in Go, but it is optional: nothing in the gateway knows it. [Build a policy without the SDK](/docs/guides/custom-policies/without-sdk/) shows two policies that keep the contract by their own code.

## Three ways to run a policy

The author of a policy chooses between a module and a service. The platform team chooses where a service runs: it keeps the block `local` of the definition, or it removes the block and names an address in each environment. [Choose how to build a policy](/docs/guides/custom-policies/choose/) compares the ways.

| | Wasm module | Local service | Service outside the pods |
| --- | --- | --- | --- |
| Definition | `type: wasm` | `type: extProc` with `local` | `type: extProc` without `local` |
| Artifact | an OCI artifact with one layer of the type `application/wasm` | a container image | whatever the platform team deploys |
| Pinned by | `implementation.digest`, the digest of the OCI manifest | `local.digest` | the deployment of the platform team |
| In the bundle | image and digest, in the [manifest](/reference/bundle/#manifest) | image and digest, in the manifest; the agent checks only that its socket exists | its address |
| Fetched by | the agent, when it loads a bundle | the cluster, when the pod starts | the platform team |
| Allowed by | its repository in `bundle.allowedSources` of the [gateway](/reference/resources/gateway/) | the definition in `policyContainers` of the gateway, if the gateway lists them | its address in `services` of the [environment](/reference/resources/environment/) |
| Registry login | `kubernetes.registrySecret` of the gateway, which the agent reads; with Docker Compose `compose.registryAuthFile` | the same Secret, for the image; with Docker Compose the login of Docker on the machine | that of the platform team |
| Signature checked by | the platform team, by hand; the agent checks none | the platform team, by hand, and an admission controller of the cluster, if it has one | the platform team |
| Reached over | – | the Unix socket `/var/run/spg/proc/<service>.sock` | HTTP/2 at its address, with or without TLS |
| Gets its settings | in the document, as the configuration of the plugin | in the document, in the gRPC metadata `x-spg-config` of every call | the same |
| Gets from the pod | nothing | the [variables, volumes and endpoints](#the-pod) below | nothing |
| Data files | no | yes | no |
| Credentials | settings with `x-type: credential`, and the hashes of client secrets | none | none |
| A new version needs | a bundle | new pods, then a bundle | a deployment of the service; with a new `service`, also its address in each environment, then a bundle |
| If it fails | `503`, or a cut-off response once the response has begun; no `onFailure` | `onFailure` decides | `onFailure` decides |
| Health | – | the pod asks `/ready` and `/healthz` | the probes of the platform team |
| Its log lines go to | the log of Envoy | standard output of its container | the log of the service |

The form of the document, the names of the capabilities and the form of the log lines are the same for all three. A service also gets its time limit, `onFailure` and its body limits in the document. Only a module can get hashes. The gateway holds only a service to its [capabilities](#capabilities).

## The document

The gateway gives each [instance](/docs/overview/terms/#instance) of a custom policy its own document. A standard policy built as a Wasm module gets the same. These are the documents of the five example policies of Symplegate on the API `invoices` in `test`, shown indented. `country-allow-list` and `response-stamp` are Wasm modules, `json-depth-limit` and `request-tag` local services, and `word-filter` is a service outside the pods. A policy gets its document on one line, in the [form](#form) below:

{{< tabs >}}
{{< tab name="country-allow-list" >}}{{< example "external-policies/documents/country-allow-list.json" >}}{{< /tab >}}
{{< tab name="response-stamp" >}}{{< example "external-policies/documents/response-stamp.json" >}}{{< /tab >}}
{{< tab name="json-depth-limit" >}}{{< example "external-policies/documents/json-depth-limit.json" >}}{{< /tab >}}
{{< tab name="request-tag" >}}{{< example "external-policies/documents/request-tag.json" >}}{{< /tab >}}
{{< tab name="word-filter" >}}{{< example "external-policies/documents/word-filter.json" >}}{{< /tab >}}
{{< /tabs >}}

The services get `timeoutMs` and `onFailure`. `json-depth-limit` and `word-filter` read the body of the request, so they also get `maxRequestBytes`. No example needs contracts, so no document has `contracts`. [Contracts](#contracts) lists their fields.

| Field | Present | Meaning |
| --- | --- | --- |
| `config` | always | The settings of the instance on this route: the entries of every level merged, with the defaults of `configSchema` filled in. `{}` if the definition takes no settings. |
| `context` | always | What the instance is and where it runs. |
| `contracts` | with `needs: [contracts]` | The contracts of the API. |

No other field stands at the top. A policy ignores fields that it does not know, because spg can be newer than the policy. A policy has to start with every document that its `configSchema` allows.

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
| `maxRequestBytes` | Only for a service that acts on requests and needs `requestBody`: the largest body that the route lets through. It is the smallest `maxRequestBytes` of all size limits in the chain of the route, such as [`spg-size-limit`](/policies/spg-size-limit/), or 1048576 without one. |
| `maxResponseBytes` | Only for a service that acts on responses and needs `responseBody`: 1048576. |

The gateway calls a Wasm module in both directions, also in one where the instance does not act. To keep the order of the chain, spg can split an instance that acts in both directions in two. Each part then has a document of its own, with one direction.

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
| `credential` | Wasm: the value from the secret store, as a string. A service gets no credentials: spg reports [`RENDER_CREDENTIAL_TARGET`](/reference/findings/#RENDER_CREDENTIAL_TARGET). |
| `file` | Local service: the absolute path of the file on the gateway, `/etc/spg/files/<group-path>/@<digest>/<path>`. See [Rendered directory](/reference/bundle/#rendered-directory). A module reads no files, and neither does a service outside the pods: spg reports [`DEF_ADAPTER_SCHEMA`](/reference/findings/#DEF_ADAPTER_SCHEMA). |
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

spg reports any other value as [`DEF_NEEDS`](/reference/findings/#DEF_NEEDS). So does `requestBody` or `responseBody` without the capability `reads-body`, a part of a direction that the definition lacks, and a service definition without the headers of one of its directions.

## Where a policy finds what it needs

| | Wasm module | Service |
| --- | --- | --- |
| The document | the plugin configuration, a string | the gRPC metadata `x-spg-config` of each stream |
| The route | the property `xds.route_name` | the attribute `xds.route_name` |
| The request ID | the property `request.id` | the attribute `request.id` |
| Correlation and trace | the request headers `x-correlation-id` and `traceparent` | the attributes `request.headers['x-correlation-id']` and `request.headers['traceparent']` |
| The client | the properties `client_id` and `plan` | the attributes `filter_state['wasm.client_id']` and `filter_state['wasm.plan']` |

A module can read the request ID and the request headers only while the headers of the request pass, and again at the end of the request. Keep the IDs for the lines of the response. The package `wasmpolicy` does so. A service gets the attributes with each direction in which it acts.

### Identify the client

A policy that provides the [fact](/docs/overview/terms/#fact) `client-identity` sets the properties `client_id` and `plan`. Later policies, [`spg-contract-rate-limit`](/policies/spg-contract-rate-limit/) and the [access line](/reference/log-formats/#access-line) read them.

- Only a Wasm policy can provide `client-identity`. If a policy of another type provides it, `spg-contract-rate-limit` rejects every request.
- The module declares both properties read-only when it starts, so that the first value stays.
- If one of them already has a value or cannot be set, the policy answers `503 policy_unavailable`. So no policy in front of it can choose the client.
- With the package `wasmpolicy`, set `Identifies: true` and call `Message.Identify` with the client ID and the plan.

## The pod

A local service runs in a container of the pod of the gateway. The pod runs it with what this table lists, and nothing else: no token, no secret and no other file.

| What | Value |
| --- | --- |
| `SPG_PROC_SERVICE` | The `service` of the definition, such as `json-depth-limit-1-0-0`. The socket is `/var/run/spg/proc/<service>.sock`. |
| `SPG_PROC_MEMORY_LIMIT` | The memory limit of the container, in bytes. |
| `SPG_PROC_LISTEN` | The address of the endpoints, such as `:8091`. |
| `/var/run/spg/proc/` | A writable directory, for the socket. |
| `/etc/spg/files/` | A read-only directory with the [data files](/docs/overview/terms/#data-file) of the bundle. |
| User | A user of its own, in the group of Envoy. |
| File system | Read-only, with no directory for temporary files. Keep working data in memory. |

The service answers on `SPG_PROC_LISTEN`:

| Endpoint | Answer |
| --- | --- |
| `/ready` | `200` once the socket is open. The pod asks every 2 seconds until the service has started. |
| `/healthz` | `200` while the service works. The pod restarts a service that does not answer. |
| `/metrics` | The metrics of the service, in the format of Prometheus. |

- **Start.** Remove a socket file that an earlier container left, open the socket and give it the mode 0660, so that Envoy can connect. Only then answer `/ready` with `200`. The services start before the agent, which checks each socket before it applies a bundle. So the first start has no data files yet.
- **Stop.** On `SIGTERM`, take no new stream, finish the running checks and stop within 10 seconds. The pod stops Envoy first.
- **Docker Compose.** The image needs a health check. The agent starts only once the check passes, and without a check the start fails. A service on the package `extproc` has the argument `--probe` for it.

A service outside the pods gets none of this. Its deployment gives it what it needs, and spg writes no workload for it. The gateway calls it at the `url` of its entry in [`services`](/reference/resources/environment/#fields) of the environment. A service on the package `extproc` reads its address and certificates from variables, which [SDK](/reference/sdk/#extproc) lists.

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
- The client gets the code in the [form of the gateway's errors](/reference/error-responses/#form), as JSON or, on a route with [`spg-soap-fault`](/policies/spg-soap-fault/), as a SOAP fault.
- A service can add `detail`: one line that says what is wrong with the request, such as `body /amount/currency: enum`. It has at most 512 characters, no control characters, none of `<`, `>` and `&`, none of U+FFFD, U+FFFE and U+FFFF, and never a value of the request. The package `extproc` leaves out any other detail. A Wasm module sends no `detail`.

| | Wasm module | Service |
| --- | --- | --- |
| Reject | a local reply with the status, and the code as its body | `ImmediateResponse` with the status, the code as its body, and `details` set to `spg.<code>` |
| Detail | – | the dynamic metadata `detail` in the namespace `symplegate` |

The module `country-allow-list` and the service `json-depth-limit` rejected these requests through a gateway:

{{< tabs >}}
{{< tab name="country-allow-list" >}}{{< example "external-policies/trial/answers/another-country.http" >}}{{< /tab >}}
{{< tab name="json-depth-limit" >}}{{< example "external-policies/trial/answers/deep-body.http" >}}{{< /tab >}}
{{< /tabs >}}

### Failures

| | Wasm module | Service |
| --- | --- | --- |
| The policy fails | The client gets `503 policy_unavailable`, or `503 policy_overloaded` if the failure has this code. A Wasm policy has no `onFailure`. | With `onFailure: deny`, the client gets `503 policy_unavailable`. With `allow`, the message goes on unchecked. |
| A panic | The package `wasmpolicy` catches it in `configure` and in a handler, and logs only the type of the error. | The package `extproc` catches it. |
| A crash that nothing catches | Every request that the module handles at that moment ends, also those of other APIs: with `503`, or cut off if the response has begun. A later request starts the module again, but not before 0.1 seconds since its last start. Until then, every API that uses the module gets `503`. | The service gives no answer. With `onFailure: allow`, the message goes on unchecked, as long as no part of a body that the policy reads has arrived at the gateway. After that, the client gets `503 policy_unavailable`. |

A module that refuses its document does not start. Envoy then refuses the new routes of the group and keeps the previous ones. The agent reports [`AGENT_ENVOY_REJECTED`](/reference/agent/#envoy).

A module starts no goroutine, because the package `wasmpolicy` cannot catch a panic in another one. It never calls `os.Exit` or `log.Fatal`: the gateway ignores the call, and the request goes on unchecked.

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
- A service that reads the body of a request holds its answer to the headers until it has decided. Otherwise the backend gets the headers of a request that the service then rejects.
- Bound the memory for the bodies that the service holds at the same time. The package `extproc` holds at most a quarter of `SPG_PROC_MEMORY_LIMIT`. For a local service, spg reports a route whose body limit is larger as [`RENDER_SERVICE_BUDGET`](/reference/findings/#RENDER_SERVICE_BUDGET).
- End a stream before the last answer only with an error status. Otherwise keep it open until the gateway closes it. Never answer the trailers before the headers and the body. Otherwise a message passes unchecked or hangs.
- Never answer with `StreamedImmediateResponse`. The client gets such an answer as it is, without the form of the gateway's errors, also without `can-reject`.
- Never put a value of the request into the text of a gRPC status.

A service outside the pods has two more rules:

- Accept a question whether the connection lives, an HTTP/2 ping, every 5 seconds, also while no call is open. The gateway asks before a call that follows 10 seconds of silence. A gRPC server in Go with its default settings allows one ping in 5 minutes. It closes the connection at the third ping that comes too early, with every call on it.
- After a few minutes, tell the gateway to open a new connection, and close the old one once its calls have ended. A Kubernetes Service picks a pod for each connection, so new replicas would otherwise get no calls from a gateway that is connected. The package `extproc` does so after about 5 minutes.

## Limits

| What | Limit |
| --- | --- |
| The document of a service | 16 KiB, with every `%` counted twice. spg reports a longer one as [`RENDER_CONFIG_SIZE`](/reference/findings/#RENDER_CONFIG_SIZE). |
| The document of a Wasm module | None. 500 contracts, each with one hash, take about 93 KB, in the document of each instance. |
| A module | [`limits.wasmBytes`](/reference/agent/#settings) of the agent, 32 MiB by default. |
| A body that a service reads | `context.maxRequestBytes`, or 1 MiB for a response. |
| A code | 64 characters. |
| A `detail` | 512 characters. |

## Logs

Every custom policy writes one line for each message that it handles, with its result and the reason. [Lines of policies](/reference/log-formats/#lines-of-policies) lists the fields. On the SDK, the packages `wasmpolicy` and `extproc` write these lines, so a policy cannot leave out a field. A policy without them writes the lines itself, with the same fields.

| | Wasm module | Service |
| --- | --- | --- |
| Where the lines go | the log of Envoy, on standard error of the container `envoy` | standard output of the service |
| If the policy cannot write | Envoy writes [`policy_failed`](/reference/log-formats/#when-a-policy-cannot-run). | the same |

## Related pages

{{< next-steps "reference/sdk" "docs/guides/custom-policies/without-sdk" "docs/guides/custom-policies/choose" "reference/resources/policy-definition" "reference/log-formats" "reference/error-responses" >}}
