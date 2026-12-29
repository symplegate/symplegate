---
title: "GroupOverride"
description: "The values of a group that differ in one environment."
weight: 2
---

A `GroupOverride` holds the values of one group that differ in one environment, such as another backend in `prod`. gwr merges it into the group for that environment. It changes values that `group.yaml` sets, but adds no client, API or plan. These pages call it `group.<env>.yaml`. [Environments and overrides](/docs/concepts/environments/) explains overrides. [Set values per environment](/docs/guides/api-teams/environment-values/) shows how to write one.

| Property | Value |
| --- | --- |
| `apiVersion` | `gatewright.org/v1alpha1` |
| `kind` | `GroupOverride` |
| Identity | `metadata.group` and `metadata.environment`; an override has no `metadata.name` |
| Input | `--source` or `--platform`; in the arrangement of these pages `groups/<group-path>/group.<env>.yaml` |
| Schema | [groupoverride.json](/schemas/v1alpha1/groupoverride.json) |

## Example

In `prod`, the API `invoices` of `billing` sends its requests to another backend. The plan `gold` lets 200 requests through instead of 100:

{{< example "resource-group-override/groups/billing/group.prod.yaml" >}}

## Fields

`spec` has the fields of the `spec` of a [Group](/reference/resources/group/). None of them is required. gwr merges `spec` into `group.yaml` by these rules:

- Maps merge key by key. A single value replaces the value in `group.yaml`.
- A list replaces the list in `group.yaml` as a whole. It keeps its length. So the routes and the policy entries of an API keep their number, but each can change.
- Every key outside a list item must exist in `group.yaml`. Only `credential.path` and [`credential.version`](/docs/guides/consumers/rotate-credentials/#if-the-client-pins-a-version) of a client and `upstreamTls.clientCertificate.version` of an API may be new.
- A value keeps its kind: a map stays a map and a list a list. No value can be null, so an override cannot remove a value.
- An override cannot change `drop` of a route. A route that it replaces repeats its `drop`.

{{% fields "groupoverride" %}}

## Findings

gwr validate reports these codes for an override. Any resource can also get `SCHEMA` when it breaks the JSON Schema of its kind. Any file can also get `LOAD_YAML`.

| Code | Severity | Meaning |
| --- | --- | --- |
| `LOAD_NAME` | error | A segment of `metadata.group`, or `metadata.environment`, is not a valid name. |
| `LOAD_DUPLICATE` | error | Another override has the same group and environment. |
| `SOURCE_GROUP` | error | A bound source holds the override, but its group is neither the group of the source nor below it. |
| `GROUP_MISSING` | error | The group of the override has no `Group` among the inputs. |
| `OVERRIDE_ENVIRONMENT` | error | `metadata.environment` names an environment that does not exist. gwr merges nothing. |
| `OVERRIDE_STRUCTURE` | error | The override adds a key that `group.yaml` lacks, changes the length of a list or the kind of a value, or changes `drop` of a route. gwr leaves that value out and merges the rest. |

The codes of a [Group](/reference/resources/group/#findings) apply to the merged result in every environment. A finding that occurs only in the merged result points to the value in `group.<env>.yaml` that causes it. It ends with its environments, such as `(in prod)`.

## Related kinds

{{< next-steps "reference/resources/group" "reference/resources/environment" >}}
