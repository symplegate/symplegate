---
title: "See which policies apply to an API"
description: "Use gwr explain to see the policies of an API or route, where each one comes from and what changes over time."
weight: 9
---

Read what gwr explain prints for your API: the policies of each route, where each one comes from, and what changes on later days. When you are done, you know which policies run on each route of your API in an environment, and why.

## What you need

- The files of the platform and of your group, such as a checkout of the configuration repository.
- gwr on your machine. See [Install gwr](/docs/get-started/install/).

## Steps

The examples use the API `invoices` of the group `billing`:

{{< example "explain-policies/groups/billing/group.yaml" >}}

{{% steps %}}

### Run gwr explain

Name the API as `<group-path>:<name>` and the environment with `--env`. Name the files with `--platform` and `--source`, as for gwr validate:

{{< output "explain-policies/explain" >}}

The first line names the API, the environment and the day the output starts from. That is the [reference date](/docs/overview/terms/#reference-date): today in UTC, or the day you give with `--now`. Then follow the labels of the API, the bindings and exemptions that apply to it, one part per route, its contracts and the changes.

### Read the route chains

Each route has two lists, `request` and `response`, with the policies in the order they run. A line holds the phase and the policy with its version. Behind `←` stand the entries it comes from: `platform binding`, `group binding`, `api` for the policies of the API, and `route` for those of the route.

On `POST /invoices`, the API sets [`gwr-rate-limit`](/policies/gwr-rate-limit/), and the route tightens it. `requests narrowed from api` says that the route lowered the setting `requests`. A request that matches no route takes `route default`, which runs the policies of the bindings and of the API.

Below a route, `dropped` names a policy of the API that the route leaves out with `drop`. `skipped` names a policy that an exemption removes until it expires. On `GET /health`, the route drops `gwr-rate-limit` and [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/), and the exemption `invoices-health` of the platform removes [`gwr-client-contract`](/policies/gwr-client-contract/). Until 2027-03-31, the route runs no policy.

### Show one route

Add the method and the path of a request. gwr explain then shows only the chain that this request would use. `POST /invoices/7` uses the route `POST /invoices`:

{{< output "explain-policies/explain-route" >}}

### Read the changes

`changes` lists what differs on later days, because an exemption or a contract expires. From 2027-04-01, `GET /health` runs `gwr-client-contract` again. From 2027-07-01, the contract of `orders-app` no longer applies.

To see the whole chain in every later [time slice](/docs/overview/terms/#time-slice), add `--slices`, here for `GET /health`. A slice that equals the one before reads `unchanged`:

{{< output "explain-policies/explain-slices" >}}

### See the settings

The text names the settings that a level changed, but not their values. `--format json` prints them. Per policy, `config` holds the merged settings. `sources` holds the entries they come from, with file and line. `configSources` holds the entry that set each value, as an index in `sources`:

{{< output "explain-policies/explain-json" >}}

Here `per` comes from the API (`0`) and `requests` from the route (`1`).

{{% /steps %}}

## Check that it works

gwr explain exits with 0 if no error concerns the API. Otherwise it prints the chains as far as it can, lists the findings below the line `findings` at the end, and exits with 1. See [Fix validation findings](/docs/guides/api-teams/fix-findings/).

## Related pages

{{< next-steps "docs/concepts/policies" "docs/concepts/policy-enforcement" "docs/guides/api-teams/routes" "reference/cli/gwr-explain" >}}
