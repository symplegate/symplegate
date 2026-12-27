---
title: "Validate your first configuration"
description: "Write one environment and one API, check them with gwr validate and read the result of gwr explain."
weight: 2
---

In this tutorial you describe the API `invoices` of the group `billing` for the environment `test`, check it with gwr validate and fix a mistake that gwr finds. Then gwr explain shows you which policy runs for the API. You need a text editor and gwr; [Install gwr](/docs/get-started/install/) shows how to get it.

{{% steps %}}

### Make a directory

Create a directory for your configuration, and run every command of this tutorial in it:

```sh
mkdir first-configuration
cd first-configuration
mkdir -p platform/environments platform/policy-definitions/gwr-client-contract groups/billing
```

The files of the platform go below `platform/`, those of the groups below `groups/`. gwr learns what a file holds from its content, not from its name or place; these are the names that all pages use.

### Describe an environment

An environment is a stage in which APIs run, such as `test` or `prod`. Write the environment `test` into `platform/environments/test.yaml`:

{{< example "first-configuration/platform/environments/test.yaml" >}}

Each of your files holds one resource: `apiVersion`, `kind`, a name under `metadata` and the content under `spec`. An environment names its secret store, where the gateway finds secrets such as those of clients. gwr never connects to it.

### Add a policy definition

A policy is a step that the gateway carries out for the requests of an API. Your API uses the policy `gwr-client-contract`, which identifies the calling client and checks its contract. gwr needs the definition of the policy: what it is for, where it runs and which settings it takes. In your organization the platform team writes the definitions; here you write this one, into `platform/policy-definitions/gwr-client-contract/1.3.0.yaml`:

{{< example "first-configuration/platform/policy-definitions/gwr-client-contract/1.3.0.yaml" >}}

`interface` tells teams what the policy does: it runs on the request, in the phase `auth`, and takes no settings. `implementation` names the Wasm module that carries it out. With `needs`, the module receives the contracts of the API and the hashes of the clients' secrets.

### Describe a group and its API

A group is a part of your organization that owns APIs and clients. Write the group `billing` with its API `invoices` into `groups/billing/group.yaml`:

{{< example "first-configuration/groups/billing/group.yaml" >}}

`owner` is the e-mail address of the team that owns the group. Callers reach the API at `host`, and the gateway passes their requests to the backend in `upstream`. Under `policies` the API uses `gwr-client-contract@1`, the highest version 1.x of the definition.

### Validate the configuration

{{< output "first-configuration/validate" >}}

`--platform` names the directory of the platform, `--source` the directory of the groups. gwr reads every YAML file below them, checks the resources and finds no problem in your three files. It ends with exit code 0. [Configuration and inputs](/docs/concepts/configuration/) explains how gwr finds the files.

### Make a mistake on purpose

In `groups/billing/group.yaml`, write the host as a URL: `host: https://invoices.example.com`. Run gwr validate again:

{{< output "first-configuration-mistake/validate" >}}

Each finding is one line: the file, the line and the column, the severity, the code and a message. The code `SCHEMA` says that the resource does not match the schema of its kind. The message names the field and what it must be: a lower-case DNS name without port. `https://` does not belong in it. Because the finding is an error, gwr ends with exit code 1. It reports every finding in one run, so you can fix them all at once.

### Fix the mistake

Write the host as before, `host: invoices.example.com`, and run gwr validate once more:

{{< output "first-configuration/validate" >}}

[Fix validation findings](/docs/guides/api-teams/fix-findings/) shows how to read and fix other findings.

### See which policies apply

gwr explain shows the policies of one API in one environment and where each one comes from. You name the API as `<group-path>:<api>` and the environment with `--env`:

{{< output "first-configuration/explain" >}}

The first line names the API, the environment and the date from which the result holds, the [reference date](/docs/overview/terms/#reference-date). `--now` sets it; without it, gwr takes today. Below it:

- `labels` shows the labels of the API: here only the three that gwr gives every API. Bindings select APIs by their labels.
- `bindings` are the rules that require or forbid policies for this API; `exemptions` let it deviate from them. There are none yet.
- `route default` is the route that every request takes, because the API has no routes of its own. On the request it runs one policy: `gwr-client-contract` in version 1.3.0, in the phase `auth`. `← api` says that the API itself added it.
- `contracts` lists the clients that have a contract for the API. There are none yet, so no client has access.
- `changes` lists what changes on a later date, such as when a contract expires.

{{% /steps %}}

## Next steps

{{< next-steps "docs/concepts/groups-apis-clients" "docs/concepts/policies" "docs/concepts/contracts-and-plans" >}}
