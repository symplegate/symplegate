---
title: "Fix validation findings"
description: "Read what gwr validate reports, find the cause and correct it."
weight: 10
---

Read the findings of gwr validate and correct them. When you are done, gwr validate reports no error.

## What you need

- The files of the platform and of your group, such as a checkout of the configuration repository.
- gwr on your machine. See [Install gwr](/docs/get-started/install/).

## Steps

{{% steps %}}

### Run gwr validate

{{< output "fix-findings/validate" >}}

gwr validate checks all files in one run and reports every finding.

### Read the findings

Each line is one finding. In the first one:

- `groups/billing/contracts/sales/orders/orders-app.invoices.yaml` is the file, written from the path you named with `--source`.
- `6:9` is the line and the column of the value at fault.
- `error` is the severity: `error`, `warning` or `info`.
- `CONTRACT_PLAN` is the code of the rule.
- The rest is the message. It names fields by their path, such as `apis.invoices.plans.gold.rateLimit.per`.

A finding that gwr checks per environment ends with the environments in which it occurs, such as `(in prod)` or `(in prod, test)`. Findings about the policies of a route do, and so do findings that occur only once an override is merged.

The last line counts the errors, the warnings and the files in [scope](/docs/overview/terms/#scope), here every file that gwr read. Findings with severity `info` are listed but not counted.

### Correct each finding

Open the file at the line and column, and correct the value. The section [Typical findings](#typical-findings) shows how for the three findings above.

### Run gwr validate again

{{< output "fix-findings-fixed/validate" >}}

No error is left, so gwr validate exits with 0. The warning says that the contract ends in 19 days; a warning changes the exit code only with `--strict`. The command sets the [reference date](/docs/overview/terms/#reference-date) with `--now`, so that the output stays the same on every day.

gwr does not check a part with an error any further, so a correction can reveal a new finding. Run gwr validate until it reports no error.

{{% /steps %}}

## Check that it works

The last line of gwr validate reads `0 errors`, and the exit code is 0. With `--strict`, it also needs `0 warnings`.

In a pipeline, the exit code decides whether the check of the pull request passes. A pipeline that shows the findings in a view of its own reads `--format json` or `--format junit`; see [gwr validate](/reference/cli/gwr-validate/#output).

## Typical findings

### CONTRACT_PLAN

The contract names a plan that the API does not offer:

{{< example "fix-findings/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

Write one of the plans of the API, here `basic` or `gold`, or add the plan to the API in `group.yaml`.

### SCHEMA

A field is unknown, missing, or holds a value of the wrong type. In the contract above, `expire` stands for `expires`. Compare the field with the reference page of its kind, here [Contract](/reference/resources/contract/).

A misspelled name of a required field gives two findings: one for the unknown field, and one for the field that is missing.

### PLAN_RATE_LIMIT

The rate limit of a plan has a value that `gwr-rate-limit` does not accept. The message lists the values that `per` allows, so write `1m`:

{{< example "fix-findings/groups/billing/group.prod.yaml" >}}

The finding ends with `(in prod)`, because the value comes from `group.prod.yaml`.

### CONTRACT_EXPIRING and CONTRACT_EXPIRED

gwr validate warns with `CONTRACT_EXPIRING` from 30 days before the last day of a contract, and with `CONTRACT_EXPIRED` after it. To extend the contract, set a later date in `expires`. To end the access, delete the contract after its last day. See [Approve and manage access](/docs/guides/api-teams/approve-access/).

### OVERRIDE_STRUCTURE

An override adds a key that `group.yaml` lacks, changes the number of items in a list, turns a value into another kind, such as a map into a single value, or changes the `drop` of a route. See [Set values per environment](/docs/guides/api-teams/environment-values/).

## Related pages

{{< next-steps "reference/cli/gwr-validate" "docs/guides/api-teams/environment-values" "docs/guides/api-teams/approve-access" >}}
