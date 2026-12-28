---
title: "Findings"
description: "Every code that gwr reports, with its severity and meaning."
weight: 3
---

gwr reports each problem that it finds in a configuration or a bundle as a finding. A finding has a code, a severity, the file, line and column, and a message. The code names the rule and stays the same from one release to the next.

## Severities

| Severity | Effect |
| --- | --- |
| `error` | The command exits with code 1. |
| `warning` | Only gwr validate with `--strict` exits with code 1. |
| `info` | No command fails because of it. |

Each code has one severity. Only `PUSH_SIGNATURE_INVALID` has a lower one, under the condition that the table names.

## Codes

The link to a code is the address of this page with `#` and the code, such as `#CONTRACT_PLAN`.

{{< findings >}}

## Related pages

{{< next-steps "docs/guides/api-teams/fix-findings" "reference/cli/gwr-validate" "docs/overview/terms" >}}
