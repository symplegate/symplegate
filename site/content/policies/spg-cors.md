---
title: "spg-cors"
description: "Answers the cross-origin requests of browsers."
weight: 9
---

{{< policy-badges "spg-cors" >}}

`spg-cors` lets the pages of other origins call an API from a browser. A browser asks with a preflight, an `OPTIONS` request, whether a page may send a call. The gateway answers the preflight itself. To the answers for a page of an origin in `allowOrigins`, it adds the CORS headers that let the page read them.

{{< policy-summary "spg-cors" >}}

## Example

The group binding `browser-pages` lets the pages of two origins call the APIs of `billing`, without cookies. The API `invoices` allows only one of them. It sets the methods and headers that its page needs, and how long the browser may keep the answer to a preflight:

{{< example "policy-spg-cors/groups/billing/group.yaml" >}}

spg explain shows the chain of `PUT /invoices`. `spg-cors` runs in `pre-auth`, before [`spg-jwt`](/policies/spg-jwt/) asks for a token:

{{< output "policy-spg-cors/explain" >}}

A preflight that asks for `PUT /invoices` takes this chain too. The gateway answers it before `spg-jwt` runs, so a preflight needs no token. spg explain shows no preflight of its own: `OPTIONS` there means a request without the header `access-control-request-method`.

## Settings

{{% settings "spg-cors" %}}

Write an origin as browsers send it: in lower case, without a path and without the default port of its scheme. `https://*.example.com` allows `https://shop.example.com`, but neither `https://example.com` nor `https://a.shop.example.com`. `null` is not allowed, because every sandboxed page has this origin. spg validate reports an origin of another form as `RESOLVE_CONFIG`. It reports a `*` next to `allowCredentials: true` the same way.

The gateway does not send a list that you leave out. A page reads the [lifecycle headers](/reference/error-responses/#lifecycle-headers) of an API only if `exposeHeaders` names `deprecation`, `sunset` and `link`.

## Behaviour

- A preflight is an `OPTIONS` request with the headers `origin` and `access-control-request-method`. The gateway answers it, and the backend never gets it.
- A route with `methods: [OPTIONS]` gets only the `OPTIONS` requests that are no preflight. Its policies do not apply to a preflight.
- An `OPTIONS` request without these headers runs the whole chain of its route, like any other request.
- A page of an allowed origin can also read the `401` of [`spg-client-contract`](/policies/spg-client-contract/), which runs after `spg-cors`.
- The gateway removes `access-control-allow-origin`, `access-control-allow-credentials` and `access-control-expose-headers` from the answers of the backend. So the backend cannot allow more than the policy.
- Every answer of the route gets `vary: origin`, so that a cache does not mix the answers for different origins. The answer to a preflight has none. An [`spg-header-mutation`](/policies/spg-header-mutation/) that sets or removes `vary` on the response replaces this value too. `append` keeps it.
- A preflight for a route without `spg-cors`, such as one that drops it, goes to the backend, with the policies of that route.
- `spg-cors` does not change the [SOAP fault](/reference/error-responses/#errors-of-the-backend) that [`spg-soap-fault`](/policies/spg-soap-fault/) puts in place of an error of the backend.
- In the [access log](/reference/log-formats/#access-line), the route of a preflight ends in `preflight`.
- A route runs one instance of `spg-cors`. A second one, such as an entry with an `id` of its own, is [`RENDER_CONFLICT`](/reference/findings/#RENDER_CONFLICT). Otherwise the answers would allow what either instance allows, and a team could lift the rule of a binding. To tighten the policy of a binding, list `spg-cors` once, without an `id`.
- `spg-cors` must run in both directions. If the `directions` of its entries leave it only one, spg validate reports [`RENDER_ORDER`](/reference/findings/#RENDER_ORDER).

## Answers a caller can get

`spg-cors` sends no error answer. It answers a preflight from an origin in `allowOrigins` with `200` and the CORS headers. A preflight from any other origin gets an answer without `access-control-allow-origin`, and the browser reports a CORS error. Neither answer has a code.

[Gateway error responses](/reference/error-responses/) shows the answers of the other policies.

## How settings of several levels merge

The four lists have `x-merge: intersect`, and `maxAge` and `allowCredentials` have `x-merge: min`. A lower level can only allow less: fewer origins, methods and headers, a shorter `maxAge`, and `false` where a higher level has `true`.

Merging compares origins as text. If a higher level sets `*` or `https://*.example.com`, a lower level cannot narrow it to `https://app.example.com`. spg validate reports this as `RESOLVE_LOOSENED`.

In the example, the binding sets two origins, and the API keeps one. The binding also sets `allowCredentials: false`, so the APIs of `billing` cannot change it to `true`. The default would not do that: a level may set any value for a setting that no higher level sets. For the same reason, the API sets `allowMethods` and the other lists as it needs them.

If `invoices` adds an origin and allows cookies, spg validate reports both:

{{< change "policy-spg-cors/validate-widened/groups/billing/group.yaml" >}}

{{< output "policy-spg-cors/validate-widened" >}}

## Versions

{{< versions "spg-cors" >}}
