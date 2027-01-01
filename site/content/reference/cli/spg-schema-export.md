---
title: "spg schema export"
description: "Write the JSON Schemas into a directory."
weight: 4
---

spg schema export writes the JSON Schemas of every kind into a directory. Your editor and other tools can then use the schemas that spg validate uses.

## Synopsis

{{< synopsis "spg-schema-export" >}}

## Examples

{{< output "spg-schema-export/export" >}}

The command prints nothing. It writes into `schemas/`:

- one file per kind, named after the kind in lower case: `contract.json`, `environment.json`, `exemption.json`, `gateway.json`, `gatewayoverride.json`, `group.json`, `groupoverride.json`, `labeldefinition.json`, `policy.json`, `policybinding.json`, `policydefinition.json` and `ruleset.json`;
- below `adapters/`, one file for each value of `implementation.filter` that a policy definition can name, `adapters/<filter>.json`.

## Inputs

The command reads no configuration. It needs only the directory to write to, which you name with `-o`. If it does not exist, spg creates it and the directories above it. It overwrites the files with these names. It leaves every other file as it is.

## Options

{{< options "spg-schema-export" >}}

## Output

Nothing on standard output. The files follow JSON Schema draft 2020-12. They refer to each other with relative `$ref`, so keep them together. Every field of the kinds has a description, which your editor shows. [JSON Schemas](/reference/schemas/) explains how an editor finds them.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | spg wrote every file |
| 2 | no `-o`, an argument, an unknown option, or a directory that spg cannot write |

With exit code 2, spg writes one line to standard error and nothing to standard output.

## See also

{{< next-steps "reference/schemas" "reference/resources" "reference/cli/spg-validate" >}}
