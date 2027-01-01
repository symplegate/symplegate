---
title: "spg-size-limit"
description: "Rejects requests whose body is too large."
weight: 6
---

{{< policy-badges "spg-size-limit" >}}

`spg-size-limit` rejects a request whose body is larger than `maxRequestBytes`. The gateway collects the body and passes the request on only when it is complete. Without the policy, a route passes bodies of any size on as they arrive, unless a policy reads them.

{{< policy-summary "spg-size-limit" >}}

## Example

A platform binding sets a limit of 10 MiB for every API:

{{< example "policy-spg-size-limit/platform/policy-bindings/size-limit.yaml" >}}

The API `invoices` lowers the limit to 64 KiB on the route `POST /invoices`. The route `POST /imports` keeps the limit of the platform:

{{< example "policy-spg-size-limit/groups/billing/group.yaml" >}}

spg explain shows where the limit of each route comes from:

{{< output "policy-spg-size-limit/explain" >}}

{{< output "policy-spg-size-limit/explain-imports" >}}

## Settings

{{% settings "spg-size-limit" %}}

## Behaviour

- The gateway holds up to `maxRequestBytes` in memory for each running upload. With a policy behind the limit that reads the body, it holds about three times as much.
- A larger body gets `413`, with `Content-Length` and with a chunked body. The backend gets nothing of it.
- The policy gives a request with a chunked body a `Content-Length`.
- A policy that runs as a [service](/docs/guides/custom-policies/choose/#service) and reads the body stops at the same size. On a route without `spg-size-limit`, it stops at 1 MiB.
- A [local service](/docs/overview/terms/#local-service) holds bodies of up to a quarter of its memory at the same time. If the limit of a route is larger, spg validate reports [`RENDER_SERVICE_BUDGET`](/reference/findings/#RENDER_SERVICE_BUDGET).
- A [service outside the pods](/docs/overview/terms/#service-outside-the-pods) built on the package `extproc` also holds up to a quarter of its memory. spg does not know its memory and reports nothing. A body larger than that gets `503` and `policy_unavailable`, or passes unchecked with `onFailure: allow`.
- The line of [`spg-access-log`](/policies/spg-access-log/) for a rejected request has the [details](/reference/log-formats/#details) `request_payload_too_large`.

## Answers a caller can get

| Status | Code | When |
| --- | --- | --- |
| `413` | `request_too_large` | The body is larger than `maxRequestBytes`. |

[Gateway error responses](/reference/error-responses/) shows the form of the answer.

## How settings of several levels merge

`maxRequestBytes` has `x-merge: min`. A lower level can lower the limit that a higher level sets, but never raise it. Of two entries of one level, such as two platform bindings, the smaller limit counts. A route that asks for 50 MiB fails:

{{< change "policy-spg-size-limit/validate-raised/groups/billing/group.yaml" >}}

{{< output "policy-spg-size-limit/validate-raised" >}}

The definition allows at most 100 MiB. [Adapt a policy](/docs/guides/platform/policy-catalog/#adapt-a-policy) shows a copy with a lower maximum.

## Versions

{{< versions "spg-size-limit" >}}
