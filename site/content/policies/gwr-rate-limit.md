---
title: "gwr-rate-limit"
description: "Limits the requests per time for an API or a route."
weight: 4
---

{{< policy-badges "gwr-rate-limit" >}}

`gwr-rate-limit` limits the requests that an API or a route lets through per period, from all clients together. A request above the limit gets `429` and does not reach the backend. For a limit per client, the API offers plans, and [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/) applies them.

{{< policy-summary "gwr-rate-limit" >}}

## Example

A platform binding limits every API to 1000 requests per second:

{{< example "policy-gwr-rate-limit/platform/policy-bindings/rate-limit.yaml" >}}

The API `invoices` lowers the limit to 10 requests per second on the route `POST /invoices`. Every other request takes the default route and keeps the limit of the binding:

{{< example "policy-gwr-rate-limit/groups/billing/group.yaml" >}}

gwr explain shows where the limit of each route comes from:

{{< output "policy-gwr-rate-limit/explain" >}}

{{< output "policy-gwr-rate-limit/explain-default" >}}

## Settings

{{% settings "gwr-rate-limit" %}}

The gateway lets `requests` through per `per`, spread evenly over the period. With `requests: 2` and `per: 1m`, one more request may pass every 30 seconds. Requests that the clients leave unused build up to at most `burst`.

The `rateLimit` of a [plan](/docs/overview/terms/#plan) takes the same settings, for each client whose contract names the plan. [Offer plans and limit traffic](/docs/guides/api-teams/plans-and-rate-limits/) sets both kinds of limit on one API.

## Behaviour

- The limit of an API has one counter. Every route with the same values shares it, also one that lists the policy itself. `60s` and `1m` count as the same value.
- A route with other values, such as `POST /invoices` above, has a counter of its own. Its requests do not count towards that of the API.
- On one route, the entries of all levels merge into one limit. An entry with an `id` of its own adds a second limit with a counter of its own, also with the same values.
- With two replicas of the gateway, an API lets up to twice its limit through.
- The counters of a group start again whenever its routes change, for example for a new contract or another limit. For limits per second or minute this does not matter.
- The answer to a rejected request has the header [`retry-after`](/reference/error-responses/#retry-after). Its value is always `per` in seconds divided by `requests`, rounded up, at least 1. No header tells the client how many requests remain.
- The line of [`gwr-access-log`](/policies/gwr-access-log/) for a rejected request has the [details](/reference/log-formats/#details) `local_rate_limited`.

## Answers a caller can get

| Status | Code | When |
| --- | --- | --- |
| `429` | `rate_limited` | The clients together have sent more requests than the limit lets through. |

[Gateway error responses](/reference/error-responses/) shows the form of the answer.

## How settings of several levels merge

`requests` and `burst` have `x-merge: min`. A lower level can lower them, but never raise them. `per` has no `x-merge`. The first level that sets it locks it, and lower levels can only repeat it.

Each setting merges on its own. A route that sets only `requests: 10` keeps the `burst` of 1000 from the binding, so after a pause 1000 requests pass at once. That is why `POST /invoices` sets `burst` as well.

A route that asks for 600 requests per minute fails, although that is 10 per second:

{{< change "policy-gwr-rate-limit/validate-per/groups/billing/group.yaml" >}}

{{< output "policy-gwr-rate-limit/validate-per" >}}

Write the limit in the period that the binding sets.

## Versions

{{< versions "gwr-rate-limit" >}}
