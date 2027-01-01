---
title: "Call an API through the gateway"
description: "Send credentials and understand the answers of the gateway."
weight: 3
---

Send the client ID and the secret of your client with every request. The gateway checks them and your contract, then passes the request to the backend of the API or answers with a code that says what is wrong.

## What you need

- Your client, registered in your group. Here it is `sales/orders:orders-app`, with the client ID `orders-app`. See [Register a client](/docs/guides/consumers/register-a-client/).
- The secret of your client. The secret store holds only its [hash](/docs/concepts/credentials/#what-the-store-holds).
- A contract of your client for the API. Here it is `billing:invoices` with the plan `gold`. See [Request access to an API](/docs/guides/consumers/request-access/).
- The host of the API, here `invoices.example.com`. It stands under `host` of the API, in the `group.yaml` of its group.
- spg on your machine. See [Install spg](/docs/get-started/install/).

## Steps

{{% steps %}}

### Check your contract

Run spg explain from the root of the configuration repository, for the environment that you call:

{{< output "call-an-api/explain" >}}

`--now` sets the [reference date](/docs/overview/terms/#reference-date). Without it, spg takes today.

- Under `contracts`, your client must have the status `active`.
- [`spg-client-contract`](/policies/spg-client-contract/) checks the client ID and the secret.
- [`spg-contract-rate-limit`](/policies/spg-contract-rate-limit/) limits your client to the rate limit of its plan. `overrides` in the contract can change it.

### Send the client ID and the secret

Send them in the headers `x-client-id` and `x-client-secret`:

```sh
curl -i https://invoices.example.com/invoices \
  -H 'x-client-id: orders-app' \
  -H 'x-client-secret: orders-secret-1'
```

The gateway removes `x-client-secret` before it passes the request on. The backend gets `x-client-id`. A header `authorization` stays as you sent it, because it may be meant for the backend.

Or send them with HTTP Basic, the client ID as the user and the secret as the password:

```sh
curl -i https://invoices.example.com/invoices -u 'orders-app:orders-secret-1'
```

The gateway then removes `authorization`, and the backend gets neither that header nor `x-client-id`.

Use one of the two ways. The gateway reads HTTP Basic only if the request has neither header. Send each header once. If the API team has set another header with the setting `idHeader` of `spg-client-contract`, send the client ID in that header.

### Read the answer

The body of an answer from the backend passes unchanged, also for an error, unless the route has [`spg-soap-fault`](/policies/spg-soap-fault/). When the gateway answers itself, the body has the type `application/problem+json`. A request without a client ID and secret gets this answer:

```text
HTTP/1.1 401 Unauthorized
content-length: 90
content-type: application/problem+json
date: Tue, 29 Dec 2026 12:36:24 GMT

{"code":"invalid_client","requestId":"024b48af-e4c9-46bf-9a99-b3be75965188","status":401}
```

`status` repeats the status of the answer. `code` says what is wrong. `requestId` names the request in the logs of the gateway. These codes concern your client:

| Code | Status | Cause | What to do |
| --- | --- | --- | --- |
| [`invalid_client`](/reference/error-responses/#codes) | 401 | The client ID or the secret is missing or came twice, or the secret is wrong. The secret store may also lack the hash of your client. | Check the secret. If it is right, ask the people who run the secret store for the hash of your client. A new secret takes a while to reach every pod. See [Rotate a client secret](/docs/guides/consumers/rotate-credentials/#wait-until-every-pod-has-the-value). |
| [`no_contract`](/reference/error-responses/#codes) | 403 | No contract gives this client ID access to the API in this environment, for example because it has expired or the ID is misspelt. Letter case counts. | Check the client ID and the output of spg explain. Without a contract, [request access](/docs/guides/consumers/request-access/). With one, the change may not have reached the gateway yet. |
| [`contract_suspended`](/reference/error-responses/#codes) | 403 | The API team has suspended your contract. | Ask the API team. The reason stands in the contract, not in the answer. |
| [`rate_limited`](/reference/error-responses/#codes) | 429 | Your client has used up its [rate limit](/docs/guides/api-teams/plans-and-rate-limits/), or all clients together that of the API or the route. | Wait as many seconds as the header [`retry-after`](/reference/error-responses/#retry-after) says, then send the request again. The gateway sends no `x-ratelimit-*` headers. |
| [`unknown_host`](/reference/error-responses/#codes) | 404 | No API of this gateway has the host of the request. | Check the host in the URL. |

The gateway looks up the client ID first, so an ID without a contract gets `403 no_contract` with any secret. It checks the secret before the state of the contract. Only a client with the right secret learns that its contract is suspended.

On a route with `spg-soap-fault`, every error comes as a [SOAP fault](/reference/error-responses/#soap-faults), also one of the backend. A [gRPC client](/reference/error-responses/#grpc) gets the body of the gateway's answer in the header `grpc-message`. [Gateway error responses](/reference/error-responses/) lists every code.

### Ask the API team with the request ID

Give the API team the `requestId` of the answer. In the logs of the gateway, it leads to the lines of your request. They hold the reason that the answer leaves out, such as `wrong secret` or `no client ID or no secret`. [Read the logs](/docs/guides/operations/logs/) shows how to find them.

The gateway adds no request ID to an answer of the backend. The backend gets it in the header `x-request-id`. To name such a request, send an ID of your own in the header `x-correlation-id`, with up to 128 characters from `A-Z`, `a-z`, `0-9`, `.`, `_`, `:` and `-`. The backend gets this header too. If the gateway logs at the level `info`, the default, the [line](/reference/log-formats/#lines-of-policies) of `spg-client-contract` holds the ID as `correlationId`.

{{% /steps %}}

## Check that it works

Send the request of the second step. The answer comes from the backend, here with the invoices:

```text
HTTP/1.1 200 OK
content-type: application/json
date: Tue, 29 Dec 2026 12:36:20 GMT
content-length: 66

{"invoices":[{"id":"INV-1001","total":"120.00","currency":"EUR"}]}
```

HTTP Basic gets the same answer.

## Related pages

{{< next-steps "docs/guides/consumers/rotate-credentials" "reference/error-responses" "docs/concepts/contracts-and-plans" "docs/concepts/credentials" >}}
