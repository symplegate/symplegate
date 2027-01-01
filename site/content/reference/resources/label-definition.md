---
title: "LabelDefinition"
description: "The allowed values of a label, and whether every API must set it."
weight: 9
---

A `LabelDefinition` lists the values that a label of an API may take. A misspelled value then fails validation instead of keeping an API out of a binding without notice. The definition can also require every API to set the label. A label without a definition takes any value. [Restrict labels](/docs/guides/platform/labels/) shows how to use one.

| Property | Value |
| --- | --- |
| `apiVersion` | `symplegate.org/v1alpha1` |
| `kind` | `LabelDefinition` |
| Identity | `metadata.name`, the label key, such as `exposure` |
| Input | `--platform`; in the arrangement of these pages `platform/label-definitions/<name>.yaml` |
| Schema | [labeldefinition.json](/schemas/v1alpha1/labeldefinition.json) |

## Example

The label `exposure` takes one of three values. Every API must set it:

{{< example "resource-label-definition/platform/label-definitions/exposure.yaml" >}}

## Fields

Without `values`, the label takes any value. `values: []` allows none. The selectors of bindings may name only the values that the definition lists. The built-in labels `symplegate.org/group`, `symplegate.org/api` and `symplegate.org/version` have no definition.

{{% fields "labeldefinition" %}}

## Findings

spg validate reports the first three codes at the definition, and the others at the APIs and selectors that break it. Any resource can also get `SCHEMA` when it breaks the JSON Schema of its kind. Any file can also get `LOAD_YAML`.

| Code | Severity | Meaning |
| --- | --- | --- |
| `LOAD_NAME` | error | The name is not a valid name, such as a key with the prefix `symplegate.org/`. Such a definition defines no label. |
| `LOAD_DUPLICATE` | error | Another label definition has the same name. |
| `SOURCE_KIND` | error | A source holds the definition; only a platform input may. |
| `LABEL_VALUE` | error | An API sets the label to a value that `values` does not list. |
| `LABEL_MISSING` | error | An API lacks a label with `required: true`. |
| `SELECTOR_VALUE` | error | A selector names a value that `values` does not list. |

## Related kinds

{{< next-steps "reference/resources/policy-binding" "reference/resources/group" >}}
