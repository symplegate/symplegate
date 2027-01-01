---
title: "Fix validation findings"
description: "Read what spg validate reports, find the cause and correct it."
weight: 10
---

Read the findings of spg validate and correct them. When you are done, spg validate reports no error.

## What you need

- The files of the platform and of your group, such as a checkout of the configuration repository.
- spg on your machine. See [Install spg](/docs/get-started/install/).

## Steps

{{% steps %}}

### Run spg validate

{{< output "fix-findings/validate" >}}

spg validate checks all files in one run and reports every finding.

### Read the findings

Each line is one finding. In the first one:

- `groups/billing/contracts/sales/orders/orders-app.invoices.yaml` is the file, written from the path you named with `--source`.
- `6:9` is the line and the column of the value at fault.
- `error` is the severity: `error`, `warning` or `info`.
- `CONTRACT_PLAN` is the code of the rule. [Findings](/reference/findings/#CONTRACT_PLAN) says what each code means.
- The rest is the message. It names fields by their path, such as `apis.invoices.plans.gold.rateLimit.per`.

A finding that spg checks per environment names the environments where it occurs, such as `(in prod)` or `(in prod, test)`. Findings about the policies of a route are among them. So are findings that occur only once spg merges an override.

A finding that names a binding or an exemption by its name ends with its `reason`, after the environments, such as `(in prod): Baseline for APIs reachable from outside`. It tells you why the binding or the exemption exists.

The last line counts the errors, the warnings and the files in [scope](/docs/overview/terms/#scope), here every file that spg read. spg lists findings with severity `info` but does not count them.

### Correct each finding

Open the file at the line and column, and correct the value. Here the contract names a plan that the API does not offer, and misspells `expires`:

{{< example "fix-findings/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

- `CONTRACT_PLAN`: write a plan that the API offers, here `basic` or `gold`, or add the plan in `group.yaml`.
- `SCHEMA`: `expire` stands for `expires`. [Contract](/reference/resources/contract/) lists the fields. A misspelled required field gives two findings, one unknown and one missing.

The override for `prod` gives `per` a value that [`spg-rate-limit`](/policies/spg-rate-limit/) does not accept:

{{< example "fix-findings/groups/billing/group.prod.yaml" >}}

- `PLAN_RATE_LIMIT`: `per` takes only the values that the message lists, so write `1m`.

### Run spg validate again

{{< output "fix-findings-fixed/validate" >}}

No error is left, so spg validate exits with 0. The warning says that the contract ends in 19 days. A warning changes the exit code only with `--strict`. The command sets the [reference date](/docs/overview/terms/#reference-date) with `--now`, so that the output stays the same every day. To clear the warning, set a later date in `expires`. See [End access on a date](/docs/guides/api-teams/approve-access/#end-access-on-a-date).

spg does not check a part with an error any further, so a correction can reveal a new finding. Run spg validate until it reports no error.

{{% /steps %}}

## Check that it works

The last line of spg validate reads `0 errors`, and the exit code is 0. With `--strict`, it also needs `0 warnings`.

In a pipeline, the exit code decides whether the check of the pull request passes. A pipeline that shows the findings in a view of its own reads `--format json` or `--format junit`. See [spg validate](/reference/cli/spg-validate/#output).

## Related pages

{{< next-steps "reference/cli/spg-validate" "docs/guides/api-teams/environment-values" "docs/guides/api-teams/approve-access" >}}
