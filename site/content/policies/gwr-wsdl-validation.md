---
title: "gwr-wsdl-validation"
description: "Checks SOAP messages against the WSDL of the API, including MTOM."
weight: 8
---

{{< policy-badges "gwr-wsdl-validation" >}}

`gwr-wsdl-validation` checks every SOAP request against the WSDL document of its API and the XSD schemas of that document, before the request reaches the backend. It finds the operation by the element in `Body` and compares every action that the request names with it. It checks the whole envelope against the schemas, also in a message with MTOM attachments. A request that breaks the document gets an error, or in `report` mode passes with a log line. The backend gets the bytes that the client sent. Responses pass unchecked.

{{< policy-summary "gwr-wsdl-validation" >}}

## Example

A platform binding requires the validator for every API with the label `protocol: soap`. It also requires [`gwr-soap-fault`](/policies/gwr-soap-fault/), because SOAP clients cannot read errors in JSON:

{{< example "policy-gwr-wsdl-validation/platform/policy-bindings/soap-requests.yaml" >}}

The API `shipments` of the group `sales/shipping` names its WSDL document in `wsdl` and the version of the document in `wsdlVersion`. The setting `spec` takes the document from `wsdl`, so no entry sets it:

{{< change "policy-gwr-wsdl-validation/validate-shipments/groups/sales/shipping/group.yaml" >}}

The document has the operations `track` and `cancel`, with a binding for SOAP 1.1. Its schema imports the elements of the messages from `shipments.xsd`, a file in the same directory:

{{< change "policy-gwr-wsdl-validation/validate-shipments/groups/sales/shipping/files/api-specs/shipments/shipments.wsdl" >}}

{{< change "policy-gwr-wsdl-validation/validate-shipments/groups/sales/shipping/files/api-specs/shipments/shipments.xsd" >}}

gwr validate loads the document and its schema with the code of the validator:

{{< output "policy-gwr-wsdl-validation/validate-shipments" >}}

gwr explain shows the validator on the request and `gwr-soap-fault` on the response:

{{< output "policy-gwr-wsdl-validation/explain" >}}

