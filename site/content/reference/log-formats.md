---
title: "Log formats"
description: "The fields of every log line."
weight: 5
---

The access line, `policy_failed` and the lines of the policies and of the agent each hold one JSON object. This page lists the fields of each kind of line. [Read the logs](/docs/guides/operations/logs/) shows how to find the lines of one request.

## Where the lines go

| Line | `event` | Written by | Log |
| --- | --- | --- | --- |
| [Access line](#access-line) | `access` | Envoy, for the policy [`spg-access-log`](/policies/spg-access-log/) | standard output of the container `envoy` |
| [Line of a policy](#lines-of-policies) | `policy`, `policy_step` and the [events](#events) of the life cycle | a Wasm module | standard error of `envoy`, behind a [prefix](#lines-of-a-wasm-module) |
| | | a local service | standard output of its container `service-<service>` |
| | | a service outside the pods | the log of that service |
| [`policy_failed`](#when-a-policy-cannot-run) | `policy_failed` | Envoy | standard output of `envoy` |
| [Line of the agent](#lines-of-the-agent) | none | the agent | standard output of `gateway-agent` |

A field without a value is left out. Only `details` in the access line can be an empty string. Envoy collects the access lines and `policy_failed` and writes them at least once a second.

## Access line

`spg-access-log` writes one line for every request on a route whose chain holds the policy, once the answer is sent. A request that never reaches a group gets no line: one for an unknown host, one that gets `410` because its API is past its sunset, one that the gateway refuses before it knows the API, such as `400` for `%2F` in the path or `gateway_overloaded`, and one that Envoy cannot read.

In this group, the route `/invoices/export` logs two headers of the request:

{{< example "log-formats/groups/billing/group.yaml" >}}

A call of `/invoices/export` in the environment `test`, with the header `accept: text/csv`, gave this line:

```json
{"api":"billing:invoices","clientId":"orders-app","clientIp":"127.0.0.1","details":"via_upstream","durationMs":0,"environment":"test","event":"access","gateway":"main","group":"billing","headers":{"accept":"text/csv","user-agent":"curl/8.11.1"},"level":"info","method":"GET","path":"/invoices/export","requestId":"31ecf1ba-3905-44b9-9bcf-121f4343b7ff","route":"billing:invoices /invoices/export","status":200,"time":"2026-12-29T12:37:27.297Z"}
```

| Field | Type | Meaning |
| --- | --- | --- |
| `time` | string | When the request began, in RFC 3339 and UTC, to the millisecond. |
| `level` | string | Always `info`. |
| `event` | string | Always `access`. |
| `gateway`, `environment` | string | The gateway and the environment, such as `main` and `prod`. |
| `group` | string | The [group path](/docs/overview/terms/#group-path) of the API, such as `billing`. |
| `api` | string | The API, such as `billing:invoices`. |
| `route` | string | The name of the route: the API, the methods if the route has some, and the path, such as `billing:invoices POST /invoices`. The default route is `billing:invoices default`. The route of a CORS preflight ends in `preflight`. |
| `method` | string | The method of the request. |
| `path` | string | The path that the client sent, normalized, without the query and cut to 1024 characters. Path parameters such as `;v=2` stay in it. |
| `status` | number | The status of the answer. A gRPC request gets `200` also when the gateway rejects it. |
| `details` | string | Envoy's reason for the answer, see [Details](#details). |
| `durationMs` | number | How long the request took, in whole milliseconds. |
| `clientIp` | string | The address of the client. The gateway takes it from `X-Forwarded-For`, as `listener.trustedProxies` of the [gateway](/reference/resources/gateway/) says. |
| `clientId` | string | The [client ID](/docs/overview/terms/#client-id), once a policy such as [`spg-client-contract`](/policies/spg-client-contract/) has identified the client. |
| `requestId` | string | The ID of the request. The [error answer](/reference/error-responses/#request-id) of the gateway, the lines of the policies and the header `x-request-id` to the backend carry the same ID. |
| `headers` | object | The request headers that the setting `headers` of `spg-access-log` lists, by name, if `includeHeaders` is `true`. |

A value in `headers` is the one at the end of the request, after other policies have changed it. Of a header that the request has more than once, the line shows the first value. Envoy itself joins some headers with a comma, such as `user-agent`, `accept` and `referer`, so they show every value. A value has at most 256 bytes. If the cut falls inside a UTF-8 character, every byte above 127 of the value stands as a character of its own.

### Details

| `details` | What happened |
| --- | --- |
| `via_upstream` | The backend answered. |
| empty | A Wasm policy answered, such as `spg-client-contract` with `401`. |
| `spg.<code>` | A service answered with this code. |
| `jwt_authn_access_denied{<reason>}` | [`spg-jwt`](/policies/spg-jwt/) rejected the request, for example with the reason `Jwt_is_missing`. |
| `rbac_access_denied_matched_policy…` | [`spg-ip-allow-list`](/policies/spg-ip-allow-list/) rejected the request. |
| `local_rate_limited` | [`spg-rate-limit`](/policies/spg-rate-limit/) or [`spg-contract-rate-limit`](/policies/spg-contract-rate-limit/) rejected the request. |
| `request_payload_too_large` | The body was larger than [`spg-size-limit`](/policies/spg-size-limit/) allows. |
| `upstream_reset_before_response_started{<reason>}` | The gateway could not reach the backend. |
| `response_timeout` | The backend did not answer within the timeout of the route. |
| `upstream_error_4xx`, `upstream_error_5xx` | [`spg-soap-fault`](/policies/spg-soap-fault/) replaced an error of the backend by a fault. |
| `wasm_fail_stream`, `ext_proc_error…` | A policy built as a Wasm module or a service could not run. Envoy also writes [`policy_failed`](#when-a-policy-cannot-run). |

The text in braces has no limit and can hold values of the request.

## Lines of policies

A policy built as a Wasm module or a [service](/docs/guides/custom-policies/choose/#service) writes one line for each request, instance and direction when it is done. Its [log level](#log-level) decides which of these lines it writes. A policy on the [SDK](/reference/sdk/) hands its result and its reason to the package `wasmpolicy` or `extproc`, which adds the other fields. A policy without the SDK writes the whole line itself. The lines of all these policies have the same fields.

`spg-client-contract` let this request pass. The request carried `x-correlation-id: order-4711` and a header `traceparent`. The line is shown as Envoy wrote it, with the digests shortened:

```text
[2026-12-29 12:37:29.587][883][info][wasm] [source/extensions/common/wasm/context.cc:1151] wasm log spg-client-contract sha256:1111…: {"time":"2026-12-29T12:37:29.587Z","level":"info","event":"policy","result":"passed","gateway":"main","environment":"test","group":"billing","api":"billing:invoices","route":"billing:invoices default","direction":"request","policy":"spg-client-contract","version":"1.3.0","id":"spg-client-contract","type":"wasm","runtime":"sha256:1111…","clientId":"orders-app","plan":"gold","requestId":"0c0d8dff-8805-4333-8e44-1bb6bb0ebb2f","correlationId":"order-4711","traceId":"4bf92f3577b34da6a3ce929d0e0e4736","durationMs":0.037}
```

A rejection of a wrong secret, without Envoy's prefix:

```json
{"time":"2026-12-29T12:37:31.098Z","level":"warning","event":"policy","result":"rejected","message":"wrong secret","gateway":"main","environment":"test","group":"billing","api":"billing:invoices","route":"billing:invoices default","direction":"request","policy":"spg-client-contract","version":"1.3.0","id":"spg-client-contract","type":"wasm","runtime":"sha256:1111…","requestId":"c28c7ff8-1887-442f-8b61-93fd254e48c5","correlationId":"c28c7ff8-1887-442f-8b61-93fd254e48c5","code":"invalid_client","status":401,"durationMs":0.061,"data":{"client":"sales/orders:orders-app"}}
```

| Field | Type | Meaning |
| --- | --- | --- |
| `time` | string | When the policy wrote the line, in RFC 3339 and UTC, to the millisecond. |
| `level` | string | `error`, `warning`, `info` or `debug`. |
| `event` | string | `policy` for the line of a request, `policy_step` for a step at `debug`, or an [event](#events) of the life cycle. |
| `result` | string | What the policy did with the request, see [Results](#results). |
| `effect` | string | Only with `failed`: `denied` if the client got an error, `passed` if the request went on unchecked. |
| `message` | string | The reason, such as `wrong secret`. |
| `gateway`, `environment`, `group`, `api`, `route`, `requestId` | string | As in the [access line](#access-line). |
| `direction` | string | `request` or `response`. |
| `policy`, `version` | string | The name and the version of the policy definition. |
| `id` | string | The id of the [instance](/docs/overview/terms/#instance). |
| `type` | string | `wasm` for a Wasm module, `extProc` for a service. |
| `runtime` | string | The digest of the module, or the name of the service. |
| `clientId`, `plan` | string | The client ID and the plan, once a policy has identified the client. |
| `correlationId` | string | The header `x-correlation-id` of the client, if it has at most 128 characters from `A-Z a-z 0-9 . _ : -`. Otherwise the request ID. |
| `traceId` | string | The 32 hexadecimal digits of the trace ID in the header `traceparent`, if the header follows W3C Trace Context. Otherwise the field is missing. |
| `code`, `status` | string, number | The answer of the policy to the client, such as `invalid_client` and `401`. A line without such an answer has neither. A `reported` line has the code that a rejection would have had, and no status. |
| `durationMs` | number | How long the policy took, in milliseconds, to the microsecond. |
| `data` | object | More about the reason. Each policy has fields of its own, such as `client`. |

`message` and `data` name rules and places, never a value of the request: no value of a header, the query or the body, no secret and no hash.

### Results

| `result` | `level` | Meaning |
| --- | --- | --- |
| `passed` | `info` | The policy let the request pass. |
| `rejected` | `warning` | The policy answered the request itself, with `code` and `status`. |
| `reported` | `warning` | The policy found a violation and only reports it. |
| `unchecked` | `warning` | The policy let the request pass without its check. |
| `failed` | `error` | The policy could not be applied, for example because of a missing document, a timeout or an internal error. With `effect: denied` the client gets `503` with the [code](/reference/error-responses/#codes) `policy_unavailable` or `policy_overloaded`. |

### Events

| `event` | `level` | When |
| --- | --- | --- |
| `policy` | by `result` | The policy is done with a request in one direction. |
| `policy_step` | `debug` | The policy took a step on the way to its result, such as the wait for a document. It has the fields of the request, but no `result`. |
| `config_loaded` | `debug` | An instance has read its settings. |
| `config_failed` | `error` | An instance cannot use its settings. `message` says why. |
| `started` | `info` | A service listens: a [local service](/docs/overview/terms/#local-service) on its socket, a [service outside the pods](/docs/overview/terms/#service-outside-the-pods) on its address. `data.version` is the version of its image. Outside the pods, `data` also holds the `address`, and `tls` and `clientCertificates` as `true` or `false`. |
| `stopped` | `info` | A service stops. |
| `document_loaded` | `info` | A local service has loaded a document. `data` holds its `path`, its version or digest as `document`, the `bytes` read and the `ms` it took. The level is `warning` for the document with which the documents of the service pass a quarter of its memory limit. |
| `document_failed` | `error` | A local service cannot load a document. `message` gives the reason. `data` holds the `path`, and `file` and `line` as far as the service knows them. |
| `certificates_loaded` | `info` | The service uses new certificates, or its files are good again after `certificates_failed`. `data.notAfter` is the end of its certificate. The start writes no such line. |
| `certificates_failed` | `error` | The service cannot use the files of its certificates, or its certificate has ended. It keeps the certificates that it has and writes the line every minute until the files are good. `message` names the file or the variable. |
| `handshake_failed` | `warning` | A TLS handshake with the service has failed, because the service refused the caller or the caller refused the service. The line comes at most once a minute. `message` is the reason of the last failure, cut to 1024 bytes, and `data.count` is the number of failures since the last such line. A connection that closes or says nothing does not count. |

The lines `config_loaded` and `config_failed` belong to an instance and have none of the fields of a request. `started`, `stopped`, `document_loaded`, `document_failed`, `certificates_loaded`, `certificates_failed` and `handshake_failed` belong to the service. They have only `time`, `level`, `event`, `message`, `type`, `runtime` and `data`. Only a service outside the pods that speaks TLS writes `certificates_loaded`, `certificates_failed` and `handshake_failed`.

### Lines of a Wasm module

Envoy writes the line of a Wasm module behind its own prefix, which ends in `wasm log <id> <digest>:`, with the id of the instance and the digest of the module. Take the JSON from the first `{`. A line from the start of an instance has only the digest: `wasm log <digest>:`.

The prefix shows the level of Envoy, which is `info` also for a line at `debug`. The field `level` counts.

If a policy on the SDK crashes, the package `wasmpolicy` catches the crash. It writes a line `failed` that names the type of the error, such as `internal error: runtime.boundsError`, never its text. A crash that it cannot catch, such as a lack of memory, gives lines that are no JSON, from the runtime of Go. They can hold values of the request, so keep them away from general access. Envoy then writes [`policy_failed`](#when-a-policy-cannot-run).

### Lines of a service

A service writes its lines through a buffer, so that a slow log never holds a request. If the buffer is full, the service drops the line and counts it. The package `extproc` takes 1 MiB and counts in the metric `spg_proc_log_dropped_total`. An error before the start, such as a missing variable or a certificate that the service cannot use, is plain text on standard error.

### Log level

The gateway sets the log level of the policies built as a Wasm module or a service:

{{< example "log-formats/platform/gateways/main.yaml" >}}

- `logging.level` applies to every such policy, `info` by default.
- `logging.policies` sets the level of one policy definition, by its name without a version. It wins over `logging.level`.
- A [GatewayOverride](/reference/resources/gateway-override/) can set other levels for one environment or one bundle.

The log levels are, from the highest: `error`, `warning`, `info` and `debug`. A policy writes the lines of its level and of every higher one. With this gateway, these policies write `warning` and `error`, and `spg-client-contract` writes `info` too. The level does not apply to the lines of a service itself, to the access line or to `policy_failed`.

A new level needs no new pod. Envoy loads the policies of the group's routes again, so their rate limits start to count anew.

## When a policy cannot run

A Wasm module that crashed or a service that does not answer writes no line. Envoy writes the line `policy_failed` for it, with or without `spg-access-log` and at every level. In a few cases Envoy writes none, for example if a later policy replaces the `503` on the way back, or if the client leaves while that policy holds it. A rejection, and a crash that the policy caught, give no such line, because the policy writes its own.

| Field | Type | Meaning |
| --- | --- | --- |
| `time`, `gateway`, `environment`, `group`, `api`, `route`, `requestId` | string | As in the [access line](#access-line). |
| `level` | string | Always `error`. |
| `event` | string | Always `policy_failed`. |
| `status` | number | The status of the answer, such as `503`. |
| `traceId` | string | The 32 hexadecimal digits behind the version in the header `traceparent`. This line can have one where the lines of the policies have none. |
| `policies` | object | The policies of the route's chain that run as a Wasm module or a service, each as `<definition>@<version>` under the name of its [slot](/docs/concepts/request-flow/#slots), such as `"slot-01": "spg-client-contract@1.3.0"`. |
| `details` | string | Envoy's reason up to the first `{`, such as `wasm_fail_stream`. |
| `failedOpen` | object | For each slot with a service: `"1"` if the service failed and let the request pass, otherwise `"0"`. |
| `calls` | object | For each slot with a service, what Envoy knows about its calls, as a list separated by commas. |

An entry of `calls` holds these parts:

- `rh` and `sh`: the call for the headers of the request and of the response, as `rh:<microseconds>:<status>`, where the status is that of gRPC.
- `rb` and `sb`: the calls for the body of the request and of the response, with their number, their time in all and the status of the last one.
- `bs` and `br`: the bytes sent to the service and received from it.
- `os`: the status before the first call.
- `ds`: the service that Envoy called, empty if it called none.

A slot with a gRPC status other than 0 in `calls`, or with `failedOpen` `"1"`, failed. If no slot shows it, `details` holds the cause: `wasm_fail_stream` if a Wasm module crashed, otherwise the reason of a service that failed between two calls. If a route has several Wasm policies, the line does not say which one failed. At `info`, the policies in front of it have a line `passed` with the same `requestId`, and the one that failed has none.

## Lines of the agent

The agent writes a line when it starts, applies a bundle or stops, and for every [status code](/reference/agent/#status-codes) that it reports. These lines come from a run:

```json
{"time":"2026-12-28T06:46:49.032144553Z","level":"info","message":"the agent runs","version":"dev","gateway":"main","environment":"prod","listen":"[::]:8081"}
{"time":"2026-12-28T06:46:50.214365637Z","level":"info","message":"the agent has applied the bundle","digest":"sha256:e0c038ac73c873994826a89fa2bfbd983a07ae0a6dab10954f76870d4778fe78","revision":"71ee59d769f88422a89cc2ac8b9af7affe3a7d2d","slice":"0"}
{"time":"2026-12-28T06:46:54.048666083Z","level":"error","message":"the bundle has no signature; it needs one from pipeline for sha256:237c6a1e9492dd45a5d158e0fb43fbe7437852fcb562d724c1d4159853f89234","code":"AGENT_SIGNATURE","digest":"sha256:237c6a1e9492dd45a5d158e0fb43fbe7437852fcb562d724c1d4159853f89234"}
```

| Field | Type | Meaning |
| --- | --- | --- |
| `time` | string | When the agent wrote the line, in RFC 3339 and UTC, to the nanosecond. |
| `level` | string | `info`, `warning` or `error`. |
| `message` | string | What happened. A message longer than 2,000 bytes is cut there and ends in ` ...`. |
| `code` | string | The status code. Every line with `warning` or `error` has one. |
| `digest`, `revision` | string | The [digest](/docs/overview/terms/#digest) and the [revision](/docs/overview/terms/#revision) of the bundle that the line is about. |
| `slice` | string | The number of the [time slice](/docs/overview/terms/#time-slice), `"0"` for the first. |
| `file` | string | A file of the bundle, such as `envoy/rds/billing.yaml`. |
| `credential` | string | The id of a secret in the bundle, such as `sales.orders.orders-app`, never its value. See [Placeholders](/reference/bundle/#placeholders). |
| `version`, `gateway`, `environment`, `listen` | string | Only in `the agent runs`: the version of the agent, the gateway and the environment that it serves, and the address of its endpoints. |

These are the lines at `info`:

| `message` | When |
| --- | --- |
| `the agent runs` | The agent has started. |
| `the agent has applied the bundle` | Envoy runs a new bundle. |
| `the agent has applied the time slice` | Envoy runs the next time slice of the bundle. |
| `the agent has applied new values of credentials` | Envoy runs new values from the secret store. |
| `a change was stopped before its end; the agent writes back what differs from its state: …` | A change was stopped by the end of the agent or by a drain. The agent writes back the files that differ. |
| `Envoy drains` | The pod ends, and Envoy finishes its connections. |
| `the agent stops` | The agent ends. |

The three lines `the agent has applied …` have `digest`, `revision` and `slice`. No line of the agent holds a secret, a token or the content of a file.

## Related pages

{{< next-steps "docs/guides/operations/logs" "docs/guides/operations/troubleshooting" "reference/error-responses" "reference/agent" "reference/resources/gateway" >}}
