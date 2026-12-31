---
title: "What is Gatewright"
description: "What Gatewright is, who it is for and what it leaves to other tools."
weight: 1
---

Gatewright lets your teams describe an API gateway as YAML files in Git. API teams describe their APIs, client teams their clients and the contracts they need, and the platform team the environments, the policies and the rules that every API follows. The command-line tool gwr checks these files in every pull request. From them it writes the configuration of Envoy. An agent next to Envoy loads it. Envoy then receives the requests and passes them to your backends.

The team billing describes its API `invoices` in the file of its group:

{{< example "what-is-gatewright/groups/billing/group.yaml" >}}

The file names the host that clients call, the backend behind it, a rate limit for the whole API and two plans. The platform team requires two policies for every API. [`gwr-client-contract`](/policies/gwr-client-contract/) identifies the calling client, and [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/) applies the limit of the client's plan. gwr explain shows the policies of the API and where each one comes from:

{{< output "what-is-gatewright/explain" >}}

## Ground rules

- **Git holds the configuration.** Every change goes through a pull request, a check and a merge. So the history of the repository is the history of your gateways.
- **You never write Envoy configuration.** You describe APIs and policies. gwr writes what Envoy needs.
- **Each API has its own policies.** A team chooses the policies of its API and their settings. The platform team can require or forbid policies for many APIs at once.
- **Envoy's own filters first.** A standard policy uses a filter built into Envoy where one exists. It uses a Wasm module or a service only where none does.
- **Fail closed.** If a policy cannot run, the gateway rejects the request. Only a policy that runs as a service can let the request pass, with `onFailure: allow` in its definition.
- **No secrets in Git.** A file holds the path of a secret in your secret store, never the secret. gwr reports a secret written where a path belongs.

## Who it is for

| You are | You use Gatewright to | Start at |
| --- | --- | --- |
| API team | describe your APIs, offer plans and decide which clients may call them | [For API teams](/docs/guides/api-teams/) |
| Client team | register your client and request access to an API | [For client teams](/docs/guides/consumers/) |
| Platform team | set up the configuration repository and set the rules for all APIs | [For platform teams](/docs/guides/platform/) |
| Policy developer | build a policy that Envoy does not offer | [Write your own policies](/docs/guides/custom-policies/) |

## What it leaves to other tools

Gatewright leaves everything else to tools you already have:

- **Envoy** handles every request.
- **Git and your Git hosting** keep the history. They decide who reviews and approves a change. gwr reads no Git.
- **Your pipeline** runs gwr in every pull request and after every merge.
- **Your load balancer** terminates TLS and holds the certificates. The gateway receives the requests from it.
- **Your secret store**, such as Vault, holds the secrets. gwr never connects to it.
- **Your identity provider** issues the tokens that the policy [`gwr-jwt`](/policies/gwr-jwt/) checks.

## Related pages

{{< next-steps "docs/overview/how-it-works" "docs/get-started/first-configuration" "docs/overview/status" >}}
