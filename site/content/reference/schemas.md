---
title: "JSON Schemas"
description: "The JSON Schemas of every kind, for editors and other tools."
weight: 10
---

Every kind has a JSON Schema, so your editor can complete and check a resource while you write it.

## Addresses

This site serves the schemas below `{{< site-url "schemas/v1alpha1/" >}}`, one file per kind, named after the kind in lower case.

| Kind | Schema |
| --- | --- |
| [Group](/reference/resources/group/) | [group.json](/schemas/v1alpha1/group.json) |
| [GroupOverride](/reference/resources/group-override/) | [groupoverride.json](/schemas/v1alpha1/groupoverride.json) |
| [Contract](/reference/resources/contract/) | [contract.json](/schemas/v1alpha1/contract.json) |
| [Environment](/reference/resources/environment/) | [environment.json](/schemas/v1alpha1/environment.json) |
| [PolicyDefinition](/reference/resources/policy-definition/) | [policydefinition.json](/schemas/v1alpha1/policydefinition.json) |
| [Policy](/reference/resources/policy/) | [policy.json](/schemas/v1alpha1/policy.json) |
| [PolicyBinding](/reference/resources/policy-binding/) | [policybinding.json](/schemas/v1alpha1/policybinding.json) |
| [Exemption](/reference/resources/exemption/) | [exemption.json](/schemas/v1alpha1/exemption.json) |
| [LabelDefinition](/reference/resources/label-definition/) | [labeldefinition.json](/schemas/v1alpha1/labeldefinition.json) |
| `Gateway` | [gateway.json](/schemas/v1alpha1/gateway.json) |
| `GatewayOverride` | [gatewayoverride.json](/schemas/v1alpha1/gatewayoverride.json) |
| `Ruleset` | [ruleset.json](/schemas/v1alpha1/ruleset.json) |

The schemas follow JSON Schema draft 2020-12. They refer to each other with relative `$ref`, so they work from any address as long as they stay together.

Below `adapters/` lies one schema for each value of `implementation.filter` that a policy definition can name. `adapters/<filter>.json` describes the settings that this built-in filter accepts. gwr checks the merged settings of such a policy against it and against the `configSchema` of the definition.

## In your editor

Editors that use the YAML language server, such as VS Code with the YAML extension, find the schema of a file in a comment or in their settings. They then complete the names of fields, show the description of a field, and mark what the schema rejects.

### A comment in the file

Name the schema in a comment at the top of the file, as in this excerpt of a `group.yaml`:

```yaml
# yaml-language-server: $schema={{< site-url "schemas/v1alpha1/group.json" >}}
apiVersion: gatewright.org/v1alpha1
kind: Group
```

The comment stands in the file, so it works in every arrangement.

### The settings of VS Code

The setting `yaml.schemas` of the YAML extension maps patterns of paths to schemas. For the arrangement of these pages, write this into the settings of your workspace:

```json {filename=".vscode/settings.json"}
{
  "yaml.schemas": {
    "{{< site-url "schemas/v1alpha1/group.json" >}}": "groups/**/group.yaml",
    "{{< site-url "schemas/v1alpha1/groupoverride.json" >}}": "groups/**/group.*.yaml",
    "{{< site-url "schemas/v1alpha1/contract.json" >}}": "groups/**/contracts/**/*.yaml",
    "{{< site-url "schemas/v1alpha1/environment.json" >}}": "platform/environments/*.yaml",
    "{{< site-url "schemas/v1alpha1/policydefinition.json" >}}": "platform/policy-definitions/*/*.yaml",
    "{{< site-url "schemas/v1alpha1/policy.json" >}}": "platform/policies/*.yaml",
    "{{< site-url "schemas/v1alpha1/policybinding.json" >}}": "platform/policy-bindings/*.yaml",
    "{{< site-url "schemas/v1alpha1/exemption.json" >}}": "platform/exemptions/*.yaml",
    "{{< site-url "schemas/v1alpha1/labeldefinition.json" >}}": "platform/label-definitions/*.yaml"
  }
}
```

gwr reads the kind of a resource from its content, but the editor goes by the path of the file. Adapt the patterns to your arrangement.

### A copy in your repository

The schemas on this site belong to the version of gwr that this site describes. To use those of the gwr you run, write them into your repository with [gwr schema export](/reference/cli/gwr-schema-export/):

{{< output "gwr-schema-export/export" >}}

A relative path in the comment starts at the file that holds it:

{{< example "gwr-schema-export/groups/billing/group.yaml" >}}

In `yaml.schemas`, a relative path starts at the root of the workspace, such as `schemas/group.json`.

## What a schema checks

A schema checks the structure of a resource: the names and types of its fields, fixed values, required fields, and the form of values such as dates. gwr validate reports what a schema rejects as `SCHEMA`, and an invalid name as `LOAD_NAME`. Only gwr validate checks every other rule, such as whether the plan of a contract exists. A file that your editor accepts can therefore still have findings.

A date must exist in the calendar. A tool checks this only if it asserts `format`. Otherwise it checks the form `YYYY-MM-DD` alone.

## See also

{{< next-steps "reference/cli/gwr-schema-export" "reference/resources" "reference/cli/gwr-validate" >}}
