# 010 Validators

Status: draft

Two services check requests against the document of an API before they reach the backend: `gwr-oas-validation` against an OpenAPI document (V-01), `gwr-wsdl-validation` against a WSDL document with its XSD schemas, including messages with MTOM attachments (V-02). Both run as separate local `ext_proc` services in the gateway pod, each with its own policy, image and container (decided, Andreas, 2026-12-23). They share one library, which any other local service can use as well. This spec defines what the validators check, how they answer, how they protect themselves against hostile bodies, how they load documents at runtime, and what every local service receives from the pod.

Background: [docs/concept.md](../../docs/concept.md), sections "Local ext_proc Services", "Candidates for XSD Validation" and "Custom Policy Contract". How Envoy calls a service is defined in [spec 003](../003-renderer/spec.md), sections "Request bodies" and "Custom policies". Documents and their versions are in specs [008](../008-api-governance/spec.md) and [009](../009-api-documents/spec.md), the containers in [spec 011](../011-workload/spec.md).

Statements about Envoy and the libraries are marked: **tested** means tried on 2026-12-23 with throwaway programs outside the repository, Envoy 1.40.2 and the library versions of [plan.md](plan.md); **documented** refers to a documentation or API definition; **assessed** is neither. The end-to-end tests repeat everything marked as tested. What is not marked as decided is a proposal.

## Requirements covered

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| V-01 | OAS validator: path, method, parameters, headers, body; report or reject | service and definition `gwr-oas-validation` | MVP (decided, open decision 3) |
| V-02 | WSDL validator: SOAP envelope, operation, XSD, MTOM | service and definition `gwr-wsdl-validation` | MVP (decided, open decision 3) |
| E-02, E-11 | Local `ext_proc` services | library, contract with the pod | MVP |
| E-12 | Load validator data at runtime | see Documents | MVP |
| S-06 | No secrets in logs and error messages | violations never contain a value of the request | MVP |
| O-08 | Uniform error format | codes and the field `detail` | MVP |
| E-14 | Uniform, complete logs of all custom policies | the library writes them for every local service, see Logs and metrics | MVP |

## Scope

In scope:

- What both validators check in a **request**, their configuration and their error codes.
- The library for local `ext_proc` services: protocol, time limit, memory budgets, documents, logs, metrics.
- What a local service receives from the pod.
- The check of documents in `gwr validate` with the same code.

Out of scope:

- Responses (V-04, Later). See MTOM for what this means for BiPRO.
- JSON Schema without an OpenAPI document (V-03), protection against deep or large bodies as a policy of its own (V-06, V1). The validators protect themselves (decided).
- Checking a body while it streams. The whole body is collected first (decided, spec 003).
- Changing the request: no default values, no conversion, no removal of unknown fields.
- The content of attachments, e.g. whether a file is a valid PDF, and virus scans.
- WS-Security: tokens and signatures are passed on, not verified.
- WSDL 2.0, `rpc/encoded` and `document/encoded`, SOAP with Attachments without XOP, Swagger 2.0, OpenAPI 3.2.
- Ports, UIDs, default memory and the pod itself ([spec 011](../011-workload/spec.md)).

## Policies

The catalog contains one definition per validator. Teams see the interface only.

```yaml
# catalog/policy-definitions/gwr-oas-validation/1.0.0.yaml
apiVersion: gatewright.org/v1alpha1
kind: PolicyDefinition
metadata: { name: gwr-oas-validation, version: 1.0.0 }
spec:
  interface:
    category: validation
    directions: [request]
    defaultPhase: { request: custom }
    capabilities: [reads-body, can-reject]
    configSchema:
      type: object
      additionalProperties: false
      required: [spec, mode]
      properties:
        spec: { type: string, x-type: file, x-from: api.openapi }
        mode: { type: string, enum: [report, reject], default: reject, x-merge: max }
        basePath: { type: string, pattern: "^/" }
  implementation:
    type: extProc
    service: gwr-oas-validation-1-0-0  # see Releases
    local:
      image: registry.internal/gateway/validators/gwr-oas-validation:1.0.0
      digest: sha256:9c2f...
      resources: { cpu: "1", memory: 512Mi }
    needs: [requestHeaders, requestBody]
    timeout: 5s
    onFailure: deny
```

`gwr-wsdl-validation` differs in the service, its image, its memory and the configuration:

```yaml
      properties:
        spec:
          type: string
          x-type: file
          x-from: api.wsdl
          description: "The WSDL document. It comes from the field `wsdl` of the API, so nobody needs to set it."
        mode:
          type: string
          enum: [report, reject]
          default: reject
          x-merge: max
          description: "`reject` answers a violation with an error. `report` logs it and lets the request pass."
        wsdlRequests:
          type: string
          enum: [allow, reject]
          default: allow
          x-merge: max
          description: "`allow` lets `GET` requests for the WSDL itself pass, such as `?wsdl`. `reject` refuses them."
  implementation:
    service: gwr-wsdl-validation-1-0-0
    local:
      image: ghcr.io/<organization>/<project>/validators/gwr-wsdl-validation:1.0.0
      resources: { cpu: "1", memory: 1Gi }
```

| Option | Meaning |
| --- | --- |
| `spec` | the document. Normally nobody sets it: it comes from the field `openapi` or `wsdl` of the API (spec 008) |
| `mode` | `reject` answers a violation with an error, `report` logs it and lets the request pass (decided, open decision 7). Without a value `reject` applies, so a forgotten option does not switch the protection off |
| `basePath` | path in front of the paths of the OpenAPI document, see Finding the operation |
| `wsdlRequests` | whether `GET` requests for the WSDL itself pass, see Requests without a message |

- **Phase `custom`:** the body is parsed only after authentication, contract and rate limit, so an unknown client cannot cause this work.
- **`timeout: 5s`** instead of the 200 ms in earlier examples. It limits the time from the last piece of the body to the verdict (spec 003) and includes waiting for memory and for a document that is still being loaded. Checking 8 MB of JSON took 0.4 to 0.5 s, 40 MB of attachments 0.6 s (tested, small test machine).
- **A route with larger bodies** needs a size limit policy (V-05) that states the maximum. Without one, both validators answer `413` above 1 MiB (decided, spec 003).
- **`memory: 1Gi`** for the WSDL validator (decided, Andreas, 2026-12-28). Schemas with deep inheritance hold up to 40 times their bytes once loaded: 5.4 MB of them held 205 MB (tested, 2026-12-28, see Documents).

### `report`

`report` never rejects a request. This is meant for introducing a validator in front of an existing API, so the mode must not have side effects of its own:

| Situation | `reject` | `report` |
| --- | --- | --- |
| violation | error to the client | logged, passes |
| body above `context.maxRequestBytes` | `413 request_too_large` | logged, passes unchecked |
| no memory free within `timeout` | `503 policy_overloaded`, also with `onFailure: allow` (decided, Andreas, 2026-12-27) | logged, passes unchecked |
| `timeout` exceeded, document cannot be loaded | `503 policy_unavailable`, or passes with `onFailure: allow` | logged, passes unchecked |
| service not running | `503 policy_unavailable`; with `onFailure: allow` the request passes if nothing of a body had arrived | the same |

- Once the limit is exceeded, the library sends what it has collected and passes the rest on as it arrives. A body of 20 MB with a limit of 1 MiB reached the backend completely, with `Content-Length` and chunked (tested).
- Without this exception, a platform binding with `mode: report` would break every upload above 1 MiB. Spec 003 describes it as well.
- In the log, a body above the limit is `unchecked`. The rows on memory, `timeout` and documents are `failed` with `effect: passed`, because there the check itself did not work (see Logs and metrics).
- The last row cannot be avoided: Envoy does not know the mode. A definition for `report` only can set `onFailure: allow`, which helps only for requests of whose body nothing has arrived (spec 003) (decided, Andreas, 2026-12-27).

## Checking OpenAPI requests

OpenAPI 3.0 and 3.1. The service checks in this order and stops at the first group with a violation:

1. **Operation:** path and method.
2. **Parameters** in path, query, header and cookie, with `style` and `explode`.
3. **Media type** of the body.
4. **Body** against the schema.

### Finding the operation

