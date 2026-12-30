---
title: "gwr-oas-validation"
description: "Checks requests against the OpenAPI document of the API."
weight: 7
draft: true
---

- Type: generated
- Written: with the feature
- Sources: spec 010; V-01

## How settings of several levels merge

`mode` and every switch in `rules` have `x-merge: max`. For `mode`, `reject` ranks above `report`. For a switch, `reject` ranks above `allow`. A lower level can tighten a value that a higher level sets, but never loosen it. [Levels](/docs/concepts/policy-enforcement/#levels) lists the levels, from the platform down to the route.

`rules` merges switch by switch. A level that sets one switch leaves the others as they are. Only a value that a level writes limits the levels below it. A default limits nothing. A binding that relies on `reject` must write it, even where `reject` is the default.

The example has three REST APIs. `sales/orders:orders` and `billing:payments` have `exposure: external`, and `billing:invoices` has `exposure: partner`. The policy catalog lacks the definitions of the two validators, so the example keeps a copy of each in `platform/policy-definitions/`. gwr validate accepts the configuration:

{{< output "validator-configuration/validate" >}}

gwr validate checks that each OpenAPI document exists. It does not read what the document holds.

### The platform logs, and refuses in prod

The platform binding `oas-report` puts the validator in front of every REST API. It only logs violations:

{{< example "validator-configuration/platform/policy-bindings/oas-report.yaml" >}}

The binding writes `mode: report`, because the default of `mode` is `reject`. The selector leaves out the APIs with the label `protocol: soap`. A SOAP API has a WSDL document and no OpenAPI document. If the configuration also held the SOAP API of [gwr-wsdl-validation](/policies/gwr-wsdl-validation/#how-settings-of-several-levels-merge), `selector: {}` would select it as well:

{{< change "validator-configuration/validate-everywhere/platform/policy-bindings/oas-report.yaml" >}}

gwr validate then reports that the API has no OpenAPI document:

{{< output "validator-configuration/validate-everywhere" >}}

`NotIn` also matches an API without the label. The REST APIs have no label `protocol`, so the binding selects all three:

{{< output "validator-configuration/binding-report" >}}

The platform binding `prod-external-reject` refuses violations on external APIs, and only in `prod`:

{{< example "validator-configuration/platform/policy-bindings/prod-external-reject.yaml" >}}

- `mode: reject` keeps every lower level from going back to `report`.
- `alias` and `repeated` are `reject` by default. The binding writes them, so that no lower level can set `allow`.
- The binding limits only what it writes. An external API can still turn off `charset` or any other switch that the binding leaves out.

The label definition of `exposure` requires the label. An API without it fails validation instead of falling outside the binding:

{{< example "validator-configuration/platform/label-definitions/exposure.yaml" >}}

In `test`, the binding matches no API:

{{< output "validator-configuration/binding-reject" >}}

### A group tightens, and exempts from its own binding

The group `sales/orders` refuses violations in every environment. In `test`, it exempts one route from its own binding until 2027-02-28:

{{< example "validator-configuration/groups/sales/orders/group.yaml" >}}

gwr explain shows the API in `test`:

{{< output "validator-configuration/explain-orders" >}}

- On the default route, `strict-validation` tightens the `report` of `oas-report` to `reject`.
- On `GET /orders/export`, the exemption lifts `strict-validation`, and the `report` of `oas-report` remains. Under `changes`, the route refuses violations again from 2027-03-01.
- The exemption lists only `test`. In `prod` it would not help: `prod-external-reject` sets `mode: reject` at a higher level, and a group exemption lifts only the bindings of its own group.

### An API turns a switch off, and a route tightens

`invoices` turns `repeated` off, and its route `POST /invoices` refuses violations:

{{< example "validator-configuration/groups/billing/group.yaml" >}}

`invoices` has `exposure: partner`, so `prod-external-reject` does not reach it. No higher level sets `repeated`, so the API may set `allow`. The route `POST /invoices` sets `mode: reject`, while the rest of the API stays at `report`. The route keeps `repeated: allow`, because a route inherits the policy entries of its API.

The text of gwr explain shows no values. With `--format json`, `config` holds the merged settings, and `configSources` gives the source of each one as an index into `sources`. Here `mode` comes from index 2, the route, and `repeated` from index 1, the API. Every other switch keeps its default:

{{< output "validator-configuration/explain-invoices" >}}

### What a group or an API cannot do

A value below the one that a higher level sets is `RESOLVE_LOOSENED`. With `exposure: external`, `invoices` falls under `prod-external-reject`, which sets `repeated: reject` in `prod`. gwr validate then refuses the `allow` of the API:

{{< output "validator-configuration/validate-external" >}}

The finding holds only in `prod`. In `test`, no higher level sets `repeated`.

A group binding cannot loosen a platform binding either. Here the binding of `sales` only logs violations, below the `mode: reject` of `prod-external-reject`:

{{< change "validator-configuration/validate-group-report/groups/sales/group.yaml" >}}

{{< output "validator-configuration/validate-group-report" >}}

A group exempts only from its own bindings. Here `sales` exempts `orders` in `prod`, but no binding of `sales` requires the validator:

{{< change "validator-configuration/validate-group-exemption/groups/sales/group.yaml" >}}

{{< output "validator-configuration/validate-group-exemption" >}}

An exemption from a platform binding is a resource of the platform.

### A platform exemption for one route

The import client of the bank sends `amount` as a string, where the document of `billing:payments` wants a number. A platform exemption lets `POST /payments/import` only log violations in `prod`, until 2027-03-31:

{{< example "validator-configuration/platform/exemptions/payments-import.yaml" >}}

Without `binding`, the exemption covers both platform bindings. It removes their entries on the route, and the replacement runs there alone. The replacement merges with no other entry, so it runs in `report` with every switch at its default. The other routes keep `mode: reject`, and `test` keeps `mode: report`. On 2027-04-01 the route refuses violations again:

{{< output "validator-configuration/explain-payments" >}}

{{< callout type="warning" >}}
With `binding: prod-external-reject`, the exemption removes only the entry of that binding. The entry of `oas-report` stays, and the route runs the validator twice: for `oas-report` and as the replacement. gwr validate reports nothing. gwr explain lists the second run as `gwr-oas-validation#2`.
{{< /callout >}}

{{< callout type="warning" >}}
An exemption removes only the entries of bindings. If `payments` listed `gwr-oas-validation` itself, that entry would stay. It would run with the default `mode: reject` next to the replacement, and gwr validate would report nothing.
{{< /callout >}}
