---
title: "Define routes"
description: "Give paths and methods settings of their own."
weight: 2
---

Give parts of your API policies of their own. When you are done, `POST /invoices` and `/invoices/exports` have lower rate limits than the rest of the API, `GET /health` needs no token, and every other request takes the default route.

## What you need

- An API in your `group.yaml`, such as `invoices` of the group `billing`. See [Publish an API](/docs/guides/api-teams/publish-an-api/).
- The definitions of the policies that your routes use, here [`spg-jwt`](/policies/spg-jwt/) and [`spg-rate-limit`](/policies/spg-rate-limit/). The platform team imports them from the [policy catalog](/docs/guides/platform/policy-catalog/).
- spg on your machine. See [Install spg](/docs/get-started/install/).

## Steps

The API `invoices` checks a token with `spg-jwt` and lets 100 requests per second through with `spg-rate-limit`. Its three routes change this for some requests:

{{< example "routes/groups/billing/group.yaml" >}}

{{% steps %}}

### Name the path

Each item of `routes` is a route. Its `path` is a prefix: `/invoices` takes `/invoices` and `/invoices/7`, but not `/invoicesx`. Letter case counts, so `/Invoices` does not match it.

- A path starts with `/` and has at most 200 characters. Between the slashes it holds only letters, digits and `- . _ ~`.
- A path other than `/` does not end with `/`. No path holds a segment `.` or `..`, nor `//`. Wildcards and templates such as `{id}` do not work: `/invoices` already covers `/invoices/7`.
- spg reports any other form as [`API_ROUTE_PATH`](/reference/findings/#API_ROUTE_PATH), and a path without `/` in front as [`SCHEMA`](/reference/findings/#SCHEMA). The gateway could never match such a path, or a client could avoid the policies of the route.

The gateway cleans up the path of a request before it chooses the route. `//invoices` and `/x/../invoices` take the route `/invoices`. So does `/invoices;v=1`, because the gateway ignores `;` and what follows in each segment.

### Choose the methods

`methods` limits a route to some methods, such as `[POST]`. Without it, the route takes every method. A request with a method that the route does not list takes another route.

Two routes may have the same path if they share no method, such as `/invoices` with `[GET]` and `/invoices` with `[POST]`. A route without `methods` shares every method. spg reports an overlap as [`API_ROUTE_DUPLICATE`](/reference/findings/#API_ROUTE_DUPLICATE).

A browser asks with an `OPTIONS` request, a preflight, before it calls an API from another origin. If the API uses [`spg-cors`](/policies/spg-cors/), the preflight takes the route of the method that it asks for.

### Give a route policies of its own

A route runs the policies of the bindings and of its API, and the entries under its own `policies`. If the API has the policy already, the entry of the route tightens it there. Here `POST /invoices` lets 10 requests per second through, and `/invoices/exports` 1.

- A route may only tighten. A higher limit than that of the API is [`RESOLVE_LOOSENED`](/reference/findings/#RESOLVE_LOOSENED).
- A route whose limit differs from that of its API counts its requests on its own. They do not count towards the 100 of the API.
- An entry for a policy that the API lacks adds it to this route only.
- Routes inherit nothing from each other. `/invoices/exports` lies below `/invoices`, but it gets only the entries of the API and its own.

### Leave out a policy

`drop` lists policies of the API that a route leaves out. `GET /health` drops `spg-jwt`, so the load balancer can check the health of the backend without a token.

- `drop` names a policy by the name of its definition, such as `spg-jwt`, or by the `id` of its entry. spg reports a name that neither the API nor a binding has as [`RESOLVE_DROP_UNKNOWN`](/reference/findings/#RESOLVE_DROP_UNKNOWN).
- A route can drop only what its API sets. If a binding requires the policy, it stays, and spg reports [`RESOLVE_DROP_REQUIRED`](/reference/findings/#RESOLVE_DROP_REQUIRED). To leave such a policy out, the team that set the binding [grants an exemption](/docs/guides/platform/exemptions/).
- To loosen a policy of the API on one route, drop it there and add your own entry, such as a higher limit.
- A new route gets every policy of its API. If you forget a `drop`, the route stays protected.

`group.<env>.yaml` can replace the routes in one environment. It keeps their number and the `drop` of each. See [Set values per environment](/docs/guides/api-teams/environment-values/).

### See which route a request takes

Of the routes whose path and method match a request, the gateway takes the one with the longest path. A request that matches no route takes the default route. The default route runs the policies of the bindings and of the API, and has none of its own.

Add a method and a path to spg explain. It shows the route that such a request takes:

{{< tabs >}}
{{< tab name="POST /invoices/7" >}}{{< output "routes/explain-post" >}}{{< /tab >}}
{{< tab name="POST /invoices/exports" >}}{{< output "routes/explain-exports" >}}{{< /tab >}}
{{< tab name="GET /invoices" >}}{{< output "routes/explain-get" >}}{{< /tab >}}
{{< /tabs >}}

- `POST /invoices/7` takes `POST /invoices`, because its path lies below `/invoices`.
- `POST /invoices/exports` takes `/invoices/exports`. `POST /invoices` matches as well, but its path is shorter.
- `GET /invoices` takes the default route, because `POST /invoices` does not list `GET`.

### Validate

{{< output "routes/validate" >}}

In another version of the file, the first route sets `requests: 200`, the second has the path `/invoices/exports/`, the third drops `spg-jtw`, and a fourth route `/invoices` lists `[GET, POST]`:

{{< output "routes/validate-mistakes" >}}

[Fix validation findings](/docs/guides/api-teams/fix-findings/) shows how to read them.

{{% /steps %}}

## Check that it works

Without a method and a path, spg explain lists every route, in the order in which the gateway compares them. The longest path comes first, the default route last:

{{< output "routes/explain" >}}

- `requests narrowed from api` says that a route lowered the limit of the API.
- `dropped spg-jwt ← route` says that `GET /health` leaves out `spg-jwt`.

On a running gateway, `GET /health` reaches the backend without a token. `GET /invoices` without a token gets `401` with the code [`token_invalid`](/reference/error-responses/#codes).

## Related pages

{{< next-steps "docs/guides/api-teams/explain-policies" "docs/guides/api-teams/protect-an-api" "docs/concepts/policies" "docs/concepts/request-flow" "reference/resources/group" >}}
