---
title: "spg render"
description: "Produce the Envoy configuration as files."
weight: 5
---

spg render writes the files that Envoy needs for one gateway in one environment: the directory of a [bundle](/docs/overview/terms/#bundle), which [spg bundle](/reference/cli/spg-bundle/) packs. It first runs the checks of spg validate, and writes nothing if they find an error. It needs no network, no Git and no secret store. For the same configuration and reference date, a release of spg writes the same bytes on every platform.

## Synopsis

{{< synopsis "spg-render" >}}

## Examples

### Render a gateway in an environment

The gateway `main` serves the APIs `invoices` of `billing` and `orders` of `sales/orders`. spg render writes its files for `prod` into `out/`:

{{< output "spg-render/render" >}}

The summary line names the gateway and the environment. It counts only the files whose findings count for this bundle, so the file of the environment `test` is left out. The pipeline passes the date of the commit as `--now`, so every run for this commit writes the same files.

`out/` now holds:

```text
out/
├── bundle.json
├── envoy/
│   ├── cds.yaml
│   ├── lds.yaml
│   └── rds/
│       ├── billing.yaml
│       ├── spg---ingress.yaml
│       └── sales--orders.yaml
└── schedule/
    └── 1/
        └── envoy/
            └── rds/
                └── billing.yaml
```

`envoy/` holds the listeners and the clusters. `envoy/rds/` holds the routes of the public listener and of each group. `bundle.json` is the manifest. The contract of `orders-app` for `invoices` expires on 2027-03-31. So `schedule/1/` holds the routes of `billing` without it, for the [time slice](/docs/overview/terms/#time-slice) from 2027-04-01 on. [Bundle format](/reference/bundle/#rendered-directory) describes each file, and [How a request passes the gateway](/docs/concepts/request-flow/) what Envoy does with the listeners and routes.

### Render a preview

A pull request can render the groups that it changes. `--group` renders only the APIs of a group and of the groups below it:

{{< output "spg-render/group" >}}

`partial` marks a [preview](/docs/overview/terms/#preview). `out/` holds no routes of `sales/orders`. The routes of `billing` have the same bytes as in the whole bundle.

`--changed-files -` reads the changed paths from standard input, one per line. Here `changed.txt` names the `group.yaml` of `sales/orders`:

{{< output "spg-render/changed-files" >}}

spg renders `sales/orders`, and `billing` too, because the client `orders-app` of `sales/orders` has a contract for `invoices`. In a pipeline, pass the output of `git diff --name-only --no-renames origin/main...HEAD`, run in the root of the repository.

`-f` and `--context platform` make a preview as well, but they limit nothing. spg push refuses a preview with `BUNDLE_PARTIAL`, because the agent replaces the whole configuration of the gateway.

### Stop on a finding

Here the route of `invoices` has a template in its path:

{{< change "spg-render/route-template/groups/billing/group.yaml" >}}

{{< output "spg-render/route-template" >}}

spg render reports the finding with the code, place and message of spg validate, and writes nothing. Write `/invoices` instead. A route path is a prefix, so it takes `/invoices/7` as well. Warnings and findings with the severity `info` never stop spg render.

### Check the files with Envoy

`envoy --mode validate` does not read the files that its configuration names by path, so it cannot check `out/`. `--validation-dir` writes one more file per time slice, which holds everything that Envoy needs in one piece:

{{< output "spg-render/validation-dir" >}}

`check/` now holds `slice-0.yaml` and `slice-1.yaml`. Check each one with the official image that `envoy.image` of the gateway names, because another build of Envoy may refuse the files:

```bash
for f in check/slice-*.yaml; do envoy --mode validate -c "$f"; done
```

Envoy then finds, for example, a route to a cluster that does not exist. The files differ from the bundle in a few places:

- Each placeholder holds a test value. A client certificate becomes a test certificate, `CN=spg-test`, which spg carries for this check only.
- Each Wasm module becomes a tiny module that does nothing, because spg fetches nothing. With `--wasm-dir`, the files name the real modules, which check their own settings too.

The check does not prove the real secrets and certificates, the files below `sds/`, whether a host exists, or without `--wasm-dir` the real modules. `check/` is not part of the bundle.

### Write into an empty directory

spg render writes only into a directory that is empty or does not exist. Here `out/` holds the files of the run before:

{{< output "spg-render/not-empty" >}}

Remove the old files, or name another directory.

## Inputs

spg render reads the inputs as [spg validate](/reference/cli/spg-validate/#inputs) does. A `Gateway` is a platform resource, so spg accepts it only from a platform input. The files depend on the content of the resources, never on the names or places of their files.

One run renders one gateway, and one of its bundles if the gateway has `bundles`:

- `--gateway` names the gateway. You can leave it out if the inputs, with those of `-f`, hold one gateway.
- `--bundle` names the bundle. You can leave it out if the gateway has no `bundles` or only one.
- `--env` names one environment.

A missing or unknown name is exit code 2. The line names what the inputs hold:

{{< output "spg-render/unknown-gateway" >}}

### Checks

spg render runs the checks of spg validate for the environment, on every time slice. It reports what concerns the bundle:

- every finding in the [chain](/docs/overview/terms/#chain) of a route of an API that it renders;
- what lies in a platform resource, except rulesets, other gateways and environments, and gateway overrides for another gateway, environment or bundle that exists;
- what lies in a group whose APIs the bundle can hold, in its override for the environment, and in a contract for one of its APIs;
- a finding about a file as a whole, such as `LOAD_YAML`, if the file could hold one of these.

An error in a group that the bundle cannot hold does not stop spg render. spg validate reports the rest, such as `GATEWAY_API_UNSERVED` for an API that no gateway selects.

If no check finds an error, spg render checks the finished bundle, a preview too:

| Code | Meaning |
| --- | --- |
| [`RENDER_SUBSCRIPTIONS`](/reference/findings/#RENDER_SUBSCRIPTIONS) | Envoy would watch more files at once than `envoy.maxSubscriptions` of the gateway allows, 60 by default. |
| [`BUNDLE_SIZE`](/reference/findings/#BUNDLE_SIZE) | The files have more than 64 MiB together, or are more than 10000. |
| [`BUNDLE_AGENT_VERSION`](/reference/findings/#BUNDLE_AGENT_VERSION) | The bundle needs a newer agent than the one in `agent.image` of the gateway. The message names the feature that needs it. |
| [`BUNDLE_AGENT_BEHIND`](/reference/findings/#BUNDLE_AGENT_BEHIND) | A warning: the agent in `agent.image` is older than this spg. Upgrade the agents before you upgrade spg in the pipeline. |

While spg render builds the files, it works out from them which filters Envoy runs on each route, and compares them with the chain of the route. A difference is a bug in spg: exit code 2, and nothing is written.

## Options

{{< options "spg-render" >}}

- `--env` and `-o` are required. An empty value of `--gateway`, `--bundle`, `-o`, `--validation-dir` or `--wasm-dir` is invalid, so that an unset variable in a pipeline does not choose something else.
- `--now` sets the [reference date](/docs/overview/terms/#reference-date). Without it, spg takes today in UTC. A pipeline passes the date of the commit.
- `-o` and `--validation-dir` must be empty or not exist. spg creates missing directories above them and follows a link to a directory. Neither may be or lie in the other.
- `--wasm-dir` needs `--validation-dir`. It names an OCI image layout that holds each Wasm module of the bundle by its digest, such as the modules that `artifacts` of `bundle.json` lists. A module that is missing or has another digest is exit code 2. The files name each module by a path that starts with the value of `--wasm-dir`, so run Envoy in the directory in which you ran spg render.
- `--group`, `--changed-files`, `-f` and `--context platform` make a [preview](#render-a-preview). `--group` and `--changed-files` select groups as for [spg validate](/reference/cli/spg-validate/#options), and several of them add up. A preview that selects no API, such as for an empty list of changed files, is no error.
- spg render has no `--base` and no `--strict`. Only an error decides whether it writes.

## Output

{{< tabs >}}

{{< tab name="Text" >}}
One line per finding, then the summary line, as for [spg validate](/reference/cli/spg-validate/#output). The parenthesis says what spg render rendered: the gateway, the bundle if the gateway has `bundles`, the environment, and `partial` for a preview.
{{< /tab >}}

{{< tab name="JSON" >}}
The findings and the counts, as for spg validate:

{{< output "spg-render/json" >}}
{{< /tab >}}

{{< tab name="JUnit" >}}
One `testsuite` named `spg render`, with one `testcase` per file and one `failure` per error:

{{< output "spg-render/junit" >}}
{{< /tab >}}

{{< /tabs >}}

spg render writes the bundle only after all checks, and `bundle.json` as its last file. The report follows. If a file or the report cannot be written, spg render removes every file and directory that it wrote. A run that is killed leaves a directory without `bundle.json`: spg render refuses it because it is not empty, and spg bundle because the manifest is missing.

spg render does not name the overrides that it merged. [spg workload render](/reference/cli/spg-workload-render/) does.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | spg render wrote the files; warnings are allowed |
| 1 | at least one error |
| 2 | spg could not render: a missing, unknown or invalid option, an input that it cannot read, no gateway among the inputs, a missing or unknown gateway, bundle or environment, an `-o` or `--validation-dir` that is not empty or lies in the other, a `--wasm-dir` that is no OCI image layout or lacks a module, a file that it cannot write, or a bug in spg |

With exit code 1 or 2, spg render leaves nothing in `-o` and `--validation-dir`. With exit code 2, spg writes one line to standard error and nothing to standard output.

## See also

{{< next-steps "reference/bundle" "reference/cli/spg-bundle" "docs/concepts/delivery" "docs/concepts/request-flow" >}}
