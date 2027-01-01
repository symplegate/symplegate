---
title: "Findings"
description: "Every code that spg reports, with its severity and meaning."
weight: 3
---

This page lists every code that spg reports, with its severity and meaning. spg reports each problem as a finding with a code, a severity, the file, line and column, and a message. The code names the rule. It stays the same from one release to the next.

## Severities

| Severity | Effect |
| --- | --- |
| `error` | The command fails with exit code 1. |
| `warning` | The command does not fail, unless it is spg validate with `--strict`. |
| `info` | The command does not fail, not even with `--strict`. |

Each code has one severity, except [`PUSH_SIGNATURE_INVALID`](#PUSH_SIGNATURE_INVALID). It is a warning if the environment of the bundle sets `trust.verify.bundle.mode` to `warn`.

## Codes

The codes are sorted by name. To link to a code, add `#` and the code to the address of this page, such as [`#CONTRACT_PLAN`](#CONTRACT_PLAN).

{{< findings >}}

## See also

{{< next-steps "docs/guides/api-teams/fix-findings" "reference/cli/spg-validate" "docs/overview/terms" >}}