- **Base path:** only the path of `servers[].url` counts, e.g. `/v1` for `https://invoices.example.com/v1`. Scheme and host are ignored, because the gateway has already chosen the API by its host, and documents often name other hosts. `basePath` replaces the paths of all `servers`. This is needed if the document describes the backend, e.g. `/api/v1`, but clients call `/`.
- The service sees the path the client sent, normalized by the public listener, before any rewrite (spec 003).
- Fixed paths win over paths with parameters, as OpenAPI requires. A trailing slash is significant.
- A `HEAD` request without its own operation is checked as `GET`.

### What counts as a violation

| Part | Rule |
| --- | --- |
| Parameters | missing although required; value does not match the schema; a parameter that is not an array appears more than once. The last one matters because validator and backend could otherwise pick different values |
| Undeclared parameters and headers | no violation. OpenAPI does not say that the list is complete, and tracing headers are never listed |
| Body | missing although required; present although the operation declares none; media type not declared; does not match the schema |
| JSON syntax | everything [RFC 8259](https://www.rfc-editor.org/rfc/rfc8259) does not allow, and in addition: duplicate member names, invalid UTF-8, unpaired surrogates, a byte order mark, data after the value. Parsers treat these cases differently, so the backend could read something else than what was checked |
| `format` | `date`, `date-time`, `byte`, `int32` and `int64` are checked, other formats are not. JSON Schema treats `format` as an annotation by default (documented, [JSON Schema Validation 2020-12](https://json-schema.org/draft/2020-12/json-schema-validation), section 7) |
| `readOnly` | a property that is sent although it is `readOnly` is no violation; OpenAPI 3.0 says it "SHOULD NOT be sent" (documented, [OpenAPI 3.0.3](https://spec.openapis.org/oas/v3.0.3.html), Schema Object) |
| `security` | not checked, this is the job of the authentication policies |

### Media types

| Media type | Checked |
| --- | --- |
| `application/json` and `+json` | completely |
| `application/x-www-form-urlencoded` | completely |
| `multipart/form-data` | field names, and parts with `application/json` or a scalar type against the schema; files only by their presence |
| `text/plain` | as a string |
| all others, e.g. `application/pdf` or `application/xml` | only that the media type is declared. `gwr validate` warns with `DOCUMENT_UNCHECKED` if such a media type has a schema for XML |

A body with a `Content-Encoding` other than `identity` is a violation, `415`. Unpacking could multiply the size of a body, and passing it unchecked would be a way around the policy. In `report` mode the log shows whether an API has clients that compress. The same applies to the WSDL validator.

## Checking SOAP requests

WSDL 1.1 with SOAP 1.1 and 1.2 over HTTP, `document/literal` and `rpc/literal`. All bindings of the document and the documents it imports count; the addresses in it are ignored. A `wsdl:import` may also name an XSD file. A SOAP binding counts if its transport is HTTP (`http://schemas.xmlsoap.org/soap/http` or `http://www.w3.org/2003/05/soap/bindings/HTTP/`, each with or without the last slash); others are ignored with `DOCUMENT_UNCHECKED`. A missing `use` counts as `literal` (WS-I R2707). A binding operation without `soap:body` takes the defaults of an empty one: every part that no `soap:header` binds goes into `Body`. A message is checked in two passes over the collected body.

**Pass 1, the message:**

| Check | Rule |
| --- | --- |
| Media type | `text/xml` with the envelope of SOAP 1.1, `application/soap+xml` with SOAP 1.2, or MTOM (see below). The WSDL must have a binding for this version. A charset other than UTF-8, a `Content-Type` that cannot be parsed or is sent twice, and an envelope of another SOAP version than the media type are `415`. The parameters are `charset` and `action`, for MTOM also `type`, `boundary`, `start`, `start-info` and `startinfo`. Any other parameter, `action=` anywhere but as an action parameter, and outside MTOM an encoded parameter such as `action*` are `415` (decided, Andreas, 2026-12-28). CXF and Spring-WS find the action by searching the header (documented in their source), and Go's parser lets `action*` replace `action` (tested, 2026-12-28). With MTOM the name `boundary` must be written in lower case, and `boundary=` may stand nowhere else in the header, e.g. in the value of `start`; otherwise `415`. CXF searches the raw header for `boundary=` and takes the first match, and without one it takes a line of the body as the delimiter (documented in its source). A body beyond ASCII, with a byte of 0x80 or more, must carry the parameter `charset=utf-8`. With MTOM the rule holds for the root part: if the root part is beyond ASCII, its own `Content-Type` must carry the parameter. Otherwise the request is `415`; a body of ASCII only needs none (decided, Andreas, 2026-12-28). A charset inside the `type` of the root part does not count, and an attachment beyond ASCII needs none. CXF reads a body without a charset as ISO-8859-1, so ten `€` that pass `maxLength` 10 here would reach it as 30 characters (documented in its source). The name `charset` must be written in lower case wherever it stands, inline and in the root part of MTOM; its value may have any case. Every `charset=` in the `Content-Type` of the request or of the root part, in any case and also inside the value of a parameter such as `start`, `boundary`, `action`, `start-info` or `type`, must name UTF-8. Otherwise the request is `415` (decided, Andreas, 2026-12-28). CXF searches the raw header for `charset=` and takes the first match, also one inside the value of `start` or `boundary`, and in the root part it finds only a lower-case `charset=` (documented in its source). A `Content-Type` of the request whose raw text holds `application/xml`, `application/x-www-form-urlencoded` or `multipart/form-data`, in any case, is `415` (decided, Andreas, 2026-12-29). Axis2 reads a `POST` as REST if its raw `Content-Type` holds one of them, and then takes the operation from the target (documented in its source). The `Content-Type` of an MTOM part may hold them |
| Encoding | UTF-8, stated in the XML declaration or the `charset` parameter, or by default; beyond ASCII also in the `charset` parameter, see Media type. Others, e.g. UTF-16 or ISO-8859-1, are a violation |
| XML | no `DOCTYPE`, hence no entities and no external files |
| Processing instructions | refused: SOAP 1.1 forbids them, SOAP 1.2 says a receiver should fault |
| Schema hints | `xsi:schemaLocation` and `xsi:noNamespaceSchemaLocation` are refused on any element: a backend could fetch them (decided, Andreas, 2026-12-28) |
| Envelope | the root is the `Envelope` of the version of the media type and has a `Body` |
| Encrypted body and header blocks | `xenc:EncryptedData` as the first element in `Body` is refused before the operation is looked up, because nothing in it can be checked. `wsse11:EncryptedHeader` and `xenc:EncryptedData` as header blocks are refused as well, at `/Envelope/Header` with the rule `encrypted` (decided, Andreas, 2026-12-28). WSS4J puts the decrypted block in the place of such a block before the service reads it (documented in its source). Encrypted parts inside `wsse:Security` stay allowed (decided, Andreas, 2026-12-28). A policy whose `sp:EncryptedParts` holds `sp:Body` or `sp:Header` loads with `DOCUMENT_UNCHECKED`, because the validator refuses the requests of clients that follow it. CXF through WSS4J and WCF both put an encrypted block in the place of each header block that `sp:Header` names (documented in their source). A policy with `sp:EncryptedElements` or `sp:ContentEncryptedElements` loads with `DOCUMENT_UNCHECKED` as well: pass 2 refuses encrypted data in the place of an element or of content that the schemas declare |
| Operation | the first element in `Body` must be the input element of an operation: the element of its one body part, or for `rpc/literal` the operation name in the namespace of `soap:body`. An empty `Body` is allowed only for an operation without body parts; the action chooses if there are several. Operations may share an input element; the action then chooses among them, and without an action the log names the first of them in document order (decided, Andreas, 2026-12-28) |
| Action | every action that the request carries must belong to the operation of the element in `Body`: `SOAPAction` and the parameter `action` of `Content-Type`, in either version, with MTOM also the actions in `start-info` and in the root part, and a `wsa:Action` header block of WS-Addressing 1.0 or of its submissions of 2004/03 and 2004/08, all of which CXF accepts (documented in its source). The request target, the path with its query, is cut into pieces at every `/` and `?` (decided, Andreas, 2026-12-29). Every piece, as it stands, undecoded and in its own case, that names an operation of any portType of the document counts as an action as well and must name the operation of the element in `Body`. A portType that no binding over HTTP serves counts too. A target whose pieces name no operation changes nothing, and `ping;jsessionid=1` is one piece that names no operation (decided, Andreas, 2026-12-28). A piece also names an operation if it equals one of its actions, as defined below; it must then be the name or an action of the operation of the element in `Body` (decided, Andreas, 2026-12-29). A piece also names an operation if it equals the name of its input or output message; it must then be a message of the operation of the element in `Body`, and a message that several operations share belongs to each of them (decided, Andreas, 2026-12-29). Axis2 maps the message names of every operation it builds from code to that operation (documented in its source). A piece also counts by the text after each `.` in it: `Shipments.urn:shop.delete` also counts as `urn:shop.delete` and as `delete` (decided, Andreas, 2026-12-29). A piece that equals the name of an operation names no other operation, also when it is a message name or an action of another operation; the message name or action counts for the other operation only when no operation has that name (decided, Andreas, 2026-12-29). A piece that is the name of one operation and an action or a message name of an operation of another name names neither: it is `action_mismatch` for any element in `Body`, and a request for the WSDL whose target holds it is `405` (decided, Andreas, 2026-12-29). A message name of another operation counts here as an action, because Axis2 keeps message names, like actions, as aliases of an operation. So `/services/Orders/cancelRequest` with a `cancel` body is `action_mismatch` if the document has an operation `cancelRequest`, and passes if it has none. Axis2 builds its operations from the portType. When `SOAPAction` is empty, it takes the operation from the piece after the service name or from the text after `<service>.`, for a REST request also from the query, and finds it by its name or by an action (documented in its source). It looks a piece up as the name of an operation in the target namespace of the WSDL that holds the service before it tries actions and message names (tested, Axis2 1.6.4 and 2.0.2). For an operation whose portType an imported WSDL of another namespace holds, it tries actions first: if `cancelOrder` is the soapAction of `cancel`, it runs `cancel` for `/services/Orders/cancelOrder` with a `cancelOrder` body (tested, Axis2 1.6.4 and 2.0.2). The validator does not know the service name. A known limit: an alias that the document does not hold names no operation here, such as an `actionMapping` of `services.xml` or the `urn:<operation>` that Axis2 gives each operation of a service it did not build from this WSDL. A known limit as well (decided, Andreas, 2026-12-29): Axis2 1.6.0 to 1.6.4 take the operation from the text after the service name and any one character, not only after `<service>.`, so `/services/Svc.SvcHttpSoap11Endpoint/Svc-deleteAll` names no operation here and runs `deleteAll` there (tested, Axis2 1.6.4). The page of the definition recommends that a route to an Axis2 backend names the exact path of the endpoint (decided, Andreas, 2026-12-29). All must name the same operation. Otherwise a client could name a harmless operation in one place and call another one in the body. An action belongs to an operation if it is the `soapAction` of one of its bindings, its `wsam:Action` or `wsaw:Action`, or else its default action by WS-Addressing (decided, Andreas, 2026-12-28). The `soapAction` of a SOAP binding over another transport also names its operation; the operation of the element in `Body` is still compared only by the actions of its bindings over HTTP. The attribute `Action` of the input counts in four namespaces: those of WS-Addressing Metadata, of its WSDL binding, of WS-Addressing 1.0 and of the submission of 2004/08. Axis2 reads all four as `wsaw:Action` (documented in its source). For an input without a name, the default action also counts without `Request`, as CXF builds it (documented in its source). This holds also for an operation without a `soapAction`. An action that several operations share, such as the one `soapAction` of every operation of SAP PI, belongs to each of them. An empty `SOAPAction` names no action; two `SOAPAction` headers are `request_invalid` |

**Pass 2, the schemas.** The whole envelope is checked against one compiled set of schemas: the validator's envelope schemas of SOAP 1.1 and 1.2 and the W3C schema of `xmlmime`, taken by namespace and official address in place of copies in the document, the schemas of the WSDL, and for `rpc/literal` generated elements for the operations.

- **XML Signature and XML Encryption:** the validator also embeds their W3C schemas and takes them by namespace and official address in place of copies in the document (decided, Andreas, 2026-12-28). They join the set only if a schema of the document imports their namespace or a part of a message names an element or type in it. With XML Signature comes the W3C schema of exclusive canonicalization (decided, Andreas, 2026-12-28): the signature allows any declared element in `ds:CanonicalizationMethod`, and WSS4J and CXF put `ec:InclusiveNamespaces` there (tested, 2026-12-28). The published files carry a `DOCTYPE`, which the library refuses. The embedded copies have none; they use none of its entities, and a comment keeps the W3C notice and lists the changes. The copy of exclusive canonicalization also lets `PrefixList` hold `#default`, which the Recommendation defines for the default namespace; the W3C schema types the list as name tokens, which refuse it (tested, 2026-12-28). Any other `DOCTYPE` in a WSDL or XSD file is `DOCUMENT_UNSUPPORTED`.
- **.NET DataSets:** ASMX and WCF refer to the element `schema` of XML Schema for a DataSet (assessed), and such a reference does not compile (tested, 2026-12-28). If a schema refers to it, the validator adds a stub of its own that declares the element and skips its content (decided, Andreas, 2026-12-28). The document then loads, and a request that carries a DataSet is still refused (tested, 2026-12-28).
- **`Body`:** the envelope schemas allow at most one element in it, and it must be declared in the schemas; pass 1 requires one unless the operation has no parts. SOAP 1.1 allows no element after `Body` (WS-I R1011).
- **`Header`:** a block whose element the schemas declare is checked; others pass, e.g. `wsse:Security`, which WSDL documents usually do not mention. A missing block is no violation.
- **Attributes of SOAP, WS-Addressing and WS-Security** are left out of the check: those of the envelope namespace, wsu, the three namespaces of WS-Addressing above, wsse and wsse11 on every header block, and `wsu:Id` on the element in `Body`. Schemas rarely declare them, and without this rule a declared block with `mustUnderstand="1"` would be refused (tested). In SOAP 1.1 `mustUnderstand="true"` would otherwise be refused on any block (tested, 2026-12-28).
- **Signatures stay valid:** the backend receives the bytes the client sent.

### MTOM

Required (decided, Andreas, 2026-12-23; BiPRO norm 430). An MTOM request is a `multipart/related` body. The first part is the envelope; elements with binary content hold a reference `<xop:Include href="cid:…"/>` instead of base64 text, and the other parts hold the bytes (documented, [MTOM](https://www.w3.org/TR/soap12-mtom/) and [XOP](https://www.w3.org/TR/xop10/)). No XSD library accepts `xop:Include` (tested, concept), so the validator restores the original message for the check:

1. It splits the body into parts. The envelope is the first part; a `start` parameter, if present, must name it (decided, Andreas, 2026-12-28).
2. In pass 1 it looks up the part for every `xop:Include` by the `Content-ID` in its `href`, byte for byte.
3. In pass 2 the schema check reads the envelope as a stream in which every reference is replaced by the base64 text of its part.

The schema check thus sees exactly the message XOP describes, including limits such as `maxLength` of a `base64Binary` type (tested). The request itself is passed on unchanged.

| Violation (`attachment_invalid`) | Why |
| --- | --- |
| `href` does not start with `cid:` in any case, names no part or the envelope part, or appears in a message without MTOM | an `http:` address could make the backend fetch something |
| a part that two `xop:Include` refer to | MTOM forbids it (documented) |
| a part that no `xop:Include` refers to | it would pass unchecked. MTOM allows such parts (4.3.1.1); the validator does not, on purpose |
| `start` does not name the first part (decided, Andreas, 2026-12-28), or the body has no parts | a backend that reads `start` in another way could take an unchecked part as the envelope |
| two parts have the same `Content-ID`, also if they differ only in case (decided, Andreas, 2026-12-28) | validator and backend could use different ones |
| any part has a `Content-ID` with a space, a control character, a character outside ASCII or one of `"%(),;<>[\]` (decided, Andreas, 2026-12-28), or a part after the first has none | parsers read quotes, comments, brackets and escapes in it differently |
| a `Content-ID` that starts with `cid:`, in any case | CXF and Metro strip only a lower-case `cid:` from an `href`, and CXF also from a `Content-ID`, so an `href` could name another part there than here (documented in their source) |
| a `Content-ID`, `Content-Type` or `Content-Transfer-Encoding` header twice in one part | validator and backend could use different lines |
| `Content-Transfer-Encoding` other than `binary`, `8bit` or `7bit` | MTOM needs none, and decoding would be another way to disagree. A missing one passes: RFC 2045 then means `7bit` |
| a bare LF as line end, an encoded parameter such as `start*` in the header of the request or of a part, or a `Content-Type` of an attachment, a part after the first, that cannot be parsed | parsers read them differently |
| content in the preamble or the epilogue, padding after a delimiter, a folded header line, or the delimiter inside a part (decided, Andreas, 2026-12-28), and a part without data whose empty line also serves as the line end before the delimiter (`headers CRLF CRLF --boundary`) | as above; the validator reads MIME by one strict grammar |

Pass 1 refuses text, white space, a comment or an element next to an `xop:Include`, and text or a comment in it (`attachment_invalid`). It accepts a reference in an element of any type: XOP rebuilds the same base64 text whatever the type, and pass 2 checks that text (tested, 2026-12-28). Messages without MTOM pass on the same route. There is no option to require or forbid MTOM.

A known limit: with the setting `org.apache.cxf.attachment.xop.follow.urls`, off by default, CXF fetches a `cid:` id that holds `://` as a URL (documented in its source); the validator does not refuse such ids, because WCF uses them.

**BiPRO.** In the published interface of one insurer, the transfer service has the operations `listShipments`, `getShipment` and `acknowledgeShipment`, uses SOAP 1.1 with `text/xml` and a `SecurityContextToken` in `wsse:Security`, and `getShipment` asks for MTOM in its header (documented, [KS Auxilia](https://vermittler.ks-auxilia.de/fileadmin/nexton-migration/KS-AUXILIA_BiPRO_Interface_Stand_06.2023.pdf)). The documents are therefore probably in the **response** of `getShipment` (assessed). Such responses pass through the gateway unchecked until V-04 exists; V-04 can then use the same code. Requests that carry documents are checked from the MVP on.

### Requests without a message

SOAP messages are sent with `POST`. Any other method is a violation, with one exception: with `wsdlRequests: allow`, a `GET` whose query names the WSDL or a schema (`?wsdl`, `?singleWsdl`, `?xsd=…`) passes. Only the first key of the query counts: the text before the first `&`, up to its `=`. Axis2 splits a query only at `&`, so for it `?wsdl;x` names no WSDL, and it would run the operation of the path (documented in its source). The key is compared undecoded and in any case, and the value of `wsdl` or `xsd` does not matter; `HEAD` counts as `GET`. With a body, such a request is `405` (decided, Andreas, 2026-12-28): a backend that reads the body whatever the method would otherwise run an unchecked message. So is such a request whose target has a piece that names an operation, read as for the action (decided, Andreas, 2026-12-28), also a piece of its query (decided, Andreas, 2026-12-29). `GET /Svc.svc?singleWsdl` and `GET /Svc?xsd=ping` still pass. Axis2 knows no key `singleWsdl` and would run the operation that the path or the query names (documented in its source). For the whole query `singleWsdl` it also runs the one operation without body parts of a service built from the WSDL, or the only operation of a service built from code. The validator would pass the same empty message in a `POST`, so no unchecked content reaches the operation (tested, Axis2 1.6.4 and 2.0.2). A first key `singleWsdl` passes only as the whole query, in any case; `?singleWsdl=…` and `?singleWsdl&…` are `405` (decided, Andreas, 2026-12-29). Axis2 reads such a `GET` as REST and takes both the service and the operation from the last `/axis2/services/` of path and query, so `GET /axis2/services/Shipments?singleWsdl=/axis2/services/Admin/deleteAll` would run an operation of another service, which the document does not hold (tested, Axis2 1.6.4 and 2.0.2). SOAP clients often load the WSDL from the service address, and BiPRO providers publish their addresses in this form (documented, [ConceptIF](https://www.conceptif.de/bipro/BiPRO-Webservice-Schnittstellenbeschreibung-ConceptIF-NORM-430.4.pdf)). The platform can set `reject`, because the WSDL of a backend often contains its internal address.

## Errors

| Code | Status | Validator | Cause |
| --- | --- | --- | --- |
| `operation_not_found` | 404, `wsdl` 400 | both | path not in the document; element in `Body` belongs to no operation |
| `method_not_allowed` | 405 | both | path exists, method does not |
| `media_type_unsupported` | 415 | both | media type not declared, SOAP version without a binding, `Content-Encoding`, a charset other than UTF-8, its name not in lower case or none for a WSDL message beyond ASCII, an envelope of the other SOAP version, an MTOM root part that is not `application/xop+xml` with a SOAP `type` or whose `Content-Type` cannot be parsed, a `start-info` that differs from that `type`, a `Content-Type` of a WSDL message that holds a media type of Axis2's REST mode |
| `request_invalid` | 400 | both | parameters, body or message do not match the document |
| `action_mismatch` | 400 | `wsdl` | an action of the request, or an operation that a piece of its target names, belongs to another operation than the element in `Body` |
| `attachment_invalid` | 400 | `wsdl` | see MTOM |
| `request_too_complex` | 400 | both | nesting, number of values or parts above the limits, see Memory |
| `request_too_large`, `policy_overloaded`, `policy_unavailable` | 413, 503, 503 | library | spec 003 |

- **`detail`:** the error format of spec 003 gets the optional field `detail`. It names the first violation: the place and the rule, never a value. A detail that breaks the limits of spec 003 or contains `<`, `>` or `&` is left out, and the code stays. The codes of the library have none.

  ```json
  { "status": 400, "code": "request_invalid", "requestId": "1e639755-…", "detail": "body /amount/currency: enum" }
  ```

  The place contains no `<`, `>` or `&`, so it can be inserted into XML as well. Further examples are `query limit: maximum`, `header X-Tenant: pattern` and `/Envelope/Body/setShipment/Id: facet`. Without it, a client learns only that something is wrong and has to ask the provider. The service sends `detail` as dynamic metadata together with the rejection, and `local_reply_config` inserts it (tested).
- **No values, no foreign names.** The messages of both libraries can contain values of the request (tested), so they are never used. A property or element that the document does not declare is not named; the place is its parent, e.g. `body /amount: additionalProperties`.
- **Place and rule of a WSDL violation:** the place is an element path of local names, cut before the first name the schemas do not declare; a header with its name; `path`; or `part`, with the number of the MIME part if the rule concerns one. What the XML reader refuses in pass 1, such as a syntax error or a nesting too deep, has no place. The rule is a code of the XSD check (`root`, `element`, `attribute`, `text`, `type`, `facet`, `content`, `nil`, `identity`, `limit`) or one of `syntax`, `doctype`, `entity`, `encoding`, `xmlVersion`, `processingInstruction`, `version`, `required`, `repeated`, `unsupported`, `parameter`, `encodedParameter`, `charset`, `binding`, `start`, `startInfo`, `encrypted`, `action`, `parts`, `headerSize`, `transferEncoding`, `contentId`, `duplicateId`, `include`, `href`, `referencedTwice`, `unreferenced`, `depth`, `attributes`, `size`, `scope`, `schemaLocation`. Examples: `header Content-Type: start`, `part 2: contentId`, `/Envelope/Body: encrypted`, `path: action`.
- `405` has no `Allow` header, although RFC 9110 requires it: Envoy drops every header except `Retry-After` of a service without `modifies-headers` (tested) (decided, Andreas, 2026-12-27).
- **Both validators always answer in the uniform format, i.e. JSON** (decided, Andreas, 2026-12-23, open decision 28), also the WSDL validator. SOAP libraries do not read `application/problem+json`; for their clients a policy of its own, `gwr-soap-fault`, turns every error response of a route into a SOAP fault (O-09, [spec 003](../003-renderer/spec.md), section Error format). The validator does not know whether it is active.

## Library for local services

The package `internal/extproc` implements the service side of spec 003, for policies that act on requests. A policy reads its configuration once per document, states how much memory the check of a request needs, and decides about the complete request: headers and body. The library does the rest:

- **Protocol:** collect the body, hold the answer to the headers until the verdict, return the body in pieces of 64 KiB and, without trailers, its end as an empty piece of its own (all spec 003). A policy cannot send `StreamedImmediateResponse`, end the stream itself or answer the trailers before the headers and the body (spec 003, Custom policies) (decided, Andreas, 2026-12-27).
- **Unchanged bodies keep their `Content-Length`.** In the mode `FULL_DUPLEX_STREAMED` Envoy removes `content-length` and sends the body chunked, which older SOAP servers may not accept (assessed). With `allow_content_length_header: true` the backend receives the same `Content-Length` as sent by the client (tested). Envoy warns that a wrong length can lead to request smuggling (documented, [ext_proc.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/ext_proc/v3/ext_proc.proto)). The renderer therefore sets it only for definitions without `modifies-body`, and for them the library offers no way to change the body. The library returns the collected bytes unchanged and does not touch `Content-Length` (decided, Andreas, 2026-12-27).
- **`Expect: 100-continue`**, which .NET clients send, works: Envoy answers it before the service is called (tested).
- **Configuration:** reads the JSON document from `x-gwr-config` (spec 003) and keeps it by its hash, so it is parsed once.
- **A document the library cannot use:** if the stream has no or several `x-gwr-config`, or the library cannot read the document, or its `logLevel`, `timeoutMs` or `onFailure` is invalid, the library ends the stream at once with a gRPC error and a fixed text. Envoy then answers `503 policy_unavailable`, or with `onFailure: allow` lets the request pass if nothing of its body had arrived (spec 003, What `onFailure: allow` covers). A document without `config`, a configuration that the policy refuses, a direction other than `request` and a missing `maxRequestBytes` for a policy with `requestBody` are failures of the request, answered by `onFailure`.
- **Time limit:** `context.timeoutMs`, see spec 003. A check that is still running keeps its memory reserved until it ends.
- The gRPC server accepts messages of any size (`MaxRecvMsgSize`); without this a body above 4 MiB behind a size limit policy fails (tested) (decided, Andreas, 2026-12-27).
- The library compares `Content-Length` with `context.maxRequestBytes` and reserves the size in its budget before it receives the first piece of the body (decided, Andreas, 2026-12-27).
- **Never an end without an answer:** the library ends a stream before its last answer only with an error status and a fixed text, also after a panic (spec 003, What `onFailure: deny` does not cover) (decided, Andreas, 2026-12-27).

### Memory

One number controls everything: the memory limit of the container. Spec 003 decided a quarter of it for collected bodies. Parsing needs a budget of its own, because the parsed form can be much larger than the body:

| Body of 8 MB | Values | Parsed form | Factor |
| --- | --- | --- | --- |
| typical objects of an invoice | 1.1 million | 56 MB | 7 |
| `[0,0,0,…]` | 4.2 million | 127 MB | 15 |
| `[{},{},…]` | 5.6 million | 180 MB | 21 |
| `[{"a":1},{"a":1},…]` | 4.2 million | 379 MB | 45 |

(tested; without a second budget, 16 bodies of 8 MB in the budget of a container with 512 MiB could need 6 GB)

| Share | For | Rule |
| --- | --- | --- |
| 1/4 | collected bodies | reserved before reading, see spec 003. A size limit of a route above this share is reported by `RENDER_SERVICE_BUDGET` (spec 003) |
| 1/4 | running checks | reserved before parsing: 100 bytes per JSON value, 5 bytes per byte of all attachments or of the longest text or start tag of an XML message, whichever is more; if the schemas use ID, IDREF or identity constraints, 120 bytes per element and 1.25 times the bytes of the message per constraint |
| 1/2 | documents, runtime, reserve | not reserved; the service warns if documents take more than half of this share, see below |

- **JSON** is scanned once before it is parsed. The scan builds nothing, takes 13 to 91 ms for 8 MB (tested), counts the values and finds all syntax violations. Counted are names, scalars and brackets.
- **XML** is checked as a stream: a message of 2.9 MB with 60,000 elements needed less than 1 MB (tested). Only single long values are held: an attachment of 10 or 40 MB needed 5 times its size, five of 10 MB together 2.5 times (tested). The live memory is 4.1 to 4.2 times an attachment and 3 times a single long text (tested, 2026-12-28). Values of IDs and identity constraints are held, each in memory that Go rounds up by as much as 18.5 %: 10,000 IDs of 3,457 bytes, a message of 34.7 MB, held 41.7 MB (tested, 2026-12-28).
- If the memory is in use, the request waits up to `timeout`, then `policy_overloaded`. If the check of a request alone needs more than the whole share for checks, it is `request_too_complex`. With 512 MiB these are about 1.3 million JSON values or 25 MB of attachments per request; with the 1 GiB of the WSDL validator, about 50 MB of attachments.
- **Waiting for the body budget** lasts at most `timeout` each time; the upload itself has no limit. Once the end of the body has arrived, one `timeout` covers the wait and the check. If the end arrives within 50 ms after a wait, the time limit counts from the start of that wait, because the rest of the body was already on its way. Without a size limit Envoy sends the end as an empty piece of its own right after the last bytes (documented in the source, `http1/codec_impl.cc` and `ext_proc.cc` of Envoy v1.40.2).
- **A body larger than the whole share for bodies** could never be checked. It is a failure of the service: `policy_unavailable` without `Retry-After`, answered by `onFailure`. `RENDER_SERVICE_BUDGET` keeps the case rare (spec 003).
- **A fixed gRPC window of 64 KiB per stream.** A stream that waits for the budget reads nothing, so gRPC holds at most its window for it, outside the budget. Without a fixed window gRPC grows it up to 16 MiB per stream (documented in the source, `bdp_estimator.go` of grpc-go v1.84.0).
- **`Retry-After: 1`** on `policy_overloaded`: a check takes well below a second, so memory is soon free again (decided, Andreas, 2026-12-27).
- **A body that passes unchecked**, in report mode or after a failure with `onFailure: allow`, counts in the body budget while the library holds a piece of it. A piece waits at most `timeout` for the budget and then passes all the same, because the request has already been let through.
- **Documents** are not reserved. The loader estimates the memory each document holds, and the library adds up the loaded documents. While it runs, a WSDL load holds 13 times the bytes of its schemas with little inheritance, 19 times with types in chains of 3 and 41 times in chains of 20 (live heap, tested, 2026-12-28). The loader estimates this peak from its scan, before it compiles. The library expands a reference to the head of a substitution group into one particle per member, and repeats with counts nested in each other into the product of their counts; the estimate counts both (tested, 2026-12-28). Above 256 MiB, a quarter of the 1 GiB of `gwr-wsdl-validation`, the document is `DOCUMENT_UNSUPPORTED` (decided, Andreas, 2026-12-28). Schemas without inheritance reach that at about 18 MB. A loaded document keeps 1.5 to 2 times its bytes, up to about 40 times with deep inheritance, and over 1,000 times with repeats with counts nested in each other, about as much as its peak; the estimate of what it keeps counts their units as well (tested, 2026-12-28). When the sum passes a quarter of the container's limit, the `document_loaded` line of the document that crossed it is written at `warning`. The next warning comes only once the sum has fallen to a quarter or less.
- The library also sets Go's soft memory limit to 90 % of the container's limit.

**Fixed limits:** 100 levels of nesting in JSON and XML, 256 attributes per element, 100 parts per message, 16 KiB of headers per part. For XML also 64 KiB of element names and namespace declarations of the open elements, 1,024 attributes removed from header blocks, and 16 values of type ID or IDREF if the schemas use neither (decided, Andreas, 2026-12-28). A body of 100,000 nested brackets or elements is refused within milliseconds (tested). Pattern work of the XSD check is bounded per value and per message, so a pattern cannot hold a check for seconds after its time limit. A value under a pattern can therefore hold at most 16 MiB, and less under a pattern that the library cannot run as a table (tested, 2026-12-28). The work on one value outside patterns, every member of a union and item of a list that the check tries, is bounded too: by 8 units per byte of the longest token, at least 2^25. A list of a union of 100 members is refused after 0.6 seconds in 4 MiB and after 2 seconds in 16 MiB; without the bound it held a check for 11 seconds in 4 MiB (tested, 2026-12-28). Thousands of operations that share one input message or action cannot hold a check past its time limit either, because pass 1 reads the time limit while it compares the pieces of the target with them (tested, 2026-12-29).

### Documents

- **Cache by path.** The configuration contains the path of the document, `/etc/gwr/files/<group-path>/@<digest>/<path>`. A directory never changes (specs 005 and 009), so a loaded document stays valid as long as it exists, and a changed one has another path. There is no switching inside the service: the route decides which document applies, so a request never sees a mix of old and new. A configuration that differs only in other values, e.g. `logLevel`, uses the loaded document; the policy keeps what it derives from the document with the document, not with the configuration.
- **The form of the path** is checked once per configuration: `/etc/gwr/files/`, the segments of a group, `@` with 12 lower-case hexadecimal characters, and a path without empty segments, `.` or `..` (spec 005). A path of another form is a configuration that the policy refuses.
- **Loaded in advance.** Every 2 seconds the service looks for new `@<digest>` directories and loads the documents of its type, one at a time: files with `openapi` at the top level, or with the root element `wsdl:definitions`. The agent writes documents before the routes that use them (spec 004), so they are normally ready in time.
- **A failed preload is no failure yet** (decided, Andreas, 2026-12-27). The poll can meet a directory that the agent is still writing, a file that only a reference uses, or a document that only a newer release of the validator understands. Such a load gives no line, no count and no pause; the service tries it again when the files of its directory change.
- **Loaded on demand.** A request whose document is not loaded yet starts the load when its headers arrive, so the load runs during the upload. After the body the request waits for the document within its `timeout`, and several requests wait for one load. A load belongs to no request: it has no time limit and runs to its end even if every request that waited for it has ended.
- **Removed** once its directory is gone and no request has used it for 30 seconds, the default `drainTime` of the agent (spec 004). A loaded document also goes once its file is gone: a preload may catch a temporary file of the agent before its rename (spec 004). A failed document stays while its directory does, so that its pause holds. Below a directory that a poll cannot read, nothing goes. A request uses its document from its headers until its check ends.
- **Restricted.** Only files below `/etc/gwr/files/` are read, references must stay inside the document's `@<digest>` directory, and nothing is fetched from the network. The loader gets only this directory, opened with `os.OpenRoot`, so no reference can leave it. A symbolic link and a file that is not regular are refused; a bundle holds neither (spec 005).
- **A document that cannot be loaded** affects only the APIs that use it. It counts as failed only if a configuration of the service names its path (decided, Andreas, 2026-12-27). The service then writes `document_failed` and counts it in `gwr_proc_documents`. For 60 seconds every request for it gets its answer at once, as for a refused configuration; after that the next request loads it again and waits as for the first load. The answer is `policy_unavailable` by `onFailure`, and `data.document` of the line is the digest in the path.

The time to load a document depends on its size and structure (tested, small test machine):

| Document | Load |
| --- | --- |
| XSD, 5.3 MB, 12,000 types with little inheritance | 0.35 s, 1.5 to 1.9 times the bytes |
| XSD, 5.3 MB, 12,000 types in chains of 3 | 0.3 to 0.5 s, 41 MB (tested, 2026-12-28) |
| XSD, 5.4 MB, 17,000 types in chains of 20 on a base with 100 elements | 1.5 to 1.7 s, 205 MB (tested, 2026-12-28) |
| OpenAPI 3.1, 0.6 MB, 400 schemas in a tree | 2.4 s, 16 MB |
| OpenAPI 3.1, 0.15 MB, 100 schemas that all refer to each other in a circle | 10.6 s, 2 MB |

The last case is slow because the library compiles the schemas once per operation. Acceptance criterion 16 sets the target, and the plan names the way out. OpenAPI 3.0 does not have this step.

## The same check in the pipeline

`gwr validate` loads the document of every policy instance whose configuration comes from `x-from: api.openapi` or `x-from: api.wsdl`, with the same packages as the validators. A document that passes in the pull request can therefore be loaded on the gateway, as long as validator and `gwr` have the same version of these packages; if they differ, the end-to-end test of the catalog release covers the combination.

| Code | Severity | Rule |
| --- | --- | --- |
| `DOCUMENT_UNSUPPORTED` | error | the document is valid but uses something the validator cannot check, see below |
| `DOCUMENT_UNCHECKED` | warning | a schema of the document has no effect, e.g. for a body with `application/xml`; for WSDL a binding that is not SOAP over HTTP, the document's own copy of a schema that the validator embeds, or a policy that encrypts the body, a header block or elements |

An invalid document is `API_DOCUMENT_INVALID` (spec 008). For WSDL these are invalid too:

- a reference to a component that is missing from a namespace with a schema, and a component declared twice;
- a location that names no file or a directory, or differs in case from its file, and an `xs:include` or `xs:redefine` without a location;
- an import whose namespace differs from the imported document, for `wsdl:import` and `xs:import` alike;
- one schema file reached under two paths, and one location that stands for two schema documents in one schema;
- a second `soap:binding`, `soap:operation`, `soap:body` or `wsdl:input` in one element;
- a file without an encoding declaration that holds bytes that are not UTF-8: it is not well-formed XML;
- a named file that is missing, a symbolic link or a directory, at line 0.

The references in the parts of a message are checked only for the messages of inputs, because the validator checks requests only; the schemas compile in full. The findings point to the line in the document. A WSDL load reports at most 1,000 findings; the last one says how many more it left out. An error of the file system, such as a missing permission, is a failure of the loader, not a finding.

`gwr validate` checks the version of a document with this spec as well: `DOCUMENT_VERSION` (spec 009) is part of the MVP and covers every document that an API names, with or without a validator policy (decided, Andreas, 2026-12-27). A document that passes in the MVP then does not fail when stages arrive with V1.

| `DOCUMENT_UNSUPPORTED` | Hint in the message |
| --- | --- |
| Swagger 2.0, OpenAPI 3.2 or later, WSDL 2.0 | convert the document |
| regular expression with look-ahead, look-behind or back-references | Go's expressions take linear time and have none of these, which protects against expressions that run for minutes. `^(?=.*[0-9]).{8,}$` can be written as `pattern: "[0-9]"` with `minLength: 8`, several conditions with `allOf`, negated ones with `not` |
| `xs:redefine`, XSD 1.1 | not supported by the library (concept) |
| `use="encoded"` | not supported |
| a WSDL or XSD file that declares another encoding than UTF-8 or starts with the byte order mark of UTF-16 | convert the file to UTF-8 (decided, Andreas, 2026-12-28) |
| a `DOCTYPE`, XML 1.1, an undeclared entity | remove the `DOCTYPE`, use XML 1.0, replace the entity by its character. The library supports neither DTDs nor XML 1.1 (concept). The schemas of XML Signature and XML Encryption come with the validator, see Checking SOAP requests |
| `xml:base`, except inside `wsdl:documentation`, `xs:documentation` and `xs:appinfo` | remove it: it changes where relative locations point |
| a schema in an old XML Schema namespace, e.g. `http://www.w3.org/2000/10/XMLSchema` | convert it to XML Schema 1.0 |
| a type that is or derives from `xs:ENTITY` or `xs:ENTITIES` | an entity needs a DTD, so every value would be refused (tested, 2026-12-28). Use `xs:NCName` or a list of it |
| `rpc/literal` without `soap:body/@namespace` or with element parts, `document/literal` with a `type=` part or several body parts, header parts with `type=`, overloaded operations | the WS-I Basic Profile forbids them. Wrap several body parts in one element |
| SOAP with Attachments (`mime:multipartRelated`) | use MTOM |
| no SOAP binding over HTTP | the validator checks SOAP 1.1 and 1.2 over HTTP only |
| a reference to `Fault` or another part of the SOAP 1.2 envelope that the validator leaves out | requests do not carry them, and they would need `xml.xsd` |
| schemas above a limit of the validator | the message names the limit |
| schemas that need more than 256 MiB to load, see Memory (decided, Andreas, 2026-12-28) | the schemas need more memory than the validator has |
| a reference into a namespace for which the WSDL and its files hold no schema | the library compiles such a document; every request that reaches the missing type would be refused, and a missing `substitutionGroup` head would let anything pass (tested, 2026-12-28). Copy the schema next to the WSDL and refer to it with a relative location; `xml.xsd` too. The location of an `xs:import` is a hint: if it is refused or names no file, a file of the document that holds the namespace takes its place (decided, Andreas, 2026-12-28). An empty location counts as none |
| a location with a scheme such as `http:`, a host, a query, a fragment, an absolute path or a `\`, also as `%5C`, or one that leaves the directory, unless an `xs:import` names a namespace that the validator embeds or a file of the document holds | nothing is fetched, and no file outside the directory is read. Copy the schema next to the WSDL and refer to it with a relative location |
| a location whose path holds `#` or starts with `gwr:` | rename the file: the validator names its own schemas this way |

## Contract with the pod

Agreed with the workload spec (011). It applies to every local service, not only to validators:

| What | Value |
| --- | --- |
| `GWR_PROC_SERVICE` | name of the service. The socket is `/var/run/gwr/proc/<service>.sock` |
| `GWR_PROC_MEMORY_LIMIT` | memory limit of the container in bytes, from which all budgets follow |
| `GWR_PROC_LISTEN` | address for the HTTP endpoints, e.g. `:8091` |
| Volumes | `/var/run/gwr/proc/` writable, `/etc/gwr/files/` read-only; nothing else, no token, no secrets |
| File system | read-only, without a directory for temporary files (R-14, spec 011). The service keeps all working data in memory, within the budgets above |
| User | own UID, Envoy's group. The service sets the socket to mode 0660 after opening it, because the default 0755 lets only the owner connect (tested, spec 011) |

- **Start:** the service removes a socket file that an earlier container left behind, opens the socket and then answers `/ready` with 200. Services start before the agent, because the agent checks the sockets before it applies a bundle (spec 004), so there are no documents yet at the first start.
- **Endpoints:** `/ready` for the startup probe, `/healthz` for the liveness probe, `/metrics`. There is no readiness probe, because it would take the whole pod out of service if one document cannot be loaded.
- **Stop:** on `SIGTERM` the service accepts no new streams, finishes running checks and exits. It waits at most 10 seconds, because Kubernetes stops Envoy first (spec 011).

### Releases

A gateway can run only one image per service name (`DEF_SERVICE_IMAGE_CONFLICT`, spec 001), and existing versions of a definition never change (concept, open decision 12). Therefore:

- **The service name is the name of the policy with the version of the image,** e.g. `gwr-oas-validation-1-0-0` (concept, "Names of Policies"). Every release of a validator adds a new version of the definition with a new service name. Old and new run side by side.
- **Order of an update:** import the new definition, roll out the pods, then the bundle that uses the new service applies. An agent that receives the bundle first refuses it with `AGENT_SERVICE_MISSING` and keeps its configuration (spec 004) until the pod is replaced.
- The platform deletes the old version once no gateway uses it. Until then it takes its memory in every pod.
- A new version of the definition with the same image keeps the service name.

## Logs and metrics

The validators log by the ground rule for custom policies ([spec 003](../003-renderer/spec.md), section Logging of custom policies): one JSON line per request with identity, group, IDs, result and reason, at the levels `error`, `warning`, `info` and `debug`. The library writes it for every service that uses it. This spec adds the content for the validators:

| Result | Level | When |
| --- | --- | --- |
| `passed` | `info` | the request matches the document |
| `rejected` | `warning` | violation with `mode: reject`, or a limit of the library, e.g. `request_too_large` |
| `reported` | `warning` | violation with `mode: report` |
| `unchecked` | `warning` | `mode: report` and body above the limit |
| `failed` | `error` | document cannot be loaded, `timeout` or budget exhausted, internal error; `effect` says whether the request was denied or passed |

```json
"data": { "mode": "report", "document": "1.4.2", "operation": "POST /invoices", "bodyBytes": 2140,
          "violations": [ { "in": "body", "at": "/amount/currency", "rule": "enum" } ] }
```

- `document` is `info.version`, or the digest in the path for WSDL, which carries no version. `operation` is the path of the document, not the path of the request, or the SOAP operation as `<portType>/<operation>`.
- At most 10 violations per request; `violationsTotal` counts all that were found.
- `debug` adds the steps: media type, SOAP version, base path, waiting time for memory, duration of scan and check, number of values. It contains no names of undeclared properties either.
- **Document lines:** a load gives `document_loaded` at `info`, or at `warning` for the memory warning (Memory). Its `data` holds `path`, `document` (as in the line of a request), `bytes` (what the loader read) and `ms` (the time of the load). A load that fails gives `document_failed` at `error`, with the reason as `message`. Its `data` holds `path`, and `file` and `line` as far as the loader knows them. The library cuts the reason and the file to 1024 bytes of valid UTF-8, and the version to 256 bytes of valid UTF-8. The line of a request names the same cut version. A failed preload gives no line (Documents).
- Never a value, a header, a query string or a part of the body (S-06).
- **Lines of the service:** `started` once the socket is open, with the version of the image in `data.version`, and `stopped` when the service stops. Like the document lines, they are written whatever the level (spec 003, Logging of custom policies; decided, Andreas, 2026-12-27).
- **Configuration:** each time the library reads a document of an instance, it writes `config_loaded` at `debug` or `config_failed` at `error` with the reason, if the level of the instance lets them through. A request of a refused configuration still gets its own `failed` line. For a document that it cannot use, the library writes no line; Envoy's line `policy_failed` shows it (spec 003).
- **No line and no count** for a stream that the library ends with a gRPC error: one without a usable `x-gwr-config`, one with another body mode or a message out of order, and one after a panic of the library. Envoy's line `policy_failed` shows them. Neither for a stream that Envoy ends before the library has decided.
- **`durationMs`** is the time from the end of the body to the line, with the wait for memory, as the time limit counts it (Memory). An answer before the body is complete counts from the arrival of the headers. `gwr_proc_check_duration_seconds` observes the same value for every request, also one whose line its level leaves out, with the default buckets of the Prometheus library, 5 ms to 10 s.
- **Steps** at `debug`: the library writes the wait for the body budget, the wait for the document, the wait for the check budget and the time of the scan and of the check. A policy adds its own through `Request.Step`. A step that comes after the line of its request is dropped.
- **Lines are written through a buffer of 1 MiB**, counted in the bytes of the encoded lines with their line feed. A line that does not fit is dropped and counted, so slow output never holds a request. One goroutine writes the lines in order to standard output. On `SIGTERM` the service writes `stopped` once the running checks have ended, at the latest after 9 of the 10 seconds, and empties the buffer in the time that remains. An error before the start, e.g. a missing variable, is plain text on standard error.

| Metric | Type | Labels |
| --- | --- | --- |
| `gwr_proc_requests_total` | counter | `policy` (name of the definition), `api`, `mode`, `result` (`passed`, `rejected`, `reported`, `unchecked`, `failed`), `code` |
| `gwr_proc_check_duration_seconds` | histogram | `policy`, `api` |
| `gwr_proc_reserved_bytes`, `gwr_proc_budget_bytes` | gauge | `budget` (`body`, `check`) |
| `gwr_proc_documents` | gauge | `state` (`loaded`, `failed`) |
| `gwr_proc_document_load_seconds` | histogram | – |
| `gwr_proc_log_dropped_total` | counter | – |
| `gwr_proc_build_info` | gauge, always 1 | `service`, `version` |

- `policy` is the name of the definition without its version, `api` is `context.api`, and `mode` is `report` or `reject` as the policy read it. It is empty if the policy or the library refused the configuration; the line then has no `data.mode` either.
- `gwr_proc_documents` counts the loaded documents as `loaded`, and as `failed` those whose path a configuration names and whose last load failed. `gwr_proc_document_load_seconds` observes every load that gives a line, with the buckets 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30 and 60 seconds; loads were measured at up to 10.6 seconds (Documents).
- `code` is the code of the verdict, also for a failure that lets the request pass, whose line has none (spec 003): `policy_unavailable` or `policy_overloaded` for `failed`, the code that the rejection would have had for `reported`, empty for `passed` and `unchecked`. In report mode the metric therefore still shows whether a request failed because no memory became free in time (`policy_overloaded`) or for another cause (`policy_unavailable`).

`result="unchecked"` and `result="failed"` need an alert: with `report` or `onFailure: allow`, requests pass without a check.

## Acceptance criteria

Requests go through a running Envoy unless stated otherwise.

1. For the document `invoices` of spec 009 with `mode: reject`: a valid `POST /invoices` arrives at the backend byte by byte and with the same `Content-Length`. A missing required property gives `400 request_invalid` with `detail`, an undeclared path `404 operation_not_found`, an undeclared method `405 method_not_allowed`, `text/plain` instead of JSON `415 media_type_unsupported`. In all four cases the backend receives nothing.
2. With `mode: report` the same requests arrive at the backend, and each writes one line `reported` with the same code. A body of 20 MB with a limit of 1 MiB arrives completely and is counted as `unchecked`.
3. `{"a":1,"a":2}`, invalid UTF-8, `{}{}`, a byte order mark and `?limit=5&limit=500` for a parameter that is no array are `request_invalid`.
4. A table of at least 45 requests gives the same verdicts for the OpenAPI 3.0 and the 3.1 version of a document, including `nullable`, `exclusiveMinimum`, `oneOf` with `discriminator`, `deepObject`, form and multipart bodies.
5. `servers: [{ url: https://other.example.com/v1 }]` accepts `/v1/invoices` and refuses `/invoices`; with `basePath: /` it is the other way round.
6. A valid SOAP 1.1 and a valid SOAP 1.2 message arrive unchanged. An unknown element in `Body`, a second one, an invalid value and an unknown operation give the codes of this spec. A `SOAPAction` of another operation gives `action_mismatch`.
7. A message with `wsse:Security` and `mustUnderstand="1"` passes. A declared header block with `mustUnderstand="1"` passes, and with wrong content it is `request_invalid`.
8. An MTOM message with a binary attachment arrives byte by byte. The violations of the MTOM table give `attachment_invalid`. An attachment of 11 bytes for a type with `maxLength` 10 gives `request_invalid`, one of 10 bytes passes.
9. A message with a `DOCTYPE` is refused, and no file is read and no connection opened.
10. `GET /service?wsdl` passes with `wsdlRequests: allow` and gives `405` with `reject`.
11. A service with 512 MiB survives 100 parallel requests with the worst body of the memory table, 8 MB each, without being killed. Requests get a verdict, `400 request_too_complex` or `503 policy_overloaded`; a small valid request sent at the same time gets an answer within `timeout`.
12. No log line, error or metric contains a value of the request. The test sends a marker in every place of a request, including names of undeclared properties, and searches all outputs for it.
13. While requests run, a new bundle with a changed document is applied. Every request is checked against exactly one version, and none fails because of the change.
14. A request for a document that is not loaded yet waits and succeeds. A document that cannot be loaded gives `503 policy_unavailable` for its API only, and `/healthz` stays 200.
15. `gwr validate` reports every row of the `DOCUMENT_UNSUPPORTED` table at the right line, without network access. Documents it accepts are loaded by both validators.
16. An OpenAPI document of 1 MB with 500 operations is loaded within 2 seconds on a CI runner, for 3.0 and 3.1, also if all schemas refer to each other. A WSDL with 5 MB of schemas is loaded within 2 seconds.
17. The W3C suite for XSD 1.0, `github.com/w3c/xsdtests` at commit 3d686a51, gives the expected result for at least 14,190 of 14,393 schema tests and 24,788 of 25,068 instance tests, counted as plan.md describes (decided, Andreas, 2026-12-28). It runs whenever the version of the library changes.
18. After a restart of the container, the service opens its socket although the old file exists.
19. The WSDL validator answers a violation with JSON and the status of the table above, for SOAP 1.1 and 1.2.
20. The library passes the log test of spec 003 with a test policy that gives every result (unit test).
21. A standard output that blocks delays no request, and `gwr_proc_log_dropped_total` counts the lines that were dropped (unit test).
22. Ten requests for a document that is not loaded yet cause one load, and all of them pass. A configuration with another `logLevel` loads nothing again. A document that cannot be loaded gives `policy_unavailable` at once for 60 seconds and is loaded again after that; a failed preload gives no line (unit test).
23. A document whose directory is removed stays loaded while a request uses it and 30 seconds after; a request on the old route passes. A configuration with a path of another form is refused, and nothing is loaded. A reference out of `@<digest>`, a symbolic link and a named pipe fail the load, and no file outside the directory is read (unit test).
24. Once the loaded documents take more than a quarter of the limit, `document_loaded` is written at `warning`, once until the sum has fallen to a quarter or less (unit test).

## Alternatives considered

| Question | Option | Why not |
| --- | --- | --- |
| Library for OpenAPI | `github.com/pb33f/libopenapi-validator` v0.17.1 | its verdicts are as good as those of the chosen library, but it expands references when it loads a document: 100 schemas in a chain took 8 s and 657 MB, and 20 schemas that refer to the next three each more than 3 GB (tested) |
| | own code on a JSON Schema library | would load fast, but parameters, styles, forms and references would have to be written and tested again |
| Memory for attachments | replace them by a short valid value instead of their base64 text | needs almost no memory, but does not check `maxLength`. Possible later for schemas without such limits |
| One service for both validators | rejected (decided, Andreas, 2026-12-23) | a flaw in one parser would affect both, and every release would replace both |
| Rejecting undeclared query parameters | option of `gwr-oas-validation` | many APIs receive parameters nobody documented; can be added later without breaking anything |
| Decompressing bodies | in the validator or with Envoy's `decompressor` | see Media types; can be added when an API needs it |
| MIME parts of MTOM | `NextRawPart` of `mime/multipart` with checked offsets | accepts forms that other parsers read differently |
| `Content-Type` of SOAP | `mime.ParseMediaType` | lets `action*` replace `action` (tested, 2026-12-28) |
| SOAP versions | one compiled set per version | compiles twice; pass 1 checks the version |
| `xml.xsd` | embedded | not needed without `Fault`; its licence is not settled |

## Changes needed in other specs

| Spec | Change | State |
| --- | --- | --- |
| 003 | `allow_content_length_header` for definitions without `modifies-body`; `detail` in the error format; behaviour with `mode: report`; codes of this spec; policy `gwr-soap-fault`; logging of custom policies | in this pull request |
| concept | open decision 28, O-09 and E-14; specs of the library and the validators; service names with a version | in this pull request |
| 001 | findings `DOCUMENT_UNSUPPORTED` and `DOCUMENT_UNCHECKED` join `gwr validate`. No change to the text of spec 001; its example with `service: oas` stays valid | with the implementation of this spec |
| concept, plan of 001 | `go 1.27.0` in `go.mod` instead of `1.26.0`, because `github.com/jacoelho/xsd` requires it (documented, its `go.mod`). Go 1.26 is supported until 1.28 appears, planned for February 2027 (assessed) | with the implementation of this spec |
| 011 | the contract with the pod, order of the containers, Envoy's memory limit including a quarter of every local service | agreed, in spec 011 |
| 009 | `DOCUMENT_VERSION` is built with this spec, for the MVP | decided, Andreas, 2026-12-27; adopted in spec 009 |
| 003 | the lines of a service are written whatever the level, and the log test does not compare their level | decided, Andreas, 2026-12-27; in spec 003 |
| 003 | `document_loaded` is written at `warning` for the memory warning (Memory) | with this spec; in spec 003 |
| concept | the validator polls `/etc/gwr/files/` every 2 seconds instead of watching it | with the implementation of this spec |

## Open questions

1. Do requests in the BiPRO use cases carry attachments, or only responses? If only responses do, response validation (V-04) matters more for BiPRO than MTOM in requests.
2. Should `detail` be an option? Someone who knows the document learns nothing new from it; for others it reveals names of fields. The proposal is to always send it.
