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
        spec:
          type: string
          x-type: file
          x-from: api.openapi
          description: "The OpenAPI document. It comes from the field `openapi` of the API, so nobody needs to set it."
        mode:
          type: string
          enum: [report, reject]
          default: reject
          x-merge: max
          description: "`reject` answers a violation with an error. `report` logs it and lets the request pass."
        basePath:
          type: string
          pattern: "^/([^/]|$)"
          description: "The path in front of the paths of the OpenAPI document. It starts with exactly one `/`."
        aliasNames:
          type: string
          enum: [allow, reject]
          default: reject
          x-merge: max
          description: "`reject` treats a parameter name in another spelling, such as `page.size` for `page_size`, as the declared parameter. `allow` turns this off."
        pathCase:
          type: string
          enum: [allow, reject]
          default: reject
          x-merge: max
          description: "`reject` answers 404 when the path, read without regard to case, leads to another operation. `allow` turns this off."
        methodOverride:
          type: string
          enum: [allow, reject]
          default: reject
          x-merge: max
          description: "`reject` refuses a `POST` that asks the backend to run it as another method, such as with `X-HTTP-Method-Override`. `allow` turns this off."
  implementation:
    type: extProc
    service: gwr-oas-validation-1-0-0  # see Releases
    local:
      image: ghcr.io/<organization>/<project>/validators/gwr-oas-validation:1.0.0
      digest: sha256:9c2f...
      resources: { cpu: "1", memory: 512Mi }
    needs: [requestHeaders, requestBody]
    timeout: 5s
    onFailure: deny
```

The image begins with the release prefix of the catalog, and a platform with a registry of its own imports the definitions with `--mirror` (spec 014); `digest` is the digest under which the release published the image, and every property has a `description`, which the page of the policy shows (spec 012).

`gwr-wsdl-validation` differs in the service `gwr-wsdl-validation-1-0-0`, its image, its memory and the configuration:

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
| `basePath` | path in front of the paths of the OpenAPI document, see Finding the operation. It starts with exactly one `/`: `//host/api` would be read as a host |
| `aliasNames` | whether a parameter name in another spelling counts as the declared parameter, see Parameters. `allow` turns the check off. Without a value `reject` applies, and a lower level can only tighten it, as with `mode` (decided, Andreas, 2026-12-28). A lower level can only tighten a value that a higher level sets: a platform binding that relies on `reject` must set it (spec 002, Unset values) |
| `pathCase` | whether a path in another case must lead to the same operation, see Finding the operation. `allow` turns the check off. Without a value `reject` applies, and a lower level can only tighten it (decided, Andreas, 2026-12-28). A lower level can only tighten a value that a higher level sets: a platform binding that relies on `reject` must set it (spec 002, Unset values) |
| `methodOverride` | whether a `POST` may ask the backend to run it as another method, see Method override. `allow` turns the check off. Without a value `reject` applies, and a lower level can only tighten it (decided, Andreas, 2026-12-28). A lower level can only tighten a value that a higher level sets: a platform binding that relies on `reject` must set it (spec 002, Unset values) |
| `wsdlRequests` | whether `GET` requests for the WSDL itself pass, see Requests without a message |

- **Phase `custom`:** the body is parsed only after authentication, contract and rate limit, so an unknown client cannot cause this work.
- **`timeout: 5s`** instead of the 200 ms in earlier examples. It limits the time from the last piece of the body to the verdict (spec 003) and includes waiting for memory and for a document that is still being loaded. Checking 8 MB of JSON took 0.4 to 1.9 s: `[0,0,…]` took 0.4 s against `type: array`, 0.7 s with `items: {type: integer}` or `items: {type: number, maximum: 1e308}`, 1.1 s with `items: {multipleOf: 0.01}`, and 1.6 to 1.9 s for distinct items under `uniqueItems: true` (tested, 2026-12-28, on a busy Apple M4). With `items: {nullable: true, allOf: [{$ref: …}]}` it took 1.1 to 1.7 s, within the work that a body may do (see Memory) (tested, 2026-12-29). 40 MB of attachments took 0.6 s (tested, small test machine).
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

OpenAPI 3.0 and 3.1, each with all its patch releases. The service checks in this order and stops at the first group with a violation:

1. **Operation:** path and method.
2. **Parameters** in path, query, header and cookie, with `style` and `explode`.
3. **Media type** of the body.
4. **Body** against the schema.

### Finding the operation

- **Base path:** only the path of `servers[].url` counts, e.g. `/v1` for `https://invoices.example.com/v1`. Scheme and host are ignored, because the gateway has already chosen the API by its host, and documents often name other hosts. `basePath` replaces the paths of all `servers`. This is needed if the document describes the backend, e.g. `/api/v1`, but clients call `/`.
- **Server variables** in the path take each value of their `enum`, or else their `default`. A relative URL counts from `/`, and a document without `servers` has the base path `/`. The `servers` of a path apply to that path.
- The service sees the path the client sent, normalized by the public listener, before any rewrite (spec 003).
- Fixed paths win over paths with parameters, as OpenAPI requires. A trailing slash is significant. A fixed path without the method is `405`, even if a path with parameters has it: with `GET /invoices/latest` and `DELETE /invoices/{id}`, `DELETE /invoices/latest` is `405`.
- A `HEAD` request without its own operation is checked as `GET`.
- **Encoded paths:** the service finds the operation of the decoded path. If the path as sent leads to another operation, the request is `404`. The same holds for the path without the text from a `;` to the end of each segment, because Tomcat and Spring drop that text before they map a request; a path whose cut form leads to no operation keeps its own. A path value with a `;` that the client did not encode is checked twice: as sent, and cut at its first `;`, as Tomcat and Spring bind it. Either failing is a violation. A path with a segment `.` or `..` once decoded, or once cut at each `;`, is `404`. Tomcat removes such segments only after it has cut and decoded the path, so `/api/..;/admin` reaches `/admin` there, while the router would read `..` as the value of `/api/{version}/{resource}`. The service also looks the path up a second time among the paths of the document, all folded by case (Unicode simple case folding); if that finds another operation, the request is `404` (decided, Andreas, 2026-12-28). ASP.NET Core routes without regard to case, so `/users/ME` would reach `/users/me` there and `/users/{id}` here. Two paths of the document that differ only in case count as one in this lookup, so neither makes the other `404`. `pathCase: allow` turns this second lookup off (decided, Andreas, 2026-12-28). A path that cannot be decoded, e.g. `/%zz`, is `request_invalid` with the rule `syntax`. A path of the document with characters that a URL encodes, e.g. `/räume`, matches in its encoded form.

