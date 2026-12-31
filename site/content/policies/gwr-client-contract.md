---
title: "gwr-client-contract"
description: "Identifies the calling client by ID and secret and checks its contract."
weight: 1
---

{{< policy-badges "gwr-client-contract" >}}

`gwr-client-contract` lets a request pass only with the ID and the secret of a client that has a contract for the API. The gateway compares the secret with the hash in the secret store and checks the state of the contract. The policies after it then know the client and its plan, so [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/) can apply the limit of the plan.

{{< policy-summary "gwr-client-contract" >}}

## Example

A platform binding requires the policy for every API, together with `gwr-contract-rate-limit`, which applies the limits of the plans:

{{< example "policy-gwr-client-contract/platform/policy-bindings/client-contract.yaml" >}}

The API `invoices` offers the plans `basic` and `gold`. The client `orders-app` of `sales/orders` has a contract for it with `gold`:

{{< example "policy-gwr-client-contract/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

gwr explain shows the policy and the contracts that it checks:

{{< output "policy-gwr-client-contract/explain" >}}

In `prod`, the secret store holds the hash of the secret of `orders-app` at `kv/gateway/sales/orders/orders-app`. [Secrets and credentials](/docs/concepts/credentials/#what-the-store-holds) shows its form. [Call an API through the gateway](/docs/guides/consumers/call-an-api/) shows how the client sends its ID and secret.

The agent loads the module from the image in the definition. Add `ghcr.io/andreaseri/gatewright/policies` to `bundle.allowedSources` of every gateway that uses the policy, as [Import and adapt the policy catalog](/docs/guides/platform/policy-catalog/#import-the-definitions) explains.

## Settings

{{% settings "gwr-client-contract" %}}

The gateway joins repeated lines of some headers, such as `authorization`, with a comma before the policy reads them. A client ID sent twice in such a header would count as one value.

## Behaviour

- With the headers of the ID and the secret, the gateway removes `x-client-secret` and passes the header of the ID on. A header `authorization` stays, because it may be meant for the backend.
- With HTTP Basic, the gateway removes `authorization`. The backend then gets neither that header nor the header of the ID.
- A request with only one of these headers gets `401`, also if it carries HTTP Basic. A header `authorization` with another scheme, such as `Bearer`, holds no credentials for this policy. On a route that also runs [`gwr-jwt`](/policies/gwr-jwt/), the client therefore sends its ID and secret in the headers.
- The client ID counts with its letter case.
- The gateway compares the SHA-256 hash of the secret with the hashes in the secret store: `sha256`, and `sha256Previous` while the secret changes. The check takes as long for a wrong secret as for the right one.
- Until the agent of a pod has read a new hash, that pod refuses the new secret. [Rotate a client secret](/docs/guides/consumers/rotate-credentials/) shows how to change it without an outage.
- The gateway looks up the contract first, then checks the secret, then the state of the contract. So an unknown client ID gets `no_contract` with any secret. Only a client with the right secret learns that its contract is suspended.
- The gateway knows the contracts of the API that apply in its environment in the current [time slice](/docs/overview/terms/#time-slice). An expired contract and one for other environments grant nothing. From midnight UTC after `expires`, the gateway refuses the client, without a new bundle.
- If the secret store has no hash for a client, the gateway refuses only this client.
- Once a client has passed, the policies after it know its client ID and its plan. `gwr-contract-rate-limit` counts by them. The line of [`gwr-access-log`](/policies/gwr-access-log/) shows the client ID, and the lines of later Wasm modules and local services show both.
- No policy in front of it can choose the client. If one has already named a client, the policy answers `503`.
- At the default [log level](/reference/log-formats/#log-level) `info`, the policy writes a [line](/reference/log-formats/#lines-of-policies) for each request. A rejection gives its reason in `message`, such as `wrong secret`, and never a secret or a hash.

## Answers a caller can get

| Status | Code | When |
| --- | --- | --- |
| `401` | `invalid_client` | The client ID or the secret is missing, empty or sent more than once, the secret is wrong, or the secret store has no hash for the client. |
| `403` | `no_contract` | No contract for the API names this client ID in this environment. The client has none, its contract has expired, or the ID is misspelt. |
| `403` | `contract_suspended` | The contract of the client is suspended. |
| `503` | `policy_unavailable` | The module could not run, or a policy in front of it has already named a client. |

[Gateway error responses](/reference/error-responses/) shows the form of the answer.

## How settings of several levels merge

`idHeader` has no `x-merge`. The first level that sets it locks it, and lower levels may only repeat it. A default locks nothing, because it is no value of a higher level. The binding `client-contract` therefore sets the default `x-client-id` itself. An API that asks for another header fails:

{{< change "policy-gwr-client-contract/validate-other-header/groups/billing/group.yaml" >}}

{{< output "policy-gwr-client-contract/validate-other-header" >}}

## Versions

{{< versions "gwr-client-contract" >}}
