---
title: "gwr-wsdl-validation"
description: "Checks SOAP messages against the WSDL of the API, including MTOM."
weight: 8
draft: true
---

- Type: generated
- Written: with the feature
- Sources: spec 010; V-02

## How settings of several levels merge

`mode` and every switch in `rules` have `x-merge: max`. `reject` ranks above `report` and above `allow`. A lower level can tighten a value that a higher level sets, but never loosen it. Only a value that a level writes limits the levels below it. A default limits nothing. [gwr-oas-validation](/policies/gwr-oas-validation/#how-settings-of-several-levels-merge) shows each level in an example.

The example adds the SOAP API `sales/shipping:shipments` to the configuration of that page. The policy catalog lacks the definition of the validator, so the example keeps a copy in `platform/policy-definitions/gwr-wsdl-validation/1.0.0.yaml`.

### The platform sets a switch for every SOAP API

The platform binding `soap-validation` requires the validator for every API with `protocol: soap`. It sets `targetAction: reject`, and `exemptible: false` lets no exemption lift the binding:

{{< change "validator-configuration/validate-soap/platform/policy-bindings/soap-validation.yaml" >}}

`targetAction` is `reject` by default. The binding writes it, so that no API can set `allow`.

### The API turns one switch on and another off

The API takes its document from `wsdl`. It sets `wsdlRequests: reject`, whose default is `allow`. It turns off `schemaLocation`, which no higher level sets. The label `protocol: soap` also keeps it out of `oas-report`, the binding for REST APIs:

{{< change "validator-configuration/validate-soap/groups/sales/shipping/group.yaml" >}}

With the WSDL document in `groups/sales/shipping/files/api-specs/shipments/shipments.wsdl`, gwr validate accepts the configuration:

{{< output "validator-configuration/validate-soap" >}}

gwr validate checks that the document exists. It does not read what the document holds.

With `--format json`, gwr explain shows the merged settings. `configSources` gives the source of each one as an index into `sources`. `mode` and `targetAction` come from index 0, the binding. `schemaLocation` and `wsdlRequests` come from index 1, the API:

{{< output "validator-configuration/explain-soap" >}}

### What the API cannot do

If the API also sets `targetAction: allow`, gwr validate refuses it in every environment:

{{< output "validator-configuration/validate-soap-target-action" >}}

No exemption lifts `soap-validation`:

{{< change "validator-configuration/validate-soap-exemption/platform/exemptions/shipments-without-validation.yaml" >}}

{{< output "validator-configuration/validate-soap-exemption" >}}

The entry of the binding stays, so the validator still runs.
