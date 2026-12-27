---
title: "Restrict labels"
description: "Say which values a label takes and make every API set it, so that a typo fails validation."
weight: 6
---

Restrict a label that your bindings rely on to the values you allow, and make every API set it. gwr validate then rejects an API without the label. It also rejects a value that you do not allow, in an API or in a selector.

## What you need

- A configuration repository with the platform and the groups. These pages use `platform/` and `groups/`. See [Set up a configuration repository](/docs/guides/platform/configuration-repository/).
- The label that your bindings select by, here `exposure`. It tells who can reach an API. See [Require and forbid policies](/docs/guides/platform/require-and-forbid/).

## Steps

{{% steps %}}

### Write the label definition

Write a resource of the kind `LabelDefinition` below `platform/`:

{{< example "labels/platform/label-definitions/exposure.yaml" >}}

- `metadata.name` is the key of the label.
- `description` says what the label means. gwr explain shows it next to the label.
- `values` lists the values that the label may take. Without it, the label takes any value.
- `required: true` makes every API set the label.

gwr reads a label definition only from `--platform`.

### Find the APIs without the label

{{< output "labels-missing/validate" >}}

gwr validate reports each API without the label as `LABEL_MISSING`. It reports each value that `values` does not list as `LABEL_VALUE`. It fails until every API has the label, so merge `required: true` only once they all do.

### Set the label in every API

Each API team sets the label under `labels`, in the `group.yaml` of its group:

{{< example "labels/groups/billing/group.yaml" >}}

Keys and values have lower-case letters, digits and hyphens. A group passes no labels to its APIs. Select the APIs of a group with `gatewright.org/group`. The prefix `gatewright.org/` belongs to the built-in labels. gwr validate reports a key with this prefix as `LABEL_RESERVED`. A `group.<env>.yaml` can change the value of a label for one environment but cannot add a label.

### Check the configuration

{{< output "labels/validate" >}}

{{% /steps %}}

## Check that it works

gwr explain lists the labels of an API, each with the description of its definition:

{{< output "labels/explain" >}}

A typo now fails validation. Here the API sets `exposure: partnr`, and the binding `prod-baseline` selects `exposure: NotIn [internl]`:

{{< output "labels-typos/validate" >}}

## Related pages

{{< next-steps "docs/guides/platform/require-and-forbid" "docs/concepts/policy-enforcement" "reference/resources/label-definition" >}}
