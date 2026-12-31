---
title: "How policies are enforced"
description: "How the platform and groups require, forbid and place policies for many APIs."
weight: 5
---

Bindings let the platform team and the team of a group require, forbid and move policies for many APIs at once.

## Bindings

A binding is a rule for every API that its selector matches. There are two kinds:

- A platform binding is a resource of the kind `PolicyBinding`. It applies to the APIs of all groups.
- A group binding stands under `policyBindings` in a group. It applies to the APIs of the group and of the groups below it.

A binding does one or more of these things:

- **`require`** inserts policies into every route of the APIs it matches. Its entries look like those of an API: a definition with `ref` and its settings, or a named policy with `policy`. The API team can neither remove a required policy nor change its order.
- **`require` with a category** inserts nothing. `{ category: authentication, oneOf: [gwr-client-contract@1, gwr-jwt@1] }` requires every route to run one of the policies listed. The API team chooses which, as [Protect an API](/docs/guides/api-teams/protect-an-api/#check-what-the-platform-requires) shows.
- **`forbid`** names capabilities or definitions that no API it matches may use. gwr judges a policy by the capabilities it has with its settings. [`message-log`](/docs/concepts/policies/#definition) logs headers only with `includeHeaders: true`. Only then does a binding that forbids `logs-headers` forbid it.
- **`place`** moves a policy to another phase wherever an API uses it, without inserting it, as [Phases](#phases) explains.

`environments` limits a binding to some environments. `reason` says why it exists. This platform binding applies in `prod` to every API without the label `exposure: internal`:

{{< example "policy-enforcement/platform/policy-bindings/prod-baseline.yaml" >}}

It requires [`gwr-rate-limit`](/policies/gwr-rate-limit/) with at most 1000 requests per second and forbids every policy that logs headers or bodies.

## Selectors

A selector names the labels that an API must have for the binding to apply. All its keys must match. `{}` matches every API in reach of the binding.

| Expression | Matches an API that |
| --- | --- |
| `partner` | has the label with this value |
| `In [partner, external]` | has the label with one of the values |
| `NotIn [internal]` | does not have the label, or has it with another value |
| `Exists` | has the label, with any value |
| `DoesNotExist` | does not have the label |
| `Under [sales]` | belongs to the group or to a group below it; only for `gatewright.org/group` |

A binding that protects selects with `NotIn`. An API that lacks the label then gets the stricter policies, not the weaker ones. A label definition restricts the values of a label and can require every API to set it. So a typo fails validation instead of keeping an API out of a binding. See [Restrict labels](/docs/guides/platform/labels/).

gwr explain lists the APIs that a binding matches, per environment:

{{< output "policy-enforcement/binding" >}}

## Levels

Policies and rules come from five levels, from highest to lowest:

```mermaid
flowchart TB
  levelplatform["platform: platform bindings without environments"]
  levelenvironment["environment: platform bindings with environments"]
  levelgroup["group: the bindings of the API's group and of the groups above it,<br/>each first without and then with environments"]
  levelapi["API: the policies of the API"]
  levelroute["route: the policies of the route"]
  levelplatform -->|may tighten| levelenvironment -->|may tighten| levelgroup -->|may tighten| levelapi -->|may tighten| levelroute
```

The API's group and each group above it form levels of their own, from the top down. For an API of `sales/orders`, the level of `sales` comes before that of `sales/orders`. Within a group, as on the platform, the bindings with `environments` form a level below those without.

**A lower level may only tighten.** The entries for one policy merge into one instance, from the highest level down. A lower level may make a setting stricter, never weaker. The definition says for each setting what stricter means, with `x-merge`:

| `x-merge` | A lower level may |
| --- | --- |
| none | only repeat the value: the setting is locked |
| `min` | set a value that is less or equal |
| `max` | set a value that is greater or equal |
| `intersect` | set a list that holds only values of the inherited list, not an empty one; for networks also smaller networks inside them |
| `override` | set any value |

The API `invoices` lists `gwr-rate-limit` again with 100 requests per second. That adds no second limit. It tightens the 1000 of `prod-baseline`, because `requests` has `x-merge: min`. The group `billing` requires its named policy `audit-log` for all its APIs:

{{< example "policy-enforcement/groups/billing/group.yaml" >}}

gwr explain shows where each policy comes from, in each environment:

{{< output "policy-enforcement/explain" >}}

In `prod`, the line of `gwr-rate-limit` says `requests narrowed from platform binding prod-baseline`. In `test`, `prod-baseline` does not apply. The limit of the API is the only one.

**Prohibitions hold on every level.** A lower level cannot lift a prohibition. Only an [exemption](#exemptions) can. If the API raises its limit to 2000 and adds `message-log` with `includeHeaders: true`, gwr validate reports the higher limit as `RESOLVE_LOOSENED` and the forbidden policy as `RESOLVE_FORBIDDEN`:

{{< output "policy-enforcement-mistakes/validate" >}}

Both findings occur only in `prod`, because `prod-baseline` applies only there. They end with its reason. A binding that forbids what another requires is `RESOLVE_REQUIRE_FORBID_CONFLICT`. gwr never settles such a conflict. Validation fails until one of the bindings changes.

## Phases

The API team cannot choose the phase of a policy. A policy runs in the default phase of its definition. So the order of the policies stays as the platform team designed it. A limit per client, for example, runs after the policy that identifies the client. Only a platform binding sets another phase, in two ways:

- `phase` in a `require` entry sets the phase of the policy that the entry inserts.
- `place` moves a policy wherever an API uses it, such as [`gwr-jwt`](/policies/gwr-jwt/) after [`gwr-client-contract`](/policies/gwr-client-contract/) for the APIs of `sales`.

The phases decide the order of the policies on a route, as [Policies](/docs/concepts/policies/#order) explains. Two platform bindings that set different phases for one policy are `RESOLVE_CONFLICT`.

## Exemptions

An exemption lets one API deviate from a binding until a date.

- **`skip`** removes a required policy, **`replace`** puts another policy in its place, and **`allow`** permits a forbidden one.
- **The level that issued the rule grants the exemption,** so the team that set a rule approves every deviation from it. An exemption from a platform binding is a resource of the kind `Exemption`, which gwr accepts only from a platform input. One from a group binding stands under `exemptions` in that group.
- **It covers one API,** all its routes or some of them, in all environments or some.
- **It always expires.** `expires` lies at most 180 days after the reference date. gwr validate also checks the configuration after that date. It marks what fails then with `from <date>`. gwr explain lists the change under `changes`.
- **A binding with `exemptible: false`** allows no exemption.

A route cannot `drop` a required policy. That takes an exemption as well.

## Related pages

{{< next-steps "docs/guides/platform/require-and-forbid" "docs/guides/platform/labels" "docs/guides/platform/exemptions" "docs/guides/api-teams/explain-policies" "reference/resources/policy-binding" "reference/resources/exemption" >}}
