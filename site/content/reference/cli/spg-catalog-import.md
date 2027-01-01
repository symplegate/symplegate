---
title: "spg catalog import"
description: "Copy the standard definitions of a release into a configuration."
weight: 9
---

spg catalog import copies the definitions of the [standard policies](/docs/overview/terms/#standard-policy) into your platform directory. spg carries these definitions, the [policy catalog](/docs/overview/terms/#policy-catalog), but no other command uses them. spg validate and [spg render](/reference/cli/spg-render/) know only the definitions in your repository.

The import only adds files. It never changes, moves or removes one. It needs no network and no Git.

## Synopsis

{{< synopsis "spg-catalog-import" >}}

## Examples

### Import some policies

{{< output "policy-catalog/import" >}}

Without `--policy`, spg imports every policy of the catalog.

### Import again

The platform now holds these versions, so a second run adds nothing:

{{< output "policy-catalog/again" >}}

### A directory that spg does not read

{{< output "policy-catalog/outside" >}}

## What it copies

For each policy, spg compares the versions in the catalog with those that the platform holds. It finds a definition by its `metadata.name` and `metadata.version`, wherever the file lies.

- **Update.** For each major version that the platform holds, spg adds the highest version of the catalog with the same major version, if it is higher.
- **New major version.** If the catalog holds a higher major version than the platform, or the platform holds no version of the policy, spg adds the highest version of the catalog.

| Catalog | Platform holds | Added |
| --- | --- | --- |
| 1.0.0, 1.1.0 | nothing | 1.1.0 |
| 1.0.0, 1.1.0 | 1.0.0 | 1.1.0 |
| 1.0.0, 1.1.0 | 1.1.0 | nothing |
| 1.1.0 | 1.2.0 | nothing |
| 1.1.0, 2.0.0 | 1.0.0 | 1.1.0 and 2.0.0 |
| 1.1.0, 2.0.0 | 2.0.0 | nothing |

## Where the files go

spg writes each definition to `<name>/<version>.yaml` below the directory that `--to` names. It creates missing directories. You may move the files afterwards.

- The directory is one that `--platform` names, or lies below it. spg refuses a directory whose files belong to a `--source`.
- Below the input, the path has no name that starts with `.` and no symbolic link, because spg reads neither. Write each name as the directory lists it, in the same letter case.
- spg overwrites no file. If a file that it would write exists, it writes nothing.
- If spg cannot write one of the files or its report, it removes the files that it has written.

## Inputs

- `--platform` names the platform, where spg looks for the versions that you hold.
- `--source` is accepted, so that a pipeline can pass the same inputs to every command. spg does not read the files of a source, not even those inside the platform. `--to` must not belong to a source.
- The command takes no scope options and no `-f`.

spg reads the files below `--platform` as [spg validate](/reference/cli/spg-validate/#inputs) does.

## Options

{{< options "spg-catalog-import" >}}

`--mirror` is for a platform that pulls images only from its own registry. A definition whose policy runs as a Wasm module or as a service names an image below `ghcr.io/symplegate`. With `--mirror registry.example.com/gateway`, spg writes `registry.example.com/gateway` in its place and keeps the rest of the name and the digest. spg copies no image. Copy it yourself before a gateway needs it.

## Output

{{< tabs >}}

{{< tab name="Text" >}}
One line `added <file>` per file, sorted by path. Then the findings. The last line counts both and names the release whose catalog you imported, such as `catalog of spg v0.2.0`. An spg that is no release writes `catalog of this version of spg`.
{{< /tab >}}

{{< tab name="JSON" >}}
{{< output "policy-catalog/json" >}}

`catalog` is the version of spg, or `""` for an spg that is no release. `added` is sorted by name and version. `findings` has the form that [spg validate](/reference/cli/spg-validate/#output) writes.
{{< /tab >}}

{{< /tabs >}}

## Findings

- [`CATALOG_MODIFIED`](/reference/findings/#CATALOG_MODIFIED) warns that your copy of a standard definition differs from the one in the catalog. Comments, the order of keys and the name of an image do not count. spg checks every copy in the platform, also of policies that `--policy` leaves out.
- [`LOAD_YAML`](/reference/findings/#LOAD_YAML) reports a file that is not valid YAML. It could hold a definition, so spg writes nothing. Unlike spg validate, the import also reports a [data file](/docs/overview/terms/#data-file) that a resource names. Give such a file another ending than `.yaml` or `.yml`.

spg catalog import leaves every other finding to spg validate.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | spg added the definitions or found nothing to add; warnings are allowed |
| 1 | a file of the platform is not valid YAML; spg wrote nothing |
| 2 | spg could not run: an unknown option or value, an input that it cannot read, a directory in `--to` that it does not accept, a file that exists, or one that it cannot write |

## See also

{{< next-steps "docs/guides/platform/policy-catalog" "docs/concepts/policies" "reference/resources/policy-definition" "reference/cli/spg-validate" >}}
