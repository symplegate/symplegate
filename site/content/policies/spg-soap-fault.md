---
title: "spg-soap-fault"
description: "Turns every error response into a valid SOAP fault."
weight: 12
---

{{< policy-badges "spg-soap-fault" >}}

`spg-soap-fault` turns every error answer of a route into a SOAP fault: the answers of the gateway, of the policies and of the backend. Without it, the gateway answers errors in JSON, which a SOAP client cannot read. The errors of the backend pass unchanged.

{{< policy-summary "spg-soap-fault" >}}

## Example

The API `invoices` lists the policy for all its routes. Only `GET /invoices` answers in JSON, so it drops the policy. The label `protocol: soap` matters [further down](#how-settings-of-several-levels-merge):

{{< example "policy-spg-soap-fault/groups/billing/group.yaml" >}}

A SOAP request such as `POST /soap` takes the default route, which runs the policy on the response:

{{< output "policy-spg-soap-fault/explain" >}}

On `GET /invoices`, spg explain shows the drop:

{{< output "policy-spg-soap-fault/explain-invoices" >}}

## Settings

{{% settings "spg-soap-fault" %}}

## Behaviour

- **Version.** The fault is SOAP 1.2 if the content type of the request contains `application/soap+xml` in this spelling, also in an MTOM request whose `start-info` names it. Otherwise it is SOAP 1.1. The content type of the fault is `text/xml; charset=utf-8` or `application/soap+xml; charset=utf-8`.
- **Errors of the gateway.** Every error that the gateway or a policy sends on the route becomes a fault, wherever that policy stands in the chain. The fault keeps the code of the error. Headers such as `retry-after` stay. A fault has no `www-authenticate`, because its status is never `401`.
- **Errors of the backend.** An answer of the backend with a status from 400 on becomes a fault with the code `upstream_error`. The gateway drops its body and its headers. The element `e:detail` of the fault names the status, such as `backend answered 404`.
- **SOAP stays.** An answer of the backend with the content type `text/xml`, `application/soap+xml` or `multipart/related`, in any letter case, passes unchanged. So the faults of a SOAP backend keep their content. XML that is no SOAP passes too if it comes as `text/xml`.
- **Other policies.** A fault that replaces an error of the backend passes no other policy of the response: [`spg-header-mutation`](/policies/spg-header-mutation/), [`spg-cors`](/policies/spg-cors/) and policies that run as a [service](/docs/guides/custom-policies/choose/#service) do not change it. The [lifecycle headers](/reference/error-responses/#lifecycle-headers) are added.
- **Answers below 400** stay as they are.
- **`api_sunset`.** `410 api_sunset` becomes a fault only if the policy applies to the whole API, through `policies` of the API or through a binding. A route's own entry does not count. The fault then comes on every path, also on a route that drops the policy.
- **Before the API is known.** An error that the gateway sends before it knows the API, such as `unknown_host`, stays JSON.
- **gRPC.** A gRPC client gets the SOAP 1.1 fault in the header `grpc-message`, with `grpc-status` `2`.
- **Access log.** The line of [`spg-access-log`](/policies/spg-access-log/) has the status that the client got. `details` names the cause, such as `upstream_error_4xx` or `upstream_error_5xx` for an error of the backend.
- The request reaches the backend unchanged. The policy runs only on the response.

## Answers a caller can get

| Status | Code | When |
| --- | --- | --- |
| `500` | `upstream_error` | SOAP 1.1: the backend answered with a status from 400 on. |
| `400` | `upstream_error` | SOAP 1.2: the backend answered with a status from 400 to 499. |
| `500` | `upstream_error` | SOAP 1.2: the backend answered with a status from 500 on. |

Every other error keeps its code. Its fault code and status follow from the status of the error:

| Status of the error | SOAP 1.1 | SOAP 1.2 |
| --- | --- | --- |
| below 500 | `Client`, status 500 | `Sender`, status 400 |
| 500 and above | `Server`, status 500 | `Receiver`, status 500 |

So a `401` or a `429` reaches a SOAP 1.1 client as `500`. [Gateway error responses](/reference/error-responses/#soap-faults) shows the form of the fault.

## How settings of several levels merge

`spg-soap-fault` has no settings, so no `x-merge` applies. Its entries without `id` form one instance across all levels, and listing the policy again changes nothing. A route can drop the policy of its API, as `GET /invoices` does. It cannot drop the policy if a binding requires it. With a platform binding that requires the policy for every API with the label `protocol: soap`, the drop fails:

{{< change "policy-spg-soap-fault/validate-required/platform/policy-bindings/soap-faults.yaml" >}}

{{< output "policy-spg-soap-fault/validate-required" >}}

Leaving out a required policy takes an [exemption](/docs/guides/platform/exemptions/). A second instance, with an `id` of its own, is [`RENDER_CONFLICT`](/reference/findings/#RENDER_CONFLICT), because both set the form of the errors.

## Versions

{{< versions "spg-soap-fault" >}}
