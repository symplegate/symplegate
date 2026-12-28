---
title: "Configuration and inputs"
description: "What a configuration consists of and how gwr finds its files."
weight: 1
---

A configuration consists of the resources that describe your APIs and their rules, and of the data files that they name. gwr reads exactly the files that you name on the command line. The name or place of a file means nothing to it.

## Resources

A resource is one YAML document with these fields:

- `apiVersion` is always `gatewright.org/v1alpha1`.
- `kind` says what the resource is, such as `Group` or `Environment`.
- `metadata` holds its name, except for an override and a contract (see [below](#the-content-says-what-a-resource-is)).
- `spec` holds everything else. The [JSON Schema](/reference/schemas/) of each kind lists its fields.

A file can hold several resources, separated by `---`. This file holds a whole configuration: one environment, and one group with one API.

{{< example "configuration-one-file/config/gatewright.yaml" >}}

{{< output "configuration-one-file/validate" >}}

## The platform and the groups

A configuration has two parts. The groups hold what the teams own: their clients, their APIs and the contracts between them. The platform holds what applies to every group.

| Part | Kinds | Written by |
| --- | --- | --- |
| a group | `Group`, `GroupOverride`, `Contract` | API teams and client teams |
| the platform | every other kind, such as `Environment`, `PolicyDefinition`, `PolicyBinding` and `Gateway` | the platform team |

Resources of every kind but `Group`, `GroupOverride` and `Contract` are [platform resources](/docs/overview/terms/#platform-resource). [Groups, APIs and clients](/docs/concepts/groups-apis-clients/) explains the groups.

## Inputs

You name the files with two options. Each takes a file or a directory. You can repeat each option.

| Option | May define |
| --- | --- |
| `--platform <path>` | resources of every kind; at least one is required |
| `--source <path>` | groups, overrides and contracts of any group |
| `--source <group-path>=<path>` | groups, overrides and contracts of this group and the groups below it |

- Below a directory, gwr reads every file that ends in `.yaml` or `.yml`. It skips files and directories whose names start with `.` and follows no symbolic links.
- A platform resource in a source is the error `SOURCE_KIND`. A platform input may also hold groups, so a configuration with a single owner needs only `--platform`, as above.
- A file that two inputs reach belongs to the input with the longer path: `--platform teams/platform/` inside `--source teams/` is a platform input.
- Paths are relative to the working directory. gwr knows no repository root and needs no Git.

## The content says what a resource is

gwr tells resources apart by their identity, which it reads from the content only:

- `kind` and `metadata.name` for most kinds,
- `metadata.version` as well for a policy definition,
- `metadata.group` and `metadata.environment` for an override,
- `client` and `api` for a contract.

If you move or rename a file, nothing changes. A file read on its own, in a diff or a log, still says what it holds. Two resources with one identity are the error `LOAD_DUPLICATE`.

gwr prescribes no arrangement of files, because organizations differ in their structure and in their words. Your pipeline knows your arrangement and passes it to gwr. These pages use this one:

```text
platform/                      # --platform platform/
├── environments/
├── policy-definitions/
├── policies/
├── policy-bindings/
├── exemptions/
├── label-definitions/
└── gateways/
groups/                        # --source groups/
├── billing/
│   ├── group.yaml
│   ├── group.prod.yaml
│   └── contracts/sales/orders/orders-app.invoices.yaml
└── sales/
    ├── group.yaml
    └── orders/
        └── group.yaml
```

## Bound sources

A Git host assigns reviewers by path, for example with a `CODEOWNERS` file. To gwr a path means nothing, so a file below the path of one team could define any group. A bound source closes this gap. The files below it may define only its group and the groups below it.

Here the team of `sales/orders` has put a contract for `billing:invoices` into its own directory:

{{< example "configuration-sources/groups/sales/orders/contracts/orders-app.invoices.yaml" >}}

With one source for all groups, gwr finds nothing wrong:

{{< output "configuration-sources/validate" >}}

With one source per team, gwr reports the contract:

{{< output "configuration-sources/validate-bound" >}}

A contract belongs to the group of its API. With a source per team, only the files of `billing` can hold a contract for `billing:invoices`. So only the team of `billing` can approve it.

## Data files

A resource can name another file by its path, such as an OpenAPI document in the field `openapi` of an API. Such a file is a data file. The field decides what the file must hold, not its name.

- A path is relative to the file that names it and uses `/`.
- The file must lie inside the input of the resource that names it, or gwr reports `FILE_LOCATION`. A team cannot pull in a file of another team.
- gwr warns with `FILE_UNUSED` about a YAML file below an input that is no resource and that no resource names. Often its `apiVersion` is missing or misspelled.

## Related pages

{{< next-steps "docs/concepts/groups-apis-clients" "docs/guides/platform/configuration-repository" "reference/cli/gwr-validate" >}}