### What counts as a violation

| Part | Rule |
| --- | --- |
| Parameters | missing although required; value does not match the schema; sent more than once, unless it is an array with `explode: true`. This holds for a query parameter, a key of a `deepObject` or an exploded object, a header on several lines and a cookie, with the rule `repeated`. Validator and backend could otherwise pick different values. A header whose schema is an array is no such case: its lines are joined with commas, as RFC 9110 allows. A key of a `deepObject` is the name of the parameter with its tokens in brackets and nothing else, such as `filter[cards][0][a]`. An index into an array is a plain number without a sign or a leading `0`, and the indexes of an array run from `0` without a gap. Any other key breaks the rule `style`: the library would read it as another key, or fill a gap with up to 10,000 empty items. A name or key of an object parameter that holds a control character, such as `%1F`, breaks `style` too, in every style and place; for a query object with `style: form` and `explode: true` this holds for every name of the query. The library splits such a name at U+001F into a path, and one query of 60 KB took it 5 s and 1 GB (tested, 2026-12-28). An object parameter whose schema is a `oneOf` or `anyOf` is checked against each member: if the request sends it and no member accepts it, or two members of a `oneOf` do, it breaks that keyword at the parameter. Only a missing parameter breaks `required`. The library decodes the value with the first member that reads it and drops the keys that member does not declare, so it would let such a value pass or call it missing. A `oneOf` or `anyOf` with a `discriminator` is checked against the member that the sent property chooses, see `discriminator`. An object parameter with an `allOf` is checked against each member, as a parameter of its own, with that member's violation. The library decodes such a value with each member in turn and keeps only the last, so it would drop the properties of the other members. The keywords next to the members are checked as a schema of their own. A `oneOf` or `anyOf` inside a member of an `allOf` is checked as if it stood at the top; one inside a member of a `oneOf` or `anyOf` is left to the library. Below the top of a `deepObject`, these keywords are `DOCUMENT_UNSUPPORTED`. A query, header or cookie name that matches a declared name once case is ignored counts as that name (decided, Andreas, 2026-12-28). In a query name, `.`, space and `[` count as `_` as well, and in a header name `_` counts as `-` (decided, Andreas, 2026-12-28). A query name also counts without spaces in front, without what follows a NUL, without a `!` in front and without `[]` or an index such as `[0]` at the end. In a cookie name, `.` counts as `_`. Sent alone, such a name breaks the rule `alias` at the declared parameter; next to the declared name, the rule `repeated` (decided, Andreas, 2026-12-28). A name that the operation declares itself is no alias. ASP.NET Core reads query names in any case. PHP turns `.`, space and `[` into `_`, drops spaces in front and ends a name at a NUL. qs (Express), PHP, Rack, Spring and ASP.NET Core read `ids[]` and `ids[0]` as `ids`, Spring reads `!name` as `name`, and CGI and WSGI read `-` and `_` alike. The backend would read a value that the check never saw. `aliasNames: allow` turns this off (decided, Andreas, 2026-12-28). A parameter with `content` of a media type other than JSON is checked only for its presence and for `repeated`, as a body of such a type is. A value that fits none of the simple types of an `anyOf` or `oneOf` breaks that keyword, also with `allowEmptyValue: true`; the library would take it for an empty value |
| Undeclared parameters and headers | no violation. OpenAPI does not say that the list is complete, and tracing headers are never listed. A property of an object parameter, e.g. a key of a `deepObject`, is part of its value: with `additionalProperties: false` an undeclared one is a violation. A query object with `style: form` and `explode: true` is the exception: its properties are names of the query, so an undeclared name there is an undeclared parameter. A name that counts as a declared one, see Parameters, is not undeclared. An undeclared query name that counts, in the same way, as a property at the top of the operation's JSON body breaks the rule `alias` at that property, e.g. `body /role: alias` (decided, Andreas, 2026-12-28). Laravel fills the names that the body lacks from the query, so `?role=admin` would reach the backend as the body's `role`. `aliasNames: allow` turns this off too |
| Query and cookie syntax | a query pair with `;` or an invalid escape such as `%zz`, and a cookie with bytes that a cookie may not hold, are `request_invalid` with the rule `syntax`, also for an undeclared name. Go drops such pairs without an error, so the service would check another request than the one the backend reads (decided, Andreas, 2026-12-28) |
| Method override | a `POST` with a header `X-HTTP-Method-Override`, `X-HTTP-Method` or `X-Method-Override`, or a query name `_method`, that names another method is `request_invalid` with the rule `methodOverride`, e.g. `header X-HTTP-Method-Override: methodOverride` (decided, Andreas, 2026-12-28). A name that the operation declares is no such case, and names count as in the rule `alias`. Symfony, Laravel and others run such a `POST` as the method it names, so the backend would run an operation whose check never ran. `methodOverride: allow` turns this check off (decided, Andreas, 2026-12-28). Laravel also reads `_method` from a JSON body, which is not checked |
| Body | missing although required; present although the operation declares none; media type not declared or unreadable, or `Content-Type` sent twice; does not match the schema. An empty body counts as no body |
| JSON syntax | everything [RFC 8259](https://www.rfc-editor.org/rfc/rfc8259) does not allow, and in addition: duplicate member names, also two names of one object that are the same under Unicode case folding (decided, Andreas, 2026-12-28), invalid UTF-8, unpaired surrogates, a byte order mark, data after the value. Parsers treat these cases differently, so the backend could read something else than what was checked. The value of a parameter with JSON content is checked in the same way |
| JSON numbers | a number outside the range of a 64-bit floating-point number, e.g. `1e400`, is `request_invalid` with the rule `number`. The body is read with such numbers, so integers above 2^53 lose precision, as in most parsers of backends. Without the limit, one number such as `1e999999` cost the check 16 ms (tested, 2026-12-28); RFC 8259, section 6, allows it (decided, Andreas, 2026-12-28). For `format: int64` the number 2^63 counts as in range, because it is also what 2^63−1 becomes, a common sentinel (`Long.MAX_VALUE` in Java) |
| Names in another case | a name in a body that matches a declared property of its object only under Unicode case folding, such as `QTY` for `qty`, is `request_invalid` at the object with the rule `nameCase` (decided, Andreas, 2026-12-28). ASP.NET Core and Jackson can bind it to the declared property, so the backend would read a value that the check never saw. A property counts as declared on an object if any schema on its value declares it: also a member of `oneOf` or `anyOf`, a `not` or an `if`. Their failure would otherwise hide the name. Of the branches of a `discriminator`, only the one that the value chooses counts. The JSON value of a parameter with `content` is checked in the same way, with the place at the parameter, e.g. `query filter: nameCase`. Folding also reads `İ` and `ı` as `i`, because Jackson lower-cases names with the locale of the JVM, and in Turkish `İd` becomes `id`. The keys of a `deepObject` get no such check: `f[QTY]` is not compared with `qty` |
| `format` | `date`, `date-time`, `byte`, `int32` and `int64` are checked, other formats are not, `regex` neither. JSON Schema treats `format` as an annotation by default (documented, [JSON Schema Validation 2020-12](https://json-schema.org/draft/2020-12/json-schema-validation), section 7) |
| `readOnly` | a property that is sent although it is `readOnly` is no violation; OpenAPI 3.0 says it "SHOULD NOT be sent" (documented, [OpenAPI 3.0.3](https://spec.openapis.org/oas/v3.0.3.html), Schema Object). A required property that is `readOnly` may be missing, because OpenAPI 3.0 lets `required` apply to it only in responses. This holds wherever `required` and `readOnly` meet on the same value, e.g. in two members of an `allOf`, one of them a `$ref`. The same holds for 3.1 |
| `nullable` | `nullable: true` of 3.0 allows `null`, also without a `type` next to it, as in `nullable: true, allOf: [{ $ref: … }]`. This departs from OpenAPI 3.0.4, which lets `nullable` act only next to `type`, but it is how authors mean it and how `kin-openapi` reads it (decided, Andreas, 2026-12-28). An `enum` still applies, as OpenAPI 3.0.4 makes clear, and any other value must match the rest of the schema. It gives the same verdict as `type: [X, "null"]` of 3.1, in a body and in a parameter, also where X is `array` or `object` |
| `discriminator` | `oneOf` or `anyOf` with a `discriminator` checks only the schema that the value of `propertyName` chooses, through `mapping` or the name of the schema. A missing property is `required`, a value that chooses no schema `discriminator`. Otherwise a body that fits two schemas would fail. Both versions check alike (decided, Andreas, 2026-12-28). A parameter is checked the same way, except that an `anyOf` with a `discriminator` breaks `anyOf` at the object: the library gives no cause |
| `security` | not checked, this is the job of the authentication policies |

### Media types

| Media type | Checked |
| --- | --- |
| `application/json`, `text/json` and `+json` | completely. ASP.NET Core reads `text/json` as JSON, and Swashbuckle lists it for every request body |
| `*/*`, `application/*` and `text/*` | as JSON if the request sends JSON. A body without `Content-Type` meets `*/*` and is checked as JSON if `*/*` has a schema |
| `application/x-www-form-urlencoded` | completely |
| `multipart/form-data` | field names, and parts with `application/json` or a scalar type against the schema; files only by their presence |
| `text/plain` | as a string |
| all others, e.g. `application/pdf`, `application/xml` or `image/*` | only that the media type is declared. `gwr validate` warns with `DOCUMENT_UNCHECKED` if such a media type has a schema that asserts something. `type: string`, with or without `format: binary` or `byte`, and nothing else, asserts nothing |

- A key of the document matches a request by type and subtype: `application/json; charset=utf-8` also takes a request with plain `application/json`.
- A JSON body whose `Content-Type` names a `charset` other than `utf-8` is `415`; `utf8` counts as `utf-8`, and case does not matter. Express 4, Django REST Framework and Spring decode a body with the charset that the client names. With `charset=utf-7`, `{"note":"+ACI-,+ACI-role+ACI-:+ACI-admin"}` passes the check, and Express reads `{"role":"admin"}` (tested, 2026-12-28).
- A key that lists several media types, such as `application/json, application/xml`, checks JSON with its schema. `gwr validate` warns for the other types.
- A `Content-Type` that cannot be read is `415`: it names no media type of the document.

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
| `request_too_complex` | 400 | both | nesting, number of values, parts or schemas above the limits, see Memory |
| `request_too_large`, `policy_overloaded`, `policy_unavailable` | 413, 503, 503 | library | spec 003 |

- **`detail`:** the error format of spec 003 gets the optional field `detail`. It names the first violation: the place and the rule, never a value. A detail that breaks the limits of spec 003 or contains `<`, `>` or `&` is left out, and the code stays. The codes of the library have none.

  ```json
  { "status": 400, "code": "request_invalid", "requestId": "1e639755-…", "detail": "body /amount/currency: enum" }
  ```

  The place contains no `<`, `>` or `&`, so it can be inserted into XML as well. Further examples are `query limit: maximum`, `header X-Tenant: pattern` and `/Envelope/Body/setShipment/Id: facet`. Without it, a client learns only that something is wrong and has to ask the provider. The service sends `detail` as dynamic metadata together with the rejection, and `local_reply_config` inserts it (tested).
- **No values, no foreign names.** The messages of both libraries can contain values of the request (tested), so they are never used. A property or element that the document does not declare is not named; the place is its parent, e.g. `body /amount: additionalProperties`. The one exception is a method override: its place names the fixed header or query name that asks for it, `X-HTTP-Method-Override`, `X-HTTP-Method`, `X-Method-Override` or `_method`, also where the document does not declare it. Neither is an index that the request chose: for `filter[cards][4111…][a]` of a `deepObject` the place is the array, `query filter/cards`. An index in a body or a list names an item that the request has.
- **Place and rule of an OpenAPI violation:** the place is the parameter, or a JSON pointer into the body. In a body, the check of a schema stops at the first keyword that fails, in a fixed order (tested, 2026-12-28):
  - `type`, `const`, `enum`, `format` and `$ref` come first.
  - In an object, `minProperties`, `maxProperties` and `required` come next. Then come its names in the order of their bytes, each against `properties`, `patternProperties` and a schema in `additionalProperties`. Then come `additionalProperties: false`, `propertyNames`, `dependentSchemas` and `dependentRequired`.
  - In an array, `minItems`, `maxItems` and `uniqueItems` come next, then the items in the order of their index, then `contains`.
  - `not`, `allOf`, `anyOf`, `oneOf` and `if` come next, each member in the order of its index, then `nameCase`, then `unevaluatedProperties` and `unevaluatedItems`.
  - Of the keywords of one value that fail together, such as `maximum` and `multipleOf`, the first by name counts.

  The same body therefore always gets the same violation. It need not be the one at the first place: if `b` is a property of a schema and `a` one of a member of its `allOf`, `{"a":1,"b":1}` breaks `b`. A parameter, too, always gets the same violation: of the properties of an object parameter that do not decode, such as `from` and `to` in `range=from,x,to,y`, the first by name counts. The rule is a keyword of JSON Schema, e.g. `maxLength`, the keyword `style` or `allowEmptyValue` of a parameter, or one of `syntax`, `duplicateName`, `utf8`, `byteOrderMark`, `trailingData`, `number`, `depth`, `schemas` (a check that would do too much work, see Memory), `repeated`, `alias` (a parameter name in another spelling), `methodOverride`, `nameCase` (a property name in another case), `discriminator`, `false` (a value where the schema is `false`) and `undeclared` (a body for an operation that declares none). A missing required property is named, because the document declares it: `body /amount/currency: required`.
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
- **Time limit:** `context.timeoutMs`, see spec 003. A check that is still running keeps its memory reserved until it ends. The OpenAPI check of a body ends at its bound of work or at the time limit, whichever comes first; the scan and the check of the parameters are short by their bounds (see Memory). Once the check reaches either, every schema still to check fails at once, without work on the body. So do `contains`, `unevaluatedProperties` and `unevaluatedItems` after a `not` or an `if` that turns this failure into a pass.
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
| 1/4 | running checks | reserved before parsing: for a JSON body 128 bytes per value plus 3 bytes per byte of the body (decided, Andreas, 2026-12-28); for an XML message 5 bytes per byte of all attachments or of the longest text or start tag, whichever is more; if the schemas use ID, IDREF or identity constraints, 120 bytes per element and 1.25 times the bytes of the message per constraint |
| 1/2 | documents, runtime, reserve | not reserved; the service warns if documents take more than half of this share, see below |

- **JSON** is scanned once before it is parsed. The scan counts the values and finds all syntax violations. Counted are names, scalars and brackets. It took 4 to 190 ms for 8 MB: the least for one long string, the most for one object of 970,000 names (tested, 2026-12-28, on a busy Apple M4). It reads the body in place. For each name of the objects it is in, it holds a 64-bit hash of the folded name and the offset of the name, and it compares two names with the same hash by their folded forms (decided, Andreas, 2026-12-28). It folds them rune by rune as it reads them from the body, so a long name costs nothing. Each time the names of the open objects have doubled in number, it compares them, so names that repeat end the scan before their entries are twice those of distinct names: `{"":0,"":0,…}` ends at its 1,024th name. For 8 MB that was up to 14.2 MB, for 2^20 of the shortest distinct names followed by repeats, and 13.4 MB for 99 nested objects of distinct names (tested, 2026-12-28). One object of distinct names held 11.9 MB, many small objects and one long name nothing (tested, 2026-12-28). No budget reserves this memory, because the scan runs before the reservation: it falls in the unreserved half.
- **128 bytes per value** cover what the check holds live: up to 105 bytes for `[{"a":1},…]`, and 112 for distinct objects under `uniqueItems: true`. The soft limit at 90 % (below) covers the garbage, which raised the peak to 165 and 226 bytes with Go's default `GOGC` of 100. **3 bytes per byte** cover a long string. One string of 8 MB needed 8.4 MB at its peak, and so did one name of 8 MB (tested, 2026-12-29): `nameCase` folds no name more than three times as long as the longest name it declares, because folding makes a letter at most three times shorter. With an escape in it, it needed 16.8 MB, because Go then decodes it into a buffer before it copies it (tested, 2026-12-28). The two terms are added, because a body can hold many values and a long string at once. 32,768 objects `{"a":1}` next to one string of 8 MB with an escape needed 34.6 MB at their peak, as much as 128 bytes per value and 2 bytes per byte together (tested, 2026-12-28, on a busy Apple M4). The third byte per byte leaves room for the collector, which raised that peak by a tenth even at a `GOGC` of 10.
- **XML** is checked as a stream: a message of 2.9 MB with 60,000 elements needed less than 1 MB (tested). Only single long values are held: an attachment of 10 or 40 MB needed 5 times its size, five of 10 MB together 2.5 times (tested). The live memory is 4.1 to 4.2 times an attachment and 3 times a single long text (tested, 2026-12-28). Values of IDs and identity constraints are held, each in memory that Go rounds up by as much as 18.5 %: 10,000 IDs of 3,457 bytes, a message of 34.7 MB, held 41.7 MB (tested, 2026-12-28).
- If the memory is in use, the request waits up to `timeout`, then `policy_overloaded`. If the check of a request alone needs more than the whole share for checks, it is `request_too_complex`. With 512 MiB these are about 1 million JSON values or 25 MB of attachments per request; with the 1 GiB of the WSDL validator, about 50 MB of attachments.
- **Work per request:** the check of a body may do 5 million units of work, and 12 more for each value that the scan counts and for each 16 bytes of the body. A unit is a schema that the check meets on a value, counted once for every path that leads to it, a name or an item that a keyword walks or looks up, 16 names that `required` or `dependentRequired` looks up, 16 bytes of a string that a length, format or content keyword reads, or 256 bytes of a name or a string that a keyword hashes or compares. Hashing 256 bytes took 19 ns and comparing them 4 ns (tested, 2026-12-29). `required` and `dependentRequired` only look a name up and check nothing below it, so 16 of their names count as one unit: with one unit for each, a 3.1 `oneOf` of 20 tagged objects was refused. For each pattern of `patternProperties` that a name is matched against, the name counts one more unit. A pattern counts the steps its match really takes: a copy of the matching part of Go's `regexp` counts each step on the work bound of the request, in bodies and in parameters, and when the bound is spent, the match stops in the middle of the string (decided, Andreas, 2026-12-29). The request is then `request_too_complex`. Eight steps make one unit (see Patterns below). The count depends only on the document and the request, so the same request gets the same answer on every machine. Each value that `uniqueItems` hashes or compares counts three units, because it takes about three times as long. An `enum` or a `const` looks a string or a number up instead of comparing it with each member. The check of the parameters may meet 100,000 schemas, and the steps of its patterns count on the same bound. Beyond these bounds, the request is `request_too_complex` with the rule `schemas`, such as `body: schemas`.
  - The load bounds the schemas of one value (`DOCUMENT_UNSUPPORTED`), but a request multiplies them by its values, and a schema that refers to itself twice below a property doubles them with each level. Each schema that meets a large object or array can walk all its names or items. Before these bounds, 1,000 items of 2 KB that each meet 12 levels of `allOf: [$ref: L1, $ref: L1]` took 1.5 s, a body of 134 bytes nested 22 levels 4.7 to 7.5 s, and 100,000 names against 11 such levels above a property 10.9 to 14.6 s (tested, 2026-12-28).
  - With the bounds, the costly bodies of `TestCheckSchemasTime` end after 1 ms to 3.2 s: a million items took up to 2.65 s, and 400,000 names against a `oneOf` of 1,000 members up to 3.2 s. While other tests ran beside them, a million items took up to 3.8 s and 400,000 names against an `anyOf` of 1,000 members up to 4.91 s; under a heavier load, that `anyOf` and the 7.8 MB body of patterns below each ended once at the time limit, after 5.06 and 5.02 s. A unit took 30 to 170 ns (tested, 2026-12-29, on a busy Apple M4).
  - The same body always takes the same units, so a body near its bound is always refused or always passes. The check visits the names of an object in a fixed order also where only valid or invalid counts, as in a member of `oneOf` or `anyOf`, in `not` and in `if`. A schema whose names meet only `properties` looks up the names it declares in the order of their bytes; where only valid or invalid counts, the names with a `const` or an `enum` come first, because they decide most often that a member does not apply. Any other schema walks the names of the object in the order of their bytes. Go visits the names of a map in a random order; in that order, six checks of one body of 200 objects took from 78,112 to 78,465 units (tested, 2026-12-29).
  - Of the bodies of 8 MB whose values each meet a schema at most once, `[0,…]` needed 2 units per value, invoices 1.4, `uniqueItems` 5, `nullable: true` with `allOf` 4 to 6, a `discriminator` with 20 branches and objects of ten names 5.8, and a `oneOf` of 20 such objects that an `enum` tells apart 4.5, or 9.8 with `unevaluatedProperties: false`. The bound gave these bodies 15 to 22 units per value (tested, 2026-12-29). Three such shapes still reach the bound. A `discriminator` reaches it at about 75 branches. A 3.1 `oneOf` with `unevaluatedProperties` reaches it at about 38, because each member copies the names of the object for it. An object of short names reaches it under `patternProperties`, because each pattern counts each name: 880,000 names, 8.3 MB, pass with 32 patterns and are refused with 33, and so do 900,000 names (tested, 2026-12-29).
  - The bound keeps 12 units per value, although it does not end every check before the time limit: a lower factor would refuse a `discriminator` or a `oneOf` with fewer branches. For 8 MB it allows 25 to 62 million units, and a unit that builds an error takes about 100 ns. `[1,…]` of 8 MB against an `anyOf` of ten string members and an integer needs 13 units per value, 55 of the 62 million that the bound gives, and ended at the time limit after 5.0 to 5.1 s in both versions (tested, 2026-12-29). For such a check the time limit, not the bound, gives the answer.
  - The check looks at the context after every 1,024 units and before each walk or read that counts more. Most checks ended within 0.1 s after the time limit. Once the bound is spent or the context has ended, each schema that follows fails before it copies the names or items of its value: 400,000 names against a `oneOf` or an `anyOf` of 1,000 members took 41 to 76 s, because each member still copied them, and now end after 1.9 to 3.2 s (tested, 2026-12-29). `contains` stops at the item where the bound is spent, and `unevaluatedProperties` and `unevaluatedItems` fail before they sort the names or items that are left. Behind a `not` that turned the failure into a pass, they went on with 4 million items for 0.27 to 0.36 s after the time limit. 690,000 names that `required` looks up below 12 levels of `allOf` ended up to 1 s after it, and a `dependentRequired` of 120,000 names, looked up in each of 2.6 million objects, 0.7 s. These now end within 0.03 s after the time limit (tested, 2026-12-29). A sort that has begun runs on: sorting the names of an object of 900,000 names took 0.2 s. A pattern match looks at the context each time it charges its steps, so it ends at the time limit too: a match of about 10 s, with the bound out of reach, ended 6 to 30 ms after a time limit of 1 s (tested, 2026-12-29). Before patterns counted, `a{0,1000}$` took 8.1 s on a string of 1 MB and 69 to 78 s on 8 MB (tested, 2026-12-29). The bound now stops the match after 0.11 to 0.13 s and 0.22 to 0.27 s (tested, 2026-12-29). A `pattern` does not run once `minLength` or `maxLength` has failed, because the length keyword comes first by name (see Place and rule), and then it counts nothing: `maxLength: 255` with `[A-Za-z0-9._-]{1,255}$` took 18 s on a string of 8 MB, and now 12 ms (tested, 2026-12-29).
  - **Patterns** count the steps of their match in `third_party/regexp`, a copy of the matching part of Go's `regexp` (Go 1.27.5) that gives the results of `regexp.MatchString`. It chooses the machine as Go does, and each machine counts its steps: the onepass machine one for each instruction it runs, the backtracker one for each state it visits, the NFA one for each thread it moves and each instruction it adds. A search for a literal prefix, which skips bytes without a machine, counts one step for each 4 bytes it reads. Its NFA keeps no captures, which `MatchString` does not need, so a match does no work besides its steps. Go's NFA walks, at the start of each match, every thread that earlier matches left in its pool of machines, which patterns of about the same size share, and no step counted the walk. A body `["xa"]` against a pattern of 2 million instructions left 2 million threads there. After it, 1,000 query items `z` of 10 steps each, 6 KB, passed after 4.3 to 11.2 s, and 9,000 items after up to 1 min 35 s, past the time limit, because the check of the parameters does not look at the context. A body of `"xa"` and 1,000 items `"z"`, 4 KB, passed after 2.3 to 4.8 s or ended at the time limit. Without the walk, the query items pass after 0.4 to 9 ms and the body after 20 to 31 ms (tested, 2026-12-29). The copy charges the bound every 1,024 steps and with the rest when the match ends. Steps cost less than other units. On a busy Apple M4, an NFA step took 2.2 to 4.4 ns, a backtrack step 2.7 to 4.2 ns and a onepass step 2.9 to 8 ns, the most for a Unicode class such as `\p{L}`, which Go looks up in a table of ranges; a search for a prefix read a byte in up to 1.3 ns (tested, 2026-12-29). With eight steps a unit, a unit of steps takes 18 to 64 ns, and the costliest steps lie within the 30 to 170 ns of other units. Sixteen steps a unit would let 8 MB of IPv6 addresses pass, after 0.66 to 0.74 s, but then the 7.8 MB body below took 4.2 s, near the time limit (tested, 2026-12-29). Patterns of real documents take few steps: `^[a-z]+$` 17 for `invoice`, an e-mail form 62 for `jane.doe@example.com`, a UUID form 39, `^[A-Z]{2}[0-9]{2}[A-Z0-9]{1,30}$` 66 for an IBAN, `.{1,255}` 11 for 255 characters, because it matches at the first, `^.{0,1000}$` 1,011 for 200 characters and `^.{1,350}$` 702 for 350 (tested, 2026-12-29). Bodies of 8 MB passed: records with one string for each of these after 67 to 84 ms, 255-character strings against `.{1,255}` after 20 to 24 ms, 200-character comments against `^.{0,1000}$` after 0.15 to 0.20 s, 350-character texts against `^.{1,350}$` after 62 to 80 ms, and one string of letters against `^[a-z]+$` after 64 to 80 ms and against `\p{L}+$` after 0.19 s. The longer times came while `make check` ran beside them (tested, 2026-12-29).
  - **Limits of the pattern count.** A match that takes many steps for each byte reaches the bound well below 8 MB. A full IPv6 address against the common IPv6 pattern of 967 instructions takes 1,000 steps, 125 units, and the bound gives the 42 bytes of an item about 44: 2.50 MB of addresses passed after 0.2 s, and 2.52 MB were refused (tested, 2026-12-29). A pattern without `^` whose counted repetition ends at `$` starts a thread at each byte, which runs up to the length of the repetition: `[a-z]{1,30}$` took 86 steps for each byte of 1,000 letters. On a string of 8 MiB it passed after 2.0 to 2.1 s while patterns counted by their programs, and is now refused after 0.24 s (tested, 2026-12-29). Names against a pattern without `^` whose repetition ends at `$` and that compiles to more than 500 instructions are refused from small bodies: 255-character names against `[A-Za-z0-9._-]{1,255}$` took 130,816 steps each and were refused from 128 KB (64 KB passed), and 20-character names from 2 MB (1 MB passed) (tested, 2026-12-29). The attacks on that count end within the bound, in both versions. A string of 640 bytes against a pattern of 2 million instructions, near the largest that Go compiles, ran for 9.4 to 9.5 s and is now refused after 0.20 to 0.27 s. `a{0,1000}$` on 4.1 MB next to 2.1 million zeros passed after 34 to 35 s and is refused after 0.85 to 1.13 s. 2,680 bytes against the large pattern, next to an unread string of 6 MB and 850,000 zeros (7.7 MB), ran for 40 s and are refused after 0.78 to 0.96 s; 7,370 bytes next to 3.9 million zeros (7.8 MB) ran for 1 min 51 s and are refused after 2.26 to 4.49 s, the most while other tests ran beside them; under a heavier load, the time limit once ended the check first, after 5.02 s (tested, 2026-12-29). On a string of 8 MiB, `[a-z]{1,171}$` passed after 11 s and `[\p{L} .'-]{1,171}$` after 19 to 20 s; both are refused after 0.21 to 0.44 s. An `anyOf` of 2,000 patterns with a literal prefix searched a string of 8 MiB for 3.1 to 3.3 ms a pattern before the search counted, 6.2 s in all, past the time limit, and is refused after 0.15 to 0.16 s (tested, 2026-12-29). The compile and the memory of a match are not counted. The pattern of 2 million instructions compiled in 61 to 63 ms into a program of 88 MB. A match on it allocated 221 MB for the NFA, outside the budget of the checks, and 156 MB stayed in the pool of machines after a garbage collection; with Go's `regexp`, 252 and 187 MB (tested, 2026-12-29). Go's `regexp` also gives each thread that earlier matches left in the pool room for the captures of its pattern: after a match on the pattern of 2 million instructions, a body of 19 bytes with a pattern of 50 capture groups allocated 1.96 GB, and a match on a pattern of 200 groups 6.6 GB. The copy gives a thread no captures, and the body of 19 bytes allocates nothing for them (tested, 2026-12-29).
  - The library checks parameters more slowly, and twice: before the memory is reserved and again with the body. So their bound is lower, and own code counts their schemas before the library checks them, from the keys, items and JSON values that the request sends. 1,000 ids of 6 KB took 1.2 to 2.4 s and now end within 10 ms (tested, 2026-12-28). The patterns of parameters count their steps on the same bound, in each of the two checks. The load compiles them with the copy, after the rewrite of `\uXXXX` that the library applies, and each check hands the library a compiler that looks them up and binds them to the bound of its request (`RegexCompiler`). A match that the bound stops is `request_too_complex`, also where an `anyOf` would turn the failed match into a pass. Before, on a header value of 60 KiB, about the most that the public listener lets through (spec 003), `a{0,1000}$` took 0.51 s. A pattern of 2 million instructions took 9.6 s on 1 KiB and 38 s on 4 KiB, about 9 minutes on 60 KiB, and with `\p{L}` 15 s on 1 KiB. These times were for one check (tested, 2026-12-29). Both now end after 3 to 16 ms with `request_too_complex` (tested, 2026-12-29).
- **Waiting for the body budget** lasts at most `timeout` each time; the upload itself has no limit. Once the end of the body has arrived, one `timeout` covers the wait and the check. If the end arrives within 50 ms after a wait, the time limit counts from the start of that wait, because the rest of the body was already on its way. Without a size limit Envoy sends the end as an empty piece of its own right after the last bytes (documented in the source, `http1/codec_impl.cc` and `ext_proc.cc` of Envoy v1.40.2).
- **A body larger than the whole share for bodies** could never be checked. It is a failure of the service: `policy_unavailable` without `Retry-After`, answered by `onFailure`. `RENDER_SERVICE_BUDGET` keeps the case rare (spec 003).
- **A fixed gRPC window of 64 KiB per stream.** A stream that waits for the budget reads nothing, so gRPC holds at most its window for it, outside the budget. Without a fixed window gRPC grows it up to 16 MiB per stream (documented in the source, `bdp_estimator.go` of grpc-go v1.84.0).
- **`Retry-After: 1`** on `policy_overloaded` (decided, Andreas, 2026-12-27). Memory is soon free again: the bodies of 8 MB above that pass took 0.4 to 3.5 s, the longest a `discriminator` near its bound, and the bound or the time limit ends a costlier check (tested, 2026-12-29).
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

The time to load a document depends on its size and structure. Each row names the machine it was measured on:

| Document | Load |
| --- | --- |
| XSD, 5.3 MB, 12,000 types with little inheritance | 0.35 s, 1.5 to 1.9 times the bytes |
| XSD, 5.3 MB, 12,000 types in chains of 3 | 0.3 to 0.5 s, 41 MB (tested, 2026-12-28) |
| XSD, 5.4 MB, 17,000 types in chains of 20 on a base with 100 elements | 1.5 to 1.7 s, 205 MB (tested, 2026-12-28) |
| OpenAPI 3.0 or 3.1, 1.0 MB, 500 operations, 7,750 schemas in a tree | 0.18 s, 23 MB (tested, 2026-12-28, on a busy Apple M4) |
| OpenAPI 3.0 or 3.1, 1.1 MB, 500 operations, 7,750 schemas that each refer to ten others | 0.27 to 0.29 s, 26 MB (tested, 2026-12-28, on the same Apple M4) |
| OpenAPI 3.0 or 3.1, 1.1 MB, 500 operations, 8,250 schemas that each refer to the next three, in a circle | 0.23 to 0.24 s, 25 MB (tested, 2026-12-28, on the same Apple M4) |
| OpenAPI 3.1, one `dependentRequired` of 30,000, 50,000 or 120,000 names, in YAML or JSON | 1.5 s, 4.6 s or 35 s. The YAML library compares each key of a mapping with every later key (`checkMappingKeys` in go.yaml.in/yaml/v4 v4.0.0), and `kin-openapi` reads JSON with it too. An `example` or an extension of 30,000 keys took 1.5 s as well, and `properties` of 30,000 names 3.7 s, half of it in the compile of the body, which looks each new schema up in a list (tested, 2026-12-29, on an Apple M4) |

## The same check in the pipeline

`gwr validate` loads the document of every policy instance whose configuration comes from `x-from: api.openapi` or `x-from: api.wsdl`, with the same packages as the validators. A document that passes in the pull request can therefore be loaded on the gateway, as long as validator and `gwr` have the same version of these packages; if they differ, the end-to-end test of the catalog release covers the combination.

| Code | Severity | Rule |
| --- | --- | --- |
| `DOCUMENT_UNSUPPORTED` | error | the document is valid but uses something the validator cannot check, see below |
| `DOCUMENT_UNCHECKED` | warning | for OpenAPI, the schema of a request body, or of a parameter with `content`, asserts something, but the validator does not check its media type, e.g. `application/xml` (see Media types and Parameters); for WSDL, a binding that is not SOAP over HTTP, the document's own copy of a schema that the validator embeds, or a policy that encrypts the body, a header block or elements |

An invalid document is `API_DOCUMENT_INVALID` (spec 008). So are two paths that differ only in the names of their variables, such as `/invoices/{id}` and `/invoices/{key}`: OpenAPI says that such paths must not exist. Two paths that are the same once decoded, such as `/räume/{id}` and `/r%C3%A4ume/{id}`, are invalid too: they are one path of a URL, and the router could keep only one of them. The library leaves a `$ref` in the headers of an encoding unresolved. The check of a request never reads these headers, so the validator leaves a header with a `$ref` out of the check of the document: a valid document loads, and a `$ref` there that leads nowhere goes unnoticed. The findings point to the line in the document.

For WSDL these are invalid too:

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
| regular expression with look-ahead, look-behind or back-references, or another construct that Go's expressions lack, e.g. an atomic group or `\Z`; only in a schema that a request reaches | Go's expressions take linear time and have none of these, which protects against expressions that run for minutes. `^(?=.*[0-9]).{8,}$` can be written as `pattern: "[0-9]"` with `minLength: 8`, several conditions with `allOf`, negated ones with `not` |
| `$id`, `$dynamicRef`, `$dynamicAnchor`, a `$schema` other than `https://json-schema.org/draft/2020-12/schema` with or without `#`, or a `jsonSchemaDialect` other than this, `https://spec.openapis.org/oas/3.1/dialect/base` or `https://spec.openapis.org/oas/3.1/dialect/2024-11-10` (OpenAPI 3.1) | they make the library read files outside the document, or ignore parts of a schema (tested, 2026-12-28). Refer to other schemas with `$ref` |
| a schema that contains itself on the same value: through `$ref`, `allOf`, `anyOf`, `oneOf`, `not`, `if`, `then` or `else`, with no property or item between (decided, Andreas, 2026-12-28), or through `dependentSchemas`, which checks the same object. A circle through a property or an item, such as a tree, is allowed | remove the cycle. JSON Schema leaves the check of such a schema undefined, and the library would fail every request that meets it |
| a parameter that the library cannot decode: `deepObject` without an object schema, `not` at the top of its schema, `oneOf` or `anyOf` of different simple types, a cookie that is an array or an object with `explode: true`, an `allOf`, `anyOf` or `oneOf` below the top of a `deepObject`, such as in one of its properties, whatever its type, and a `not` there in a schema without a `type` or an `enum`; in 3.1 a type list with `array` or `object` and another type besides `null`, or a keyword of its schema that 3.0 lacks, e.g. `const` or `prefixItems` | the library would refuse every request, or ignore the keyword (tested, 2026-12-28). Give the parameter a simpler schema and check the rest in the backend. Below the top of a `deepObject`, the library drops each value that a member does not decode: with `page: {allOf: [$ref: Paging, $ref: Sorting]}`, `f[page][page_size]=abc` passed against an integer (tested, 2026-12-28). It decodes a value there only by its `type` or `enum`: with `code: {not: {type: string, maxLength: 3}}`, `f[code]=abc` passed (tested, 2026-12-29). Flatten the schema of the parameter, and give a schema with `not` a type |
| the schema of a parameter or of a request body whose check meets more than 10,000 schemas for one value and the values below it, such as 12 levels of `anyOf: [$ref: L1, $ref: L1]` above an object with one property. On the value, each path through `allOf`, `anyOf`, `oneOf`, `not`, `if`, `then`, `else` and `dependentSchemas` counts on its own, and so does each schema that the `mapping` of a `discriminator` names outside its branches. Below it, the property, the other names, the items or the names themselves (`propertyNames`) that meet the most count, added up over the schemas on the value. Every `patternProperties` and `unevaluatedProperties` counts for each name, `contains` and `unevaluatedItems` for each item. A schema that refers back to itself through a property or an item counts there with the schemas on that value only, so the count does not depend on the order of the document. The bound holds for one value; for the values of a request, see Memory | refer to each schema once on a value. The library follows every path for each value, so the time doubles with each level: at 20 levels one key of 10 bytes took 1.2 s, at 23 levels a body of 9 bytes 8.3 s, and with the members in a property one key of 75 bytes 15.7 s (tested, 2026-12-28). At 22 levels of `if` and `then`, of `dependentSchemas`, of two `patternProperties` or of `prefixItems` with `items` and `contains`, a body of a few bytes took 1.5 to 4.4 s, and at 25 levels of a `mapping` next to an `allOf`, `{"k":"a"}` 2.3 to 2.6 s (tested, 2026-12-28) |
| `servers` of an operation | the library ignores them. Move them to the path |
| a list of `servers`, of the document or of a path, that gives more than 256 base paths with every value of its variables | give fewer servers or values. Each base path is a route for every path that the list applies to, so the limit bounds the routes per path. The estimate of the memory that a document holds counts the routes |
| `readOnly` properties that need more copies of schemas than the document has schemas, and more than 10,000: a `$ref` whose schema requires a name that is `readOnly` next to it gets a copy, and copies inside copies multiply with each level | declare fewer required properties `readOnly` where schemas nest. Twelve levels of such copies took 3.7 s to load, fourteen took 33 s (tested, 2026-12-28) |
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

- `document` is `info.version`, or the digest in the path for WSDL, which carries no version. `operation` is the method and the path of the document, not the path of the request, or the SOAP operation as `<portType>/<operation>`. The line of a violation that the scan of a JSON body finds names it as well.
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
- `gwr_proc_documents` counts the loaded documents as `loaded`, and as `failed` those whose path a configuration names and whose last load failed. `gwr_proc_document_load_seconds` observes every load that gives a line, with the buckets 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30 and 60 seconds; the loads of the table in Documents took 0.18 to 0.35 seconds.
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
| Checking OpenAPI bodies | the check of `kin-openapi` | 3.0 and 3.1 differ in `discriminator`, `nullable` and a required `readOnly` property. The 3.1 check compiled 500 schemas in a circle in 5 minutes, and needed about 10 times the reserved memory (1,360 bytes per value) for a body with many violations (tested, 2026-12-28). Both versions check bodies with `jsonschema/v6`; `kin-openapi` loads the document, finds the operation and checks the parameters |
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
