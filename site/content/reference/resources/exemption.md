---
title: "Exemption"
description: "Lets one API deviate from a binding until a date."
weight: 8
---

An `Exemption` lets one API deviate from a binding until a date. With `mode: skip`, it removes a policy that a binding requires. With `replace`, it puts another policy in its place. With `allow`, it permits a policy that a binding forbids. This kind holds the exemptions from platform bindings. An exemption from a group binding stands under `exemptions` in the `group.yaml` of that group. [Grant exemptions](/docs/guides/platform/exemptions/) shows how to write one.

| Property | Value |
| --- | --- |
| `apiVersion` | `gatewright.org/v1alpha1` |
| `kind` | `Exemption` |
| Identity | `metadata.name`, such as `invoices-health` |
| Input | `--platform`; in the arrangement of these pages `platform/exemptions/<name>.yaml` |
| Schema | [exemption.json](/schemas/v1alpha1/exemption.json) |

## Example

The binding `client-contract` requires [`gwr-client-contract`](/policies/gwr-client-contract/). The exemption `invoices-health` removes the policy from the route `GET /health` of `billing:invoices`, through the end of 2027-03-31:

{{< example "resource-exemption/platform/exemptions/invoices-health.yaml" >}}

## Fields

- `ref` names a definition without a version. The exemption covers the policies of that definition, whatever their version.
- `scope.api` names one API. A platform exemption writes it as `<group-path>:<name>`. A group exemption writes an API of its own group by name, or an API of the group or a group below it as `<group-path>:<name>`.
- `scope.routes` lists declared routes of the API by `path` and `methods`. Without it, the exemption covers every route, including the default route.
- `expires` lies at most 180 days after the reference date. The exemption applies through the end of that day in UTC.
- A binding with `exemptible: false` allows no exemption.

{{% fields "exemption" %}}

## Findings

gwr validate reports these codes for an exemption, on the platform and under `exemptions` of a group. Any resource can also get `SCHEMA` when it breaks the JSON Schema of its kind. Any file can also get `LOAD_YAML`.

| Code | Severity | Meaning |
| --- | --- | --- |
| `LOAD_NAME` | error | The name is not a valid name. |
| `LOAD_DUPLICATE` | error | Another exemption of the platform has the same name. |
| `SOURCE_KIND` | error | A source holds the exemption; only a platform input may. A group writes its exemptions under `exemptions`. |
| `EXEMPTION_EXPIRES_MISSING` | error | `expires` is missing. |
| `EXEMPTION_TOO_LONG` | error | `expires` lies more than 180 days after the reference date. |
| `EXEMPTION_EXPIRING` | warning | `expires` is the reference date or one of the 30 days after it. |
| `EXEMPTION_EXPIRED` | warning | `expires` lies before the reference date. The exemption exempts nothing. |
| `EXEMPTION_WILDCARD` | error | `scope.api` or the `path` of a route in `scope.routes` holds `*`. |
| `EXEMPTION_REPLACEMENT` | error | `mode: replace` has no `replacement`, or another mode has one. |
| `EXEMPTION_SCOPE` | error | A group exemption names an API outside the group and the groups below it. |
| `EXEMPTION_LEVEL` | error | A group exemption names a policy that only bindings of another level require or forbid. The exemption belongs to the level of the binding. |
| `EXEMPTION_NOT_EXEMPTIBLE` | error | The exemption would cover a binding with `exemptible: false`. |
| `EXEMPTION_ROUTE_NOT_FOUND` | error | A route in `scope.routes` is no declared route of the API with this `path` and these `methods`. |
| `EXEMPTION_DIRECTION` | error | The replacement does not run in every direction of the policy it replaces. |
| `EXEMPTION_UNUSED` | warning | The exemption matches nothing in any of its environments. |
| `REF_NOT_FOUND` | error | The definition, binding, API or environment that the exemption names does not exist. |
| `REF_FORM` | error | `ref` has a version, or `scope.api` of a platform exemption does not have the form `<group-path>:<name>`. |
| `REF_CROSS_GROUP` | error | `binding` has the form `<group-path>:<name>`. |
| `SCOPE_UNCHECKED` | info | With `--context platform`, the group of `scope.api` is not loaded, so gwr cannot check the API. |

The `replacement` also gets the codes of [policy entries](/reference/resources/group/#policy-entries) and of [chains](/reference/resources/group/#chains), such as `RESOLVE_CONFIG`, or `RESOLVE_FORBIDDEN` if a binding forbids it.

## Related kinds

{{< next-steps "reference/resources/policy-binding" "reference/resources/group" "reference/resources/policy-definition" >}}
