---
title: "Groups, APIs and clients"
description: "How a configuration is divided among teams and how its parts refer to each other."
weight: 2
---

A group is a part of your organization that owns clients and APIs, such as `billing` or `sales/orders`. Groups nest. Across groups, only a contract connects a client with an API.

## A group holds what its team owns

One resource of the kind `Group` holds everything a group owns. These pages call it `group.yaml`, whatever its file is called.

{{< example "groups-apis-clients/groups/billing/group.yaml" >}}

- `owner` is the e-mail address of the team: the contact for every client and API of the group.
- `clients` lists the applications of the group that call APIs.
- `apis` lists the APIs that the group offers.
- `policies`, `policyBindings` and `exemptions` are optional. They hold named policies, bindings and exemptions for the APIs of the group and of the groups below it. [Policies](/docs/concepts/policies/#how-an-api-uses-a-policy) explains named policies, [How policies are enforced](/docs/concepts/policy-enforcement/) bindings and exemptions.

A client or an API belongs to exactly one group: the one whose `group.yaml` lists it. With two owners, it would be unclear whose rules apply and who approves a change.

## Groups nest

The name of a group is its group path: the names of the groups above it and its own, separated by `/`. `sales/orders` lies below `sales`. The tree comes from these names, not from directories.

{{< example "groups-apis-clients/groups/sales/group.yaml" >}}

{{< example "groups-apis-clients/groups/sales/orders/group.yaml" >}}

```mermaid
flowchart TD
    platform["platform"]
    sales["sales<br/>owner team-sales@example.com"]
    orders["sales/orders<br/>client orders-app"]
    billing["billing<br/>owner team-billing@example.com<br/>API invoices"]
    platform --> sales
    platform --> billing
    sales --> orders
    orders -. contract .-> billing
```

*The owner, the bindings and the named policies pass down the tree. A contract connects a client with an API across it.*

- Every group has a `group.yaml`, also one that only structures, such as `sales`.
- A group path has at most four segments. No segment contains `--`.
- A top-level group must set `owner`. A group below inherits the owner unless it sets its own. So the owner of `sales/orders` is `team-sales@example.com`.
- A group inherits the bindings and the named policies of the groups above it. The team of `sales` can thus set rules for every API of `sales/orders`.

Because a group inherits from the groups above it, spg needs them to check it. Without `groups/sales/` among the inputs, spg cannot check `sales/orders`:

{{< output "groups-apis-clients/validate-without-sales" >}}

To check only some groups, keep every input and select the groups with the option `--group` of [spg validate](/reference/cli/spg-validate/).

## Clients

A client is an application that calls APIs through the gateway, such as `orders-app` of `sales/orders`. It is an entry under `clients`, and `{}` is enough.

- Its client ID is the ID that it sends to the gateway. It defaults to the name of the client. `clientId` sets another one.
- A client ID is unique across all groups (`CLIENT_ID_DUPLICATE`), so the gateway tells every client apart.

A contract gives a client access to an API. [Register a client](/docs/guides/consumers/register-a-client/) shows how to add one.

## APIs

An API is an entry under `apis`, such as `invoices` of `billing` above. Its name is unique within its group.

| Field | Holds |
| --- | --- |
| `host` | the DNS name under which clients reach the API; no two APIs share one (`API_HOST_DUPLICATE`) |
| `upstream` | the URL of the backend that receives the requests |
| `description` | one or two sentences about the API |
| `plans` | the service levels that a client can choose; see [Contracts and plans](/docs/concepts/contracts-and-plans/) |
| `policies` | the policies for every route of the API; see [Policies](/docs/concepts/policies/) |
| `routes` | parts of the API with policies of their own; see [Define routes](/docs/guides/api-teams/routes/) |
| `labels` | keys and values by which bindings select APIs; see [Restrict labels](/docs/guides/platform/labels/) |

`host` and `upstream` are required. [Group](/reference/resources/group/) lists every field. [Publish an API](/docs/guides/api-teams/publish-an-api/) shows how to add one.

A route takes the requests to a path and below it, optionally only those with some methods. The route above takes `GET` and `POST` requests to `/invoices`. A route runs the policies of the bindings and of its API, and its own. A request that matches no route takes the default route, which has no policies of its own.

The version of an API is part of its name. An incompatible version is an API of its own, such as `invoices-v2`.

## References

Resources name each other by name:

- Within a group, the name is enough, such as `policy: audit-log` for a named policy.
- A platform resource needs no prefix, such as `ref: spg-rate-limit@1` for a policy definition.
- Across groups, the form is `<group-path>:<name>`, such as `sales/orders:orders-app`. The `:` marks where the group path ends, because the path itself contains `/`.

Only a contract and the scope of an exemption may use this form. In a policy entry, spg reports it as `REF_CROSS_GROUP`. The contract of this configuration names the client of `sales/orders` and the API of `billing`:

{{< example "groups-apis-clients/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

Access always goes through a contract that names the client and the API. A binding selects APIs by their labels, but it never grants access.

## Related pages

{{< next-steps "docs/concepts/contracts-and-plans" "docs/guides/consumers/register-a-client" "reference/resources/group" >}}
