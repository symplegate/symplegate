---
title: "spg-header-mutation"
description: "Sets, changes and removes headers."
weight: 10
---

{{< policy-badges "spg-header-mutation" >}}

`spg-header-mutation` removes, sets and appends headers of requests and responses. The backend gets the changed request, and the client gets the changed answer of the backend. Use it to strip internal headers, or to add headers that the backend or the client needs.

{{< policy-summary "spg-header-mutation" >}}

## Example

A platform binding removes the header `x-debug` from every request and `x-powered-by` from every response:

{{< example "policy-spg-header-mutation/platform/policy-bindings/internal-headers.yaml" >}}

The API `invoices` sets `cache-control: no-store` on its responses. A second entry removes `cookie` from its requests. That entry has an `id` of its own and runs only on the request:

{{< example "policy-spg-header-mutation/groups/billing/group.yaml" >}}

spg explain shows two instances. The entry of the binding and the first entry of the API form one instance, and `no-cookies` is the other:

{{< output "policy-spg-header-mutation/explain" >}}

## Settings

{{% settings "spg-header-mutation" %}}

A name has at most 256 characters. A value has 1 to 8192 printable ASCII characters, without a blank at its start or end. The gateway sends it as you write it, also with `%`.

Some names are not allowed, because a change would break the message or bypass the gateway:

- in both directions: names that start with `:`, `host`, `connection`, `content-length`, `keep-alive`, `proxy-connection`, `te`, `trailer`, `transfer-encoding` and `upgrade`;
- in `request`: `x-forwarded-host` and `x-request-id`;
- in `set` and `append` of `request`: every name that starts with `x-envoy-`.

spg validate reports such a name, and one in upper case, as `RESOLVE_CONFIG`.

## Behaviour

- On the request, the policy runs in the last phase before the backend. The policies of earlier phases, such as [`spg-jwt`](/policies/spg-jwt/), see the headers before the change. [`spg-access-log`](/policies/spg-access-log/) logs the headers after the change, as [Log formats](/reference/log-formats/#access-line) explains.
- An instance runs in the directions of all its entries together. `no-cookies` has one entry, with `directions: [request]`, so it runs only on the request.
- An instance that runs in one direction only ignores its settings for the other direction. spg reports nothing about them.
- On a route with [`spg-cors`](/policies/spg-cors/), the gateway adds `vary: origin` to the answers. `set` or `remove` of `vary` in `response` replaces this value too. `append` keeps it.
- The policy does not change the [SOAP fault](/reference/error-responses/#errors-of-the-backend) that [`spg-soap-fault`](/policies/spg-soap-fault/) puts in place of an error of the backend.

## Answers a caller can get

`spg-header-mutation` rejects no request and sends no answer of its own.

[Gateway error responses](/reference/error-responses/) shows the answers of the other policies.

## How settings of several levels merge

`request` and `response` merge field by field. `remove` has no `x-merge`, so the first level that sets it decides the list. `set` and `append` take new names from every level, but no level can change the value of a name that a higher level sets.

In the example, the API adds `cache-control` to the instance of the binding. It cannot remove more headers in that instance. If its entry adds `cookie` to the `remove` of the binding, spg validate reports it:

{{< change "policy-spg-header-mutation/validate-locked/groups/billing/group.yaml" >}}

{{< output "policy-spg-header-mutation/validate-locked" >}}

An entry with an `id` forms an [instance of its own](/docs/concepts/policies/#how-an-api-uses-a-policy), as `no-cookies` does. It runs next to the instance of the binding and leaves its settings as they are.

The `remove` of a binding does not stop a lower level from setting the same header in the instance of the binding, because the gateway removes first. A binding that must keep a header out of the answers requires a [named policy](/docs/overview/terms/#named-policy) instead. No lower level can change it, and on the response it runs after the instances of the lower levels. On the request it runs before them, so they can still set the header.

## Versions

{{< versions "spg-header-mutation" >}}
