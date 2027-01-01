---
title: "spg-contract-rate-limit"
description: "Applies the limit of the plan that the client's contract names."
weight: 5
---

{{< policy-badges "spg-contract-rate-limit" >}}

`spg-contract-rate-limit` limits the requests of each client to the rate limit of its plan. The `overrides` of the client's contract can change that limit for this one client. Each client has a counter of its own, for all routes of the API together. The policy needs [`spg-client-contract`](/policies/spg-client-contract/) in front of it, which identifies the client.

{{< policy-summary "spg-contract-rate-limit" >}}

## Example

A platform binding requires `spg-client-contract` and `spg-contract-rate-limit` for every API:

{{< example "policy-spg-contract-rate-limit/platform/policy-bindings/contracts.yaml" >}}

The API `invoices` offers two plans:

{{< example "policy-spg-contract-rate-limit/groups/billing/group.yaml" >}}

The contract of `orders-app` names `gold` and raises `requests` to 250:

{{< example "policy-spg-contract-rate-limit/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

spg explain shows the policy on the default route, after `spg-client-contract`, and the plan of each contract. `--format json` also prints the limit of each contract under `rateLimit`. For `orders-app` that is 250 requests per second, with the `burst` of `gold`:

{{< tabs >}}
{{< tab name="Text" >}}{{< output "policy-spg-contract-rate-limit/explain" >}}{{< /tab >}}
{{< tab name="JSON" >}}{{< output "policy-spg-contract-rate-limit/explain-json" >}}{{< /tab >}}
{{< /tabs >}}

## Settings

{{% settings "spg-contract-rate-limit" %}}

The limits stand in the [plans](/docs/concepts/contracts-and-plans/#plans) of the API and in the contracts. The `rateLimit` of a plan and the `overrides` of a contract take the [settings of `spg-rate-limit`](/policies/spg-rate-limit/#settings). spg checks them against the definition of `spg-rate-limit` with the highest version, and reports a value that it does not accept as `PLAN_RATE_LIMIT` or `CONTRACT_OVERRIDE`. Without that definition, an API with plans gets `PLAN_NO_DEFINITION`. [Offer plans and limit traffic](/docs/guides/api-teams/plans-and-rate-limits/) shows each step.

## Behaviour

- Two clients with the same plan do not share their limit. Each client whose contract names `gold` without `overrides` may send 100 requests per second.
- Every route of the API with the policy adds to the same counter of a client. Only a route on which the policy has another `id` or another version of its definition counts on its own.
- A route without the policy has no limit per client. spg validate warns about it with [`RESOLVE_PLANS_UNENFORCED`](/reference/findings/#RESOLVE_PLANS_UNENFORCED), unless the route drops the policy or an exemption removes it. A binding that requires the policy puts it on every route, and the API team cannot remove it.
- The policy runs after `spg-client-contract`. So nobody can use up the limit of a client without its secret. A request that another policy in front of it rejects, such as [`spg-jwt`](/policies/spg-jwt/), does not count either.
- Without a policy in front of it that provides `client-identity`, spg validate reports `RESOLVE_DEPENDENCY`.
- Each replica of the gateway counts on its own. With two replicas, a client can send up to twice its limit.
- The counters of the group start again whenever its routes change, for example for a new contract. For limits per second or minute this does not matter.
- A request above the limit does not reach the backend. The answer has the header [`retry-after`](/reference/error-responses/#retry-after): the seconds until the client may send its next request, rounded up, at least 1. No header tells the client how many requests remain.
- The line of [`spg-access-log`](/policies/spg-access-log/) for a rejected request has the [details](/reference/log-formats/#details) `local_rate_limited`.

## Answers a caller can get

| Status | Code | When |
| --- | --- | --- |
| `429` | `rate_limited` | The client has sent more requests than its limit lets through. |
| `429` | `rate_limited` | No policy in front of it has identified the client. The answer has no `retry-after`. |

[Gateway error responses](/reference/error-responses/) shows the form of the answer.

## How settings of several levels merge

The policy takes no settings, so the levels have nothing to merge. An entry with a setting fails:

{{< change "policy-spg-contract-rate-limit/validate-config/groups/billing/group.yaml" >}}

{{< output "policy-spg-contract-rate-limit/validate-config" >}}

To limit a route for all clients together, add [`spg-rate-limit`](/policies/spg-rate-limit/). To change the limit of one client, change its contract.

The limit of a client comes from its plan and its contract, in this order:

1. The `rateLimit` of the plan, with the values that `group.<env>.yaml` sets for the environment. See [Set values per environment](/docs/guides/api-teams/environment-values/).
2. Each key of `overrides`, in place of the value of the plan. `x-merge` does not apply here, so a contract can raise a value as well as lower it.

A key that `overrides` leaves out keeps the value of the plan. In the example, `orders-app` gets 250 requests per second, but `burst` stays at 200. After a pause, it can send 200 requests at once, not 250.

## Versions

{{< versions "spg-contract-rate-limit" >}}
