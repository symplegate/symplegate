---
title: "spg gateway list"
description: "List the bundles of every gateway per environment."
weight: 3
---

spg gateway list prints one line per gateway, environment and bundle. A pipeline can run [spg render](/reference/cli/spg-render/) once for each line, so a new bundle needs no change to the pipeline.

A [bundle](/docs/overview/terms/#bundle) is the part of a gateway's APIs that spg render writes in one run, for one environment. A gateway without `bundles` has one bundle with all the APIs that it serves. With `bundles`, each entry is a bundle. It names the groups whose APIs it holds.

## Synopsis

{{< synopsis "spg-gateway-list" >}}

## Examples

### List the bundles

This gateway serves every API, in the bundles `finance` and `sales`:

{{< example "spg-gateway-list/platform/gateways/main.yaml" >}}

{{< output "spg-gateway-list/list" >}}

### List the hosts of each bundle

With `--format json`, each entry also lists the hosts of the APIs in the bundle. They help you set up the load balancer. The hosts stand in the groups, so name them with `--source`:

{{< output "spg-gateway-list/json" >}}

The bundle `sales` holds no API, so its list of hosts is empty.

## Inputs

- `--platform` names the platform, where spg finds the gateways and the environments. The text needs no other input. An error in a group does not stop it.
- `--source` names the groups, which the JSON needs for the hosts.
- The command takes no scope options and no `-f`.

spg reads the files below an input as [spg validate](/reference/cli/spg-validate/#inputs) does.

## Options

{{< options "spg-gateway-list" >}}

Without `--env`, spg lists every environment.

## Output

{{< tabs >}}

{{< tab name="Text" >}}
One line per gateway, environment and bundle: the names, separated by one space, sorted by gateway, environment and bundle. A gateway without `bundles` has lines with two names, such as `main prod`. A bundle has its line even if it holds no API in the environment. The text has no header, no summary and no hosts.
{{< /tab >}}

{{< tab name="JSON" >}}
An array with one object per line of the text, with the keys `gateway`, `environment`, `bundle` and `hosts`. `bundle` is missing for a gateway without `bundles`. `hosts` holds the host of every API in the bundle, after spg merges `group.<env>.yaml`, each once and sorted. It is `[]` if the bundle holds no API there.
{{< /tab >}}

{{< /tabs >}}

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | the list is complete |
| 1 | an error that can change the list; spg writes the findings to standard error and nothing to standard output |
| 2 | spg could not run: an unknown option or value, an input that it cannot read, no gateway, no environment, or an unknown `--env` |

These errors stop the list:

- `LOAD_*`, `SOURCE_KIND` and `SCHEMA` in a gateway.
- An error in a platform file or document that spg cannot read, because it could hold a gateway, or without `--env` an environment.
- An error about the name of a listed environment, or one that leaves it out, such as a wrong `apiVersion`.
- With `--format json`, an error that changes which APIs a bundle holds.

spg gateway list leaves every other finding to spg validate.

Here `--source` is missing, so spg finds none of the groups that `bundles` names. The list stops:

{{< output "spg-gateway-list/json-without-groups" >}}

An empty list would look like success, and a pipeline would deliver nothing. So spg stops with exit code 2 if it finds no gateway, no environment or not the environment that you name:

{{< output "spg-gateway-list/unknown-env" >}}

## See also

{{< next-steps "reference/cli/spg-validate" "docs/concepts/environments" "docs/overview/how-it-works" "docs/concepts/delivery" >}}
