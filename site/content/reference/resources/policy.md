---
title: "Policy"
description: "A named policy of the platform: a policy definition with its settings, which entries use by name."
weight: 6
---

A `Policy` gives a policy definition and its settings a name, such as `partner-limit`. A policy entry uses it with `policy: <name>`, so many APIs share one set of settings. This kind holds the named policies of the platform. A group defines its own under `policies` in `group.yaml`, with the same fields. [Policies](/docs/concepts/policies/) explains how APIs use policies.

| Property | Value |
| --- | --- |
| `apiVersion` | `symplegate.org/v1alpha1` |
| `kind` | `Policy` |
| Identity | `metadata.name`, such as `partner-limit` |
| Input | `--platform`; in the arrangement of these pages `platform/policies/<name>.yaml` |
| Schema | [policy.json](/schemas/v1alpha1/policy.json) |

## Example

The named policy `partner-limit` lets at most 1000 requests per second through:

{{< example "resource-policy/platform/policies/partner-limit.yaml" >}}

The API `invoices` uses it, as in this excerpt of its `group.yaml`:

```yaml
policies:
  - policy: partner-limit
```

## Fields

`spec` holds only `ref`, `config` and `directions`. A named policy cannot name another one.

An entry looks for the name in its own group, then in each group above it, then on the platform. An entry in a platform binding looks only on the platform. A lower level cannot tighten a named policy. An entry that names it again changes only its directions.

{{% fields "policy" %}}

## Findings

spg validate reports these codes for a named policy, on the platform and under `policies` of a group. Any resource can also get `SCHEMA` when it breaks the JSON Schema of its kind. Any file can also get `LOAD_YAML`.

| Code | Severity | Meaning |
| --- | --- | --- |
| `LOAD_NAME` | error | The name is not a valid name. |
| `LOAD_DUPLICATE` | error | Another named policy of the platform has the same name. |
| `SOURCE_KIND` | error | A source holds the `Policy`; only a platform input may. A group writes its named policies under `policies`. |
| `POLICY_NAME_RESERVED` | error | The name starts with `spg-`. |
| `REF_NOT_FOUND` | error | The definition that `ref` names does not exist. |
| `REF_VERSION` | error | The definition exists, but no version matches `ref`. |
| `REF_FORM` | error | `ref` has no version: it names a definition as `<name>@<major>` or `<name>@<major>.<minor>.<patch>`. |
| `REF_CROSS_GROUP` | error | `ref` has the form `<group-path>:<name>`. |
| `POLICY_CONFIG` | error | `config` breaks the `configSchema` of the definition. |
| `POLICY_CREDENTIAL_LITERAL` | error | A setting for a secret holds a value instead of `{ credential: <path> }`. |
| `POLICY_FILE_NOT_FOUND` | error | A setting that takes a file names no file that exists. |
| `FILE_LOCATION` | error | Such a path starts with `/`, holds `://` or a backslash, leads out of its input, or goes through a symbolic link or a name that starts with `.`. |
| `POLICY_DIRECTION` | error | An item of `directions` is no direction of the definition. |

An entry that names a policy that exists neither in its group, nor above it, nor on the platform is `REF_NOT_FOUND` at the entry.

## Related kinds

{{< next-steps "reference/resources/policy-definition" "reference/resources/policy-binding" "reference/resources/group" >}}
