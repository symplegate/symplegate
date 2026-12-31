---
title: "Request access to an API"
description: "Ask the API team for a contract with a pull request that adds the contract file."
weight: 2
---

Ask for access to an API with a pull request that adds a contract. Once the API team merges it, the configuration grants your client access to the API with the plan that the contract names.

## What you need

- Your client, registered in your group. Here it is `sales/orders:orders-app`. See [Register a client](/docs/guides/consumers/register-a-client/).
- The API, written as `<group-path>:<name>`. Here it is `billing:invoices`.
- gwr on your machine. See [Install gwr](/docs/get-started/install/).

## Steps

{{% steps %}}

### Choose a plan

The plans of an API stand in the `group.yaml` of its group. Each plan has a rate limit for the clients whose contracts name it:

{{< example "request-access/groups/billing/group.yaml" >}}

`invoices` offers `basic`, 10 requests per second, and `gold`, 100 per second. The gateway applies these limits on the routes that run [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/). [Offer plans and limit traffic](/docs/guides/api-teams/plans-and-rate-limits/#define-the-plans) shows how it counts. If you are unsure which plan fits, ask the `owner` of the group, here `team-billing@example.com`.

### Write the contract

The contract belongs to the group of the API, not to yours, because the API team decides who may call it. Put the file where that group keeps its contracts. In the arrangement of these pages, that is below `groups/billing/contracts/`. gwr takes nothing from the file name, so follow the names your repository uses.

{{< example "request-access/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

- `client` and `api` name both sides as `<group-path>:<name>`.
- `plan` names a plan of the API.
- `reason` tells the API team why you need access.
- Without `environments`, the contract applies in every environment of the API. Add `environments: [test]` to ask for `test` only.

A contract in the directory of your own group fails with `SOURCE_GROUP` in a repository that gives every team its place. See [Set up a configuration repository](/docs/guides/platform/configuration-repository/).

### Check the contract

Run gwr validate from the root of the configuration repository:

{{< output "request-access/validate" >}}

gwr validate checks that the client, the API and the plan exist. A plan that the API does not offer gives `CONTRACT_PLAN`.

### Open a pull request

Commit the file on a branch and open a pull request. The API team reviews it and merges it, asks for changes, or closes it.

{{% /steps %}}

## Check that it works

After the merge, gwr explain lists your client among the contracts of the API, with the plan `gold` and the status `active`. `--now` sets the [reference date](/docs/overview/terms/#reference-date). Without it, gwr takes today.

{{< output "request-access/explain" >}}

## Related pages

{{< next-steps "docs/guides/consumers/call-an-api" "docs/concepts/contracts-and-plans" "docs/guides/api-teams/approve-access" "reference/resources/contract" >}}
