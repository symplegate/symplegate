---
title: "Define gateways"
description: "Decide which gateway serves which APIs."
weight: 9
---

Write one `Gateway` per kind of traffic, and split it into bundles where groups need pods of their own. Here the gateway `edge` serves the APIs that are reachable from outside, in a bundle per area, and `internal` serves all others.

## What you need

- A configuration repository with the platform and the groups. These pages use `platform/` and `groups/`. See [Set up a configuration repository](/docs/guides/platform/configuration-repository/).
- A label that tells the APIs apart, here `exposure`. The API teams set it. A label definition makes it required. See [Restrict labels](/docs/guides/platform/labels/).
- A registry for the bundles and the images of Envoy and the agent, each with its digest.

## Steps

{{% steps %}}

### Choose the APIs

A selector maps the key of a label to an expression, as in a binding. [Selectors](/docs/concepts/policy-enforcement/#selectors) lists the expressions. `{}` matches every API.

Give each API one gateway, or two on purpose. `edge` takes `exposure: In [external]`, and `internal` takes `exposure: NotIn [external]`. An API without the label then lands on `internal`, where a forgotten label does no harm.

To limit a gateway to some groups, list them in `apis.groups`. An API that the selector matches outside them is then an error, `GATEWAY_GROUP_NOT_LISTED`, so no API disappears without notice.

### Split into bundles

Without `bundles`, one set of pods serves every API of the gateway. With `bundles`, each entry gets pods of its own, which you can size, scale and roll out apart from the others:

{{< example "gateways/platform/gateways/edge.yaml" >}}

- `groups` lists the groups of the bundle, each with its subgroups. `sales` holds `sales/orders`.
- `except` takes subgroups out, such as `except: [sales/orders]`.
- The name of a bundle follows the rules of a name and holds no `--`.

Each entry stands for itself. You read one entry to know what its bundle holds, and a new entry changes no other bundle.

### Write the rest of the gateway

The gateway also names the repository of its bundles and the images of Envoy and the agent:

{{< example "gateways/platform/gateways/internal.yaml" >}}

Two gateways may not share a repository, nor may one lie below the other. spg appends the name of a bundle to the repository, so `edge` has the repositories `…/bundles/edge/finance` and `…/bundles/edge/sales`.

[Gateway](/reference/resources/gateway/) lists every field. Values that differ per environment or per bundle go into a [GatewayOverride](/reference/resources/gateway-override/).

### Check the gateways

{{< output "gateways/validate" >}}

spg gateway list prints a line per gateway, environment and bundle. A pipeline can run [spg render](/reference/cli/spg-render/) once per line:

{{< output "gateways/list" >}}

With `--format json` it lists the hosts of each bundle, which the load balancer needs:

{{< output "gateways/hosts" >}}

{{% /steps %}}

## When a group arrives or moves

A new top-level group needs a line in `bundles`. Here the team `support` adds an API that is reachable from outside, and a second bundle holds `sales/orders` as well:

{{< output "gateways-mistakes/validate" >}}

- **No bundle holds `support`.** spg reports an error, because the pods of no bundle would serve the API. Add `support` to an entry, or give it one of its own.
- **`sales/orders` is in two bundles.** spg warns, because this is mostly a forgotten `except`. While a group moves it is what you want: add the new bundle, point the load balancer at its pods, then take the group out of the old one with `except`.

## Related pages

{{< next-steps "docs/guides/platform/deploy-kubernetes" "docs/concepts/gateways" "reference/cli/spg-gateway-list" >}}
