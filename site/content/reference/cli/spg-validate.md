---
title: "spg validate"
description: "Check a configuration against the resource model and the platform's rules."
weight: 1
---

spg validate checks a configuration against the resource model and the rules of the platform. If an API runs a validator, spg also loads its OpenAPI or WSDL document as the validator does ([Validate requests against OpenAPI or WSDL](/docs/guides/api-teams/validate-requests/#validate)). It reports every finding in one run. It reads only the files that you name. It needs no network and no Git.

## Synopsis

{{< synopsis "spg-validate" >}}

## Examples

### Check a whole configuration

This contract names a plan that the API `invoices` does not offer:

{{< example "spg-validate/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

{{< output "spg-validate/validate" >}}

spg finds an error, so it exits with code 1.

### Check one group

`--group sales` checks the groups `sales` and `sales/orders` and the contracts for their APIs. The contract above belongs to `billing`, so spg does not report it:

{{< output "spg-validate/group" >}}

### Check a file before you add it

`-f -` reads resources from standard input. Here `contract.yaml` holds the same contract with the plan `gold`. It takes the place of the contract with the same client and API. spg reports only its findings:

{{< output "spg-validate/file" >}}

### Check what a change affects

`--changed-files -` reads the changed paths from standard input, one per line. Here `changed.txt` names the `group.yaml` of `sales/orders`. Its client `orders-app` has a contract, so spg checks that contract too:

{{< output "spg-validate/changed-files" >}}

In a pipeline, pass the output of `git diff --name-only --no-renames origin/main...HEAD`, run in the root of the repository.

### Check a repository that holds only some groups

`--context platform` tells spg that the inputs hold the platform and only some of the groups. spg cannot check a reference into a group that it has not loaded. Nor can it compare a host or a client ID with those of such a group. It reports each check that it cannot make with the severity `info`:

{{< output "spg-validate/context" >}}

## Inputs

spg reads only the files that you name with these options. Paths are relative to the working directory.

| Option | Reads | May define |
| --- | --- | --- |
| `--platform <path>` | a file, or a directory with everything below it; at least one is required | resources of every kind |
| `--source <path>` | a file or a directory | groups, overrides and contracts of any group |
| `--source <group-path>=<path>` | a file or a directory | groups, overrides and contracts of this group and the groups below it |
| `-f <file>`, `-f -` | a file, or standard input | resources of every kind |

- Below a directory, spg reads every file that ends in `.yaml` or `.yml`. A file whose first document has the key `apiVersion` holds resources. Any other such file is a [data file](/docs/overview/terms/#data-file), such as an OpenAPI document. If no resource names it, spg warns with `FILE_UNUSED`. This warning also catches a misspelt `apiVersion`. spg reads a file with another ending only if a resource names it. It skips files and directories whose names start with `.` and follows no symbolic links.
- spg reads the identity of a resource from its content, never from the name or the place of its file.
- A platform resource in a source is the error `SOURCE_KIND`. A resource in a bound source that belongs to another group is the error `SOURCE_GROUP`.
- A file that several inputs reach belongs to the input with the longest path. The same path in two inputs is exit code 2.
- A resource from `-f` takes the place of the resource with the same identity, or adds one. `SOURCE_KIND` and `SOURCE_GROUP` do not apply to it. You can give `-f -` once, but not together with `--changed-files -`.
- With `--context platform`, the inputs must still hold the `group.yaml` of every group above a group that they hold.

[Configuration and inputs](/docs/concepts/configuration/) explains the inputs.

## Options

{{< options "spg-validate" >}}

spg reports the findings of the resources in scope. `--group`, `--changed-files` and `-f` each add resources to it. Without them, the scope is everything that spg reads. spg loads every input either way, to resolve references.

- `--group` adds a group, the groups below it and the contracts for their APIs.
- `--changed-files` adds what each path affects. A group adds itself, the groups below it and every contract for their clients and APIs. An override adds the same, for its environment only. A contract adds itself. A platform resource adds the groups that it can affect. A policy definition also adds every environment with `services`. A path that does not exist counts as deleted. It adds everything that its input may define. A file that spg does not read, such as a `README.md`, adds nothing.
- `--env` checks only these environments. The checks on `group.yaml` itself always run.
- spg takes each item of `--group` and `--env` as written and removes no spaces.
- `--strict` makes a warning count as an error for the exit code. A finding with the severity `info` never counts.
- `--now` sets the [reference date](/docs/overview/terms/#reference-date), which the help of spg validate calls the validation date. It decides whether a contract or an exemption has expired.
- `--base` names a directory with the state before the change. spg checks only that it can read the directory. It uses nothing in it.
- You can give `--changed-files` once. Every other option that takes one value keeps the last value given.

## Output

{{< tabs >}}

{{< tab name="Text" >}}
One line per finding, `<file>:<line>:<column>: <severity> <code> <message>`, sorted by file, line, column, code and message. The last line counts the errors, the warnings and the files in scope. Findings with the severity `info` stand in the list but not in the count. With `--group`, `-f`, `--changed-files` or `--env`, the last line also names the scope and the environments:

{{< output "spg-validate/env" >}}

The message of a finding can end with four additions, in this order:

- `on <api> <route>`, or `on <n> routes (first: <api> <route>)`: the routes whose policies have the problem.
- `from <date>`: the problem occurs from this date on, in a later [time slice](/docs/overview/terms/#time-slice).
- `(in prod, test)`: the environments in which the problem occurs, for a problem that spg finds per environment.
- `: <reason>`: the `reason` of each binding and exemption that the message names by its name, in their order, separated by `; `. An equal reason appears once.
{{< /tab >}}

{{< tab name="JSON" >}}
One object with the findings and the counts. `findings` is `[]` if there are none.

{{< output "spg-validate/json" >}}
{{< /tab >}}

{{< tab name="JUnit" >}}
One `testsuite` named `spg validate`, with one `testcase` per file and one `failure` per error, its code as `type`. Warnings and findings with the severity `info` stand in the `system-out` of the file's `testcase`, one per line.

{{< output "spg-validate/junit" >}}
{{< /tab >}}

{{< /tabs >}}

A message names fields by their path. It never shows the value of a secret.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | no error; warnings are allowed, unless you give `--strict` |
| 1 | at least one error |
| 2 | spg could not check: an unknown option or value, no `--platform`, an input or a file that it cannot read, or an unknown `--group` or `--env` |

With exit code 2, spg writes one line to standard error and nothing to standard output, in every format:

{{< output "spg-validate/no-platform" >}}

## See also

{{< next-steps "docs/guides/api-teams/fix-findings" "docs/concepts/configuration" "reference/cli/spg-explain" >}}
