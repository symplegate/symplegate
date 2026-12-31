---
title: "Offer plans and limit traffic"
description: "Define service levels for clients and limits for the API."
weight: 5
---

Offer plans with a rate limit for each client, and set a limit for the whole API. When you are done, the gateway answers each request above a limit with `429 rate_limited`.

## What you need

- An API in your `group.yaml`, such as `invoices` of the group `billing`. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/).
- The definitions of [`gwr-rate-limit`](/policies/gwr-rate-limit/) and [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/) on the platform. The platform team imports them from the [policy catalog](/docs/guides/platform/policy-catalog/).
- The policy [`gwr-client-contract`](/policies/gwr-client-contract/) on every route of the API. It identifies the calling client and the plan of its contract. On these pages, a platform binding requires it for every API.
- A contract for your API, such as that of `orders-app` with the plan `gold`. See [Approve and manage access](/docs/guides/api-teams/approve-access/).
- gwr on your machine. See [Install gwr](/docs/get-started/install/).

## Steps

{{% steps %}}

### Define the plans

List the plans of your API under `plans`, each with its rate limit under `rateLimit`. The file also holds the policies of the next steps:

{{< example "plans-and-rate-limits/groups/billing/group.yaml" >}}

`rateLimit` takes the settings of `gwr-rate-limit`:

- `requests`: the number of requests that each client with the plan may send per period. Here `basic` allows 10 per second and `gold` 100.
- `per`: the period, in whole seconds, minutes or hours, such as `1s`, `5m` or `1h`.
- `burst`: the number of requests that may pass at once after a pause. Without it, the value of `requests`.

How the gateway counts:

- It spreads the requests of a period evenly. With 2 requests per minute, a client gets one more every 30 seconds.
- Each replica of the gateway counts on its own. With two replicas, a client with `gold` can send up to 200 requests per second.
- The counters of your group start again whenever the gateway gets changed routes for the group, for example for a new contract. For limits per second or minute this does not matter.

gwr checks each `rateLimit` against the definition of `gwr-rate-limit` with the highest version. A value that it does not accept gives `PLAN_RATE_LIMIT`. Without the definition, plans give `PLAN_NO_DEFINITION`.

To give a plan other values in one environment, such as `prod`, see [Set values per environment](/docs/guides/api-teams/environment-values/).

### Apply the plans

A plan limits its clients only on routes that run `gwr-contract-rate-limit`. On every other route, the clients of the plan have no limit of their own. gwr validate warns about such a route with [`RESOLVE_PLANS_UNENFORCED`](/reference/findings/#RESOLVE_PLANS_UNENFORCED).

Add the policy under `policies` of the API, as in the file above. It then runs on every route of the API. A client's requests on all these routes count against one limit. A route that then names the policy in its `drop` has no limit per client, and gwr validate does not warn about it.

`gwr-contract-rate-limit` needs `gwr-client-contract` in front of it, because that policy identifies the client. Without it, gwr validate reports `RESOLVE_DEPENDENCY`.

The platform team can require `gwr-contract-rate-limit` for every API with a [binding](/docs/guides/platform/require-and-forbid/). You then need no entry of your own. A route cannot drop the policy then. That takes an [exemption](/docs/guides/platform/exemptions/).

### Give one client a limit of its own

Add `overrides` to the contract of the client. Each key replaces the value of the plan for this client:

{{< example "plans-and-rate-limits/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

`orders-app` may now send 250 requests per second. `per` stays `1s`, as in `gold`.

- A key can also lower a value, or set `burst`, which the plan leaves out.
- The keys hold in every environment of the contract, also where `group.<env>.yaml` changes the plan.
- A key other than `requests`, `per` and `burst` gives `CONTRACT_OVERRIDE`.

### Limit the whole API

Add `gwr-rate-limit` under `policies` of the API, with its settings under `config`, as in the file above. It counts the requests of all clients together. Here each replica of the gateway lets at most 1000 requests per second through to the API, whatever the plans allow.

- A route with its own `gwr-rate-limit` and other values counts on its own. Its requests do not count towards the limit of the API.
- If a platform binding already sets `gwr-rate-limit`, your entry can lower the `requests` and `burst` that it sets, but not change its `per`. gwr validate reports anything else as `RESOLVE_LOOSENED` or `RESOLVE_LOCKED`.

### Validate

{{< output "plans-and-rate-limits/validate" >}}

gwr checks every plan, and the limit of every contract with its `overrides`, in each environment. See [Fix validation findings](/docs/guides/api-teams/fix-findings/).

{{% /steps %}}

## Check that it works

gwr explain lists the policies of each route. On `route default`, `gwr-contract-rate-limit` runs after `gwr-client-contract`, and `gwr-rate-limit` after both. The text names the plan of each contract, but no limit. `--format json` prints the limit of each contract under `rateLimit`: its plan, with the `overrides` in place. For `orders-app` that is 250 requests per second:

{{< tabs >}}
{{< tab name="Text" >}}{{< output "plans-and-rate-limits/explain" >}}{{< /tab >}}
{{< tab name="JSON" >}}{{< output "plans-and-rate-limits/explain-json" >}}{{< /tab >}}
{{< /tabs >}}

`--now` sets the [reference date](/docs/overview/terms/#reference-date).

On a running gateway, send more requests than a plan allows. Here `gold` allowed only 2 requests per minute, and `orders-app` sent a third one within the minute:

```sh
curl -i https://invoices.example.com/invoices \
  -H 'x-client-id: orders-app' \
  -H 'x-client-secret: orders-secret-1'
```

```http
HTTP/1.1 429 Too Many Requests
retry-after: 29
content-length: 88
content-type: application/problem+json
date: Tue, 29 Dec 2026 12:36:36 GMT

{"code":"rate_limited","requestId":"fa13a22d-f166-4191-ac55-d7592856d69a","status":429}
```

The request does not reach the backend. [`retry-after`](/reference/error-responses/#retry-after) gives the seconds until the client may send its next request. No header tells the client how many requests remain. With `overrides: { requests: 5 }` in the contract, the third request got through, and the sixth got `429` with `retry-after: 9`.

The limit of `gwr-rate-limit` gives the same answer. Its `retry-after` is `per` divided by `requests`, rounded up: `30` for 2 requests per minute.

If the API runs [`gwr-access-log`](/policies/gwr-access-log/), the line of such a request has the status `429` and the [details](/reference/log-formats/#details) `local_rate_limited`, for both limits:

```json
{"api":"billing:invoices","clientId":"orders-app","clientIp":"127.0.0.1","details":"local_rate_limited","durationMs":0,"environment":"test","event":"access","gateway":"main","group":"billing","level":"info","method":"GET","path":"/invoices","requestId":"fa13a22d-f166-4191-ac55-d7592856d69a","route":"billing:invoices default","status":429,"time":"2026-12-29T12:36:36.033Z"}
```

## Related pages

{{< next-steps "docs/concepts/contracts-and-plans" "docs/guides/api-teams/approve-access" "docs/guides/api-teams/environment-values" >}}
