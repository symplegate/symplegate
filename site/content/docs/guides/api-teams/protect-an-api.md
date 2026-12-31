---
title: "Protect an API"
description: "Let only known callers in."
weight: 3
---

Choose how the callers of your API prove who they are, and add the policies that check it. When you are done, the gateway passes only the requests of known callers to the backend and rejects every other one with `401` or `403`.

## What you need

- An API in your `group.yaml`, such as `invoices` of the group `billing`. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/).
- The definitions of [`gwr-client-contract`](/policies/gwr-client-contract/), [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/), [`gwr-jwt`](/policies/gwr-jwt/) and [`gwr-ip-allow-list`](/policies/gwr-ip-allow-list/) on the platform. The platform team imports them from the [policy catalog](/docs/guides/platform/policy-catalog/).
- For client ID and secret: a contract for each client that may call, such as `orders-app` with the plan `gold`. See [Approve and manage access](/docs/guides/api-teams/approve-access/).
- For tokens: the issuer of your identity provider and the URL of its public keys.
- gwr on your machine. See [Install gwr](/docs/get-started/install/).

## Steps

{{% steps %}}

### Choose how callers prove who they are

| Policy | The caller sends | The gateway lets in |
| --- | --- | --- |
| `gwr-client-contract` | its client ID and secret | a client with a contract for the API |
| `gwr-jwt` | a JSON Web Token in `Authorization: Bearer <token>` | a request with a valid token of your identity provider |
| `gwr-ip-allow-list` | no credentials | a request from a network in `allow` |

- Choose `gwr-client-contract` for applications that you know by name. Of the three, only this policy tells the gateway which client calls, so the [plans](/docs/guides/api-teams/plans-and-rate-limits/) of your API need it.
- Choose `gwr-jwt` for callers that get their tokens from your identity provider. The gateway checks the signature, the issuer, the audience and the expiry of each token.
- `gwr-ip-allow-list` checks where a request comes from, not who sends it. Add it to one of the other two.

### Check what the platform requires

Your platform team can require one policy for your API, or one of several. Here the platform binding `authentication` requires `gwr-client-contract` or `gwr-jwt` on every route of every API:

{{< example "protect-an-api/platform/policy-bindings/authentication.yaml" >}}

