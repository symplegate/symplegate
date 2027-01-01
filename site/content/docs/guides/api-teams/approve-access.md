---
title: "Approve and manage access"
description: "Approve a contract for your API, and change, suspend, end or revoke it later."
weight: 8
---

Approve a client's access to your API, and change, suspend, end or revoke it later. When you are done, every client that may call your API has a contract with one of your plans, for as long as you allow.

## What you need

- An API with plans in your `group.yaml`, such as `invoices` with `basic` and `gold`.
- The policy [`spg-client-contract`](/policies/spg-client-contract/) on every route of the API, because it checks the contracts. On these pages, a platform binding requires it for every API. Without it, spg validate warns with `RESOLVE_CONTRACTS_UNENFORCED`.
- The policy [`spg-contract-rate-limit`](/policies/spg-contract-rate-limit/) on every route. Without it, a plan limits nothing, and spg validate warns with [`RESOLVE_PLANS_UNENFORCED`](/reference/findings/#RESOLVE_PLANS_UNENFORCED). On this page, the same binding requires it. See [Offer plans and limit traffic](/docs/guides/api-teams/plans-and-rate-limits/).
- A pull request from the client team that adds a contract. See [Request access to an API](/docs/guides/consumers/request-access/).

## Steps

{{% steps %}}

### Read the contract

{{< example "approve-access/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

Check what it asks for:

- `client`: the client that gets access, here `orders-app` of the group `sales/orders`.
- `api`: your API.
- `plan`: one of the plans of your API. Its rate limit applies to this client on the routes that run `spg-contract-rate-limit`.
- `environments`: where the contract applies. Without the field, it applies in every environment of the API.
- `expires`: the last day of access, in UTC. Without it, access has no end date.
- `reason`: why the client needs access.

### Validate it

{{< output "approve-access/validate" >}}

The commands on this page set the [reference date](/docs/overview/terms/#reference-date) with `--now`, because an expiry date makes the result depend on the day. A plan that your API does not offer gives `CONTRACT_PLAN`. See [Fix validation findings](/docs/guides/api-teams/fix-findings/).

### Approve the pull request

A contract belongs to the group of its API, so your team approves it. The platform team can make sure that no other team can approve it. See [Set up a configuration repository](/docs/guides/platform/configuration-repository/).

{{% /steps %}}

### Change the plan or the limit

Change `plan` in the contract to another plan of your API.

To give one client a limit of its own, add `overrides` to its contract, such as `overrides: { requests: 250 }`. Each key replaces the value of the plan for this client only. A key must be a setting of [`spg-rate-limit`](/policies/spg-rate-limit/). Any other key gives `CONTRACT_OVERRIDE`. Like the plan, `overrides` takes effect only where `spg-contract-rate-limit` runs. See [Give one client a limit of its own](/docs/guides/api-teams/plans-and-rate-limits/#give-one-client-a-limit-of-its-own).

### Suspend access

Set `suspended: true`, and write in `reason` why:

{{< example "approve-access-suspend/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

The gateway then [answers the client](/reference/error-responses/#codes) with `403 contract_suspended`. Without `reason`, spg validate reports `CONTRACT_SUSPENDED_REASON`. To lift the suspension, remove `suspended` or set it to `false`.

### End access on a date

Set `expires` to the last day of access. The contract holds through the end of that day in UTC. From the next day on, it grants no access.

From 30 days before that day, spg validate warns:

{{< output "approve-access/validate-expiring" >}}

After that day, spg validate warns that the contract has expired:

{{< output "approve-access/validate-expired" >}}

Both are warnings, so they fail spg validate only with `--strict`. To extend the contract, set a later date. Delete a contract once it has expired.

### Revoke access

Delete the file of the contract. The client loses access in every environment. The gateway [answers it](/reference/error-responses/#codes) with `403 no_contract`. To get access again, the client team requests a new contract.

## Check that it works

spg explain lists the contracts of your API in an environment, each with its plan, its status and its last day. Under `changes`, it shows the day from which a contract grants no access:

{{< tabs >}}
{{< tab name="Approved" >}}{{< output "approve-access/explain" >}}{{< /tab >}}
{{< tab name="Suspended" >}}{{< output "approve-access-suspend/explain" >}}{{< /tab >}}
{{< /tabs >}}

A contract that you revoked is missing from the list.

## Related pages

{{< next-steps "docs/concepts/contracts-and-plans" "docs/guides/api-teams/plans-and-rate-limits" "reference/resources/contract" "docs/guides/api-teams/explain-policies" >}}
