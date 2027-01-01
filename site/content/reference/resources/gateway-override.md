---
title: "GatewayOverride"
description: "The values of a gateway for one environment or bundle."
weight: 12
---

A `GatewayOverride` changes the values of a [gateway](/reference/resources/gateway/) for one environment, for one bundle, or for both. spg merges it into the gateway. Nobody names it on the command line, so a pipeline cannot forget it.

| Property | Value |
| --- | --- |
| `apiVersion` | `symplegate.org/v1alpha1` |
| `kind` | `GatewayOverride` |
| Identity | `metadata.gateway` with `metadata.environment`, `metadata.bundle` or both |
| Input | `--platform`; in the arrangement of these pages `platform/gateways/<gateway>.<env>.yaml` |
| Schema | [gatewayoverride.json](/schemas/v1alpha1/gatewayoverride.json) |

## Example

In `prod` the gateway `main` runs four pods, and its agent asks the registry every 10 seconds:

{{< example "resource-gateway/platform/gateways/main.prod.yaml" >}}

The pods of the bundle `finance` get more memory for Envoy, in every environment:

{{< example "resource-gateway/platform/gateways/main.finance.yaml" >}}

spg workload render names the overrides it merged, in the order of merging:

{{< output "resource-gateway/finance" >}}

In `test` no override applies to the bundle `sales`:

{{< output "resource-gateway/sales" >}}

## Merging

spg merges a `GatewayOverride` as it merges a [GroupOverride](/reference/resources/group-override/): maps merge, and a single value replaces the value of the gateway. `null` is not allowed. Four points differ:

- A key need not exist in the gateway.
- A list replaces the list of the gateway, whatever its length.
- `kubernetes.credentialsVolume` is replaced as a whole, because a volume has one source.
- `apis` and `bundles` are not allowed. A gateway serves the same APIs in the same bundles in every environment.

The order is the gateway, then the override for the environment, then the one for the bundle, then the one for both. A later one wins.

- `metadata.name` is not allowed. The file name means nothing.
- `image` and `digest` of `envoy` or `agent` come together. spg reads the version from the tag, so a new tag needs its digest.
- `bundle.repository` can differ per environment, not per bundle, because spg appends the name of the bundle.

{{% fields "gatewayoverride" %}}

## Findings

An override gets the codes of its gateway, for the values it changes. Besides them:

| Code | Severity | Meaning |
| --- | --- | --- |
| `REF_NOT_FOUND` | error | `metadata.gateway` names no gateway, or `metadata.bundle` no bundle of that gateway. |
| `OVERRIDE_ENVIRONMENT` | error | `metadata.environment` names an environment that does not exist. |
| `LOAD_DUPLICATE` | error | Another override has the same gateway, environment and bundle. |
| `LOAD_NAME` | error | A name in `metadata` is not a valid name. |

spg merges no override with one of these findings.

## Related kinds

{{< next-steps "reference/resources/gateway" "reference/resources/environment" "reference/resources/group-override" >}}
