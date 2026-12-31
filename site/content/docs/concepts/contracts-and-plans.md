---
title: "Contracts and plans"
description: "How a client gets access to an API and at which service level."
weight: 3
---

A contract gives one client access to one API with one plan. The API team offers the plans and approves each contract. The client team asks for one.

```mermaid
flowchart LR
    subgraph orders["group sales/orders"]
        client["client orders-app"]
    end
    subgraph billing["group billing"]
        api["API invoices<br/>plans basic, gold"]
        contract["contract<br/>orders-app, invoices, gold"]
    end
    contract -->|client| client
    contract -->|api, plan| api
```

*The contract lies in the group of the API. It names the client, the API and one of its plans.*

## Plans

A plan is a service level of an API, such as `gold`, with the rate limit that each client with this plan gets. The API team lists the plans under `plans` of its API:

{{< example "contracts-and-plans/groups/billing/group.yaml" >}}

- A plan belongs to its API. `gold` of `invoices` has nothing to do with a `gold` of another API.
- `rateLimit` takes the settings of the policy [`gwr-rate-limit`](/policies/gwr-rate-limit/): here at most 100 requests per second for each client with `gold`. gwr checks them against the definition of `gwr-rate-limit` with the highest version (`PLAN_RATE_LIMIT`). An API with plans needs such a definition (`PLAN_NO_DEFINITION`).
- The policy [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/) [applies these limits](/docs/guides/api-teams/plans-and-rate-limits/). A route without it limits no client. gwr validate warns about such a route, unless the route drops the policy or an exemption removes it. The platform team can require the policy for every API with a binding. Each replica of the gateway counts the requests on its own.
- An override can change a plan in one environment, but cannot add one. Here `gold` allows 200 requests per second in `prod`:

{{< example "contracts-and-plans/groups/billing/group.prod.yaml" >}}

[Environments and overrides](/docs/concepts/environments/) explains overrides.

## Contracts

A contract is a resource of the kind `Contract`:

{{< example "contracts-and-plans/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

- `client` and `api` name the client and the API in the form `<group-path>:<name>`. They are the identity of the contract, which has no name. A client has at most one contract per API (`LOAD_DUPLICATE`).
- `plan` names one plan of the API (`CONTRACT_PLAN`). To change the plan, you change the contract.
- `reason` says why the client needs access.
- `expires` is the last day of the contract.
- `overrides` changes the rate limit of the plan for this one client. Each key replaces the value of the plan. So `orders-app` may send 250 requests per second in every environment, more than `gold` allows.
- `environments`, which this contract leaves out, limits a contract to some environments. Without it, the contract applies in every environment.

A contract belongs to the group of its API, not to the group of its client, because the API team decides who calls its API. The client team writes the contract and asks the API team to accept it. With a source per team, only the files of the API team can hold it. See [Bound sources](/docs/concepts/configuration/#bound-sources).

## When access ends

A contract stops granting access when you suspend it with `suspended: true`, when you delete it, or at the end of the day in `expires`, in UTC. The gateway then [answers the client](/reference/error-responses/#codes) with `403 contract_suspended`, or with `403 no_contract` for a deleted or expired contract. gwr explain lists a suspended contract as `suspended`. Access returns when you remove `suspended`. [Approve and manage access](/docs/guides/api-teams/approve-access/) shows each change.

From 30 days before the date in `expires`, gwr validate warns:

{{< output "contracts-and-plans/validate-expiring" >}}

After that day the warning is `CONTRACT_EXPIRED`. Expiry gives warnings, never errors, so without `--strict` an old contract blocks no pull request of another team.

## Time slices

A contract that expires changes what applies to its API. gwr therefore divides the time from the reference date on into time slices: periods in which the policies and contracts of an environment stay the same. gwr explain lists the changes at the start of each later slice:

{{< output "contracts-and-plans/explain" >}}

The contract is active until 2027-03-31. From 2027-04-01 on, the API has no contract. `--now` sets the reference date. Without it, gwr takes today in UTC.

The output also shows two policies on the default route that a platform binding requires for every API. [`gwr-client-contract`](/policies/gwr-client-contract/) identifies the calling client and checks its contract. `gwr-contract-rate-limit` applies the limit of the contract's plan.

An exemption that expires starts a slice as well. So does the end of the last day of an API with `afterSunset: gone`. gwr validate checks every slice, so a state that would fail on a later date fails today. [See which policies apply to an API](/docs/guides/api-teams/explain-policies/) shows how to read the slices.

## Related pages

{{< next-steps "docs/guides/consumers/request-access" "docs/guides/api-teams/approve-access" "docs/guides/api-teams/plans-and-rate-limits" "docs/guides/consumers/call-an-api" "reference/resources/contract" >}}
