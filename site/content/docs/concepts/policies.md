---
title: "Policies"
description: "What a policy is, how an API uses one and in which order the policies of a route run."
weight: 4
---

A policy is a step that the gateway carries out for the requests or responses of an API, such as checking a token or limiting requests.

## Definition

Every policy has a definition, a resource of the kind `PolicyDefinition` that describes one version of the policy. It belongs to the platform. spg accepts it only from a platform input. A definition has two parts:

- `interface` is what teams see: the category, the directions, the default phase, the capabilities, the facts, and the settings, as a JSON Schema in `configSchema`.
- `implementation` tells the gateway how to carry out the policy.

Teams use only the name and the settings of a policy. So the implementation can change without changing any API, if the interface stays the same. Such a change is a new minor or patch version.

`message-log` is a custom policy, built as a Wasm module. It logs the metadata of every request and response, and their headers if the setting `includeHeaders` is `true`:

{{< example "policy-model/platform/policy-definitions/message-log/1.0.0.yaml" >}}

## Names and versions

- **Standard policies** are those that Symplegate provides, such as [`spg-jwt`](/policies/spg-jwt/) and [`spg-rate-limit`](/policies/spg-rate-limit/). The prefix `spg-` is theirs. spg validate reports it in any other name as `POLICY_NAME_RESERVED`. The platform team [imports their definitions](/docs/guides/platform/policy-catalog/).
- **Custom policies,** which your organization builds, take any other name, such as `message-log`.
- **A name says what a policy does,** not how it is built, so the implementation can change under the same name. It holds no version.
- **The version** stands in `metadata.version`, as `MAJOR.MINOR.PATCH`. A reference names a definition with a version. `spg-jwt@1` takes the highest version 1.x, and `spg-jwt@1.0.0` exactly that one. With `@1`, a new version 1.x reaches every API that uses the policy. An incompatible change comes as version 2, which an API takes with `@2`.

## How an API uses a policy

An API lists its policies under `policies`. Each item is a policy entry. Its `ref` names a definition, and its `config` holds the settings. spg validate checks the settings against the `configSchema` of the definition.

{{< example "policy-model/groups/billing/group.yaml" >}}

- **Routes.** A route runs the policies of the bindings, of its API and its own. Here only `POST /invoices` limits requests with `spg-rate-limit`. A request that matches no route takes the default route.
- **Drop.** `drop` leaves out a policy of the API on one route, here `spg-jwt` on the health check. A route cannot drop a policy that a [binding](/docs/concepts/policy-enforcement/) requires.
- **Named policies.** A named policy is a definition with its settings under a name of its own. The group `billing` defines `audit-log` under `policies`, and the API uses it with `policy: audit-log`. The platform defines named policies as resources of the kind `Policy`. An entry looks for the name in its own group, then in the groups above it, then on the platform.
- **Directions.** `directions: [response]` limits an entry to some of the directions of its definition.

On one route, the `ref` entries for one definition form one instance, the policy as it runs there. So do the entries for one named policy. The entries can come from several levels, such as a platform binding and the API. Their settings merge. A lower level may only tighten a setting, as [How policies are enforced](/docs/concepts/policy-enforcement/#levels) explains. An entry with an `id` forms an instance of its own. `drop` and spg explain name an instance by this id, or else by the name of its definition or named policy.

## Order

Each route has two chains. The request runs through one on its way to the backend, and the response through the other on its way back to the client. A policy runs in the directions of its definition: `request`, `response` or both. Each direction has phases in a fixed order:

```mermaid
flowchart LR
  client1([Client]) --> preauth
  subgraph Request
    preauth[pre-auth] --> auth[auth] --> postauth[post-auth] --> custom1[custom] --> preupstream[pre-upstream]
  end
  preupstream --> backend([Backend])
  backend --> postupstream
  subgraph Response
    postupstream[post-upstream] --> custom2[custom] --> preclient[pre-client]
  end
  preclient --> client2([Client])
```

- **Phase.** A policy runs in the default phase of its definition, or in `custom` if the definition names none. The phases put policies in the order they need: authentication in `auth`, and what depends on the caller's identity after it. Only a platform binding can set another phase, as [How policies are enforced](/docs/concepts/policy-enforcement/#phases) explains.
- **Within a phase,** the request runs the policies of the platform first, then those of the groups from the top down, then those of the API and of the route, each list in its order. The response runs them in reverse order, so the policies of the platform are the outermost on both sides.

spg explain shows the chains of a route, with the phase of each policy and where it comes from:

{{< output "policy-model/explain-post" >}}

[`spg-client-contract`](/policies/spg-client-contract/) and `spg-jwt` share the phase `auth`. A platform binding requires `spg-client-contract`, so it runs before the policy of the API. `audit-log` runs on both sides, because its definition has both directions.

On `GET /health`, the route drops `spg-jwt`:

{{< output "policy-model/explain-health" >}}

## Facts

A policy can need the result of an earlier one. A definition lists the facts it provides in `provides` and those it needs in `requires`. `spg-client-contract` provides `client-identity`, the client that calls. spg validate reports `RESOLVE_DEPENDENCY` if a policy needs a fact that no earlier policy of the request provides.

## Category and capabilities

Two fields of the interface say what a policy does, so rules can name policies without knowing each one.

The category says what a policy is for: `authentication`, `authorization`, `validation`, `traffic`, `transformation` or `logging`.

The capabilities say what a policy does with a request or a response:

| Capability | The policy |
| --- | --- |
| `reads-body` | reads the body |
| `modifies-headers` | sets, changes or removes headers |
| `modifies-body` | changes the body |
| `logs-metadata` | logs status, duration, route and client ID |
| `logs-headers` | logs the values of headers |
| `logs-body` | logs the body |
| `reads-secrets` | receives secrets from the secret store |
| `calls-external` | calls another service |
| `can-reject` | can reject the request |

A capability can depend on a setting, with `when`. `message-log` has `logs-headers` only if `includeHeaders` is `true`. The author of a definition declares its capabilities. spg trusts the declaration. A binding can require a category or forbid a capability for many APIs at once. Such a rule also covers a policy written later, because it names what policies do, not which ones exist.

## Related pages

{{< next-steps "docs/concepts/policy-enforcement" "docs/guides/api-teams/routes" "docs/guides/api-teams/explain-policies" "docs/concepts/request-flow" "docs/guides/custom-policies/policy-definition" "reference/resources/policy-definition" "reference/resources/policy" >}}
