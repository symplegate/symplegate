---
title: "Write a policy definition"
description: "Describe your policy for the teams that use it: what it is for, where it runs, what it can do and which settings it takes."
weight: 2
---

Describe a custom policy in a policy definition, so that teams can use it in their APIs and bindings can require or forbid it. Here you describe `country-allow-list`, a Wasm module that lets in only callers from the countries in its settings.

## What you need

- The module or the service that carries out the policy, as an image in your registry, with its digest. A built-in filter needs neither. A service outside the pods needs an address that the gateways reach instead. To choose, see [Choose how to build a policy](/docs/guides/custom-policies/choose/).
- For a policy from another repository, the definition that its author publishes. Copy it into your platform inputs, as [Adopt a policy from another repository](/docs/guides/platform/adopt-a-policy/) shows.
- Write access to the platform inputs. spg reads policy definitions only from `--platform`.

## Steps

{{% steps %}}

### Name the policy and its version

Write the definition as a resource of the kind `PolicyDefinition` in your platform inputs, one file per version. This is the definition of the example policy `country-allow-list`, which its author keeps next to the code:

{{< example "policies/country-allow-list/definition/country-allow-list/1.0.0.yaml" >}}

- `metadata.name` says what the policy does, not how it is built. The prefix `spg-` belongs to the standard policies. spg validate reports it in any other name as `POLICY_NAME_RESERVED`. See [Names and versions](/docs/concepts/policies/#names-and-versions).
- `metadata.version` has the form `MAJOR.MINOR.PATCH`. Entries name the definition with the major version, as `country-allow-list@1`. They get the highest version 1.x. A change that breaks the entries of teams needs version 2.0.0.

### Set the category, directions and phase

- `category` says what the policy is for: `authentication`, `authorization`, `validation`, `traffic`, `transformation` or `logging`. A binding that requires a category accepts only definitions of that category. `country-allow-list` decides who may call, so it is `authorization`.
- `directions` says whether the policy runs on the request, the response or both.
- `defaultPhase` sets the phase per direction. Without it, the policy runs in `custom`. [Policies](/docs/concepts/policies/#order) shows the phases and their order. In `pre-auth`, `country-allow-list` turns callers away before any policy checks their credentials.

### Declare what the policy can do

`capabilities` lists what the policy does with a message, such as `reads-body` or `can-reject`. [Policies](/docs/concepts/policies/) explains each one. Declare every capability that applies, because bindings forbid policies by their capabilities. spg takes your word for them. `[]` declares none.

An item can depend on a setting. With `when: config.reject`, the policy has `can-reject` only while its setting `reject` is `true`. The setting must be a boolean at the top of `configSchema`. With `directions`, an item counts only where the policy runs in one of them.

### Describe the settings

`configSchema` is a JSON Schema of draft 2020-12. spg validate checks the `config` of every entry against it. It checks the merged settings of each route against the whole schema, `required` included. `false` means the policy takes no settings. Give every setting a `description` so that teams know what it does.

Settings can come from several levels, such as a binding and an API. `x-merge` says how a lower level may change a value that a higher level set. [Levels](/docs/concepts/policy-enforcement/#levels) explains the values `min`, `max`, `intersect` and `override`. A setting without `x-merge` is locked.

`min` and `max` work on numbers, booleans (`false` before `true`), durations (`x-type: duration`), and strings with `enum`, in the order of the enum. `intersect` works on arrays. Here a route can tighten the `countries` of its API, and a lower level can turn `reject: false` into `true`, never back. A default does not count as the value of a higher level. A binding that relies on `reject: true` must set it.

`x-type` says what a value is, and spg checks it:

| `x-type` | The value |
| --- | --- |
| `credential` | a secret, which an entry gives as `{ credential: <path> }`, a path in the secret store; spg reports a secret written in its place as `POLICY_CREDENTIAL_LITERAL` |
| `file` | the path of a data file, relative to the file of the entry; with `x-from: api.openapi` or `api.wsdl`, the path in that field of the API, if no level sets one |
| `duration` | a time such as `500ms`, `5s` or `1m` |
| `cidr` | a network such as `10.0.0.0/8` |

A Wasm module reads no files, and neither does a service without `local`. spg reports `x-type: file` in their definitions as `DEF_ADAPTER_SCHEMA`. A service gets no credentials. spg reports `x-type: credential` in an `extProc` definition as `RENDER_CREDENTIAL_TARGET`.

### Name the facts

Skip this step if your policy neither needs nor provides a fact. A fact is a name for the result of a policy, such as `client-identity`, which [`spg-client-contract`](/policies/spg-client-contract/) provides. List the facts that your policy provides under `provides`, and those it needs under `requires`. spg validate reports `RESOLVE_DEPENDENCY` if no earlier policy of the request provides a fact that a policy requires. It warns with `DEF_FACT_UNPROVIDED` about a fact that no definition provides, such as a misspelled one.

spg itself looks for two facts. Provide `client-identity` only from a Wasm module that tells the gateway the client and its plan, as `spg-client-contract` does. Behind any other policy with this fact, `spg-contract-rate-limit` rejects every request. Provide `plan-limits` if it applies the limit of the client's plan in place of [`spg-contract-rate-limit`](/policies/spg-contract-rate-limit/). Otherwise spg validate warns that the plans of an API have no effect.

### Say how the gateway runs it

`implementation` belongs to you alone: teams never see it. For a built-in filter, `type: envoy` names the filter with `filter`. The `configSchema` must then fit the settings that the filter accepts, or spg reports `DEF_ADAPTER_SCHEMA`. [spg schema export](/reference/cli/spg-schema-export/) writes these settings into `adapters/<filter>.json`. For a Wasm module, `type: wasm` names the module with `image` and `digest`. For a service, `type: extProc` names the `service`, its `timeout`, its `onFailure` and the parts of the message in `needs`. `service` carries the version of the image, such as `json-depth-limit-1-0-0`, so that a new image runs next to the old one. The definition of a [local service](/docs/overview/terms/#local-service) also names its image and digest under `local`. Without `local`, the service runs outside the pods. Each [environment](/reference/resources/environment/#fields) that uses the policy names the address of the service under `services`.

The platform team decides where a service runs. It keeps `local`, or removes it from every version with that `service`. spg reports two definitions with the same `service`, one with `local` and one without, as [`DEF_SERVICE_IMAGE_CONFLICT`](/reference/findings/#DEF_SERVICE_IMAGE_CONFLICT). The definition does not say how the code is built: with the SDK, without it, or in another language. See [Choose how to build a policy](/docs/guides/custom-policies/choose/).

### Check the definition

{{< output "policy-definition/validate" >}}

spg checks every definition, even one that no API uses yet.

{{% /steps %}}

## Check that it works

Use the policy in an API. Here `billing:invoices` lets in callers from three countries, and its route `/invoices/export` only those from one:

{{< example "policy-definition/groups/billing/group.yaml" >}}

{{< output "policy-definition/explain" >}}

The policy runs in `pre-auth`, before `spg-client-contract`. On the route, `countries narrowed from api` shows that the route has tightened the list of its API. A route that adds a country, such as `[DE, FR]`, gets `RESOLVE_LOOSENED`.

## Related pages

{{< next-steps "docs/guides/custom-policies/choose" "docs/concepts/policies" "docs/guides/platform/require-and-forbid" "reference/resources/policy-definition" >}}
