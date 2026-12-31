---
title: "Group"
description: "Everything a group owns: its clients, and its APIs with their plans, policies and routes."
weight: 1
---

A `Group` holds everything that one group of your organization owns: the clients it calls APIs with, and the APIs it offers, with their plans, policies and routes. Every group has one, even a group that only holds others, such as `sales` above `sales/orders`. [Groups, APIs and clients](/docs/concepts/groups-apis-clients/) explains how groups divide a configuration.

| Property | Value |
| --- | --- |
| `apiVersion` | `gatewright.org/v1alpha1` |
| `kind` | `Group` |
| Identity | `metadata.name`, the group path, such as `sales/orders` |
| Input | `--source` or `--platform`; in the arrangement of these pages `groups/<group-path>/group.yaml` |
| Schema | [group.json](/schemas/v1alpha1/group.json) |

## Example

The group `billing` has one client and the API `invoices`. The API offers two plans. It lets 500 requests per second through, but only 50 to `POST /invoices`:

{{< example "resource-group/groups/billing/group.yaml" >}}

## Fields

{{% fields "group" %}}

## Findings

gwr validate reports these codes for a group. Any resource can also get `SCHEMA` when it breaks the JSON Schema of its kind. Any file can also get `LOAD_YAML`. The entries under `policyBindings` and `exemptions` get the codes of [PolicyBinding](/reference/resources/policy-binding/#findings) and [Exemption](/reference/resources/exemption/#findings).

### The group

| Code | Severity | Meaning |
| --- | --- | --- |
| `LOAD_NAME` | error | The group path, or a key of `clients`, `apis`, `plans`, `policies`, `policyBindings` or `exemptions`, is not a valid name. |
| `LOAD_DUPLICATE` | error | Another group has the same path. |
| `SOURCE_GROUP` | error | A bound source holds the group, but the group is neither the group of the source nor below it. |
| `GROUP_OWNER` | error | `owner` is not a single e-mail address, or a top-level group has none. |
| `GROUP_MISSING` | error | The group directly above has no `Group` among the inputs. |
| `GROUP_SEGMENT` | error | A segment of the group path contains `--`. |
| `GROUP_DEPTH` | error | The group path has more than four segments. |

### Clients and APIs

| Code | Severity | Meaning |
| --- | --- | --- |
| `CLIENT_ID_DUPLICATE` | error | Another client, in any group, has the same client ID. |
| `CLIENT_CREDENTIAL_VERSION` | error | `credential.version` is below 1, or is set for an environment whose secret store is not `vault`. |
| `API_HOST_DUPLICATE` | error | Another API, in any group, has the same host. |
| `API_ROUTE_DUPLICATE` | error | Two routes of the API have the same `path` and a method in common. A route without `methods` has every method. |
| `API_ROUTE_PATH` | error | The `path` of a route other than `/` ends with `/`, holds `//` or a segment `.` or `..`, or holds a character such as `%`, `*` or `{`. Between its slashes, a path holds only letters, digits and `- . _ ~`. |
| `API_UPSTREAM_TLS` | error | `upstreamTls` stands next to an `http` upstream, `clientCertificate.version` is below 1 or set for a secret store other than `vault`, or the file in `ca` is no file of CA certificates. |
| `LABEL_VALUE` | error | A label has a value that its label definition does not list. |
| `LABEL_RESERVED` | error | A label key starts with `gatewright.org/`, which belongs to the built-in labels. |
| `LABEL_MISSING` | error | The API lacks a label that a label definition requires. |
| `PLAN_RATE_LIMIT` | error | The `rateLimit` of a plan breaks the settings of the [`gwr-rate-limit`](/policies/gwr-rate-limit/) definition with the highest version. |
| `PLAN_NO_DEFINITION` | error | The API has plans, but no `gwr-rate-limit` definition exists. |
| `POLICY_FILE_NOT_FOUND` | error | `openapi`, `wsdl` or `upstreamTls.ca` names no file that exists. |
| `FILE_LOCATION` | error | Such a path starts with `/`, holds `://` or a backslash, leads out of the input of the group, or goes through a symbolic link or a name that starts with `.`. |
| `SCOPE_UNCHECKED` | info | With `--context platform`, gwr cannot compare a host or a client ID with the groups it has not loaded. |

### Policy entries

These codes apply to every policy entry of the group: under `policies` of an API or a route, in a named policy under `policies`, and under `require` of a group binding.

| Code | Severity | Meaning |
| --- | --- | --- |
| `POLICY_ENTRY_FORM` | error | The entry has none or more than one of `ref`, `policy` and `category`, `category` without `oneOf`, or a field that its form does not take, such as `config` next to `policy`. |
| `POLICY_CONFIG` | error | `config` breaks the `configSchema` of the definition. Required settings may be missing in one entry. |
| `POLICY_CREDENTIAL_LITERAL` | error | A setting for a secret holds a value instead of `{ credential: <path> }`. |
| `POLICY_FILE_NOT_FOUND` | error | A setting that takes a file names no file that exists. |
| `FILE_LOCATION` | error | Such a path starts with `/`, holds `://` or a backslash, leads out of its input, or goes through a symbolic link or a name that starts with `.`. |
| `POLICY_DIRECTION` | error | An item of `directions` is no direction of the definition or the named policy. |
| `POLICY_PHASE_OUTSIDE_BINDING` | error | `phase` or `place` stands outside a platform binding. |
| `POLICY_DUPLICATE_IN_CHAIN` | warning | One list names the same definition twice without `id`, or two entries of one list have the same `id`. |
| `POLICY_NAME_RESERVED` | error | A named policy or the `id` of an entry starts with `gwr-`. |
| `REF_NOT_FOUND` | error | The definition or named policy that the entry names does not exist. |
| `REF_VERSION` | error | The definition exists, but no version matches, such as `gwr-rate-limit@2`. |
| `REF_FORM` | error | The reference has no version: an entry names a definition as `<name>@<major>` or `<name>@<major>.<minor>.<patch>`. |
| `REF_CROSS_GROUP` | error | The reference has the form `<group-path>:<name>`, which only contracts and exemptions may use. |

### Chains

gwr resolves the chain of every route in every environment, from the reference date on. A finding of a chain names the route, such as `on billing:invoices POST /invoices`, and its environments, such as `(in prod, test)`. A finding that starts at a later date says from when, such as `from 2027-04-01`.

| Code | Severity | Meaning |
| --- | --- | --- |
| `RESOLVE_LOCKED` | error | An entry changes a setting that a higher level set and that the definition locks. |
| `RESOLVE_LOOSENED` | error | An entry loosens a setting that a higher level set, such as a higher rate limit. |
| `RESOLVE_CONFLICT` | error | Two entries of one level set one setting to values that gwr cannot merge, such as two values of a setting without `x-merge`. |
| `RESOLVE_CONFIG` | error | The merged settings of a policy break its `configSchema`, such as a required setting that no level sets. |
| `RESOLVE_VERSION_CONFLICT` | error | The entries of one policy resolve to different versions of its definition. |
| `RESOLVE_AMBIGUOUS` | error | An entry could tighten two instances of its definition, or two instances of a chain have the same id. An `id` solves it. |
| `RESOLVE_FORBIDDEN` | error | A binding forbids a policy that the API or a route adds. |
| `RESOLVE_ALLOW_EXPIRED` | warning | An exemption that allowed a forbidden policy has expired, and gwr leaves the entry out. |
| `RESOLVE_REQUIREMENT_UNMET` | error | A route has none of the policies that a binding requires for a category. |
| `RESOLVE_DEPENDENCY` | error | A policy requires a fact that no earlier policy of the chain provides. |
| `RESOLVE_CONTRACTS_UNENFORCED` | warning | The API has plans, but a route has no policy that provides `client-identity`, so contracts grant nothing and plans limit nothing. |
| `RESOLVE_PLANS_UNENFORCED` | warning | The API has plans and a policy that identifies the client, but on a route no policy applies the limits of the plans. |
| `RESOLVE_DROP_REQUIRED` | error | A route drops a policy that a binding requires. That takes an exemption. |
| `RESOLVE_DROP_UNKNOWN` | error | A route drops an id that neither the API nor a binding has. |
| `RENDER_ORDER` | error | Two policies of a route need an order on the request and the response that the gateway cannot give them, or a policy that must run in both directions runs in one. |
| `RENDER_CONFLICT` | error | Two policies of a route set the same setting of the whole route, such as its timeout. |
| `RENDER_SERVICE_ADDRESS` | error | A route uses a policy whose service has no `local` block, and gwr knows no address for the service. |

## Related kinds

{{< next-steps "reference/resources/group-override" "reference/resources/contract" "reference/resources/policy" "reference/resources/policy-binding" "reference/resources/exemption" "reference/resources/label-definition" >}}
