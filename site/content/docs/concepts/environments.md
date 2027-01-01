---
title: "Environments and overrides"
description: "How one configuration serves test and production, and what an override may change."
weight: 6
---

One configuration serves all your environments, such as `test` and `prod`. Each group describes its APIs once. An override holds the values that differ in one environment.

## Environments

An environment is a stage in which your APIs run. The platform team describes each one in a resource of the kind `Environment`:

{{< example "environments/platform/environments/prod.yaml" >}}

- **The name** is what other resources and commands use: `metadata.environment` of an override, `environments` of a contract, a binding or an exemption, and `--env` of spg validate and spg explain.
- **`secretStore`** names the store that holds the secrets of the environment. `type` is `vault`, `file` for files, or `env` for environment variables. In a `vault` or `file` store, the paths of secrets start below `pathPrefix`. An `env` store derives the name of a variable from the path.
- **A contract, a binding or an exemption** applies in every environment, unless its field `environments` lists some. `environments: []` lists none.

spg checks every group once as written and once for each environment, merged with its override for that environment. Without `--env`, spg validate checks every environment.

```mermaid
flowchart LR
  group["group.yaml"] --> checktest["checked for test"]
  group --> checkprod["checked for prod"]
  override["group.prod.yaml"] --> checkprod
  envtest["Environment test"] --> checktest
  envprod["Environment prod"] --> checkprod
```

## Secrets

No file holds a secret. Where a resource needs one, such as a key in the settings of a policy, it holds `{ credential: <path> }`, a path in the secret store. The path starts below the `pathPrefix` of the store, if it has one, so the same path works in every environment. spg validate reports a secret written in its place as `POLICY_CREDENTIAL_LITERAL`.

A client needs no such path. The secret store holds the hash of its secret at `<pathPrefix>/<group-path>/<client>`, unless the client sets `credential.path`. For `orders-app` of the group `sales/orders`, that is `kv/gateway/sales/orders/orders-app` in `prod` and `kv/gateway-test/sales/orders/orders-app` in `test`.

spg never connects to a secret store and never sees a secret. It checks only the paths. [Secrets and credentials](/docs/concepts/credentials/) explains what the store holds and how the agent reads it.

## Overrides

An override holds the values of one group that differ in one environment. It is a resource of the kind `GroupOverride`, which these pages call `group.<env>.yaml`. It names its group in `metadata.group` and its environment in `metadata.environment`. It has no name of its own.

This is the group `billing`:

{{< example "environments/groups/billing/group.yaml" >}}

And this is its override for `prod`:

{{< example "environments/groups/billing/group.prod.yaml" >}}

In `prod`, the API `invoices` sends its requests to another backend, and the plan `gold` has a rate limit of 200 requests per second instead of 100. `test` has no override, so `group.yaml` applies there as it is.

**Values, not structure.** An override changes values that `group.yaml` sets. It never adds or removes a client, an API or a plan. So every environment has the same clients, APIs and plans. An override merges with `group.yaml` by these rules:

- A map merges key by key. Every key must exist in `group.yaml`.
- A single value replaces the value in `group.yaml`.
- A list replaces the list in `group.yaml` as a whole and keeps its length. So an API keeps the number of its routes and policy entries, though a route or an entry may differ. The `drop` of a route stays as `group.yaml` sets it.
- An override may set the values of the secret store even if `group.yaml` lacks them: `credential.path` and `credential.version` of a client, and `upstreamTls.clientCertificate.version` of an API.
- A path to a file is relative to the file of the override.
- An override cannot unset a value. `null` is an error.
- An override holds no bindings and no exemptions. These limit themselves to environments with their field `environments`.

spg validate reports a key that an override adds, or a list of another length, as `OVERRIDE_STRUCTURE`. It reports an override for an environment that does not exist as `OVERRIDE_ENVIRONMENT`. A finding that occurs only after spg merges an override names its environment, such as `(in prod)`. Here the override for `prod` adds a plan `platinum` and sets `gold` to 0 requests:

{{< output "environments-mistakes/validate" >}}

## Related pages

{{< next-steps "docs/guides/platform/environments-and-secrets" "docs/guides/api-teams/environment-values" "docs/concepts/configuration" "reference/resources/environment" "reference/resources/group-override" >}}
