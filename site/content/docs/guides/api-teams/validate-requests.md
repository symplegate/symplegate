---
title: "Validate requests against OpenAPI or WSDL"
description: "Reject requests that do not match your API document."
weight: 4
---

Let the gateway check each request against the OpenAPI or WSDL document of your API. When you are done, the backend gets only the requests that match the document, and the gateway answers every other one with an error such as `400 request_invalid`.

## What you need

- An API in your `group.yaml`, such as `invoices` of the group `billing`. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/).
- The document of the API: OpenAPI 3.0 or 3.1, or WSDL 1.1 for SOAP 1.1 or 1.2 over HTTP. spg reports other versions, such as Swagger 2.0, as [`DOCUMENT_UNSUPPORTED`](/reference/findings/#DOCUMENT_UNSUPPORTED).
- The definition of [`spg-oas-validation`](/policies/spg-oas-validation/) for OpenAPI, or of [`spg-wsdl-validation`](/policies/spg-wsdl-validation/) for WSDL, on the platform. The platform team imports it from the [policy catalog](/docs/guides/platform/policy-catalog/). Each validator runs as a [local service](/docs/overview/terms/#local-service) in the pods of the gateway.
- spg on your machine. See [Install spg](/docs/get-started/install/).

## Steps

{{% steps %}}

### Name the document

Put the document into the directory of your group. Here it lies in `groups/billing/files/api-specs/invoices/`:

{{< example "validate-requests/groups/billing/files/api-specs/invoices/openapi.yaml" >}}

Name it in the field `openapi` of the API:

{{< change "validate-requests/validate-named/groups/billing/group.yaml" >}}

- The path is relative to `group.yaml`. The file must lie inside the [input](/docs/overview/terms/#input) of your group, or spg reports [`FILE_LOCATION`](/reference/findings/#FILE_LOCATION).
- The files that the document refers to, such as a schema in a file of its own, must lie there too. spg puts them into the bundle with the document. The validator fetches nothing from the network.
- `info.version` must be a semantic version, such as `1.4.2`. spg reports a version of another form as [`DOCUMENT_VERSION`](/reference/findings/#DOCUMENT_VERSION).
- For a SOAP API, name the WSDL document in `wsdl`. WSDL has no version field, so the API also needs `wsdlVersion`, such as `1.0.0`.
- An API has `openapi` or `wsdl`, not both. [Group](/reference/resources/group/#spec-apis-name) lists the fields.

{{< output "validate-requests/validate-named" >}}

spg checks that the file exists and reads its version. It loads the document once a validator uses it.

### Check what the platform requires

A platform binding may already put a validator in front of your API. spg explain shows the policies of each route and where each one comes from:

{{< output "validate-requests/explain-named" >}}

The platform binding `client-contract` inserts [`spg-client-contract`](/policies/spg-client-contract/). No binding inserts a validator, so you add one yourself.

- If a binding inserts a validator, the chain lists it with `← platform binding` or `← group binding` and the name of the binding. It then runs without an entry of your own. An entry of yours can only tighten its settings, such as from `report` to `reject`. [How settings of several levels merge](/policies/spg-oas-validation/#how-settings-of-several-levels-merge) shows such bindings.
- A binding can also require a policy of the [category](/docs/overview/terms/#category) `validation` and leave the choice to you. spg validate then reports [`RESOLVE_REQUIREMENT_UNMET`](/reference/findings/#RESOLVE_REQUIREMENT_UNMET) until you add one.

### Add the validator in report mode

Add the validator under `policies` of the API, with `mode: report`:

{{< tabs >}}
{{< tab name="OpenAPI" >}}{{< example "validate-requests/groups/billing/group.yaml" >}}{{< /tab >}}
{{< tab name="WSDL" >}}{{< change "validate-requests/validate-soap/groups/sales/shipping/group.yaml" >}}{{< /tab >}}
{{< /tabs >}}

- The setting `spec` takes the document from `openapi` or `wsdl`. You do not set it. If the API lacks the field, spg validate reports [`RESOLVE_CONFIG`](/reference/findings/#RESOLVE_CONFIG).
- `report` logs each request that breaks the document and lets it pass. Start with it in front of an API that has clients, so that you see what they send before the gateway refuses anything. A caller then gets an error only when the service of the validator does not answer at all: `503 policy_unavailable`.
- Without `mode`, the validator refuses violations. A forgotten setting therefore never turns the check off.
- The validator runs in the [phase](/docs/overview/terms/#phase) `custom`, after the policies that check who calls. A caller that they refuse never makes it read a body.
- The validator collects the whole body before it checks it. On a route without [`spg-size-limit`](/policies/spg-size-limit/), it takes bodies of up to 1 MiB. For larger bodies, add that policy.
- `spg-oas-validation` finds the operation of a request by the path in `servers` of the document, or by `/` without `servers`. If that path is the path of the backend, such as `/api/v1`, and clients call `/`, set [`basePath`](/policies/spg-oas-validation/#settings).
- The validators answer in JSON. A SOAP client does not read it, so add [`spg-soap-fault`](/policies/spg-soap-fault/) to a SOAP API. It turns every error answer of a route into a SOAP fault.

### Validate

{{< output "validate-requests/validate" >}}

spg validate now loads the document with the code of the validator. A document that passes loads on the gateway too, if spg and the validator have the same version.

Here the document of the first step has three mistakes:

{{< change "validate-requests/validate-document/groups/billing/files/api-specs/invoices/openapi.yaml" >}}

{{< output "validate-requests/validate-document" >}}

- [`DOCUMENT_VERSION`](/reference/findings/#DOCUMENT_VERSION): `1.5` lacks its patch number. spg checks the version of every document that an API names, with a validator or without.
- [`DOCUMENT_UNSUPPORTED`](/reference/findings/#DOCUMENT_UNSUPPORTED): the validator runs patterns with the regular expressions of Go, which have no look-ahead. The message says what to use instead. Here `pattern: "[0-9]"` with `minLength: 8` asks for a digit and at least eight characters, as the look-ahead does.
- [`DOCUMENT_UNCHECKED`](/reference/findings/#DOCUMENT_UNCHECKED) is a warning. The validator checks no schema of an XML body, only that the operation declares `application/xml`.
- A document that is no valid OpenAPI or WSDL, such as one with a `$ref` to a schema that does not exist, gets [`API_DOCUMENT_INVALID`](/reference/findings/#API_DOCUMENT_INVALID).

Each finding points to its line in the document. spg render repeats these checks, so a document with an error never reaches the gateway. See [Fix validation findings](/docs/guides/api-teams/fix-findings/).

### Read what the validator logs

After the merge, your pipeline brings the change to the gateway. At the default [log level](/reference/log-formats/#log-level) `info`, the validator then writes one line for each request into the log of its container, such as `service-spg-oas-validation-1-0-0`. [Read the logs](/docs/guides/operations/logs/#find-the-lines-of-the-policies) shows how to find them.

A request that breaks the document gets a line with `result: reported` at the level `warning`. For `GET /invoices?status=open&status=paid`, where the document wants one `status`, the line has:

- `message`: `query status: repeated`, the place and the rule of the violation.
- `code`: `request_invalid`, the code that a rejection would have had.
- `data.operation`: `GET /invoices`, the operation of the document.
- `data.violations`: the place in `in` and `at`, and the rule in `rule`.

No line holds a value of the request. [Log formats](/reference/log-formats/#lines-of-policies) lists every field.

Watch for two more results. Both mean that a request reached the backend without a check:

- `unchecked`: the body was larger than the route allows.
- `failed` with `effect: passed`: the check did not work, for example because the document did not load or no memory became free in time.

In `reject` mode, the same requests get `413 request_too_large` and `503`.

### Turn off a rule that a client needs

`repeated` is no rule of the document. It is a strict rule of the validator. Such rules refuse requests that a backend could read differently from the check. If a client sends a parameter twice, the validator and the backend could pick different values.

If a client that you cannot change breaks such a rule, and your backend reads its requests safely, turn the rule off. Each switch in [`rules`](/policies/spg-oas-validation/#config-rules) has the name of its rule. Set it to `allow` only where the client needs it, here on the route `GET /invoices`:

{{< change "validate-requests/validate-allow/groups/billing/group.yaml" >}}

- The route keeps the entry of the API and adds the switch. The validator now checks each value of `status`, and every one must pass.
- `allow` turns off only that one rule. Every other check still runs.
- A rule of the document, such as `enum` or `required`, has no switch. Change the document or the client instead.
- `spg-wsdl-validation` has switches of its own. See its [settings](/policies/spg-wsdl-validation/#settings).
- If a binding sets the switch to `reject`, spg validate reports your `allow` as [`RESOLVE_LOOSENED`](/reference/findings/#RESOLVE_LOOSENED). Ask the team of the binding for an [exemption](/docs/guides/platform/exemptions/).

### Refuse violations

Once the lines show only violations that the gateway should refuse, set `mode: reject`. You can also delete `mode`, because `reject` is its default:

{{< change "validate-requests/validate-reject/groups/billing/group.yaml" >}}

{{< output "validate-requests/validate-reject" >}}

A request that breaks the document now gets an error, and the backend gets nothing of it. A `400 request_invalid` names the place and the rule of the violation in `detail`, never a value. [Answers a caller can get](/policies/spg-oas-validation/#answers-a-caller-can-get) lists every answer of `spg-oas-validation`, and the [page of `spg-wsdl-validation`](/policies/spg-wsdl-validation/#answers-a-caller-can-get) those of the WSDL validator.

{{% /steps %}}

## Check that it works

spg explain shows the validator on every route of the API:

{{< output "validate-requests/explain-reject" >}}

- On both routes, `spg-oas-validation` runs in `custom`, after `spg-client-contract`.
- `← api, route` on `GET /invoices` says that the entries of the API and of the route make one [instance](/docs/overview/terms/#instance). `mode` comes from the API, `repeated` from the route. `--format json` shows the values, as [See which policies apply to an API](/docs/guides/api-teams/explain-policies/#see-the-settings) explains.
- `spec from api.openapi` names the line of `group.yaml` that names the document.

On a running gateway, send requests with the credentials of a client that has a contract:

- `POST /invoices` with `Content-Type: application/json` and the body `{"customer":"a"}` gets `400` with the code `request_invalid` and the detail `body /amount: required`.
- `GET /invoices?status=open&status=paid` reaches the backend, because the route allows `repeated`.
- `GET /invoices?status=open&status=late` gets `400` with `query status: enum`.

The line of a refused request has `result: rejected`. [Gateway error responses](/reference/error-responses/) shows the form of an answer.

## Related pages

{{< next-steps "policies/spg-oas-validation" "policies/spg-wsdl-validation" "docs/guides/operations/logs" "reference/error-responses" "docs/guides/api-teams/fix-findings" >}}
