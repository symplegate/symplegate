---
title: "gwr-access-log"
description: "Writes one log line per request, with selected headers."
weight: 11
---

{{< policy-badges "gwr-access-log" >}}

`gwr-access-log` writes one line in JSON for every request of a route, once the answer is sent. The line can hold request headers that you list. Without the policy, the requests of a route leave no such line.

{{< policy-summary "gwr-access-log" >}}

## Example

A platform binding requires the line for every API. It lists the headers that a line may hold:

{{< example "policy-gwr-access-log/platform/policy-bindings/access-log.yaml" >}}

The API `invoices` switches the headers on and keeps only `x-correlation-id`. The route `GET /health` switches them off again:

{{< example "policy-gwr-access-log/groups/billing/group.yaml" >}}

A request to `GET /invoices` takes the default route. gwr explain shows that the API narrowed the list of the platform binding:

{{< output "policy-gwr-access-log/explain" >}}

On `GET /health`, the route narrowed `includeHeaders` of the API. Its line has no headers:

{{< output "policy-gwr-access-log/explain-health" >}}

[Log formats](/reference/log-formats/#access-line) shows such a line with every field.

## Settings

{{% settings "gwr-access-log" %}}

The line holds headers only with both settings: `headers` names them, and `includeHeaders: true` switches them on. Either one alone gives a line without headers.

A name in `headers` has at most 64 characters from `a-z`, `0-9`, `-` and `_`. gwr validate reports any other name, and one that the description rules out, as `RESOLVE_CONFIG`. It treats `api_key` and `apikey` like `api-key`.

A binding that forbids the capability `logs-headers` forbids `includeHeaders: true`, not the line.

## Behaviour

- Envoy writes the line to the standard output of the container `envoy`. It collects the lines and writes them at least once a second.
- Every request of the route gets a line, also one that a policy rejects. Where the policy stands in the chain does not matter.
- A CORS preflight gets a line with the headers of its route.
- A request that never reaches a group gets no line: one for an unknown host, one that gets `410` because its API is past its sunset, one that the gateway refuses before it knows the API, and one that Envoy cannot read.
- The lines of the policies built as a Wasm module or a [service](/docs/guides/custom-policies/choose/#service) do not depend on `gwr-access-log`, and neither does [`policy_failed`](/reference/log-formats/#when-a-policy-cannot-run).
- The line shows the value of a header at the end of the request, after other policies changed it, cut to 256 bytes.
- A gRPC request that the gateway rejects has the status `200` in the line. Only `details` shows the error.
- The client and the backend see no difference. The policy changes neither the request nor the answer.
- A route that starts to log a list of headers that no route of its group logged before gets lines without these headers at first. They appear once the gateway runs the whole new bundle.
- A route runs one instance of the policy. A second one, with an `id` of its own, is [`RENDER_CONFLICT`](/reference/findings/#RENDER_CONFLICT), because both set the line of the route.

## Answers a caller can get

`gwr-access-log` sends no answer of its own. [Gateway error responses](/reference/error-responses/) shows the answers of the gateway, and [Details](/reference/log-formats/#details) the reason that the line gives for each.

## How settings of several levels merge

`includeHeaders` has `x-merge: min`, and `false` counts as less than `true`. A lower level can switch the headers off, but it cannot switch them on once a higher level has set `false`. A higher level that leaves `includeHeaders` unset lets a lower level switch it on, as the API `invoices` does.

`headers` has `x-merge: intersect`. A lower level can keep some of the headers that a higher level lists, but add none. So the list of the platform binding is the most that a line can hold. An API that adds `accept` fails:

{{< change "policy-gwr-access-log/validate-loosened/groups/billing/group.yaml" >}}

{{< output "policy-gwr-access-log/validate-loosened" >}}

A route that needs a header that its API does not list drops the API's entry and lists its own. In this example, that fails: a binding requires the policy, and a route cannot drop a required policy.

## Versions

{{< versions "gwr-access-log" >}}
