---
title: "Grant exemptions"
description: "Let one API deviate from the rule of a binding until a date."
weight: 8
---

Exempt one API from the rule of a binding until a date. Here the payment provider sends its notifications to the route `POST /payments` of `billing:invoices`, but cannot send a client ID. The platform binding `client-contract` requires [`gwr-client-contract`](/policies/gwr-client-contract/) on every route. An exemption puts the custom policy `webhook-signature` in its place until 2027-03-31.

## What you need

- The binding and the policy that the exemption is about. Here the platform binding `client-contract` requires `gwr-client-contract@1` for every API, with `selector: {}`. gwr explain names both. See [See which policies apply to an API](/docs/guides/api-teams/explain-policies/).
- A binding without `exemptible: false`. A binding with it accepts no exemption. gwr validate reports one as `EXEMPTION_NOT_EXEMPTIBLE`.
- The routes of the exemption among the routes of the API. Here `invoices` declares `POST /payments` in the `group.yaml` of `billing`. An excerpt:

  ```yaml
  routes:
    - path: /payments
      methods: [POST]
      drop: [gwr-contract-rate-limit]
  ```

- No policy on the route that needs the exempted one. [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/) needs the client that `gwr-client-contract` identifies, so the route drops it. If a binding requires such a policy, it needs an exemption of its own. Otherwise gwr validate reports [`RESOLVE_DEPENDENCY`](/reference/findings/#RESOLVE_DEPENDENCY).

- The approval of whoever set the rule. An exemption from a platform binding is a platform resource. gwr reads it only from `--platform`, so the platform team approves it. An exemption from a group binding stands under `exemptions` in the `group.yaml` of that group.
- For a replacement, the definition of the policy that takes the place, here `webhook-signature`. It must run in every direction of the policy that it replaces, here on the request (`EXEMPTION_DIRECTION`). See [Write a policy definition](/docs/guides/custom-policies/policy-definition/).

## Steps

{{% steps %}}

### Choose the mode

| Mode | Exempts from | Effect |
| --- | --- | --- |
| `skip` | a policy that a binding requires | removes the policy |
| `replace` | a policy that a binding requires | runs another policy in its place, in the same phase |
| `allow` | a policy that a binding forbids | allows the policy |

Prefer `replace` to `skip`: the route stays protected. [`gwr-oas-validation`](/policies/gwr-oas-validation/#how-settings-of-several-levels-merge) shows a replacement for one route where two platform bindings require the same policy. A binding that requires a category adds no policy, so no exemption lifts it. Change the selector of the binding instead.

### Write the exemption

Write a resource of the kind `Exemption` below `platform/`:

{{< example "exemptions/platform/exemptions/payment-notifications.yaml" >}}

- `ref` names the definition of the policy, without a version.
- `binding` limits the exemption to one binding. Without it, a platform exemption covers every platform binding, and a group exemption every binding of its group.
- `scope.api` names the API as `<group-path>:<api>`. `scope.routes` names routes exactly as the API declares them. gwr validate reports any other as `EXEMPTION_ROUTE_NOT_FOUND`. Without `scope.routes`, the exemption covers every route of the API.
- `environments`, left out here, limits the exemption to some environments.
- `mode` is `replace`. `replacement` is a policy entry with `ref` or `policy`.
- `reason` says why the API needs the exemption. gwr explain shows it. A finding that names the exemption by its name ends with it. `ticket` is free text, such as the ticket that approved the exemption.
- `expires` is the last day on which the exemption applies, in UTC. It may lie at most 180 days after the reference date.

### Check the configuration

{{< output "exemptions/validate" >}}

The result depends on the date, so the command names the reference date with `--now`. Without it, gwr takes today in UTC.

{{% /steps %}}

## Check that it works

gwr explain shows the replacement on the route and the date on which the exemption ends:

{{< output "exemptions/explain" >}}

`webhook-signature` runs in `auth`, the phase of `gwr-client-contract`. Under `changes`, the route runs `gwr-client-contract` again from 2027-04-01. gwr validate also checks the configuration from that date on. A change that breaks a rule only once the exemption ends fails today, with `from 2027-04-01` in its message.

From 30 days before the end, gwr validate warns:

{{< output "exemptions/validate-later" >}}

After the end, the warning is `EXEMPTION_EXPIRED`. The exemption no longer applies. Delete it or get a new date approved. Once you have deleted it, remove the `drop` from the route as well. Until then, the plans limit nothing there, and gwr validate does not warn.

## Related pages

{{< next-steps "docs/concepts/policy-enforcement" "docs/guides/platform/require-and-forbid" "reference/resources/exemption" >}}
