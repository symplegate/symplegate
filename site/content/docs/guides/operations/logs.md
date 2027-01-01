---
title: "Read the logs"
description: "Find a request in the logs of Envoy, the policies and the agent."
weight: 2
---

Find out what happened to one request, and what the agent did with the last bundle. Envoy, the policies and the agent write their logs to the standard output and the standard error of their containers, one line per event.

## What you need

- The logs of the pod, for example with `kubectl logs`, or the system that collects them.
- The policy [`spg-access-log`](/policies/spg-access-log/) on the API, if you want a line for every request. Without it, you find only the lines of policies built as a Wasm module or a service.

## Steps

{{% steps %}}

### Get the ID of the request

An error that the gateway answers itself names the ID of the request. If the gateway refused the request before it gave it an ID, for example with `gateway_overloaded`, `requestId` holds the `x-request-id` of the client, or is missing. [Gateway error responses](/reference/error-responses/#request-id) lists every such case.

```json
{"code":"invalid_client","requestId":"25bd44e6-b66f-43fc-b640-deebc712e4ea","status":401}
```

The backend gets the same ID in the header `x-request-id`.

### Find the line of the request

The policy `spg-access-log` writes this line into the log of the container `envoy`:

```json
{"api":"billing:invoices","clientIp":"127.0.0.1","details":"","durationMs":0,"environment":"prod","event":"access","gateway":"main","group":"billing","level":"info","method":"GET","path":"/","requestId":"25bd44e6-b66f-43fc-b640-deebc712e4ea","route":"billing:invoices default","status":401,"time":"2026-12-28T06:46:50.264Z"}
```

[`details`](/reference/log-formats/#details) is Envoy's reason for the answer. `via_upstream` means that the answer came from the backend. A rejection by [`spg-jwt`](/policies/spg-jwt/) or [`spg-ip-allow-list`](/policies/spg-ip-allow-list/) has its reason only here. The field is empty if a Wasm policy rejected the request, as in this example. A request for an unknown host leaves no line. [Log formats](/reference/log-formats/#access-line) lists every field.

### Find the lines of the policies

A policy built as a Wasm module or a service writes a line for every request, with the reason if it rejects one. A service writes into the log of its own container. A Wasm module writes into the log of `envoy`, behind a prefix of Envoy that ends with the digest of the module. This is the rest of such a line:

```json
{"time":"2026-12-28T06:46:50.264Z","level":"warning","event":"policy","result":"rejected","message":"wrong secret","gateway":"main","environment":"prod","group":"billing","api":"billing:invoices","route":"billing:invoices default","direction":"request","policy":"spg-client-contract","version":"1.3.0","id":"spg-client-contract","type":"wasm","runtime":"sha256:6f4f1fbb34876526ae502f547a87bc3d866d45f49545a63abc98b91292bd7e18","requestId":"25bd44e6-b66f-43fc-b640-deebc712e4ea","correlationId":"25bd44e6-b66f-43fc-b640-deebc712e4ea","code":"invalid_client","status":401,"durationMs":0.031,"data":{"client":"sales/orders:orders-app"}}
```

- **`result`** is `passed`, `rejected`, `reported` for a violation that the policy only reports, `unchecked`, or `failed` if the policy could not run.
- **`message`** and **`data`** give the reason. They never hold a value from the request.
- **`correlationId`** is the header [`x-correlation-id`](/docs/guides/consumers/call-an-api/#ask-the-api-team-with-the-request-id) of the client, or else the request ID. With it you find all requests of one business case.

`event` is [`policy_failed`](/reference/log-formats/#when-a-policy-cannot-run) if a policy could not even write its own line, for example because its service is not there. [Log formats](/reference/log-formats/#lines-of-policies) lists every field.

### Read what the agent did

The agent writes into the log of its own container:

```json
{"time":"2026-12-28T06:46:49.032144553Z","level":"info","message":"the agent runs","version":"dev","gateway":"main","environment":"prod","listen":"[::]:8081"}
{"time":"2026-12-28T06:46:49.133594803Z","level":"warning","message":"the value at \"sales/orders/returns-app\" is missing","code":"AGENT_CREDENTIAL_MISSING","credential":"sales.orders.returns-app"}
{"time":"2026-12-28T06:46:50.214365637Z","level":"info","message":"the agent has applied the bundle","digest":"sha256:e0c038ac73c873994826a89fa2bfbd983a07ae0a6dab10954f76870d4778fe78","revision":"71ee59d769f88422a89cc2ac8b9af7affe3a7d2d","slice":"0"}
{"time":"2026-12-28T06:46:54.048666083Z","level":"error","message":"the bundle has no signature; it needs one from pipeline for sha256:237c6a1e9492dd45a5d158e0fb43fbe7437852fcb562d724c1d4159853f89234","code":"AGENT_SIGNATURE","digest":"sha256:237c6a1e9492dd45a5d158e0fb43fbe7437852fcb562d724c1d4159853f89234"}
{"time":"2026-12-28T06:46:56.114379667Z","level":"info","message":"the agent has applied the bundle","digest":"sha256:237c6a1e9492dd45a5d158e0fb43fbe7437852fcb562d724c1d4159853f89234","revision":"8315e6013e175ad2f132e96036c191ce57b542ae","slice":"0"}
```

Every line with the level `warning` or `error` has a `code`. The [reference](/reference/agent/#status-codes) says what each one means. `digest` and `revision` name the bundle, and `credential` the secret that is concerned, never its value. [Log formats](/reference/log-formats/#lines-of-the-agent) lists every field.

{{% /steps %}}

## Check that it works

Send a request with a wrong secret to an API with [`spg-client-contract`](/policies/spg-client-contract/):

```sh
curl -u orders-app:wrong https://invoices.example.com/
```

Look for the ID in the answer. You find the line of the policy at once. The line of `spg-access-log` can take a second, because Envoy collects these lines before it writes them.

## Related pages

{{< next-steps "reference/log-formats" "docs/guides/operations/troubleshooting" "docs/guides/operations/status-and-health" "reference/agent" >}}
