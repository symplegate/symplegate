---
title: "Require and forbid policies"
description: "Write one binding that requires or forbids a policy for many APIs at once."
weight: 6
---

Write a binding to set a rule for many APIs at once. Here the binding `prod-baseline` gives every API reachable from outside a rate limit in `prod`. There it also forbids every policy that logs headers or bodies.

## What you need

- A configuration repository with the platform and the groups. These pages use `platform/` and `groups/`. See [Set up a configuration repository](/docs/guides/platform/configuration-repository/).
- The policy definition of each policy that the binding requires, among the platform inputs. Here it is [`gwr-rate-limit`](/policies/gwr-rate-limit/).
- A label that tells the APIs apart, here `exposure`. The API teams set it in their APIs. A label definition makes it required. See [Restrict labels](/docs/guides/platform/labels/).

## Steps

{{% steps %}}

### Choose the APIs

A binding applies to every API whose labels its selector matches. A selector maps the key of a label to an expression, such as `exposure: NotIn [internal]`. [Selectors](/docs/concepts/policy-enforcement/#selectors) lists the expressions.

An API must match every key of the selector. `{}` matches every API in reach of the binding. For a group binding, these are the APIs of its group and the groups below it. Besides its own labels, every API has three built-in ones: `gatewright.org/group` with the path of its group, `gatewright.org/api` with its name and `gatewright.org/version` with its version, such as `v1`.

Select with `NotIn` when the rule protects. `exposure: NotIn [internal]` also matches an API that lacks the label, so an API with a forgotten label gets the stricter rule.

### Write the binding

Write a resource of the kind `PolicyBinding` below `platform/`. A group can write the same rule for its own APIs, under `policyBindings` in its `group.yaml`:

{{< tabs >}}
{{< tab name="For all groups" >}}
{{< example "require-and-forbid/platform/policy-bindings/prod-baseline.yaml" >}}
{{< /tab >}}
{{< tab name="For one group" >}}
{{< example "require-and-forbid-group/groups/billing/group.yaml" >}}
{{< /tab >}}
{{< /tabs >}}

- `environments` limits the binding to `prod`. Without it, the binding applies in every environment.
- `selector` chooses the APIs.
- `require` lists policy entries, as an API does. `ref` names the definition and `config` its settings. Every selected API runs `gwr-rate-limit` with 1000 requests per second. Its team can tighten the limit but neither raise it nor remove the policy.
- `forbid` lists capabilities, or definitions under `definitions`. No policy of a selected API may have them, not even one that another binding requires.
- `reason` says why the binding exists. gwr explain shows it. A finding that names the binding by its name ends with it.

A binding limits only the settings that it writes. A default limits nothing. [`gwr-oas-validation`](/policies/gwr-oas-validation/#how-settings-of-several-levels-merge) shows a binding that writes switches with their default values, so that no lower level can turn them off.

gwr reads a platform binding only from `--platform`.

The plans of an API limit clients only on routes that run [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/). A binding that requires this policy makes the plans of every selected API count. See [Offer plans and limit traffic](/docs/guides/api-teams/plans-and-rate-limits/#apply-the-plans).

To let the API team choose the policy, require a category. Every route of a selected API then needs one of the policies in `oneOf`. Each definition in `oneOf` must have the category. An excerpt:

```yaml
require:
  - category: authentication
    oneOf: [gwr-client-contract@1, gwr-jwt@1]
```

With `exemptible: false`, no exemption can lift the rule. See [Grant exemptions](/docs/guides/platform/exemptions/). A platform binding can also set the phase of a policy that it requires, with `phase`. With `place`, it can move a policy to another phase wherever an API uses it. See [PolicyBinding](/reference/resources/policy-binding/).

### See which APIs the binding matches

{{< output "require-and-forbid/binding" >}}

The binding matches nothing in `test`, because it applies only in `prod`. Name a group binding with its group, such as `--binding billing:prod-baseline`. Put this output into the pull request so that its reviewers see which APIs the rule changes.

### Check the configuration

gwr validate checks the binding, and checks every API that it selects against the rule:

{{< output "require-and-forbid/validate" >}}

{{% /steps %}}

## Check that it works

gwr explain shows the policy in the chain of the API, with the binding it comes from:

{{< output "require-and-forbid/explain" >}}

An API that breaks the rule fails validation. Here the team of `billing` raises the limit to 2000. It also adds the custom policy `message-log` with `includeHeaders: true`, which gives the policy the capability `logs-headers`. To try this, first copy the definition of `message-log` from [Policies](/docs/concepts/policies/) into `platform/policy-definitions/message-log/1.0.0.yaml`.

{{< example "require-and-forbid-mistakes/groups/billing/group.yaml" >}}

If you wrote the binding for one group, keep `policyBindings` in `group.yaml`.

{{< output "require-and-forbid-mistakes/validate" >}}

Both findings occur only in `prod`, the one environment of the binding.

## Related pages

{{< next-steps "docs/concepts/policy-enforcement" "docs/guides/platform/labels" "docs/guides/platform/exemptions" "reference/resources/policy-binding" >}}
