---
title: "Set up a configuration repository"
description: "Choose an arrangement for the files of your configuration and give every team its place."
weight: 1
---

Set up the Git repository that holds your configuration, so that every team changes its own part and nothing else. gwr validate then rejects a change that defines resources of another team, and your Git host asks the right team for each review.

## What you need

- A Git repository on a host that assigns reviewers by path, such as GitHub with a `CODEOWNERS` file.
- The list of teams and the groups each one owns. Here the platform team owns the platform, and the teams of `billing`, `sales` and `sales/orders` own their groups.
- gwr on your machine; see [Install gwr](/docs/get-started/install/).

## Steps

{{% steps %}}

### Choose an arrangement

gwr reads only the files and directories that you name on the command line. It takes what a resource is from its content, never from the name or place of its file, so any arrangement works. These pages use this one:

```text
platform/                          # the platform team
├── environments/<env>.yaml
├── policy-definitions/<name>/<version>.yaml
├── policies/<name>.yaml
├── policy-bindings/<name>.yaml
├── exemptions/<name>.yaml
├── label-definitions/<name>.yaml
└── gateways/<name>.yaml
groups/
├── billing/                       # the team of billing
│   ├── group.yaml
│   ├── group.<env>.yaml
│   └── contracts/<client-group-path>/<client>.<api>.yaml
└── sales/                         # the team of sales
    ├── group.yaml
    └── orders/                    # the team of sales/orders
        └── group.yaml
```

Give each team a directory of its own, the platform team as well, and nest the directories as the groups nest. The contracts for an API lie with the group of the API, because its team approves them; see [Request access to an API](/docs/guides/consumers/request-access/).

Keep other YAML files, such as the configuration of your pipeline, out of these directories. gwr warns about a YAML file below an input that is no resource and that no resource names (`FILE_UNUSED`).

### Put the platform in its directory

The platform team writes its environments, policy definitions, named policies, bindings, exemptions, label definitions and gateways below `platform/`. gwr accepts these [platform resources](/docs/overview/terms/#platform-resource) only from an input named with `--platform`. In a source, gwr reports them as `SOURCE_KIND`.

### Give every group its group.yaml

Create a `group.yaml` for each group, with the group path and the e-mail address of its team as `owner`. The team adds its clients and APIs later.

{{< example "configuration-repository/groups/sales/group.yaml" >}}

A top-level group needs an `owner`; a group below another inherits that owner unless it sets its own. A group above another needs a `group.yaml` of its own, even if it has no clients or APIs: without `groups/sales/group.yaml`, gwr reports `GROUP_MISSING` for `sales/orders`.

### Bind every source to its group

Name the platform with `--platform` and the directory of each team with `--source <group-path>=<path>`, a [bound source](/docs/concepts/configuration/#bound-sources). A bound source accepts only the groups, overrides and contracts of its group and of the groups below it. Run gwr from the root of the repository, because paths in options are relative to the working directory.

{{< output "configuration-repository/validate" >}}

`groups/sales/orders/` lies inside `groups/sales/`. A file belongs to the input with the longest path, so the files below `groups/sales/orders/` belong to the source of `sales/orders`. If one team owns both groups, `--source sales=groups/sales/` covers both. If one team owns all groups, `--source groups/` without a group path is enough: it accepts every group.

### Give every team its place in CODEOWNERS

Assign each input to its team, one line per input:

```text {filename=".github/CODEOWNERS"}
/.github/CODEOWNERS     @your-org/platform
/platform/              @your-org/platform
/groups/billing/        @your-org/billing
/groups/sales/          @your-org/sales
/groups/sales/orders/   @your-org/orders
```

For each file, the last line that matches wins, so the line of `groups/sales/orders/` stands below the line of `groups/sales/`. The platform team owns `CODEOWNERS` itself, so no team can change its own line. `CODEOWNERS` only asks for reviews: to require them, protect the main branch with the rule "Require review from Code Owners".

### Keep the inputs in one place

gwr has no default inputs: every command, and every job of your pipeline, needs the same `--platform` and `--source` options. Write them down once, such as in a script, and add a `--source` and a line in `CODEOWNERS` for every new team.

{{< callout type="warning" >}}
gwr checks only the files and directories that `--platform` and `--source` name.
{{< /callout >}}

{{% /steps %}}

## Check that it works

Open a pull request that changes `groups/billing/group.yaml`: your Git host asks the team of `billing` for the review.

Then check that a team cannot define what belongs to another. Here the team of `sales/orders` moves the contract of `orders-app` from `groups/billing/contracts/sales/orders/` into its own directory:

{{< example "configuration-repository-wrong-source/groups/sales/orders/contracts/orders-app.invoices.yaml" >}}

gwr validate rejects it, because a contract belongs to the group of its API:

{{< output "configuration-repository-wrong-source/validate" >}}

With `--source groups/` alone, gwr accepts the moved file. Only the review of the `sales/orders` team, which asks for the access, would then stand between the file and the main branch.

## Related pages

{{< next-steps "docs/concepts/configuration" "docs/concepts/groups-apis-clients" "reference/cli/gwr-validate" >}}