The binding inserts no policy, so you choose which one runs. `gwr-ip-allow-list` cannot meet it. Its [category](/docs/overview/terms/#category) is `authorization`, and each policy in `oneOf` must have the category of its entry, here `authentication`.

A binding can also insert a policy, such as `gwr-client-contract`. You then need no entry of your own, and you can only tighten its settings. See [How policies are enforced](/docs/concepts/policy-enforcement/).

### Add the policies

Add the policies under `policies` of the API. They then run on every route of the API. A route adds more under its own `policies`:

{{< example "protect-an-api/groups/billing/group.yaml" >}}

- `gwr-ip-allow-list` lets in only clients from `10.20.0.0/16`. The gateway learns the address of a client from the load balancer in front of it. [`gwr-ip-allow-list`](/policies/gwr-ip-allow-list/#behaviour) explains how. Its setting `deny` keeps out networks inside `allow`.
- `gwr-client-contract` needs no settings. A client sends its ID in `x-client-id` and its secret in `x-client-secret`, or both with HTTP Basic. [`idHeader`](/policies/gwr-client-contract/#settings) names another header for the ID. The secret store of each environment holds the hash of each client's secret, as [Register a client](/docs/guides/consumers/register-a-client/) explains.
- `gwr-contract-rate-limit` applies the limit of the plan `gold` to each client of that plan. It needs the client that `gwr-client-contract` identifies. Without it, the plans of the API limit nothing.
- `gwr-jwt` on `POST /invoices` accepts tokens of `https://login.example.com` for the audience `invoices`. [`jwksUri`](/policies/gwr-jwt/#settings) is the address of the issuer's public keys. gwr does not derive it from `issuer`.

### Combine the policies

A request must pass every policy of its route. A request to `POST /invoices` must pass all four, every other request all but `gwr-jwt`. They run in this order:

- `gwr-ip-allow-list` runs in the [phase](/docs/overview/terms/#phase) `pre-auth`, before the others check credentials. A request from another network gets `403`, whatever credentials it carries.
- `gwr-client-contract` and `gwr-jwt` share the phase `auth`. The policies of the API run before those of the route.
- `gwr-contract-rate-limit` runs in `post-auth`, once the client is known.
- You cannot change the phases. Only a platform binding can.

To call `POST /invoices`, a client sends its token in `Authorization: Bearer <token>` and its ID and secret in `x-client-id` and `x-client-secret`. HTTP Basic does not work there, because `Authorization` holds the token. The backend gets `x-client-id`, but neither the secret nor the token. With [`forward: true`](/policies/gwr-jwt/#behaviour), `gwr-jwt` passes the token on.

### Cover every route

The binding checks each route on its own. A route that leaves out a policy of the API with `drop` must still run one of the policies of the binding. Here a health check drops `gwr-client-contract`, and with it `gwr-contract-rate-limit`, which needs the client:

{{< change "protect-an-api/validate-open-route/groups/billing/group.yaml" >}}

{{< output "protect-an-api/validate-open-route" >}}

- [`RESOLVE_REQUIREMENT_UNMET`](/reference/findings/#RESOLVE_REQUIREMENT_UNMET) names the route and ends with the reason of the binding.
- [`RESOLVE_CONTRACTS_UNENFORCED`](/reference/findings/#RESOLVE_CONTRACTS_UNENFORCED) warns that the contracts of the API grant nothing on this route.
- An exemption cannot lift such a requirement. Only the platform team can take your API out of the binding, by changing its selector.
- A route cannot drop a policy that a binding inserts. That takes an [exemption](/docs/guides/platform/exemptions/).

### Validate

{{< output "protect-an-api/validate" >}}

See [Fix validation findings](/docs/guides/api-teams/fix-findings/).

{{% /steps %}}

## Check that it works

gwr explain shows the chain of each route, with where each policy comes from:

{{< output "protect-an-api/explain" >}}

`--now` sets the [reference date](/docs/overview/terms/#reference-date). Under `bindings`, gwr explain lists `authentication`, though the binding inserts nothing. `route POST /invoices` runs all four policies, `route default` all but `gwr-jwt`.

A caller that fails a check gets one of these answers. The gateway checks in the order of the chain, so a request from another network gets `access_denied`, whatever it carries.

| Status | Code | Policy | When |
| --- | --- | --- | --- |
| `403` | `access_denied` | `gwr-ip-allow-list` | The address of the client lies outside `allow`. |
| `401` | `invalid_client` | `gwr-client-contract` | The client ID or the secret is missing, or the secret is wrong. Without a hash in the secret store, every secret is wrong. |
| `403` | `no_contract` | `gwr-client-contract` | No contract gives this client ID access to the API in this environment. An unknown client ID gets this answer too. |
| `403` | `contract_suspended` | `gwr-client-contract` | The contract of the client is suspended. |
| `401` | `token_invalid` | `gwr-jwt` | The token is missing or fails a check. |
| `429` | `rate_limited` | `gwr-contract-rate-limit` | The client has sent more requests than its plan allows. |
| `503` | `policy_unavailable` | `gwr-client-contract`, `gwr-jwt` | The policy could not run, or the gateway has no keys of the issuer and cannot fetch them within 5 seconds. |

The policy pages give every case under "Answers a caller can get". [Gateway error responses](/reference/error-responses/#form) shows the form of an answer, with the `401 invalid_client` of a request without credentials.

## Related pages

{{< next-steps "docs/concepts/policy-enforcement" "docs/guides/api-teams/approve-access" "docs/guides/consumers/call-an-api" "docs/guides/api-teams/cors-and-headers" "reference/error-responses" >}}
