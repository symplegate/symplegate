---
title: "Publish an API"
description: "Add an API to your group and bring it to the gateway."
weight: 1
---

Add the API `invoices` to the group `billing`, try it in `test`, then bring it to `prod`. When you are done, the gateway serves `invoices.example.com`, and a client with a contract reaches your backend through it.

## What you need

- Your group in the configuration repository, here `billing` with its `group.yaml`. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/).
- The label that the gateways of your platform select, here `exposure`. Your platform team knows it. See [Define gateways](/docs/guides/platform/gateways/).
- gwr on your machine. See [Install gwr](/docs/get-started/install/).

## Steps

{{% steps %}}

### Add the entry

Write the name of the API under `apis` in your `group.yaml`. Start with an empty entry:

{{< change "publish-an-api/validate-empty/groups/billing/group.yaml" >}}

The name is unique within the group. Other resources name the API `billing:invoices`. gwr validate says what the entry still needs:

{{< output "publish-an-api/validate-empty" >}}

### Name the host and the backend

Fill in the entry:

{{< example "publish-an-api/groups/billing/group.yaml" >}}

- `host` is the DNS name under which clients reach the API, in lower case and without a port. No two APIs share a host, in any group. gwr reports a second one as [`API_HOST_DUPLICATE`](/reference/findings/#API_HOST_DUPLICATE).
- `upstream` is the URL of your backend, with `http` or `https`. Its path goes in front of the path of each request: `/api/v1` turns `/invoices/7` into `/api/v1/invoices/7`.
- `description` says in one or two sentences what the API does.

The backend gets the host of `upstream` in the header `Host`, and the host that the client sent in `x-forwarded-host`. If your backend needs the client's host in `Host`, add `hostHeader: preserve`. [How a request passes the gateway](/docs/concepts/request-flow/#to-the-backend) says what else the backend gets.

### Choose the gateway

A gateway serves the APIs whose labels its selector matches. Here the gateway `main` selects `exposure: In [partner, external]`, so `exposure: partner` brings `invoices` to it. If the gateway also lists groups, yours or a group above it must be among them, or gwr reports [`GATEWAY_GROUP_NOT_LISTED`](/reference/findings/#GATEWAY_GROUP_NOT_LISTED).

Without a label that a gateway selects, gwr validate warns with [`GATEWAY_API_UNSERVED`](/reference/findings/#GATEWAY_API_UNSERVED): no gateway would serve the API. [Gateways and workloads](/docs/concepts/gateways/) explains selectors.

### Start in test

`environments: [test]` makes the API exist in `test` only. The gateway of `prod` does not know it, and gwr checks nothing for it there. Without the field, the API exists in every environment. An override cannot change it.

### Validate

{{< output "publish-an-api/validate" >}}

gwr checks the API in every environment in which it exists, and ends with exit code 0. If it reports a finding, see [Fix validation findings](/docs/guides/api-teams/fix-findings/).

### See which policies apply

{{< output "publish-an-api/explain" >}}

- In `prod`, the API does not exist yet.
- In `test`, every request takes `route default`, because the API has no routes. It runs [`gwr-client-contract`](/policies/gwr-client-contract/), which a platform binding requires for every API.
- `contracts` is empty, so no client has access yet.

`--now` sets the [reference date](/docs/overview/terms/#reference-date). To add policies of your own, see [Protect an API](/docs/guides/api-teams/protect-an-api/). To give a path policies of its own, see [Define routes](/docs/guides/api-teams/routes/).

### Render

gwr render writes the files that the gateway `main` gets in `test`. Your pipeline runs it after the merge. Run it now to see that nothing stops it:

{{< output "publish-an-api/render" >}}

gwr render repeats the checks of gwr validate and writes nothing if one fails. `-o` names the directory for the files, which must be empty or not exist yet. [gwr render](/reference/cli/gwr-render/) explains the options.

### Open a pull request

Commit `group.yaml` and open a pull request. Your pipeline checks it with gwr validate. After the merge, it renders, packs and pushes a bundle for each gateway and environment, and the agents of the gateway load it. [From Git to the gateway](/docs/concepts/delivery/) follows each step.

### Bring it to prod

Once the API works in `test`, remove `environments` and open another pull request. After its merge, the gateway of `prod` serves the API too.

{{% /steps %}}

## Check that it works

gwr gateway list with `--format json` lists the hosts that each gateway serves in each environment. `invoices.example.com` stands under `test`, and not yet under `prod`:

{{< output "publish-an-api/hosts" >}}

Send a request to the host:

- Until the bundle arrives, the gateway answers `404` with the code [`unknown_host`](/reference/error-responses/#codes).
- Once it has arrived, a request without a client ID gets `401 invalid_client` from `gwr-client-contract`.
- A client with a contract reaches your backend. [Approve and manage access](/docs/guides/api-teams/approve-access/) shows how a client gets one.

[Check status and health](/docs/guides/operations/status-and-health/) shows which commit a gateway runs.

## Related pages

{{< next-steps "docs/guides/api-teams/protect-an-api" "docs/guides/api-teams/routes" "docs/guides/api-teams/approve-access" "docs/concepts/delivery" >}}
