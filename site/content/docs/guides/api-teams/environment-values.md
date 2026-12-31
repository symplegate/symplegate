---
title: "Set values per environment"
description: "Give an API another backend or another limit in one environment, such as production."
weight: 7
---

Give the API `invoices` another backend and a higher limit in `prod`. When you are done, `prod` uses its own values and every other environment keeps those of `group.yaml`.

## What you need

- An API with plans, such as `invoices` of `billing` with `basic` and `gold`. See [Contracts and plans](/docs/concepts/contracts-and-plans/).
- The definition of [`gwr-rate-limit`](/policies/gwr-rate-limit/) on the platform. Without it, plans give `PLAN_NO_DEFINITION`.
- The policy [`gwr-client-contract`](/policies/gwr-client-contract/) on every route of the API. Without it, plans give the warning `RESOLVE_CONTRACTS_UNENFORCED`.
- The policy [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/) on every route. Without it, a plan limits nothing, and gwr validate warns with [`RESOLVE_PLANS_UNENFORCED`](/reference/findings/#RESOLVE_PLANS_UNENFORCED). See [Offer plans and limit traffic](/docs/guides/api-teams/plans-and-rate-limits/).
- The environment, such as `prod`, on the platform.
- For the check, a contract that names `gold`, such as that of `orders-app`. See [Approve and manage access](/docs/guides/api-teams/approve-access/).
- gwr on your machine. See [Install gwr](/docs/get-started/install/).

## Steps

{{% steps %}}

### Find the values that differ

`group.yaml` holds the values for every environment. Here the backend is `https://backend.example.com`. The plan `gold` has a rate limit of 100 requests per second.

{{< example "environment-values/groups/billing/group.yaml" >}}

### Write the override

Create a file for the [override](/docs/concepts/environments/#overrides) next to `group.yaml`, such as `group.prod.yaml`. gwr ignores the file name. `metadata.group` names the group, and `metadata.environment` the environment.

Under `spec`, write only the keys that differ, in the same place as in `group.yaml`:

{{< example "environment-values/groups/billing/group.prod.yaml" >}}

gwr merges maps key by key, so `per` of the plan `gold` stays `1s`. A list, such as the policies of an API, replaces the whole list. Write each item in full, and keep the number of items.

### Validate

{{< output "environment-values/validate" >}}

gwr validate checks `group.yaml`, and then each environment with its override merged.

A plan `platinum` that only `group.prod.yaml` names fails, because an override cannot add a plan:

{{< example "environment-values-new-plan/groups/billing/group.prod.yaml" >}}

{{< output "environment-values-new-plan/validate" >}}

Add such a plan to `group.yaml`. An override can then change its values.

{{% /steps %}}

## Check that it works

gwr explain with `--format json` prints the settings of the policies and the rate limit of each contract in one environment. `gwr-contract-rate-limit` applies this limit on the routes that run it. The contract of `orders-app` names the plan `gold`, so its `rateLimit` shows 200 requests in `prod` and 100 in `test`:

{{< tabs >}}
{{< tab name="prod" >}}{{< output "environment-values/explain-prod" >}}{{< /tab >}}
{{< tab name="test" >}}{{< output "environment-values/explain-test" >}}{{< /tab >}}
{{< /tabs >}}

The backend does not appear in this output.

## Related pages

{{< next-steps "docs/concepts/environments" "reference/resources/group-override" "docs/guides/api-teams/fix-findings" >}}
