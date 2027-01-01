---
title: "Build a policy without the SDK"
description: "Keep the contract in any language, without the helpers."
weight: 7
---

Keep the contract of a custom policy with code of your own, in any language. The gateway knows the definition and the contract, not the SDK. Here two policies in Go import no package of Symplegate. `response-stamp` is a Wasm module that sets the response header `x-demo-stamp`. `request-tag` is a local service that adds the request header `x-demo-tag` for the backend. Both change headers, which the packages of the SDK do not cover. At the end both pass their tests and write the same lines as a policy on the SDK.

## What you need

- The page [Custom policy contract](/reference/custom-policy-contract/). The whole contract stands there. This page takes you through it, step by step.
- For a Wasm module, a proxy-wasm SDK for your language. `response-stamp` uses the one for Go.
- For a service, a gRPC server and the types of Envoy's `ext_proc` protocol. `request-tag` uses grpc-go and go-control-plane.

## Steps

{{% steps %}}

### Read the document and write the lines

Both policies keep the document and the log lines in a file `log.go`, and the two files are the same:

{{< example "policies/response-stamp/log.go" >}}

- **The document** holds the settings of one instance in `config`, and in `context` where it runs. Read the fields that you need. Ignore those that you do not know, because spg can be newer than your policy. [The document](/reference/custom-policy-contract/#the-document) lists the fields.
- **One line for each message** that the policy handles, with every fixed field. [Lines of policies](/reference/log-formats/#lines-of-policies) lists them. A line holds no header, query or body, at any level.
- **The IDs of the request** go into the line only if they have the form of an ID. `correlationId` takes `x-correlation-id` only if it has the form of an ID, and the request ID otherwise. `traceId` comes only from a valid `traceparent`.
- **`context.logLevel`** of the instance decides which lines go out.
- **A failure** gives a line `failed` with its effect. The client gets `503 policy_unavailable`, unless the definition of a service says `onFailure: allow`.

### Write the Wasm module

{{< example "policies/response-stamp/main.go" >}}

A module does all of this itself:

- **It reads the document** from its plugin configuration. It refuses a document that it cannot use. The module then does not start, and the gateway keeps the routes that it has.
- **It acts only in the directions of `context.directions`.** The gateway calls a module in both directions, also in one where the instance does not act. `response-stamp` acts on the response and refuses a document with other directions.
- **It keeps the IDs of the request** for the line of the response. Envoy no longer has them when the response comes.
- **It answers a rejection with its status, and with its code as the body.** The gateway writes the answer around the code. `response-stamp` rejects nothing, but answers its own failure this way, with `503 policy_unavailable`.
- **It catches its own crashes,** and logs only the type of the error, because its text could hold a value of the message.
- **It writes its lines to the log of Envoy,** with the digest of the module as `runtime`. Envoy drops what lies below its own level, `info` by default. So a line at `debug` goes out as `info`, and the field `level` is what counts.

Build the module for WebAssembly:

{{< example "policies/response-stamp/build.sh" >}}

`-buildmode=c-shared` makes a module that Envoy can call. [Publish a Wasm module](/docs/guides/custom-policies/publish-wasm/) pushes it to a registry.

### Write the service

{{< example "policies/request-tag/policy.go" >}}

A service does all of this itself:

- **It reads the document** from the gRPC metadata `x-spg-config` of every call. It ends a call whose document it cannot use with an error.
- **It holds its answer to the headers until the verdict.** `request-tag` needs only the headers, so its answer to them is the verdict. A service that reads the body answers the headers only after it has checked the body. So the backend gets nothing of a request that the service rejects.
- **It keeps the time limit and its memory.** For a service that reads no body, the gateway waits at most the `timeout` of the definition. A service that reads bodies enforces `context.timeoutMs` itself, and keeps the bodies that it collects within `SPG_PROC_MEMORY_LIMIT`.
- **It never ends a call with OK before its last answer.** The gateway would let the request pass unchecked. `request-tag` ends a call with an error, or after the gateway has ended it. The text of the error is fixed, so it holds no value of the request.
- **It writes its lines to standard output.**
- **It keeps to its capabilities.** The gateway drops changes to headers without `modifies-headers`. It cannot enforce `modifies-body`, so a service without it returns every body unchanged. A service never answers with `StreamedImmediateResponse`.

[Rules for a service](/reference/custom-policy-contract/#rules-for-a-service) lists what else the gateway expects.

### Run the service in the pod

{{< example "policies/request-tag/main.go" >}}

A local service also keeps the rules of [the pod](/reference/custom-policy-contract/#the-pod):

- **The socket.** It removes an old socket first, and listens on `/var/run/spg/proc/<service>.sock`, with the name from `SPG_PROC_SERVICE`. It gives the socket the mode 0660, so that Envoy, a user of the same group, can connect.
- **The endpoints.** It answers `/ready`, `/healthz` and `/metrics` at the address in `SPG_PROC_LISTEN`. `request-tag` counts in `/metrics` the lines that it had to drop.
- **The stop.** On `SIGTERM` it takes no new calls and stops within 10 seconds. `request-tag` cuts the calls that still run after 9 seconds, and keeps the last second for its lines.
- **A silent connection does not hold up the stop.** gRPC waits for a connection that has not begun, by default for up to two minutes. `request-tag` gives a new connection 3 seconds to begin.
- **The health check.** With the argument `--probe`, the program asks the service in the same container for `/ready`. The image names this call as its health check, which Docker Compose needs:

{{< example "policies/request-tag/Dockerfile" >}}

### Run the service outside the pods

Outside the pods, a service listens for HTTP/2 on an address, with or without TLS, in place of the socket. It keeps two more rules:

- **Accept an HTTP/2 ping every 5 seconds,** also while no call is open. If nothing has arrived on a connection for 10 seconds, the gateway pings before its next call, and gives the connection up after 5 seconds without an answer. A gRPC server with default settings accepts a ping every 5 minutes, and closes the connection at the third that comes too early, with every call on it. With grpc-go, set `MinTime` of `keepalive.EnforcementPolicy` below 5 seconds, and `PermitWithoutStream` to `true`. The package `extproc` takes 2.5 seconds, so that a ping that comes a moment early does not count.
- **End each connection after about 5 minutes.** Tell the gateway to open a new one, and close the old one once its calls have ended, without cutting one. A Kubernetes Service picks a pod for each connection, so new replicas get calls only over new connections. With grpc-go, set `MaxConnectionAge` of `keepalive.ServerParameters` to 5 minutes. grpc-go adds up to a tenth either way, so that the connections do not all end at once.

### Test the policy

Each example tests its code in `main_test.go`. The tests put a marker into a message and check that no line holds it. `test.sh` runs them:

{{< example "policies/response-stamp/test.sh" >}}

`response-stamp` runs in the emulator of the proxy-wasm SDK, and `request-tag` calls its service as the gateway does. The emulator runs the Go code, not the built module, so try the module in a gateway as well.

{{% /steps %}}

## Check that it works

A platform team reviews a policy without the SDK by its lines from a run. In a gateway, both policies wrote a line for the same request:

{{< tabs >}}
{{< tab name="response-stamp" >}}{{< example "external-policies/trial/lines/response-stamp.json" >}}{{< /tab >}}
{{< tab name="request-tag" >}}{{< example "external-policies/trial/lines/request-tag.json" >}}{{< /tab >}}
{{< /tabs >}}

The trial checked that the backend got `x-demo-tag`. The answer carries `x-demo-stamp`:

{{< example "external-policies/trial/answers/passes.http" >}}

## Related pages

{{< next-steps "reference/custom-policy-contract" "docs/guides/custom-policies/logging" "reference/sdk" "docs/guides/custom-policies/choose" >}}
