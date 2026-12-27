---
title: "Contract"
description: "Gives one client access to one API with one plan."
weight: 3
---

A `Contract` gives one client access to one API with one plan. It belongs to the group of the API, whose team approves it. It has no name: its `client` and `api` identify it. [Contracts and plans](/docs/concepts/contracts-and-plans/) explains how a client gets access, and [Approve and manage access](/docs/guides/api-teams/approve-access/) shows how to suspend, revoke and end a contract.

| Property | Value |
| --- | --- |
| `apiVersion` | `gatewright.org/v1alpha1` |
| `kind` | `Contract` |
| Identity | `spec.client` and `spec.api`; a contract has no `metadata.name` |
| Input | `--source` or `--platform`; in the arrangement of these pages `groups/<group-path>/contracts/<client-group-path>/<client>.<api>.yaml`, below the group of the API |
| Schema | [contract.json](/schemas/v1alpha1/contract.json) |

## Example

The client `orders-app` of `sales/orders` may call the API `invoices` of `billing` with the plan `gold`:

{{< example "resource-contract/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

## Fields

{{% fields "contract" %}}

## Findings

gwr validate reports these codes for a contract. Any resource can also get `SCHEMA`, when it breaks the JSON Schema of its kind, and any file `LOAD_YAML`.

| Code | Severity | Meaning |
| --- | --- | --- |
| `LOAD_DUPLICATE` | error | Another contract has the same client and API. |
| `SOURCE_GROUP` | error | A bound source holds the contract, but the group of its API is neither the group of the source nor below it. |
| `REF_FORM` | error | `client` or `api` does not have the form `<group-path>:<name>`. |
| `REF_NOT_FOUND` | error | The client or the API does not exist. |
| `SCOPE_UNCHECKED` | info | With `--context platform`, the group of the client or of the API is not loaded, so gwr cannot check the reference. |
| `CONTRACT_PLAN` | error | The API has no plan of this name. |
| `CONTRACT_ENVIRONMENT` | error | An item of `environments` names an environment that does not exist. |
| `CONTRACT_SUSPENDED_REASON` | error | `suspended: true` stands without `reason`. |
| `CONTRACT_OVERRIDE` | error | A key of `overrides` is no setting of `gwr-rate-limit`, its value breaks that setting, or the rate limit that results for the client breaks the `configSchema` of `gwr-rate-limit`. |
| `CONTRACT_EXPIRING` | warning | `expires` is the reference date or one of the 30 days after it. |
| `CONTRACT_EXPIRED` | warning | `expires` lies before the reference date. The contract grants no access. |

An expiry is always a warning, so time passing never makes gwr validate fail, unless you give `--strict`.

## Related kinds

{{< next-steps "reference/resources/group" "reference/resources/group-override" "reference/resources/policy-definition" >}}
