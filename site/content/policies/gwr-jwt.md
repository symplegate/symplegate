---
title: "gwr-jwt"
description: "Checks a JSON Web Token: signature, issuer, audience and expiry."
weight: 2
---

{{< policy-badges "gwr-jwt" >}}

`gwr-jwt` lets a request pass only with a valid JSON Web Token of your identity provider. The gateway fetches the public keys of the provider and checks the signature, the issuer, the audience and the expiry of the token.

{{< policy-summary "gwr-jwt" >}}

## Example

The API `invoices` accepts tokens of `https://login.example.com` for the audiences `invoices` and `billing`. The route `POST /invoices` accepts only `invoices`:

{{< example "policy-gwr-jwt/groups/billing/group.yaml" >}}

gwr explain shows where the audiences of the route come from:

{{< output "policy-gwr-jwt/explain" >}}

`GET /invoices` takes the default route, with the settings of the API:

{{< output "policy-gwr-jwt/explain-get" >}}

## Settings

{{% settings "gwr-jwt" %}}

gwr does not derive `jwksUri` from `issuer`, because the address differs between identity providers. The URL must not hold user information or a fragment, and its host has at most 253 characters. gwr validate reports another value as `RESOLVE_CONFIG`.

If all your APIs use one identity provider, copy the definition under a name of your own and give `issuer` and `jwksUri` a default. [Adapt a policy](/docs/guides/platform/policy-catalog/#adapt-a-policy) shows such a copy of [`gwr-size-limit`](/policies/gwr-size-limit/).

## Behaviour

- The gateway reads the token only from the header `Authorization: Bearer <token>`. The header must occur once and hold nothing else, and `Bearer` must have this letter case.
- The gateway ignores a token in the query parameter `access_token` and passes it on like every other parameter.
- A token without `exp` fails. Its `exp` and `nbf` may differ by 60 seconds from the clock of the gateway.
- The gateway fetches the keys from `jwksUri` itself, waits up to 5 seconds for them, and keeps them for 5 minutes. A new key of the provider works after at most 5 minutes.
- For an `https` URL, the gateway checks the certificate of the host against the CA certificates of its Envoy image. You cannot give it a CA of your own for this host.
- While the gateway has keys, no request waits for them, also not one whose token names an unknown key.
- While it has none, each request with a token of the right issuer fetches them and waits up to 5 seconds. Without keys by then, it gets `503`. The gateway itself tries again every 5 seconds. A provider that does not answer therefore holds requests.
- The gateway keeps its keys while the provider does not answer, but only until it gets changed routes for the group, for example for a new contract. Such a change, also one for another API of the group, makes the gateway fetch the keys again. If the provider does not answer, the change takes effect after 5 seconds, and every API of the group with `gwr-jwt` answers `503` until the provider is back.
- After the check, the gateway removes `Authorization`. With `forward: true`, later policies and the backend get it. No claim of the token reaches the backend in a header of its own.
- Two instances of `gwr-jwt` on one route both check the token. The first needs `forward: true`, so that the second gets the token.
- On a route that also runs [`gwr-client-contract`](/policies/gwr-client-contract/), the client sends its ID and secret in their own headers, because `Authorization` holds the token.
- The policy writes no log line of its own. If the route has [`gwr-access-log`](/policies/gwr-access-log/), its line gives the reason of a rejection in [`details`](/reference/log-formats/#details).

## Answers a caller can get

| Status | Code | When |
| --- | --- | --- |
| `401` | `token_invalid` | The request has no header `Authorization: Bearer <token>` of the right form, or the token fails a check: signature, expiry, issuer or audience. The answer has the header [`www-authenticate`](/reference/error-responses/#www-authenticate), unless it is a SOAP fault. |
| `503` | `policy_unavailable` | The gateway has no keys of the provider and cannot fetch them within 5 seconds. |

[Gateway error responses](/reference/error-responses/) shows the form of the answer.

## How settings of several levels merge

`issuer`, `jwksUri` and `forward` have no `x-merge`. The first level that sets one of them locks it, and lower levels may only repeat it. `audiences` has `x-merge: intersect`: a lower level can remove audiences, never add one. In the example, `POST /invoices` removes `billing`. A route that changes the issuer and adds the audience `sales` fails twice:

{{< change "policy-gwr-jwt/validate-changed/groups/billing/group.yaml" >}}

{{< output "policy-gwr-jwt/validate-changed" >}}

A default is no value of a higher level. If no higher level sets `forward`, a lower level may set it to `true`. A binding that wants the token removed therefore sets `forward: false` itself.

## Versions

{{< versions "gwr-jwt" >}}
