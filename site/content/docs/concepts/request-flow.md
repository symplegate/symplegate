---
title: "How a request passes the gateway"
description: "What happens between the load balancer and your backend."
weight: 10
---

A request passes two listeners of Envoy on its way to the backend. The public listener finds the API by the host of the request. The listener of the API's group runs the policies of the route and sends the request on.

```mermaid
flowchart LR
  lb([load balancer]) --> ingress
  subgraph envoy [Envoy in a pod of the gateway]
    ingress["public listener spg---ingress<br/>finds the API by its host"]
    billing["listener billing<br/>runs the policies of the route"]
    orders["listener sales--orders<br/>runs the policies of the route"]
    ingress -->|invoices.example.com| billing
    ingress -->|orders.example.com| orders
  end
  billing --> invoices([backend of invoices])
  orders --> ordersbackend([backend of orders])
```

[spg render](/reference/cli/spg-render/) writes both kinds of listener, their routes and the connections to the backends. The answer takes the same way back.

## The public listener

The load balancer ends TLS and sends every request to one listener, `spg---ingress`, on the port in `listener.port` of the [gateway](/reference/resources/gateway/#spec-listener), 8080 by default. It takes HTTP/1.1 and HTTP/2. It runs no policy. It does this for every request:

- **It finds the API.** It has one virtual host per API, which takes only the host of the API. A port in `Host` does not count, so `invoices.example.com:443` finds `invoices`. A host that no API has gets `404 unknown_host`.
- **It decides the address of the client.** It takes the address from `X-Forwarded-For`, as `listener.trustedProxies` says. It hands the address on to the listener of the group in a header, and replaces what the client sent in that header. [`spg-ip-allow-list`](/policies/spg-ip-allow-list/#behaviour) explains which entry of `X-Forwarded-For` counts.
- **It gives the request an ID** of its own, also if the client sends `x-request-id`. The backend, the error answers and the log lines get this ID. See [Request ID](/reference/error-responses/#request-id).
- **It cleans the request.** It normalizes the path, so `/x/../invoices` and `//invoices` take the route `/invoices`. A path with `%2F` gets `400`. It removes the `x-forwarded-host` of the client. A client cannot set timeouts or retries of Envoy with headers that start with `x-envoy-`.
- **It limits the headers.** A request may have 100 headers with 60 KiB together, and they must arrive within 10 seconds. A connection that stays idle for an hour is closed.
- **It announces the end of an API.** For an API with `lifecycle`, it adds the headers `deprecation`, `sunset` and `link` to the answers of the backend and of the policies alike. After the last day of an API with `afterSunset: gone`, it answers `410 api_sunset` itself. No policy runs, and the backend gets nothing. See [Lifecycle headers](/reference/error-responses/#lifecycle-headers).

A malformed HTTP/2 request ends only its own stream. The requests of other clients on the same connection from the load balancer go on.

## The listener of a group

Each group with at least one API on the gateway has a listener of its own, named after its group path, such as `billing` or `sales--orders`. The public listener reaches it through an internal address of Envoy, the extension `envoy.bootstrap.internal_listener`. The listener has no port, so no other container of the pod can call it and pretend to be a client.

One listener per group keeps the groups apart:

- **A change touches one group.** When Envoy gets a new listener for one group, the requests and streams of the other groups go on.
- **A mistake stays in one group.** If Envoy refuses the routes of a group, it keeps their previous version. The other groups do not notice.

Each API is one virtual host in the routes of its group. Envoy takes the first route that matches, so spg puts the longest path first and the default route last.

- **A route path is a prefix of whole segments.** `/invoices` takes `/invoices` and `/invoices/7`, not `/invoicesx`. `methods` limits a route to some methods.
- **The default route** takes every request that matches no route, with every policy of the API.
- **Path parameters do not count** when Envoy chooses the route. `/invoices;v=1` takes the route `/invoices` with its policies. The backend gets the path as the client sent it.
- **A segment of nothing but parameters,** such as in `/;v=1/invoices`, gets `400 gateway_error`. Many backends read this path as `/invoices`, while Envoy would choose the default route, with other policies.
- **A preflight of a browser** takes the policies of the method that it asks for. For an API with [`spg-cors`](/policies/spg-cors/), every route has a copy for `OPTIONS` requests with the headers `origin` and `access-control-request-method`.

## Slots

The connection manager of Envoy, `envoy.filters.network.http_connection_manager`, runs one fixed list of filters for all requests of a listener. In Symplegate, each route has a [chain](/docs/overview/terms/#chain) of its own. The listener of a group bridges the two with slots:

```text
spg-path → slot-01 → slot-02 → … → slot-32 → router
```

- **A slot** is the filter `envoy.filters.http.filter_chain` of Envoy. It runs the filter that the route puts into it, or else that of the virtual host. A slot holds the filter of one policy, such as `envoy.filters.http.jwt_authn` for [`spg-jwt`](/policies/spg-jwt/). Each policy page names what carries the policy out.
- **The virtual host holds the chain of the default route.** A route sets only the slots in which its chain differs. It switches a slot off for a policy that it [drops](/docs/overview/terms/#drop). A route without settings of its own runs every policy of the API.
- **An empty slot passes the request on.** A group has 32 slots. If an API of the group needs more, the list grows to the next multiple of 8.
- **`spg-path`** keeps the path that the client sent, so that the access line shows it.
- **The router** sends the request to the backend.

Envoy runs the filters in this order on the request and in the reverse order on the response. spg puts the policies into the slots so that each direction runs its chain in the order of spg explain. If a policy cannot keep one place for both directions, spg gives it two filters, one for the request and one for the response. Only the filter of [`spg-cors`](/policies/spg-cors/) cannot be split. Two policies with this filter that run in the same order on the request and on the response give [`RENDER_ORDER`](/reference/findings/#RENDER_ORDER).

Before spg render writes the files, it works out from them which filters Envoy runs on each route. It compares them with the chain of the route. A difference is a bug in spg, and spg render writes nothing.

**Why slots.** A new policy, another limit or a new contract changes only the routes of one group, not its listener. Envoy takes the new routes without a restart, and running requests and long-lived streams go on. A changed listener would end the streams of its group after the drain time. A change of policies touches the listener only when the group needs more slots, or when an API logs a list of headers that no API of the group logged before.

## To the backend

After the last slot, the router sends the request to the backend of the API:

- **The path.** The router puts the path of `upstream` in front of the path of the request. With the upstream `https://backend.example.com/api/v1`, `/invoices/7` becomes `/api/v1/invoices/7`. The query stays as it is.
- **The host.** By default the backend gets the host of `upstream` in `Host`, and the host that the client sent in `x-forwarded-host`. With `hostHeader: preserve`, it gets the host that the client sent, as [Group](/reference/resources/group/) describes the field.
- **TLS.** For an `https` upstream, Envoy checks the certificate of the backend against the host. It trusts the CAs of the Envoy image, or only those that [`upstreamTls`](/reference/resources/group/#spec-apis-name-upstreamtls) names. It allows TLS 1.2 and 1.3, and speaks HTTP/1.1 with the backend.
- **Time.** The backend has 15 seconds from the end of the request to answer. If no byte moves in either direction for 5 minutes, the gateway ends the request. A policy can set other times.

An answer of the backend passes the response chain and goes back through both listeners to the client. Its status and body stay as they are, unless a policy changes them.

## Bodies

- **A body streams.** Without a policy that reads it, both listeners pass a body on as it arrives. The gateway sets no limit for its size. The 15 seconds for the answer start when the whole body has arrived, so a slow upload does not run out of time.
- **[`spg-size-limit`](/policies/spg-size-limit/)** collects the whole body before it passes the request on, and rejects a body above its limit.
- **A policy that reads the body** runs as a [service](/docs/guides/custom-policies/choose/#service). Envoy sends it the body in pieces. The service collects the body, checks it, and gives it back in pieces. It answers the headers of the request only with its verdict, so the backend gets nothing of a request that the service rejects.
- **A policy that reads the body of the answer** holds the answer back until it has checked all of it. The client gets the first byte only after the check. Such a policy does not suit event streams or large downloads.

## Calls to a service

A slot that holds a service calls it for the messages that its definition needs. A [local service](/docs/overview/terms/#local-service) listens on a Unix socket in the pod. A [service outside the pods](/docs/overview/terms/#service-outside-the-pods) listens at the address that the [environment](/reference/resources/environment/#fields) names under `services`.

- **Over HTTP/2.** The gateway calls a service outside the pods over HTTP/2, with TLS for an `https` address. It checks the certificate of the service against the host, and sends the host with the call, so that a proxy in front of the service can route it.
- **A silent connection.** If nothing has arrived on the connection to a service outside the pods for 10 seconds, the gateway asks with an HTTP/2 ping before its next call. Without an answer within 5 seconds, it gives the connection up.
- **The code does not count.** The gateway gives every custom policy one JSON document and knows only its definition. A policy of another author, or one built without the SDK, runs like one of your own.

## Answers of the gateway

When the gateway answers itself, both listeners give the answer the same form: a JSON object with `status`, `code` and `requestId`. They turn what Envoy reports into a code, so no text of Envoy reaches the client. The access line holds Envoy's own details. [Gateway error responses](/reference/error-responses/) lists the codes. On a route with [`spg-soap-fault`](/policies/spg-soap-fault/), the answers are SOAP faults.

## Logs and counters

- **The access line.** On a route with [`spg-access-log`](/policies/spg-access-log/), the listener of the group writes one line per request. The public listener writes none, so a request that never reaches a group has no line, such as one for an unknown host.
- **A policy that cannot run.** If a Wasm module crashes or a service cannot be reached, the listener of the group writes a line `policy_failed`, also without `spg-access-log`. See [Log formats](/reference/log-formats/#when-a-policy-cannot-run).
- **Rate limits** count in each replica of the gateway. The counters of a group start again when its routes change, such as for a new contract. [Offer plans and limit traffic](/docs/guides/api-teams/plans-and-rate-limits/) explains how they count.

## Related pages

{{< next-steps "docs/guides/api-teams/routes" "docs/guides/api-teams/publish-an-api" "reference/error-responses" "reference/log-formats" "docs/concepts/policies" "docs/concepts/gateways" >}}
