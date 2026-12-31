---
title: "Set CORS and headers"
description: "Allow browsers to call the API and control which headers pass."
weight: 6
---

Let the pages of a web app call your API from a browser, and change the headers of requests and answers. When you are done, the pages of `https://app.example.com` can call `invoices.example.com`, and the gateway removes and sets the headers that you name, on the way to the backend and back.

## What you need

- An API in your `group.yaml`, such as `invoices` of the group `billing`. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/).
- The definitions of [`gwr-cors`](/policies/gwr-cors/) and [`gwr-header-mutation`](/policies/gwr-header-mutation/) on the platform, and here of [`gwr-jwt`](/policies/gwr-jwt/). The platform team imports them from the [policy catalog](/docs/guides/platform/policy-catalog/).
- The origin of the web app, such as `https://app.example.com`.
- gwr on your machine. See [Install gwr](/docs/get-started/install/).

## Steps

{{% steps %}}

### Allow a browser app

A browser lets a page read the answers of an API on another origin only if the API allows the origin of the page. Add `gwr-cors` under `policies` of the API. The file also holds the policies of the next steps:

{{< example "cors-and-headers/groups/billing/group.yaml" >}}

A browser asks first with a preflight, an `OPTIONS` request, whether the page may send its call. The gateway answers it itself, and the backend never gets it.

The [settings](/policies/gwr-cors/#settings) of `gwr-cors`:

- `allowOrigins` lists the origins whose pages may call the API. Write an origin as the browser sends it: in lower case, without a path and without the default port of its scheme.
- `allowMethods` lists the methods besides `GET`, `HEAD` and `POST`, which browsers always allow.
- `allowHeaders` lists the headers that the page may set. Here the page puts its token into `Authorization` and names the type of its body in `Content-Type`.
- `maxAge` says how long the browser may keep the answer to a preflight, here 10 minutes.
- `allowCredentials` says whether a page may send requests with cookies and read the answers. It is `false` by default. With `true`, no list may hold `*`.

`gwr-cors` runs in the [phase](/docs/overview/terms/#phase) `pre-auth`, before `gwr-jwt` asks for a token, so a preflight needs no token.

A route runs one instance of `gwr-cors`. A second entry, such as one with an `id` of its own, is [`RENDER_CONFLICT`](/reference/findings/#RENDER_CONFLICT). If a binding of your platform requires `gwr-cors`, tighten its settings in one entry without an `id`.

### Expose a response header

`exposeHeaders` names the headers of an answer that a page may read, here `X-Total-Count`, which the backend sends.

- A page reads the [lifecycle headers](/reference/error-responses/#lifecycle-headers) `deprecation`, `sunset` and `link` only if `exposeHeaders` names them too.
- The gateway removes `access-control-allow-origin`, `access-control-allow-credentials` and `access-control-expose-headers` from the answers of the backend. So the backend cannot allow more than `gwr-cors`.

### Change the headers of requests

The [`request`](/policies/gwr-header-mutation/#config-request) of `gwr-header-mutation` changes each request before the backend gets it:

- `remove` takes `x-debug` out, so no client can switch on the debug output of the backend.
- `set` gives every request `x-tenant: billing`. If the request already has the header, `set` replaces its values.
- `append` adds a value behind those that the header has.

The gateway removes first, then sets, then appends. Write each name in lower case. Some names are not allowed, such as `host` and `content-length`. The [policy page](/policies/gwr-header-mutation/#settings) lists them.

The policy runs in `pre-upstream`, the last phase before the backend. The policies of earlier phases, such as `gwr-jwt`, see the headers before the change.

### Change the headers of answers

The [`response`](/policies/gwr-header-mutation/#config-response) of `gwr-header-mutation` changes each answer of the backend before the client gets it. It takes the same `remove`, `set` and `append`:

- `remove` takes `x-powered-by` out, so the answers do not name the software of the backend.
- `set` gives every answer `cache-control: no-store`.

On a route with `gwr-cors`, the gateway adds `vary: origin` to the answers, so that a cache does not mix the answers for different origins. Before you change `vary`, read the [behaviour](/policies/gwr-header-mutation/#behaviour) of `gwr-header-mutation`.

### Validate

{{< output "cors-and-headers/validate" >}}

gwr validate checks the settings of each policy. Here `maxAge` is a number of seconds instead of a duration such as `10m`, and `remove` names one header instead of a list:

{{< change "cors-and-headers/validate-mistakes/groups/billing/group.yaml" >}}

{{< output "cors-and-headers/validate-mistakes" >}}

An origin of another form, such as one with `/` at the end, and a header name in upper case in `gwr-header-mutation` give [`RESOLVE_CONFIG`](/reference/findings/#RESOLVE_CONFIG).

See [Fix validation findings](/docs/guides/api-teams/fix-findings/).

{{% /steps %}}

## Check that it works

gwr explain shows the chains of the API:

{{< output "cors-and-headers/explain" >}}

`--now` sets the [reference date](/docs/overview/terms/#reference-date).

- On the request, `gwr-cors` runs first and `gwr-header-mutation` last.
- On the response, `gwr-header-mutation` runs first and `gwr-cors` last.
- A preflight takes the chain of the method that it asks for. gwr explain shows no preflight of its own.

On a running gateway, a preflight from an origin in `allowOrigins` gets `200` with the CORS headers. A preflight from any other origin gets an answer without `access-control-allow-origin`, and the browser reports a CORS error. Neither answer has a [code](/reference/error-responses/#codes).

## Related pages

{{< next-steps "policies/gwr-cors" "policies/gwr-header-mutation" "docs/guides/api-teams/protect-an-api" "reference/error-responses" >}}