The validator runs as a [local service](/docs/overview/terms/#local-service) in every pod of the gateway. Roll out its container before a bundle uses it, as [Import and adapt the policy catalog](/docs/guides/platform/policy-catalog/#install-new-local-services-first) explains.

## Settings

{{% settings "gwr-wsdl-validation" %}}

Each switch in `rules` stands for one rule beyond the document: `reject` keeps it, and `allow` turns it off. The detail of an answer names the rule that a request breaks, such as `path: targetAction`. In `report` mode, the log line names it. So you see which rules your clients break before you set a switch to `allow`. [Validate requests against OpenAPI or WSDL](/docs/guides/api-teams/validate-requests/) shows the steps.

## Behaviour

### SOAP 1.1 and 1.2

- A SOAP 1.1 request has the content type `text/xml`, a SOAP 1.2 request `application/soap+xml`. The envelope must have the same version, and the document must bind that version. The example binds only SOAP 1.1, so a SOAP 1.2 request gets `415`.
- The content type takes the parameters `charset` and `action`, each once. Any other parameter gets `415`.
- The charset must be UTF-8. A body with a byte beyond ASCII must carry `charset=utf-8`, because some backends read a body without a charset as ISO-8859-1. `rules.charsetMissing: allow` reads such a body as UTF-8.
- A body with a `Content-Encoding` other than `identity`, such as `gzip`, gets `415`. The header is a list, on one line or on several. A body passes only if each coding in it is `identity`, in any case, so `identity, gzip` gets `415`.
- A content type that holds `application/xml`, `application/x-www-form-urlencoded` or `multipart/form-data` gets `415`. Axis2 reads such a request as REST and takes the operation from the path.

### The envelope

- The root is an `Envelope` with a `Body`. `Body` holds one element, which the schemas declare.
- The validator refuses a `DOCTYPE`. So a message can neither define an entity nor make the validator read a file. It refuses processing instructions too.
- The validator checks a header block whose element the schemas declare. Other blocks pass, such as `wsse:Security`. A missing block is no violation.
- The check leaves out the attributes of SOAP, WS-Addressing and WS-Security on a header block, such as `mustUnderstand`.
- The validator refuses `xsi:schemaLocation` and `xsi:noNamespaceSchemaLocation` on every element, because a backend could fetch the schemas that they name. `rules.schemaLocation: allow` lets them pass, and the validator never uses them.
- The validator refuses an encrypted `Body`, because it cannot check anything in it. It refuses an encrypted header block too, because the backend decrypts it after the check. `rules.encryptedHeader: allow` lets such a block pass. Encrypted parts inside `wsse:Security` pass.
- The validator checks no signature and no token of WS-Security. It passes them on unchanged, so a signature stays valid.

### Finding the operation

- The first element in `Body` chooses the operation: the element of its input message in `document/literal`, or the name of the operation in `rpc/literal`. In the example, `track` in `Body` chooses the operation `track`. An element of no operation gets `operation_not_found`.
- An empty `Body` passes only for an operation whose input has no body parts.
- Every action that the request carries must belong to the operation of `Body`: `SOAPAction`, the `action` of the content type and a `wsa:Action` header block. Otherwise the request gets `action_mismatch`. A client could otherwise name a harmless operation in one place and run another one in the body. `SOAPAction: "urn:example:shipments:cancel"` with `track` in `Body` gets the detail `header SOAPAction: action`.
- The path and the query count as well. The validator cuts them at every `/` and `?`. A piece that names an operation of the document, by its name, an action or the name of a message, must name the operation of `Body`, because Axis2 runs the operation that the path names. `POST /soap/cancel` with `track` in `Body` gets `action_mismatch` with the detail `path: targetAction`. `rules.targetAction: allow` keeps the path from refusing a request.

Axis2 also takes the operation from the path by names that the document does not hold, such as an alias in its own configuration. Axis2 1.6.0 to 1.6.4 read the operation after the name of the service and any one character, so they run `cancel` for a path that ends in `Shipments-cancel`. The validator knows only the names of the document, so such a path passes. A route cannot stop it either: the path of a route is a prefix, so the route also takes every longer path.

### XSD

- The validator checks the whole envelope against the schemas of the document: those in `types` and the files that they import or include. It brings its own schemas of the SOAP envelope, and those of XML Signature and XML Encryption for a document that imports their namespace.
- The check stops at the first violation. The detail names its place as a path of element names, cut before the first name that the schemas do not declare. An `id` of `42`, which breaks the pattern of `ShipmentId`, gets the detail `/Envelope/Body/track/id: facet`.
- The validator ignores the addresses in the document, such as `soap:address`. The `upstream` of the API decides where a request goes.

### MTOM and XOP

- An MTOM request has the content type `multipart/related; type="application/xop+xml"`. Its first part holds the envelope. An element with binary content holds `<xop:Include href="cid:…"/>`, and another part holds the bytes.
- For the check, the validator puts the base64 text of each part in the place of its reference. So the schemas check the message that XOP describes, with limits such as `maxLength` of an `xs:base64Binary`. The backend gets the request unchanged.
- A message that breaks a rule of MTOM gets `attachment_invalid`. Such rules refuse an `href` that does not start with `cid:` or names no part, a part that two references name, and a part that no reference names, which would reach the backend unchecked. They also refuse two parts with one `Content-ID`, and a `start` that names any part but the first.
- The validator reads the parts by one strict grammar. A bare line feed, text before the first delimiter, a folded header line and a `Content-Transfer-Encoding` other than `binary`, `8bit` and `7bit` get `attachment_invalid`, because parsers read them in different ways.
- Messages with and without MTOM pass on the same route. No setting requires or forbids MTOM.
- The validator does not look into the content of an attachment, such as whether a file is a valid PDF.

### Requests without a message

- A SOAP message comes as `POST`. Another method gets `405`.
- A `GET` or `HEAD` whose query asks for the WSDL or a schema, such as `?wsdl`, `?singleWsdl` or `?xsd=…`, passes unchecked. Only the first key of the query counts.
- `rules.wsdlRequests: reject` refuses every request for the WSDL or a schema with `405`, because the WSDL of a backend often holds its internal address.
- A request for the WSDL with a body gets `405`, because a backend could run the message. So does one whose path names an operation, unless `rules.targetAction` is `allow`.

### Limits and memory

- The validator collects the whole body before it checks it. Without [`gwr-size-limit`](/policies/gwr-size-limit/), it takes bodies of up to 1 MiB, and a larger one gets `413`. A route with larger messages needs `gwr-size-limit`.
- The XML of a message nests at most 100 levels, and an element has at most 256 attributes. The open elements hold at most 64 KiB of names and namespace declarations. An MTOM message has at most 100 parts, each with at most 16 KiB of headers. A message beyond these limits gets `request_too_complex`.
- The definition gives the validator 1 GiB of memory. A quarter of it holds the bodies that it collects, and another quarter the checks that run. A check reserves five bytes for each byte of the attachments or of the longest text, so one request can carry about 50 MB of attachments.
- A request whose check alone needs more than the quarter for checks gets `request_too_complex`. If the memory is in use, a request waits for it.
- By default, the validator runs in the [phase](/docs/overview/terms/#phase) `custom`, after the policies that identify the client, such as [`gwr-client-contract`](/policies/gwr-client-contract/). So an unknown client cannot make it parse a body.
- The time limit is 5 seconds, from the end of the body to the verdict. A request that waits that long for memory gets `policy_overloaded`. If its document or its check takes longer, it gets `policy_unavailable`.

### Documents

- The bundle carries the document and every file that it imports or includes. The validator reads only these files, and it fetches nothing from the network.
- gwr validate loads the document with the code of the validator. It reports an invalid document as [`API_DOCUMENT_INVALID`](/reference/findings/#API_DOCUMENT_INVALID), and one that the validator cannot check as [`DOCUMENT_UNSUPPORTED`](/reference/findings/#DOCUMENT_UNSUPPORTED). [`DOCUMENT_UNCHECKED`](/reference/findings/#DOCUMENT_UNCHECKED) warns about a part that the validator leaves unchecked, such as a binding that is no SOAP over HTTP. [`DOCUMENT_VERSION`](/reference/findings/#DOCUMENT_VERSION) reports an API with `wsdl` whose `wsdlVersion` is missing or no semantic version.
- If the import of the example names `https://schemas.example.com/shipments.xsd` in place of `shipments.xsd`, gwr validate refuses the document:

  {{< output "policy-gwr-wsdl-validation/validate-remote" >}}

- The validator checks WSDL 1.1 with SOAP 1.1 and 1.2 over HTTP, in `document/literal` and `rpc/literal`, and XML Schema 1.0. WSDL 2.0, `use="encoded"`, SOAP with Attachments without XOP, `xs:redefine` and XML Schema 1.1 are `DOCUMENT_UNSUPPORTED`. So are schemas that need more than 256 MiB of memory to load.
- The validator looks for new documents every 2 seconds and loads them in advance. A request whose document is still loading waits for it.
- A document that the validator cannot load affects only the APIs that use it. For 60 seconds their requests get `policy_unavailable` at once. Then the next request loads the document again.

### Logs

- At the default [log level](/reference/log-formats/#log-level) `info`, the validator writes a [line](/reference/log-formats/#lines-of-policies) for each request. A rejection and a violation in `report` mode come at `warning`, a failure of the check at `error`.
- `data` holds `mode` and the operation as `<portType>/<operation>`, such as `ShipmentsPort/track`. WSDL carries no version, so `document` holds a digest of the document. The line of a violation names its place and its rule in `violations`.
- In `report` mode, a body above the size limit passes as `unchecked`. A check that fails passes as `failed` with `effect: passed`.
- A line holds no value of the request, and no name that the schemas do not declare.
- At `debug`, the validator also writes its steps, such as the media type, the SOAP version and the number of elements.

### With gwr-soap-fault

The validator always answers in JSON. On a route with [`gwr-soap-fault`](/policies/gwr-soap-fault/), the client gets a SOAP fault instead, in the SOAP version of its request. The fault keeps the code, and its element `e:detail` holds the detail.

## Answers a caller can get

| Status | Code | When |
| --- | --- | --- |
| `400` | `request_invalid` | The message breaks the schemas or a rule of the envelope, such as a `DOCTYPE`, `xsi:schemaLocation` or two `SOAPAction` headers. Or the body is empty. |
| `400` | `operation_not_found` | No operation of the document takes the element in `Body`. |
| `400` | `action_mismatch` | An action of the request, or a piece of its path or query, names another operation than the element in `Body`. |
| `400` | `attachment_invalid` | An MTOM message breaks a rule of its parts or its references. |
| `400` | `request_too_complex` | The message is above a fixed limit, or its check needs more memory than the validator has for checks. |
| `405` | `method_not_allowed` | The method is not `POST`, and the request asks for no WSDL or schema. Or it asks for one with a body, with a path that names an operation, or under `rules.wsdlRequests: reject`. |
| `413` | `request_too_large` | The body is larger than the size limit of the route, 1 MiB without `gwr-size-limit`. |
| `415` | `media_type_unsupported` | The content type is missing, sent twice, none of `text/xml`, `application/soap+xml` and `multipart/related`, or has a parameter that the validator does not take. The document binds no SOAP of that version, or the envelope has the other version. The charset is not UTF-8, or missing beyond ASCII. The body has a `Content-Encoding` with a coding other than `identity`. |
| `503` | `policy_overloaded` | No memory became free within 5 seconds. The answer has `retry-after: 1`. |
| `503` | `policy_unavailable` | The check did not end within 5 seconds, the document cannot be loaded, or the validator does not answer. |

- `detail` names the place and the rule of the violation, such as `/Envelope/Body/track/id: facet` or `header Content-Type: charsetMissing`. It never holds a value of the request.
- `operation_not_found`, `413` and `503` have no `detail`. Neither has a `405` for another method, nor a `request_too_complex` for lack of memory.
- A `405` has no header `allow`.
- In `report` mode, the caller gets only `503 policy_unavailable`, when the validator does not answer. Every other request passes.

[Gateway error responses](/reference/error-responses/) shows the form of the answer. On a route with `gwr-soap-fault`, the status follows the [SOAP version](/policies/gwr-soap-fault/#answers-a-caller-can-get): a SOAP 1.1 client gets `500` for each of these answers.

## How settings of several levels merge

`mode` and every switch in `rules` have `x-merge: max`. `reject` ranks above `report` and above `allow`. A lower level can tighten a value that a higher level sets, but never loosen it. Only a value that a level writes limits the levels below it. A default limits nothing. [gwr-oas-validation](/policies/gwr-oas-validation/#how-settings-of-several-levels-merge) shows each level in an example.

This section takes the configuration of that page and adds the SOAP API `sales/shipping:shipments` to it. The configuration keeps a copy of the definition in `platform/policy-definitions/gwr-wsdl-validation/1.0.0.yaml`.

### The platform sets a switch for every SOAP API

The platform binding `soap-validation` requires the validator for every API with `protocol: soap`. It writes `mode: reject` and `targetAction: reject`, and `exemptible: false` lets no exemption lift the binding:

{{< change "validator-configuration/validate-soap/platform/policy-bindings/soap-validation.yaml" >}}

`targetAction` is `reject` by default. The binding writes it, so that no API can set `allow`.

### The API turns one switch on and another off

The API names its document in `wsdl`. It sets `wsdlRequests: reject`, whose default is `allow`. It turns off `schemaLocation`, which no higher level sets. The label `protocol: soap` also keeps it out of `oas-report`, the binding for REST APIs:

{{< change "validator-configuration/validate-soap/groups/sales/shipping/group.yaml" >}}

With the WSDL document in `groups/sales/shipping/files/api-specs/shipments/shipments.wsdl`, gwr validate accepts the configuration:

{{< output "validator-configuration/validate-soap" >}}

gwr validate loads the document as the validator does. [Documents](#documents) shows a document that it refuses.

With `--format json`, gwr explain shows the merged settings. `configSources` gives the source of each one as an index into `sources`, as [See which policies apply to an API](/docs/guides/api-teams/explain-policies/#see-the-settings) explains. `mode` and `targetAction` come from index 0, the binding. `schemaLocation` and `wsdlRequests` come from index 1, the API:

{{< output "validator-configuration/explain-soap" >}}

### What the API cannot do

If the API also sets `targetAction: allow`, gwr validate refuses it in every environment:

{{< output "validator-configuration/validate-soap-target-action" >}}

No exemption lifts `soap-validation`:

{{< change "validator-configuration/validate-soap-exemption/platform/exemptions/shipments-without-validation.yaml" >}}

{{< output "validator-configuration/validate-soap-exemption" >}}

The entry of the binding stays, so the validator still runs.

## Versions

{{< versions "gwr-wsdl-validation" >}}
