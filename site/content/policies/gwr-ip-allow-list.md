---
title: "gwr-ip-allow-list"
description: "Lets only callers from the listed networks in."
weight: 3
---

{{< policy-badges "gwr-ip-allow-list" >}}

`gwr-ip-allow-list` rejects a request whose client comes from a network outside `allow` or inside `deny`. It also rejects a request that lacks a header of `requireHeaders`. The gateway learns the address of the client from the load balancer in front of it.

{{< policy-summary "gwr-ip-allow-list" >}}

## Example

A platform binding lets only clients from the company network, `10.0.0.0/8`, reach any API:

{{< example "policy-gwr-ip-allow-list/platform/policy-bindings/internal-networks.yaml" >}}

The API `invoices` narrows `allow` to `10.20.0.0/16` and keeps out `10.20.99.0/24` with `deny`. The route `POST /invoices` also requires the header `x-correlation-id`:

{{< example "policy-gwr-ip-allow-list/groups/billing/group.yaml" >}}

On `POST /invoices`, the entries of the binding, the API and the route form one instance. `allow narrowed from platform binding internal-networks` says that a lower level narrowed the networks of the binding:

{{< output "policy-gwr-ip-allow-list/explain" >}}

A request that matches no route, such as `GET /invoices`, takes the default route. The default route has no policies of its own, so it requires no `x-correlation-id`:

{{< output "policy-gwr-ip-allow-list/explain-default" >}}

## Settings

{{% settings "gwr-ip-allow-list" %}}

An instance needs at least one of the three settings. gwr validate reports an empty `config` as `POLICY_CONFIG`, and an instance whose entries set nothing as `RESOLVE_CONFIG`.

A network is an address and a length, with every bit behind the length zero: `10.20.0.0/16`, not `10.20.1.0/16`. A single address is `10.20.1.7/32`. Write an IPv4 network in its IPv4 form, not as `::ffff:10.20.0.0/112`. gwr validate reports every other form as `POLICY_CONFIG`.

A header name has at most 256 characters: letters, digits and the punctuation that HTTP allows in a name, such as `-` and `_`. A name with a space gets `RESOLVE_CONFIG`.

## Behaviour

- A request passes only if it meets every setting of the instance.
- The gateway takes the address of the client from `X-Forwarded-For`, as `listener.trustedProxies` of the [gateway](/reference/resources/gateway/#spec-listener) says. With the default of 1, it is the last entry, which the load balancer appended. An entry that the client forged in front of it changes nothing.
- If `X-Forwarded-For` holds fewer entries than `trustedProxies`, the gateway checks the address of the connection: that of the load balancer. Keep the addresses of your load balancers out of `allow`, and let only the load balancers reach the gateway.
- An IPv6 network such as `::/0` holds IPv6 clients only.
- A header with an empty value counts as missing, also if the request repeats the header with a value.
- In its default phase `pre-auth`, the policy runs before [`gwr-client-contract`](/policies/gwr-client-contract/) and [`gwr-jwt`](/policies/gwr-jwt/) check credentials. A rejected request gets `403`, whatever credentials it carries.
- The policy changes nothing in a request that passes.
- The policy writes no log line of its own. On a route with [`gwr-access-log`](/policies/gwr-access-log/), the access line of a rejected request shows `rbac_access_denied_matched_policy…` in [`details`](/reference/log-formats/#details). `clientIp` shows the address that the policy checked.

## Answers a caller can get

| Status | Code | When |
| --- | --- | --- |
| `403` | `access_denied` | The address of the client lies outside `allow` or inside `deny`. |
| `403` | `access_denied` | A header of `requireHeaders` is missing or empty. |

[Gateway error responses](/reference/error-responses/) shows the form of the answer.

## How settings of several levels merge

`allow` has `x-merge: intersect`. A lower level may remove networks, or name smaller networks inside them, such as `10.20.0.0/16` inside `10.0.0.0/8`. It can never let in a network that a higher level keeps out. No IPv4 network lies inside an IPv6 network, so `::/0` on a higher level does not cover `10.0.0.0/8`.

Two entries of one level, such as two platform bindings, combine to the networks that lie in both. Of two networks where one holds the other, the smaller one stays. Two entries without a common network are `RESOLVE_CONFLICT`.

`deny` and `requireHeaders` have no `x-merge`, so they are locked. The first level that sets one decides its value, and lower levels may only repeat it. Two entries of one level that set different values are `RESOLVE_CONFLICT`. A platform binding that sets only `allow` leaves both to the API team, as in the example.

Here the API adds `192.168.0.0/16` to `allow`, and the route sets a `deny` of its own:

{{< change "policy-gwr-ip-allow-list/validate-loosened/groups/billing/group.yaml" >}}

{{< output "policy-gwr-ip-allow-list/validate-loosened" >}}

`192.168.0.0/16` lies outside the network of the binding, so the first finding names the binding and ends with its reason. The second says that the route may not change the `deny` of the API.

To keep out more networks on one route, give the route an [instance](/docs/overview/terms/#instance) of its own, with an `id`. It runs next to the other one, and a request must pass both:

{{< change "policy-gwr-ip-allow-list/explain-own/groups/billing/group.yaml" >}}

gwr explain shows the second instance under its id:

{{< output "policy-gwr-ip-allow-list/explain-own" >}}

A second instance can require more headers in the same way.

## Versions

{{< versions "gwr-ip-allow-list" >}}
