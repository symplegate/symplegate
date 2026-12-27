---
title: "Set values per environment"
description: "Give an API another backend or another limit in one environment, such as production."
weight: 7
---

Give the API `invoices` another backend and a higher limit in `prod`. When you are done, `prod` uses its own values and every other environment keeps those of `group.yaml`.

## What you need

- A group with an API, such as `billing` with `invoices`. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/).
- The environment, such as `prod`, among the resources of the platform.
- gwr on your machine. See [Install gwr](/docs/get-started/install/).

## Steps

{{% steps %}}

### Find the values that differ

`group.yaml` holds the values for every environment. Here the backend is `https://backend.example.com`, and the plan `gold` allows 100 requests per second.

{{< example "environment-values/groups/billing/group.yaml" >}}

### Write the override

Create a file for the [override](/docs/concepts/environments/#overrides) next to `group.yaml`, such as `group.prod.yaml`. gwr does not read the name of the file: `metadata.group` names the group, and `metadata.environment` the environment.

Under `spec`, write only the keys that differ, at the same place as in `group.yaml`:

{{< example "environment-values/groups/billing/group.prod.yaml" >}}

gwr merges maps key by key, so `per` of the plan `gold` stays `1s`. A list, such as the policies of an API, replaces the list as a whole: write each item in full, and keep the number of items.

### Validate

{{< output "environment-values/validate" >}}

gwr validate checks `group.yaml`, and then each environment with its override merged.

An override changes values. It cannot add a client, an API or a plan, so a plan `platinum` that only `group.prod.yaml` names fails:

{{< example "environment-values-new-plan/groups/billing/group.prod.yaml" >}}

{{< output "environment-values-new-plan/validate" >}}

Add such a plan to `group.yaml`. An override can then change its values.

{{% /steps %}}

## Check that it works

gwr explain with `--format json` prints the settings of the policies and the rate limit of each contract in one environment. The contract of `orders-app` names the plan `gold`, so its `rateLimit` shows 200 requests in `prod` and 100 in `test`:

{{< tabs >}}
{{< tab name="prod" >}}{{< output "environment-values/explain-prod" >}}{{< /tab >}}
{{< tab name="test" >}}{{< output "environment-values/explain-test" >}}{{< /tab >}}
{{< /tabs >}}

The backend does not appear in this output.

## Related pages

{{< next-steps "docs/concepts/environments" "reference/resources/group-override" "docs/guides/api-teams/fix-findings" >}}
