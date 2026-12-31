---
title: "gwr catalog import"
description: "Copy the standard definitions of a release into a configuration."
weight: 9
---

gwr catalog import copies the definitions of the [standard policies](/docs/overview/terms/#standard-policy) into your platform directory. gwr carries these definitions, the [policy catalog](/docs/overview/terms/#policy-catalog), but no other command uses them. gwr validate and [gwr render](/reference/cli/gwr-render/) know only the definitions in your repository.

The import only adds files. It never changes, moves or removes one. It needs no network and no Git.

## Synopsis

{{< synopsis "gwr-catalog-import" >}}

## Examples

### Import some policies

{{< output "policy-catalog/import" >}}

Without `--policy`, gwr imports every policy of the catalog.

### Import again

The platform now holds these versions, so a second run adds nothing:

{{< output "policy-catalog/again" >}}

### A directory that gwr does not read

{{< output "policy-catalog/outside" >}}

## What it copies

For each policy, gwr compares the versions in the catalog with those that the platform holds. It finds a definition by its `metadata.name` and `metadata.version`, wherever the file lies.

- **Update.** For each major version that the platform holds, gwr adds the highest version of the catalog with the same major version, if it is higher.
- **New major version.** If the catalog holds a higher major version than the platform, or the platform holds no version of the policy, gwr adds the highest version of the catalog.

| Catalog | Platform holds | Added |
| --- | --- | --- |
| 1.0.0, 1.1.0 | nothing | 1.1.0 |
| 1.0.0, 1.1.0 | 1.0.0 | 1.1.0 |
| 1.0.0, 1.1.0 | 1.1.0 | nothing |
| 1.1.0 | 1.2.0 | nothing |
| 1.1.0, 2.0.0 | 1.0.0 | 1.1.0 and 2.0.0 |
| 1.1.0, 2.0.0 | 2.0.0 | nothing |

## Where the files go

gwr writes each definition to `<name>/<version>.yaml` below the directory that `--to` names. It creates missing directories. You may move the files afterwards.

- The directory is one that `--platform` names, or lies below it. gwr refuses a directory whose files belong to a `--source`.
- Below the input, the path has no name that starts with `.` and no symbolic link, because gwr reads neither. Write each name as the directory lists it, in the same letter case.
- gwr overwrites no file. If a file that it would write exists, it writes nothing.
- If gwr cannot write one of the files or its report, it removes the files that it has written.

## Inputs

- `--platform` names the platform, where gwr looks for the versions that you hold.
- `--source` is accepted, so that a pipeline can pass the same inputs to every command. gwr does not read the files of a source, not even those inside the platform. `--to` must not belong to a source.
- The command takes no scope options and no `-f`.

gwr reads the files below `--platform` as [gwr validate](/reference/cli/gwr-validate/#inputs) does.

## Options

{{< options "gwr-catalog-import" >}}

`--mirror` is for a platform that pulls images only from its own registry. A definition whose policy runs as a Wasm module or as a service names an image below `ghcr.io/andreaseri/gatewright`. With `--mirror registry.example.com/gateway`, gwr writes `registry.example.com/gateway` in its place and keeps the rest of the name and the digest. gwr copies no image. Copy it yourself before a gateway needs it.

## Output

{{< tabs >}}

{{< tab name="Text" >}}
One line `added <file>` per file, sorted by path. Then the findings. The last line counts both and names the release whose catalog you imported, such as `catalog of gwr v0.2.0`. A gwr that is no release writes `catalog of this version of gwr`.
{{< /tab >}}

{{< tab name="JSON" >}}
{{< output "policy-catalog/json" >}}

`catalog` is the version of gwr, or `""` for a gwr that is no release. `added` is sorted by name and version. `findings` has the form that [gwr validate](/reference/cli/gwr-validate/#output) writes.
{{< /tab >}}

{{< /tabs >}}

## Findings

- [`CATALOG_MODIFIED`](/reference/findings/#CATALOG_MODIFIED) warns that your copy of a standard definition differs from the one in the catalog. Comments, the order of keys and the name of an image do not count. gwr checks every copy in the platform, also of policies that `--policy` leaves out.
- [`LOAD_YAML`](/reference/findings/#LOAD_YAML) reports a file that is not valid YAML. It could hold a definition, so gwr writes nothing. Unlike gwr validate, the import also reports a [data file](/docs/overview/terms/#data-file) that a resource names. Give such a file another ending than `.yaml` or `.yml`.

gwr catalog import leaves every other finding to gwr validate.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | gwr added the definitions or found nothing to add; warnings are allowed |
| 1 | a file of the platform is not valid YAML; gwr wrote nothing |
| 2 | gwr could not run: an unknown option or value, an input that it cannot read, a directory in `--to` that it does not accept, a file that exists, or one that it cannot write |

## See also

{{< next-steps "docs/guides/platform/policy-catalog" "docs/concepts/policies" "reference/resources/policy-definition" "reference/cli/gwr-validate" >}}
