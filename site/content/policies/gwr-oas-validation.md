---
title: "gwr-oas-validation"
description: "Checks requests against the OpenAPI document of the API."
weight: 7
---

{{< policy-badges "gwr-oas-validation" >}}

`gwr-oas-validation` checks each request against the OpenAPI document of its API before the backend gets it: the path, the method, the parameters, the media type and the body. With `mode: reject`, it answers a request that breaks the document with an error. With `mode: report`, it logs the violation and lets the request pass. It reads OpenAPI 3.0 and 3.1. It runs after the policies that authenticate the caller, so a caller that they refuse never makes it read a body.

{{< policy-summary "gwr-oas-validation" >}}

## Example

A platform binding requires the validator for every API. It writes `mode: reject`, so that no API can switch to `report`:

{{< example "policy-gwr-oas-validation/platform/policy-bindings/oas-validation.yaml" >}}

The binding selects every API, so each one needs an OpenAPI document. [How settings of several levels merge](#how-settings-of-several-levels-merge) shows a selector that leaves SOAP APIs out.

The API `invoices` names its document in `openapi`:

{{< example "policy-gwr-oas-validation/groups/billing/group.yaml" >}}

{{< example "policy-gwr-oas-validation/groups/billing/files/api-specs/invoices/openapi.yaml" >}}

gwr validate loads the document as the validator does:

{{< output "policy-gwr-oas-validation/validate" >}}

gwr explain shows the validator on the route, with `spec` from `openapi`:

{{< output "policy-gwr-oas-validation/explain" >}}

With this document, `POST /invoices` without `amount` gets `400` with the code `request_invalid` and the detail `body /amount: required`. `GET /invoices?status=void` gets `request_invalid` with `query status: enum`. The backend gets neither request.

The validator runs patterns with the regular expressions of Go, which have no look-ahead. If `number` had the pattern `^(?!0)[0-9]{6}$`, gwr validate would fail:

{{< output "policy-gwr-oas-validation/validate-look-ahead" >}}

The document above writes the same condition as `^[1-9][0-9]{5}$`.

The validator is a [local service](/docs/overview/terms/#local-service). Roll out the pods with its container before the first bundle that uses it, as [Install new local services first](/docs/guides/platform/policy-catalog/#install-new-local-services-first) explains.

## Settings

{{% settings "gwr-oas-validation" %}}

- Start with `mode: report` in front of an API that already has clients. The log then shows which requests break the document, and which rule, before the validator refuses any. [Validate requests against OpenAPI or WSDL](/docs/guides/api-teams/validate-requests/) shows the steps.
- Set `basePath` if the `servers` of the document name a path that clients do not call, such as `/api/v1` of the backend. `basePath: /` puts the paths of the document right below the host.
- Each switch of `rules` has the name of one strict rule of the validator. `allow` turns that rule off for the API. These rules go beyond the document: they refuse requests that some backends read in another way than the check does. A violation names its rule in the detail, such as `query page_size: alias` for `PAGE_SIZE`. Set a switch to `allow` only for clients that you cannot change, in front of a backend that reads their requests safely.
- Only `undeclaredField` is `allow` by default. Its rule refuses a field or part that the schema does not declare.
- No switch turns off a rule of the document, a limit, or a rule of syntax such as `utf8`. Some rules beyond the document have no switch either, such as `dotSegment` or `semicolon`.
- gwr validate refuses an unknown setting or switch, and a value outside its list, with [`POLICY_CONFIG`](/reference/findings/#POLICY_CONFIG).

## Behaviour

### Finding the operation

- Only the path of each URL in `servers` counts, such as `/v1` of `https://invoices.example.com/v1`. A variable in it takes each value of its `enum`, or else its `default`. A document without `servers` has the base path `/`.
- `basePath` replaces the paths of all servers.
- Of the paths that match a request, fixed text wins over a variable, segment by segment from the left. The names of variables do not count.
- The path counts before the method. A path that the document holds without the method gets `405`, even if a path with a variable has the method.
- `HEAD` without an operation of its own is checked as `GET`.
- A path that a backend could read as another path gets `404`, with one of these rules in the detail. Only `pathCase` has a switch.
  - `pathCase`: in another letter case, the path leads to another operation.
  - `encodedSlash`: a `%2F` in the path changes the operation. The gateway answers a `%2F` in the path with `400` and [`gateway_error`](/reference/error-responses/#codes) before any policy runs.
  - `pathSemicolon`: cut at each `;`, the path leads to another operation.
  - `dotSegment`: the path holds a segment `.` or `..` once decoded or cut at each `;`, such as `/api/..;/admin`.
  - `pathOrder`: a backend that ranks paths in another order could run another operation.
  - `complexSegment`: a backend that splits a segment of text and variables, such as `{name}.{ext}`, in another way could run another operation.

### What counts as a violation

- The check runs in this order and stops at the first violation: operation, parameters, media type, body. The answer and the log line name that one violation.
- A parameter breaks the document if it is missing although required, does not match its schema, or comes more than once where the document wants one value (`repeated`).
- Sent alone, a query, header or cookie name in another spelling, such as `PAGE_SIZE` or `page.size` for `page_size`, breaks `alias`. Next to the declared name, it breaks `repeated`.
- Parameters and headers that the document does not declare pass.
- An undeclared query name that matches a property at the top of the body schema, such as `customer` in `POST /invoices?customer=x`, breaks `alias`.
- A `POST` that asks for another method, such as with the header `X-HTTP-Method-Override`, breaks `methodOverride`.
- A body breaks the document if it is missing although required, comes although the operation declares none (`undeclared`), or does not match the schema. An empty body counts as none.
- A JSON body must be strict: no name twice in one object, also in another letter case, valid UTF-8, no byte order mark, nothing after the value, and no number beyond the range of a 64-bit float.
- A property name in another letter case, such as `QTY` for `qty`, breaks `nameCase`.
- Of the values of `format`, only `date`, `date-time`, `byte`, `int32` and `int64` count.
- The validator ignores `security`. Policies such as [`gwr-client-contract`](/policies/gwr-client-contract/) and [`gwr-jwt`](/policies/gwr-jwt/) check the caller.

### Media types

- `application/json`, `text/json` and every type that ends in `+json`: checked completely.
- `*/*`, `application/*` and `text/*`: a JSON body is checked as JSON. A body without `Content-Type` meets `*/*`.
- `application/x-www-form-urlencoded`, `multipart/form-data` and `text/plain`: read strictly, then checked against the schema.
- Every other type, such as `application/xml` or `application/pdf`: only that the operation declares it. gwr validate warns with [`DOCUMENT_UNCHECKED`](/reference/findings/#DOCUMENT_UNCHECKED) if its schema asserts something.
- `415` for a type that the operation does not declare, for `Content-Type` sent twice, for a `Content-Encoding` with a coding other than `identity`, and for a JSON body whose charset is not UTF-8 (`charset`). The header is a list, on one line or on several, so `identity, gzip` gets `415` too. The validator does not unpack bodies.

### Forms, multipart and text

- The validator reads a form and a multipart body with a strict reader of its own. It refuses what backends read in different ways, such as a `;` in a pair (`semicolon`) or a part with an empty `filename` (`emptyFilename`).
- The fields then become one object, and the schema checks it as a JSON body.
- A file counts by its presence, its number, and its `Content-Type` against `encoding.contentType`. The validator does not read its content, its size or its name.
- A field or part that the schema does not declare passes where the schema is silent. `rules.undeclaredField: reject` refuses it.
- `utf-8` always passes as a charset. `us-ascii`, `iso-8859-1` and `windows-1252` pass only for ASCII. Every other charset breaks `charset`.
- A `text/plain` body is one string. With a byte beyond ASCII, it needs `charset=utf-8`. Without a charset, it gets `415` (`charsetMissing`).
- A form holds at most 10,000 pairs (`pairs`), a multipart body 100 parts (`parts`) and 16 KiB of headers per part (`headerSize`). Beyond that, the request gets `request_too_complex`.

### Bodies

- The validator collects the whole body before the check, as [Bodies](/docs/concepts/request-flow/#bodies) explains. A body that passes reaches the backend unchanged, with its `Content-Length`.
- The validator never changes a request. It adds no default values and removes no unknown fields.
- Without [`gwr-size-limit`](/policies/gwr-size-limit/), a body above 1 MiB gets `413`. With it, the validator takes the limit of the route.
- In `report` mode, a body above the limit passes unchecked.

### Limits and memory

- The definition gives the validator 512 MiB. A quarter holds the bodies that it collects, another quarter the running checks.
- The check of one request does a bounded amount of work. The bound counts units of work, not time, so a request gets the same verdict on every machine. Beyond it, the request gets `request_too_complex` with the rule `schemas`, or `routing` for the search of the path.
- JSON nests at most 100 levels deep. Deeper JSON breaks `depth`.
- A request whose check alone needs more than the quarter for checks gets `request_too_complex`. With 512 MiB, that is about 1 million JSON values.
- A request waits for memory within the time limit. If none becomes free, it gets `503` with `policy_overloaded`. In `report` mode it passes unchecked.
- The time limit is 5 seconds from the end of the body to the verdict, with the wait for memory and for the document.

### Documents

- gwr validate loads each document as the validator does. It reports an invalid document with [`API_DOCUMENT_INVALID`](/reference/findings/#API_DOCUMENT_INVALID), what the validator cannot check with [`DOCUMENT_UNSUPPORTED`](/reference/findings/#DOCUMENT_UNSUPPORTED), and what it leaves unchecked with the warning [`DOCUMENT_UNCHECKED`](/reference/findings/#DOCUMENT_UNCHECKED). A document that passes also loads on the gateway, if gwr and the validator have the same version.
- `info.version` must be a semantic version, or gwr validate reports [`DOCUMENT_VERSION`](/reference/findings/#DOCUMENT_VERSION). This holds for every document that an API names.
- The validator reads the document and the files that it refers to, and nothing else. A `$ref` that names a URL or leaves the [input](/docs/overview/terms/#input) of the group is `API_DOCUMENT_INVALID`.
- Each version of a document lies under a path of its own. The validator loads the documents of a new bundle in advance. A route uses its new document once the gateway applies the bundle, so no request sees a mix of old and new.
- A request whose document is not loaded yet waits for it within the time limit.
- If a document cannot be loaded, the requests that use it get `503` with `policy_unavailable` for 60 seconds. Then the next request loads it again. Other APIs keep working. In `report` mode, the requests pass unchecked.

### Logs

- At the default [log level](/reference/log-formats/#log-level) `info`, the validator writes one [line](/reference/log-formats/#lines-of-policies) for each request. Its result is `passed` at `info`, `rejected`, `reported` or `unchecked` at `warning`, or `failed` at `error`.
- `data` holds `mode`, `document`, which is `info.version` of the document, `operation`, such as `POST /invoices`, and `bodyBytes`. A violation stands in `violations`, with `in`, `at` and `rule`. No line holds a value of the request.
- At `debug`, the lines `policy_step` add the base path, the media type of the document, the number of values in the body, and how long the scan, the check and each wait took.
- The service writes `document_loaded` for each document that it loads, and `document_failed` for one that a route needs and that cannot be loaded.
- In `report` mode, watch for `unchecked`, and for `failed` with `effect: passed`. These requests reached the backend without a check.

## Answers a caller can get

| Status | Code | When |
| --- | --- | --- |
| `400` | `request_invalid` | The parameters or the body break the document or a rule of the validator. |
| `400` | `request_too_complex` | The check would need more work or memory than it may spend, such as for JSON deeper than 100 levels, a form of more than 10,000 pairs, or more than 100 parts. |
| `404` | `operation_not_found` | The document has no path for the request, or a backend could read the path as another path. |
| `405` | `method_not_allowed` | The document has the path, but not with this method. The answer has no header `allow`. |
| `413` | `request_too_large` | The body is larger than `maxRequestBytes` of `gwr-size-limit`, or than 1 MiB on a route without it. |
| `415` | `media_type_unsupported` | The operation declares no such media type, `Content-Type` comes twice, the body has a `Content-Encoding` with a coding other than `identity`, or the charset or another parameter of `Content-Type` is not allowed. |
| `503` | `policy_overloaded` | No memory became free within 5 seconds. The answer has `retry-after: 1`. |
| `503` | `policy_unavailable` | The document could not be loaded, the check took longer than 5 seconds, or the service did not answer. |

- `detail` names the place and the rule of the violation, such as `query status: enum` or `header Content-Type: charset`. It never holds a value of the request.
- A `404` or a `415` has a detail only for a rule of the validator, such as `path: pathCase`. A `405`, a `413` and a `503` have none.
- In `report` mode, the validator lets every request pass. A caller then gets only `503` with `policy_unavailable`, when the service does not answer at all.

[Gateway error responses](/reference/error-responses/) shows the form of the answer.

## How settings of several levels merge

`mode` and every switch in `rules` have `x-merge: max`. For `mode`, `reject` ranks above `report`. For a switch, `reject` ranks above `allow`. A lower level can tighten a value that a higher level sets, but never loosen it. [Levels](/docs/concepts/policy-enforcement/#levels) lists the levels, from the platform down to the route.

`rules` merges switch by switch. A level that sets one switch leaves the others as they are. Only a value that a level writes limits the levels below it. A default limits nothing. A binding that relies on `reject` must write it, even where `reject` is the default.

The example has three REST APIs. `sales/orders:orders` and `billing:payments` have `exposure: external`, and `billing:invoices` has `exposure: partner`. The example keeps a copy of each definition in `platform/policy-definitions/`. gwr validate accepts the configuration:

{{< output "validator-configuration/validate" >}}

gwr validate also loads the three OpenAPI documents, as the validator does. See [Documents](#documents).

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

The text of gwr explain shows no values. With `--format json`, `config` holds the merged settings, and `configSources` gives the source of each one as an index into `sources`, as [See which policies apply to an API](/docs/guides/api-teams/explain-policies/#see-the-settings) explains. Here `mode` comes from index 2, the route, and `repeated` from index 1, the API. Every other switch keeps its default:

{{< output "validator-configuration/explain-invoices" >}}

### What a group or an API cannot do

A value below the one that a higher level sets is [`RESOLVE_LOOSENED`](/reference/findings/#RESOLVE_LOOSENED). With `exposure: external`, `invoices` falls under `prod-external-reject`, which sets `repeated: reject` in `prod`. gwr validate then refuses the `allow` of the API:

{{< output "validator-configuration/validate-external" >}}

The finding holds only in `prod`. In `test`, no higher level sets `repeated`.

A group binding cannot loosen a platform binding either. Here the binding of `sales` only logs violations, below the `mode: reject` of `prod-external-reject`:

{{< change "validator-configuration/validate-group-report/groups/sales/group.yaml" >}}

{{< output "validator-configuration/validate-group-report" >}}

A group exempts only from its own bindings. Here `sales` exempts `orders` in `prod`, but no binding of `sales` requires the validator:

{{< change "validator-configuration/validate-group-exemption/groups/sales/group.yaml" >}}

{{< output "validator-configuration/validate-group-exemption" >}}

An exemption from a platform binding is a [platform resource](/docs/overview/terms/#platform-resource).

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

## Versions

{{< versions "gwr-oas-validation" >}}
