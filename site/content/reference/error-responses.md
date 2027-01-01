---
title: "Gateway error responses"
description: "The answers that the gateway creates itself."
weight: 4
# The namespace of the SOAP faults, https://symplegate.org/error, leads here.
aliases: [/error/]
---

The gateway answers itself when it rejects a request or cannot get an answer from the backend. Every such answer carries a code that names the cause. The error answers of the backend keep their status and body, unless the route has [`spg-soap-fault`](#soap-faults).

## Form

The answer is a JSON object with the content type `application/problem+json`. A request without credentials to an API with [`spg-client-contract`](/policies/spg-client-contract/) gets this one:

```sh
curl -i https://invoices.example.com/invoices
```

```text
HTTP/1.1 401 Unauthorized
content-length: 90
content-type: application/problem+json
date: Tue, 29 Dec 2026 12:36:24 GMT

{"code":"invalid_client","requestId":"024b48af-e4c9-46bf-9a99-b3be75965188","status":401}
```

| Field | Meaning |
| --- | --- |
| `status` | The status of the answer, as a number. |
| `code` | The cause, one of the [codes](#codes). |
| `requestId` | The ID of the request. The log lines of the request carry it too. See [Request ID](#request-id). |
| `detail` | One line in which a policy that runs as a service says what is wrong with the request. |

A field without a value is missing. Apart from `detail`, the reason behind a code stands in the logs, not in the answer. [Read the logs](/docs/guides/operations/logs/) shows how to find it by the request ID.

## Codes

| Code | Status | Cause |
| --- | --- | --- |
| `access_denied` | 403 | [`spg-ip-allow-list`](/policies/spg-ip-allow-list/) rejected the request: the address of the client lies outside `allow` or inside `deny`, or a header of `requireHeaders` is missing or empty. |
| `api_sunset` | 410 | The last day of the API has passed, and its `lifecycle` has `afterSunset: gone`. No policy runs, and the backend gets nothing. See [Lifecycle headers](#lifecycle-headers). |
| `contract_suspended` | 403 | `spg-client-contract`: the contract of the client is suspended. Only a request with the right secret gets this code. A wrong secret gets `invalid_client`. |
| `gateway_error` | varies | The gateway refused the request for another reason: `400` for `%2F` in the path or for a path such as `/;x/admin`, `403` for a request to switch the protocol, such as to WebSocket. |
| `gateway_overloaded` | 503 | The gateway runs short of memory and refuses new requests. |
| `idle_timeout` | 504 or 408 | No byte moved in either direction for 5 minutes, unless a policy sets another time. `504` if the client had sent the whole request, `408` otherwise. |
| `invalid_client` | 401 | `spg-client-contract`: the client ID or the secret is missing, empty or sent more than once, or the secret is wrong. The policy reads both from the headers `x-client-id` and `x-client-secret`, or else from HTTP Basic. If the secret store has no hash for the client, every secret is wrong. A new secret can get this code until every pod has read its hash. See [Rotate a client secret](/docs/guides/consumers/rotate-credentials/). |
| `no_contract` | 403 | `spg-client-contract`: no contract gives this client ID access to the API. The client has none, its contract has expired or applies only in other environments, or no client has this ID. |
| `policy_overloaded` | 503 | A policy that runs as a [service](/docs/guides/custom-policies/choose/#service) holds as many bodies as its memory allows, and no room became free in time. |
| `policy_unavailable` | 503 | A policy could not run, or answered in a form that the gateway does not accept. [`spg-jwt`](/policies/spg-jwt/) answers it while it has no keys of the issuer and cannot fetch them within 5 seconds. |
| `rate_limited` | 429 | [`spg-rate-limit`](/policies/spg-rate-limit/) or [`spg-contract-rate-limit`](/policies/spg-contract-rate-limit/) let no more requests through. See [Retry-After](#retry-after) and [Offer plans and limit traffic](/docs/guides/api-teams/plans-and-rate-limits/). |
| `request_too_large` | 413 | The body is larger than `maxRequestBytes` of [`spg-size-limit`](/policies/spg-size-limit/). A policy that reads bodies takes the same size, or 1 MiB on a route without `spg-size-limit`. |
| `token_invalid` | 401 | `spg-jwt` found no valid token. The header `Authorization: Bearer <token>` is missing or has another form: it must occur once, hold nothing else and write `Bearer` in this letter case. Or the token fails a check: signature, expiry, issuer or audience. |
| `unknown_host` | 404 | No API of the gateway has the host of the request, or the request has the method `CONNECT`. A host with a dot at the end is unknown too. No policy runs. |
| `upstream_error` | 500 or 400 | Only in a SOAP fault: the backend answered with a status from 400 on. See [Errors of the backend](#errors-of-the-backend). |
| `upstream_timeout` | 504 | The backend did not answer within the timeout of the route: 15 seconds from the end of the request, unless a policy sets another time. |
| `upstream_unavailable` | 503 or 502 | The gateway could not connect to the backend, or the connection broke before the answer began. A failed TLS handshake counts too. `502` if the backend broke the protocol. |

[`spg-oas-validation`](/policies/spg-oas-validation/#answers-a-caller-can-get) and [`spg-wsdl-validation`](/policies/spg-wsdl-validation/#answers-a-caller-can-get) answer with codes of their own: `action_mismatch`, `attachment_invalid`, `media_type_unsupported`, `method_not_allowed`, `operation_not_found`, `request_invalid` and `request_too_complex`. Their pages say when each one comes.

A [custom policy](/docs/overview/terms/#custom-policy) can send a code of its own, with a status from 400 to 599. Its answer has the same form. [Custom policy contract](/reference/custom-policy-contract/#rejections) gives the rules for such a code.

## Headers

| Header | Answers | Value |
| --- | --- | --- |
| `www-authenticate` | `token_invalid` | `Bearer realm="gateway"` |
| `retry-after` | `rate_limited`, `policy_overloaded` | the seconds to wait |
| `deprecation`, `sunset`, `link` | every answer of an API with `lifecycle` | the end of the API, its documentation and its successor |

### WWW-Authenticate

An API with `spg-jwt` answers a request without a token like this:

```sh
curl -i https://invoices.example.com/invoices \
  -H 'x-client-id: orders-app' \
  -H 'x-client-secret: orders-secret-1'
```

```text
HTTP/1.1 401 Unauthorized
www-authenticate: Bearer realm="gateway"
content-length: 89
content-type: application/problem+json
date: Tue, 29 Dec 2026 12:37:14 GMT

{"code":"token_invalid","requestId":"0d0a8f26-3a31-4f53-b167-dd7d251c7f51","status":401}
```

Other answers with the status `401`, such as `invalid_client`, have no `www-authenticate`. Neither has a SOAP fault.

### Retry-After

Here the plan `gold` allows 2 requests per minute, and the API has `spg-contract-rate-limit`. The third request of `orders-app` within the minute gets:

```text
HTTP/1.1 429 Too Many Requests
retry-after: 29
content-length: 88
content-type: application/problem+json
date: Tue, 29 Dec 2026 12:36:36 GMT

{"code":"rate_limited","requestId":"fa13a22d-f166-4191-ac55-d7592856d69a","status":429}
```

- With `spg-contract-rate-limit`, the value is the seconds until the limit lets the client's next request pass, rounded up, at least 1.
- With `spg-rate-limit`, it is `per` divided by `requests`, rounded up, at least 1. With 2 requests per minute it is always 30.
- If no policy in front of `spg-contract-rate-limit` has identified the client, it rejects every request with `rate_limited` and without `retry-after`.

### Lifecycle headers

An API with [`lifecycle`](/reference/resources/group/#spec-apis-name-lifecycle) announces its end in the headers of its answers, those of the backend and those of the gateway alike. They appear as soon as the API has `lifecycle`, also before the first deprecated day. Here `invoices` has `deprecated: 2027-04-01`, `sunset: 2027-12-31`, `afterSunset: gone`, the successor `invoices-v2` and `docs`. After the last day, every request gets this answer, shown with the date left out:

```text
HTTP/1.1 410 Gone
deprecation: @1806537600
sunset: Sat, 01 Jan 2028 00:00:00 GMT
link: <https://developer.example.com/invoices>; rel="deprecation"; type="text/html"
link: <https://invoices-v2.example.com/>; rel="successor-version"
content-length: 86
content-type: application/problem+json
date: …

{"code":"api_sunset","requestId":"f81c148c-8872-4fbf-b7c0-aebf0c1b7e04","status":410}
```

- `deprecation` is `@` and the seconds since 1970 of midnight UTC at the start of the first deprecated day.
- `sunset` is midnight UTC after the last day, as an HTTP date. An API without `sunset` sends none.
- One `link` leads to `docs`, another to the successor. Each is there only if its field is set.
- The headers are missing on `unknown_host`. They are also missing on the answers that the gateway gives before it knows the API, such as `400` for `%2F` in the path, `431` for headers that are too large, and `gateway_overloaded`. An API that is gone also has none on `403 gateway_error` for a request to switch the protocol.
- A script in a browser reads them only if `exposeHeaders` of [`spg-cors`](/policies/spg-cors/) names them.

## Request ID

The gateway gives every request an ID of its own, also if the client sends `x-request-id`. The ID stands in `requestId`, in the [log lines](/reference/log-formats/) of the request, and in the header `x-request-id` that the backend gets. The answer to the client has no such header.

`requestId` holds another value, or is missing, in these cases:

- If the gateway refuses a request before it sets the ID, `requestId` is the `x-request-id` of the client, and missing if the client sent none. This happens with `%2F` in the path, with a request without `Host`, and with `gateway_overloaded`.
- If the gateway cannot read the request, `requestId` is always missing. This happens with HTTP/1.0, with malformed headers or headers that are too large, with `Content-Length` together with `Transfer-Encoding`, with headers that do not end within 10 seconds, and with a method that the gateway does not know.
- A malformed HTTP/2 request gets no answer, only a reset of its stream.

## gRPC

A request with the content type `application/grpc` or `application/grpc+…` gets the error in the form of gRPC. A gRPC client without credentials gets this answer. `empty-message.bin` holds the five bytes of an empty gRPC message:

```sh
curl -i --http2 https://invoices.example.com/invoices.v1.Invoices/ListInvoices \
  -H 'content-type: application/grpc' \
  -H 'te: trailers' \
  --data-binary @empty-message.bin
```

```text
HTTP/2.0 200 OK
content-length: 0
content-type: application/grpc
date: Tue, 29 Dec 2026 12:38:13 GMT
grpc-message: {"code":"invalid_client","requestId":"b8a2f046-8e3a-49fe-9312-9bb4cbf87078","status":401}%0A
grpc-status: 16
```

- The status is `200`, and the answer has no body.
- `grpc-message` holds the JSON object with the original `status`. It ends with `%0A`, an encoded line break.
- `grpc-status` follows from the original status: `16` for 401, `14` for 503, and `2` for 410.
- On a route with [`spg-soap-fault`](/policies/spg-soap-fault/), `grpc-message` holds the SOAP 1.1 fault, and `grpc-status` is `2`.
- `application/grpc-web` gets the JSON answer.
- The line of [`spg-access-log`](/policies/spg-access-log/) has the status `200` as well.

## SOAP faults

The policy `spg-soap-fault` turns every error answer of a route into a SOAP fault: those of the gateway, of the policies and of the backend. Answers with a status below 400 stay as they are. Here only the route `/soap` has the policy:

{{< example "error-responses/groups/billing/group.yaml" >}}

A SOAP 1.1 request without credentials gets this fault. `get-invoice.xml` holds a SOAP 1.1 envelope:

```sh
curl -i https://invoices.example.com/soap \
  -H 'content-type: text/xml; charset=utf-8' \
  -H 'soapaction: "getInvoice"' \
  --data-binary @get-invoice.xml
```

```text
HTTP/1.1 500 Internal Server Error
content-length: 411
content-type: text/xml; charset=utf-8
date: Tue, 29 Dec 2026 12:37:19 GMT

<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring><![CDATA[invalid_client]]></faultstring><detail><e:error xmlns:e="https://symplegate.org/error"><e:code><![CDATA[invalid_client]]></e:code><e:requestId>c0aea59b-7330-45ce-a886-ff9c59fa5b02</e:requestId><e:detail><![CDATA[]]></e:detail></e:error></detail></s:Fault></s:Body></s:Envelope>
```

A SOAP 1.2 request without credentials gets a SOAP 1.2 fault. Here `get-invoice.xml` holds a SOAP 1.2 envelope:

```sh
curl -i https://invoices.example.com/soap \
  -H 'content-type: application/soap+xml; charset=utf-8; action="getInvoice"' \
  --data-binary @get-invoice.xml
```

```text
HTTP/1.1 400 Bad Request
content-length: 451
content-type: application/soap+xml; charset=utf-8
date: Tue, 29 Dec 2026 12:37:21 GMT

<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><s:Fault><s:Code><s:Value>s:Sender</s:Value></s:Code><s:Reason><s:Text xml:lang="en"><![CDATA[invalid_client]]></s:Text></s:Reason><s:Detail><e:error xmlns:e="https://symplegate.org/error"><e:code><![CDATA[invalid_client]]></e:code><e:requestId>c153f765-9bc5-4c2e-8db9-0d7f97860a61</e:requestId><e:detail><![CDATA[]]></e:detail></e:error></s:Detail></s:Fault></s:Body></s:Envelope>
```

- **Version.** The fault is SOAP 1.2 if the content type of the request contains `application/soap+xml` in this spelling, also in an MTOM request whose `start-info` names it. Otherwise it is SOAP 1.1. The content type of the fault is `text/xml; charset=utf-8` or `application/soap+xml; charset=utf-8`.
- **Fault code and status** follow from the status of the error:

  | Status of the error | SOAP 1.1 | SOAP 1.2 |
  | --- | --- | --- |
  | below 500 | `Client`, status 500 | `Sender`, status 400 |
  | 500 and above | `Server`, status 500 | `Receiver`, status 500 |

  So a `401` or a `429` reaches a SOAP 1.1 client as `500`. Headers such as `retry-after` stay.
- **Content.** `faultstring`, in SOAP 1.2 `Reason`, holds the code. `detail`, in SOAP 1.2 `Detail`, holds the element `e:error` in the namespace `https://symplegate.org/error`, with `e:code`, `e:requestId` and `e:detail`. `e:detail` is always there, also empty. A code or a detail that a Wasm module or a service sends stands in a CDATA section. The fault is one line without an XML declaration.
- **`api_sunset` and `unknown_host`.** `410 api_sunset` becomes a fault only if `spg-soap-fault` applies to the whole API, through `policies` of the API or through a binding. A route's own policy does not count there. An error before the gateway knows the API, such as `unknown_host`, is always JSON.

### Errors of the backend

If the backend answers with a status from 400 on, `spg-soap-fault` replaces its answer by a fault with the code `upstream_error`. Here the backend answers `/soap` with `404` and an HTML page:

```sh
curl -i https://invoices.example.com/soap \
  -H 'x-client-id: orders-app' \
  -H 'x-client-secret: orders-secret-1' \
  -H 'content-type: text/xml; charset=utf-8' \
  -H 'soapaction: "getInvoice"' \
  --data-binary @get-invoice.xml
```

```text
HTTP/1.1 500 Internal Server Error
content-length: 395
content-type: text/xml; charset=utf-8
date: Tue, 29 Dec 2026 12:37:23 GMT

<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>upstream_error</faultstring><detail><e:error xmlns:e="https://symplegate.org/error"><e:code>upstream_error</e:code><e:requestId>b8b75f14-c662-4f53-bdcf-e1711eb314a8</e:requestId><e:detail>backend answered 404</e:detail></e:error></detail></s:Fault></s:Body></s:Envelope>
```

- `e:detail` names the status of the backend. The body and the headers of its answer are dropped.
- An answer with the content type `text/xml`, `application/soap+xml` or `multipart/related`, in any letter case, passes unchanged, so the faults of a SOAP backend keep their content.
- The fault does not pass the other policies of the response again: [`spg-header-mutation`](/policies/spg-header-mutation/), `spg-cors` and policies that run as a service do not change it. The lifecycle headers are added.

## Related pages

{{< next-steps "docs/guides/consumers/call-an-api" "docs/guides/operations/troubleshooting" "docs/guides/operations/logs" "docs/concepts/contracts-and-plans" "reference/log-formats" "reference/resources/group" >}}
