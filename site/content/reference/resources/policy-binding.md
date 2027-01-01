---
title: "PolicyBinding"
description: "Requires, forbids or moves policies for every API that its selector matches."
weight: 7
---

A `PolicyBinding` sets rules for every API that its selector matches. It can require policies, which spg adds to every route. It can require a category, so that every route needs one of the policies that the binding lists. It can also forbid policies by definition or by capability, and move a policy to another phase. This kind holds the bindings of the platform, which reach all groups. A group writes its own under `policyBindings` in `group.yaml`, without `phase` and `place`. A group's bindings reach the APIs of the group and the groups below it. [How policies are enforced](/docs/concepts/policy-enforcement/) explains bindings. [Require and forbid policies](/docs/guides/platform/require-and-forbid/) shows how to write one.

| Property | Value |
| --- | --- |
| `apiVersion` | `symplegate.org/v1alpha1` |
| `kind` | `PolicyBinding` |
| Identity | `metadata.name`, such as `partner-baseline` |
| Input | `--platform`; in the arrangement of these pages `platform/policy-bindings/<name>.yaml` |
| Schema | [policybinding.json](/schemas/v1alpha1/policybinding.json) |

## Example

In `prod`, the binding `partner-baseline` matches every API whose label `exposure` is not `internal`, including an API without the label. It adds [`spg-rate-limit`](/policies/spg-rate-limit/) with 1000 requests per second, requires [`spg-client-contract`](/policies/spg-client-contract/) for authentication, and forbids every policy that logs bodies:

{{< example "resource-policy-binding/platform/policy-bindings/partner-baseline.yaml" >}}

## Fields

An entry of `require` has one of three forms:

| Form | Effect |
| --- | --- |
| `ref`, optionally with `config`, `directions`, `id` and `phase` | adds the policy to every route |
| `policy` | adds a named policy to every route |
| `category` with `oneOf` | adds nothing; every route needs one of the policies in `oneOf` |

The keys of `selector` are label keys. Each value is one of these expressions. All keys must match. `{}` matches every API that the binding reaches.

| Expression | Matches an API that |
| --- | --- |
| `partner` | has the label with this value |
| `In [partner, external]` | has the label with one of the values |
| `NotIn [internal]` | does not have the label, or has it with another value |
| `Exists` | has the label, with any value |
| `DoesNotExist` | does not have the label |
| `Under [sales]` | belongs to `sales` or a group below it; only for `symplegate.org/group` |

In a flow mapping, quote an expression with brackets: `{ exposure: "NotIn [internal]" }`.

{{% fields "policybinding" %}}

## Findings

spg validate reports these codes for a binding, on the platform and under `policyBindings` of a group. Any resource can also get `SCHEMA` when it breaks the JSON Schema of its kind. Any file can also get `LOAD_YAML`.

| Code | Severity | Meaning |
| --- | --- | --- |
| `LOAD_NAME` | error | The name is not a valid name. |
| `LOAD_DUPLICATE` | error | Another binding of the platform has the same name. |
| `SOURCE_KIND` | error | A source holds the binding; only a platform input may. A group writes its bindings under `policyBindings`. |
| `BINDING_EMPTY` | error | The binding has none of `require`, `forbid` and `place`, or only empty ones. |
| `BINDING_PHASE` | error | A `phase` in `require` or `place` does not exist for a direction of the policy, or names a direction that the definition lacks. |
| `BINDING_ONEOF_CATEGORY` | error | A definition in `oneOf` has another category than `category`. |
| `BINDING_NO_MATCH` | warning | The binding matches no API in any of its environments, or its selector names a group that does not exist. spg does not report it with `--context platform`. |
| `SELECTOR_SYNTAX` | error | An expression is not a value, `In [...]`, `NotIn [...]`, `Exists`, `DoesNotExist` or `Under [...]`, or uses `Under` with a key other than `symplegate.org/group`. |
| `SELECTOR_VALUE` | error | The expression names a value that the label definition does not list. |
| `LABEL_RESERVED` | error | A key starts with `symplegate.org/` but is no built-in label. |
| `REF_NOT_FOUND` | error | An environment, definition or named policy that the binding names does not exist. |
| `REF_VERSION` | error | The definition exists, but no version matches the reference. |
| `REF_FORM` | error | A reference has a form that its field does not allow. Entries and `oneOf` take `<name>@<major>` or `<name>@<major>.<minor>.<patch>`; `forbid.definitions` and `place` take `<name>` or `<name>@<major>`. |
| `REF_CROSS_GROUP` | error | A reference has the form `<group-path>:<name>`. |
| `POLICY_PHASE_OUTSIDE_BINDING` | error | A group binding has `place` or an entry with `phase`. |
| `RESOLVE_REQUIRE_FORBID_CONFLICT` | error | A binding forbids a policy that another binding requires, or one binding does both. |
| `RESOLVE_CONFLICT` | error | Platform bindings set different phases for one policy, or bindings of one level set different values for one setting. |

The entries of `require` also get the codes of [policy entries](/reference/resources/group/#policy-entries) and of [chains](/reference/resources/group/#chains), such as `RESOLVE_CONFIG` or `RESOLVE_DEPENDENCY`. A route that does not meet a requirement is `RESOLVE_REQUIREMENT_UNMET` at its API.

## Related kinds

{{< next-steps "reference/resources/exemption" "reference/resources/label-definition" "reference/resources/policy" "reference/resources/policy-definition" >}}
