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
- `CONTRACT_PLAN` is the code of the rule. [Findings](/reference/findings/#CONTRACT_PLAN) says what each code means.
- The rest is the message. It names fields by their path, such as `apis.invoices.plans.gold.rateLimit.per`.

A finding that gwr checks per environment names the environments where it occurs, such as `(in prod)` or `(in prod, test)`. Findings about the policies of a route are among them. So are findings that occur only once gwr merges an override.

A finding that names a binding or an exemption by its name ends with its `reason`, after the environments, such as `(in prod): Baseline for APIs reachable from outside`. It tells you why the binding or the exemption exists.

The last line counts the errors, the warnings and the files in [scope](/docs/overview/terms/#scope), here every file that gwr read. gwr lists findings with severity `info` but does not count them.

### Correct each finding

Open the file at the line and column, and correct the value. Here the contract names a plan that the API does not offer, and misspells `expires`:

{{< example "fix-findings/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

- `CONTRACT_PLAN`: write a plan that the API offers, here `basic` or `gold`, or add the plan in `group.yaml`.
- `SCHEMA`: `expire` stands for `expires`. [Contract](/reference/resources/contract/) lists the fields. A misspelled required field gives two findings, one unknown and one missing.

The override for `prod` gives `per` a value that [`gwr-rate-limit`](/policies/gwr-rate-limit/) does not accept:

{{< example "fix-findings/groups/billing/group.prod.yaml" >}}

- `PLAN_RATE_LIMIT`: `per` takes only the values that the message lists, so write `1m`.

### Run gwr validate again

{{< output "fix-findings-fixed/validate" >}}

No error is left, so gwr validate exits with 0. The warning says that the contract ends in 19 days. A warning changes the exit code only with `--strict`. The command sets the [reference date](/docs/overview/terms/#reference-date) with `--now`, so that the output stays the same every day. To clear the warning, set a later date in `expires`. See [End access on a date](/docs/guides/api-teams/approve-access/#end-access-on-a-date).

gwr does not check a part with an error any further, so a correction can reveal a new finding. Run gwr validate until it reports no error.

{{% /steps %}}

## Check that it works

The last line of gwr validate reads `0 errors`, and the exit code is 0. With `--strict`, it also needs `0 warnings`.

In a pipeline, the exit code decides whether the check of the pull request passes. A pipeline that shows the findings in a view of its own reads `--format json` or `--format junit`. See [gwr validate](/reference/cli/gwr-validate/#output).

## Related pages

{{< next-steps "reference/cli/gwr-validate" "docs/guides/api-teams/environment-values" "docs/guides/api-teams/approve-access" >}}
