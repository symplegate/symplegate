---
title: "gwr explain"
description: "Show the policies of an API and where they come from."
weight: 2
---

gwr explain shows the policies of an API in an environment: per route, in the order they run, with where each one comes from and what changes on later dates. With `--binding`, it lists the APIs that a binding matches.

## Synopsis

{{< synopsis "gwr-explain" >}}

## Examples

### Show every route of an API

The API `invoices` sets a rate limit, and its route `POST /invoices` tightens it:

{{< example "gwr-explain/groups/billing/group.yaml" >}}

{{< output "gwr-explain/api" >}}

The platform binding `client-contract` adds [`gwr-client-contract`](/policies/gwr-client-contract/) and [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/) to every route. The contract of `orders-app` expires on 2027-03-31, so `changes` lists it on the day after.

### Show the route of one request

With a method and a path, gwr explain shows the route that this request takes. `POST /invoices/7` takes the route `POST /invoices`:

{{< output "gwr-explain/request" >}}

### Show the findings of an API

gwr explain lists every error that concerns the API, including errors in its contracts. It also lists the warnings of its route chains. It lists `EXEMPTION_UNUSED` only if it shows every environment of the exemption. Warnings about expiry appear only in gwr validate. Here `contract.yaml` names a plan that the API does not offer. `-f -` puts the file in the place of the contract of `orders-app`:

{{< output "gwr-explain/findings" >}}

### List the APIs that a binding matches

{{< output "gwr-explain/binding" >}}

## Inputs

gwr explain reads its inputs as [gwr validate](/reference/cli/gwr-validate/#inputs) does: `--platform`, `--source`, `-f` and `--context`. It has no scope: the arguments say what it shows. With `-f`, you see the effect of resources that are not yet among the inputs, such as a changed binding.

- `<group-path>:<api>` names the API, such as `billing:invoices`. A leading `/` is optional.
- `<method> <path>` names a request, such as `POST /invoices/7`. The method is one that a route can list. The path starts with `/`. gwr ignores `?` and what follows it. A path with `%`, `#`, `;`, a backslash, `//`, or a segment `.` or `..` is exit code 2.
- `--binding <name>` names a platform binding, `--binding <group-path>:<name>` a group binding. You give either an API or `--binding`.
- `--env` is required for an API. With `--binding` it is optional, and gwr shows every environment.
- `--now` sets the reference date, which is today in UTC by default. It does not go with `--binding`, because which APIs a binding matches does not depend on the date.

## Options

{{< options "gwr-explain" >}}

gwr shows each environment of `--env` once, sorted by name.

## Output

{{< tabs >}}

{{< tab name="Text" >}}
One section per environment, separated by an empty line. With `--slices`, one section per time slice from the reference date on. A section that equals the one before it holds only the line `unchanged`.

A section starts with `<group-path>:<api> in <env> from <date>`. For an API it has these parts:

- `labels`: the labels of the API, each with the description of its label definition.
- `bindings`: the bindings that match the API, each with its reason.
- `exemptions`: the exemptions that apply to its routes, with their expiry and reason.
- `route <route>`: one part per route, with the policies of the request and of the response. The default route comes last.
- `contracts`: the contracts of the API, with client, plan, status and expiry.
- `changes`: what changes on later dates, and why. With `--slices` this part is missing.

With `<method> <path>`, a section holds only the chosen route and `changes`. If an error keeps gwr from resolving the API in an environment, such as a `SCHEMA` error in its `group.<env>.yaml`, the section holds only `not resolved, see findings` below its first line.

A line of a route shows the phase, the policy and, behind `←`, the policy entries that it comes from, from the highest level to the lowest:

| Behind `←` | The entry stands in |
| --- | --- |
| `platform binding <name>` | a platform binding |
| `group binding <group-path>:<name>` | a group binding |
| `api` | the policies of the API |
| `route` | the policies of the route |
| `exemption <name>, replaces <id> (until <date>)` | an exemption that puts this policy in the place of another one |

A policy appears as `<name>@<version>`. A policy whose id differs from the name of its definition appears under its id. Its line ends with `(<definition>@<version>)`. Notes follow, each after `;`:

- `<setting> narrowed from <entry>`: a lower level tightened this setting. `changed from` means that it replaced the setting. `<entry>` is the entry that set the setting first. It does not also stand behind `←`.
- `<setting> from <field> (<file>:<line>)`: the setting takes the path in this field of the API, such as `api.openapi`, through `x-from`.
- `placed by platform binding <name>`: the `place` of a binding moved the policy to this phase.
- `allowed by exemption <name> (until <date>)`: a binding forbids the policy, and an exemption allows it.

Below a route, `dropped <id> ← route` names a policy that the route drops. `skipped <id> ← exemption <name> (until <date>)` names one that an exemption removes.

The text shows no values of settings. The JSON shows them. If gwr explain lists findings, they follow the last section after an empty line, under `findings`, in the form of gwr validate.

With `--binding`, the first line names the binding and its reason. Then each environment has a line with the number of APIs, followed by the APIs.
{{< /tab >}}

{{< tab name="JSON" >}}
One object. `models` holds a model of the API per environment, for the time slice that starts at the reference date, or with `--slices` for every slice from then on. `findings` holds the findings in the form of gwr validate.

{{< output "gwr-explain/json" >}}

- `from` and `until` bound the time slice. The last slice has no `until`.
- `instances` holds the policies of the route, sorted by id. `request` and `response` hold their ids in the order they run.
- `sources` lists the entries that an instance is built from, from the highest level to the lowest, each with its level, resource, file and line.
- `configSources` gives, for each setting, the index in `sources` of the entry that set it, the field of the API for a value from `x-from`, such as `api.openapi`, or `default` for a default of the definition. `apiFields` then gives the file and line of that field.
- A secret appears only as its path in the secret store, `{ "credential": "<path>" }`.

With `--binding`, the object holds the number of APIs and the APIs per environment:

{{< output "gwr-explain/binding-json" >}}
{{< /tab >}}

{{< /tabs >}}

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | no finding that gwr explain lists is an error |
| 1 | at least one of them is an error; gwr still prints the routes, as far as it can resolve them |
| 2 | gwr could not run: an unknown option or value, no `--env` for an API, an input that it cannot read, or an unknown API, binding or environment |

With exit code 2, gwr writes one line to standard error and nothing to standard output:

{{< output "gwr-explain/unknown-api" >}}

## See also

{{< next-steps "docs/guides/api-teams/explain-policies" "docs/concepts/policy-enforcement" "reference/cli/gwr-validate" >}}
