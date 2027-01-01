---
title: "Terms"
description: "Every term of Symplegate on one page, each with the page that explains it."
weight: 3
---

This page defines the words that Symplegate and these pages use. Each term has one meaning on every page. Each entry links to the page that explains it.

## Agent

The program that runs next to Envoy in every pod of a gateway. It loads the bundle of its environment from the registry, inserts the secrets and gives the files to Envoy. See [Agent](/reference/agent/) and [From Git to the gateway](/docs/concepts/delivery/#apply).

## API

A service that a group offers to clients through the gateway, under one host. It is an entry under `apis` in its group, with its backend, plans, policies and routes. Other resources name it `<group-path>:<name>`, such as `billing:invoices`. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/).

## API team

The team that owns an API. It describes the API in its group, offers plans and approves contracts. See [For API teams](/docs/guides/api-teams/).

## Arrangement

Where a configuration repository puts its files. spg prescribes none. It derives nothing from the name or place of a file. These pages use `platform/` for the platform and `groups/<group-path>/` for each group. See [Set up a configuration repository](/docs/guides/platform/configuration-repository/).

## Backend

The service behind the gateway that receives the requests of an API. Files and messages of spg call it the upstream. The field `upstream` of an API holds its URL. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/).

## Binding

A rule that requires, forbids or moves policies for every API that its selector matches. A platform binding is a resource of the kind `PolicyBinding`. It applies to all groups. A group binding stands under `policyBindings` in its group. It applies to the APIs of that group and the groups below it. See [How policies are enforced](/docs/concepts/policy-enforcement/) and [PolicyBinding](/reference/resources/policy-binding/).

## Bundle

The part of a gateway's APIs that spg render writes in one run, for one environment. A gateway without `bundles` has one bundle with all the APIs that it serves. [spg bundle](/reference/cli/spg-bundle/) packs the rendered directory as an OCI image layout. [spg push](/reference/cli/spg-push/) uploads the bundle to a registry and moves the [tag](#tag) of its environment to it. The [agent](#agent) loads it. See [Bundle format](/reference/bundle/), [From Git to the gateway](/docs/concepts/delivery/) and [spg gateway list](/reference/cli/spg-gateway-list/).

## Capability

Something a policy does with a request or a response: `reads-body`, `modifies-headers`, `modifies-body`, `logs-metadata`, `logs-headers`, `logs-body`, `reads-secrets`, `calls-external` or `can-reject`. A policy definition declares its capabilities. A binding can forbid a capability for many APIs at once. See [Policies](/docs/concepts/policies/).

## Category

What a policy is for: `authentication`, `authorization`, `validation`, `traffic`, `transformation` or `logging`. Every policy definition has one. A binding can require a category. Every route then needs one of the policies that the binding lists. The API team chooses which. See [Policies](/docs/concepts/policies/).

## Chain

The policies that run on one route, in order: one list for the request, one for the response. spg explain prints the chain of every route. See [Policies](/docs/concepts/policies/).

## Client

An application that calls APIs through the gateway. A group lists its clients under `clients`. Other resources name a client `<group-path>:<name>`, such as `sales/orders:orders-app`. A contract gives a client access to an API. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/) and [Register a client](/docs/guides/consumers/register-a-client/).

## Client ID

The ID that a client sends to the gateway, in the field `clientId`. It defaults to the name of the client. A client ID is unique across all groups. See [Register a client](/docs/guides/consumers/register-a-client/).

## Client team

The team that owns a client. It registers the client in its group and requests contracts for the APIs that the client calls. See [For client teams](/docs/guides/consumers/).

## Configuration

Everything that describes your APIs and their rules: the resources of the platform and of every group, and the data files they name. See [Configuration and inputs](/docs/concepts/configuration/).

## Configuration repository

The Git repository that holds the configuration. spg needs no Git. It reads the files that the command line names. See [Set up a configuration repository](/docs/guides/platform/configuration-repository/).

## Context

The resources that spg loads to resolve references: everything that its inputs name. With `--context platform`, you tell spg that the inputs hold only some of the groups. It then reports each check that it cannot make as a finding with severity `info`. See [spg validate](/reference/cli/spg-validate/).

## Contract

A resource of the kind `Contract` that gives one client access to one API with one plan. It belongs to the group of the API, whose team approves it. Its `client` and `api` identify it, so it has no name. You suspend a contract with `suspended: true`, revoke it by deleting it, and end it on a date with `expires`. See [Contracts and plans](/docs/concepts/contracts-and-plans/) and [Contract](/reference/resources/contract/).

## Credential

A secret, such as the secret of a client or a key that a policy needs. No file holds one. A setting of a policy holds `{ credential: <path> }` instead, a path in the secret store of the environment. spg reports a secret written in its place as an error. The store holds the hash of a client's secret at `<pathPrefix>/<group-path>/<client>`, unless the client sets `credential.path`. See [Secrets and credentials](/docs/concepts/credentials/) and [Rotate a client secret](/docs/guides/consumers/rotate-credentials/).

## Custom policy

A policy that is no standard policy: one that your organization builds, or one from another repository that your platform team adopts. It runs as a Wasm module or a service, and a policy definition on your platform describes it. Its name must not start with `spg-`. See [Choose how to build a policy](/docs/guides/custom-policies/choose/), [Adopt a policy from another repository](/docs/guides/platform/adopt-a-policy/) and [Custom policy contract](/reference/custom-policy-contract/).

## Data file

A file that a resource names by its path, such as an OpenAPI document. spg reads it because a resource names it. spg warns about a YAML file below an input that nothing names (`FILE_UNUSED`). See [Configuration and inputs](/docs/concepts/configuration/).

## Digest

The name of a bundle by its content: `sha256:` and 64 hexadecimal characters. The image of a Wasm module or a service has a digest too. Unlike a [tag](#tag), a digest never names other content. spg bundle prints the digest of a bundle, spg push uploads the bundle under it, cosign [signs it](/docs/concepts/signing/#what-is-signed), and the [agent](#agent) shows it in `/status`. See [Bundle format](/reference/bundle/#digest).

## Direction

Where a policy runs: on the request, on the response, or on both. A policy definition states its directions. A policy entry can limit a policy to some of them. See [Policies](/docs/concepts/policies/).

## Drop

Leaving out a policy of an API on one route, with the field `drop` of the route, such as [`spg-jwt`](/policies/spg-jwt/) on a health check. A route cannot drop a policy that a binding requires. That takes an exemption. See [Policies](/docs/concepts/policies/).

## Environment

A stage in which APIs run, such as `test` or `prod`. A resource of the kind `Environment` describes it, with its secret store. spg checks every group once per environment, with the overrides for it. See [Environments and overrides](/docs/concepts/environments/) and [Environment](/reference/resources/environment/).

## Exemption

An exemption lets one API deviate from a binding until a date: `skip` removes a required policy, `replace` puts another policy in its place, and `allow` permits a forbidden one. An exemption from a platform binding is a resource of the kind `Exemption`. One from a group binding stands under `exemptions` in that group. Its `expires` lies at most 180 days after the reference date. A binding with `exemptible: false` allows none. See [Grant exemptions](/docs/guides/platform/exemptions/) and [Exemption](/reference/resources/exemption/).

## Expiry

The end of a contract or an exemption: the end of the day in `expires`, in UTC. spg validate reports a warning from 30 days before the expiry on, and never an error. See [Contracts and plans](/docs/concepts/contracts-and-plans/).

## Explain

`spg explain` shows the policies of an API in an environment: per route, in order, with where each one comes from and what changes on later dates. With `--binding` it lists the APIs that a binding matches. See [spg explain](/reference/cli/spg-explain/) and [See which policies apply to an API](/docs/guides/api-teams/explain-policies/).

## Fact

A name that a policy provides to the policies after it, such as `client-identity`. A policy definition lists the facts it provides and those it requires. spg reports a chain in which no earlier policy provides a fact that a policy requires. See [Policies](/docs/concepts/policies/).

## Finding

A problem that spg reports: a code such as `CONTRACT_PLAN`, a severity, the file, line and column, and a message. spg validate reports every finding in one run. See [Fix validation findings](/docs/guides/api-teams/fix-findings/) and [Findings](/reference/findings/), which lists every code.

## Gateway

An Envoy proxy that receives the requests of clients and passes them to the backends of the APIs it serves. The platform team describes each gateway in a resource of the kind `Gateway`. See [Gateways and workloads](/docs/concepts/gateways/) and [Gateway](/reference/resources/gateway/).

## Group

A part of your organization that owns clients and APIs, such as `billing` or `sales/orders`. One resource of the kind `Group` holds everything a group owns. These pages call it `group.yaml`, whatever its file is called. Groups nest. A group inherits the owner, the bindings and the named policies of the groups above it. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/) and [Group](/reference/resources/group/).

## Group path

The full name of a group, such as `sales/orders`. It has at most four segments, separated by `/`. It is the `metadata.name` of the group and the part before `:` in a reference to another group. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/).

## Host

The DNS name under which clients reach an API, such as `invoices.example.com`. No two APIs share a host. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/).

## Identity

What tells two resources apart: `kind` and `metadata.name`, plus `metadata.version` for a policy definition; `metadata.group` and `metadata.environment` for an override; `client` and `api` for a contract. spg reads it from the content, never from the file name. spg reports two resources with one identity as `LOAD_DUPLICATE`. See [Configuration and inputs](/docs/concepts/configuration/).

## Immutable tag

The tag that names one bundle for good, such as `prod-3f2c1ab9e0d4`: the environment, a hyphen and the first 12 characters of the [revision](#revision). spg push sets it before the [tag](#tag) of the environment and never moves it. To roll back, spg push `--existing` moves the tag of the environment back to the bundle of an earlier immutable tag. See [Bundle format](/reference/bundle/#tags) and [Roll back a change](/docs/guides/platform/rollback/).

## Input

A file or directory that you name with `--platform` or `--source`. spg reads every `.yaml` and `.yml` file below a directory input. See [Configuration and inputs](/docs/concepts/configuration/).

## Instance

One policy as it runs on a route: one version of a definition, with the settings of every entry for it merged. Its id is the `id` of its entries, or else the name of its definition or named policy. The field `drop` and spg explain name instances by id. See [Policies](/docs/concepts/policies/).

## Kind

The type of a resource, in its field `kind`, such as `Group` or `Contract`. Each kind has its own fields and JSON Schema. See [Resources](/reference/resources/).

## Label

A key and a value under `labels` of an API, such as `exposure: partner`, that selectors match. spg gives every API the built-in labels `symplegate.org/group`, `symplegate.org/api` and `symplegate.org/version`. The `metadata.labels` of a resource are only information. No selector reads them. See [Restrict labels](/docs/guides/platform/labels/).

## Label definition

A resource of the kind `LabelDefinition` that lists the allowed values of a label. It can require every API to set the label. A label without one takes any value. See [Restrict labels](/docs/guides/platform/labels/) and [LabelDefinition](/reference/resources/label-definition/).

## Local service

A service that runs the code of a policy in a container of its own, in the pod of a gateway, such as a check of request bodies. Its definition has a `local` block with image and digest. See [Gateways and workloads](/docs/concepts/gateways/#what-runs-in-the-pod) and [Add a service to the pod of the gateway](/docs/guides/platform/services-in-the-pod/).

## Level

Where a policy entry comes from. The levels, from the highest to the lowest, are platform, environment, group, API and route. Platform bindings with `environments` form the environment level. Each group above an API is a level of its own, from the top down. A lower level may only tighten what a higher one set. See [How policies are enforced](/docs/concepts/policy-enforcement/).

## Name

The names of clients, APIs, plans, environments, policies and other resources, and each segment of a group path, consist of lower-case letters, digits and hyphens. They have at most 63 characters and start and end with a letter or a digit. A segment of a group path also contains no `--`. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/).

## Named policy

A policy definition with its settings under a name, such as `audit-log`, that policy entries use with `policy: <name>`. The platform defines one as a resource of the kind `Policy`, a group under `policies`. An entry looks for the name in its own group, then in the groups above it, then on the platform. See [Policies](/docs/concepts/policies/) and [Policy](/reference/resources/policy/).

## Override

A resource of the kind `GroupOverride` with the values of one group that differ in one environment, such as another backend in `prod`. It changes values of the group but adds no client, API or plan. These pages call it `group.<env>.yaml`, whatever its file is called. The field `overrides` of a contract is something else: settings of the rate limit for one client. See [Environments and overrides](/docs/concepts/environments/), [Set values per environment](/docs/guides/api-teams/environment-values/) and [GroupOverride](/reference/resources/group-override/).

## Phase

The place of a policy in a chain. The request has the phases `pre-auth`, `auth`, `post-auth`, `custom` and `pre-upstream`. The response has `post-upstream`, `custom` and `pre-client`. A policy runs in the default phase of its definition. Only a platform binding can set another one. See [Policies](/docs/concepts/policies/).

## Plan

A service level that an API offers, such as `gold`, with its rate limit. A contract names one plan of its API. The plan `gold` of one API has nothing to do with `gold` of another. See [Contracts and plans](/docs/concepts/contracts-and-plans/) and [Offer plans and limit traffic](/docs/guides/api-teams/plans-and-rate-limits/).

## Platform

The part of a configuration that belongs to no group, such as environments, policy definitions, named policies, bindings, exemptions and label definitions. The platform team owns it. spg reads it from the inputs named with `--platform`. See [Configuration and inputs](/docs/concepts/configuration/).

## Platform resource

A resource of any kind except `Group`, `GroupOverride` and `Contract`. spg accepts it only from a platform input. spg reports one in a source as `SOURCE_KIND`. See [Configuration and inputs](/docs/concepts/configuration/).

## Platform team

The team that runs the platform. It writes environments, policy definitions, bindings, exemptions and gateways. See [For platform teams](/docs/guides/platform/).

## Policy

A step that the gateway carries out for the requests or responses of an API, such as checking a token with `spg-jwt` or limiting requests with [`spg-rate-limit`](/policies/spg-rate-limit/). A policy definition describes it. A policy entry uses it. The kind `Policy` holds a [named policy](#named-policy). See [Policies](/docs/concepts/policies/).

## Policy catalog

The definitions of the standard policies that spg carries. [spg catalog import](/reference/cli/spg-catalog-import/) copies them into your configuration repository. See [Import and adapt the policy catalog](/docs/guides/platform/policy-catalog/).

## Policy definition

A resource of the kind `PolicyDefinition`: one version of a policy. Its interface tells teams the category, the directions, the default phase, the capabilities and the settings (`configSchema`). Its implementation tells the gateway how to carry it out. See [Write a policy definition](/docs/guides/custom-policies/policy-definition/) and [PolicyDefinition](/reference/resources/policy-definition/).

## Policy developer

Someone who builds a custom policy and writes its policy definition. See [Write your own policies](/docs/guides/custom-policies/).

## Policy entry

One use of a policy in a list: under `policies` of an API or a route, under `require` of a binding, or as the `replacement` of an exemption. It names a definition with `ref` and its settings with `config`, or a named policy with `policy`. See [Policies](/docs/concepts/policies/).

## Preview

A bundle that spg render writes for part of the configuration, with `--group`, `--changed-files`, `-f` or `--context platform`. Its manifest has `partial: true`, and the summary lines of spg render and spg bundle say `partial`. spg push and the [agent](#agent) refuse it, because the agent replaces the whole configuration. See [spg render](/reference/cli/spg-render/#render-a-preview) and [Bundle format](/reference/bundle/#manifest).

## Rate limit

The number of requests that each replica of the gateway lets through per time, such as 100 per second. A plan sets one in `rateLimit`, for each client whose contract names the plan. The policy [`spg-contract-rate-limit`](/policies/spg-contract-rate-limit/) applies it. The policy `spg-rate-limit` sets one for an API or a route. See [Contracts and plans](/docs/concepts/contracts-and-plans/) and [Offer plans and limit traffic](/docs/guides/api-teams/plans-and-rate-limits/).

## Receipt

The file `push-receipt.json` that spg push writes when it moves the [tag](#tag) of an environment. It records which bundle the environment got: the repository, the [digest](#digest), both tags, the gateway, the bundle if the gateway has `bundles`, the environment, the [revision](#revision) and the time. It is not part of the bundle. See [spg push](/reference/cli/spg-push/#receipt).

## Reference

How one resource names another. Within a group the name is enough. Across groups the form is `<group-path>:<name>`. Only a contract and the `scope` of an exemption may use it. A reference names a policy definition with a version, such as `spg-jwt@1`. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/).

## Reference date

The date for which spg checks and resolves the configuration: today in UTC, or the date you give with `--now`. spg validate calls it the validation date. See [Contracts and plans](/docs/concepts/contracts-and-plans/#time-slices) and [spg validate](/reference/cli/spg-validate/).

## Render

`spg render` turns the configuration of one gateway in one environment into files for Envoy. See [spg render](/reference/cli/spg-render/), [How it works](/docs/overview/how-it-works/#render) and [From Git to the gateway](/docs/concepts/delivery/#render).

## Request ID

The ID that the gateway gives each request. An error answer of the gateway and every log line of the request hold it in `requestId`. The backend gets it in the header `x-request-id`. See [Gateway error responses](/reference/error-responses/#request-id) and [Read the logs](/docs/guides/operations/logs/).

## Resolution

What spg computes for every environment, API and route: which policies apply, in which order, with which settings, and where each one comes from. spg validate checks the result. spg explain prints it. See [How policies are enforced](/docs/concepts/policy-enforcement/).

## Resource

One YAML document with `apiVersion: symplegate.org/v1alpha1`, a `kind` and its `spec`. A file can hold several, separated by `---`. See [Configuration and inputs](/docs/concepts/configuration/) and [Resources](/reference/resources/).

## Revision

The hash of the Git commit that was rendered. The pipeline passes it to spg bundle with `--revision`. The manifest of the bundle and the [receipt](#receipt) hold it, and the [agent](#agent) shows it in `/status`. See [spg bundle](/reference/cli/spg-bundle/#pass-the-whole-revision).

## Route

A part of an API: the requests to a path such as `/invoices` and below it, optionally only those with some methods. A route runs the policies of the bindings and of its API, and its own. A request that matches no route takes the default route, which has no policies of its own. See [Groups, APIs and clients](/docs/concepts/groups-apis-clients/) and [Define routes](/docs/guides/api-teams/routes/).

## Scope

The resources whose findings spg validate reports: everything it reads, or what `--group`, `--changed-files` and `-f` select. The field `scope` of an exemption is something else: the API and the routes that the exemption covers. See [spg validate](/reference/cli/spg-validate/).

## SDK

The Go module `github.com/symplegate/symplegate/sdk`, whose packages help a custom policy in Go keep the contract: the frame of a Wasm module, the library of a service and the log test. A policy need not use it. The proxy-wasm SDK, on which its Wasm packages build, is another module. See [SDK](/reference/sdk/) and [Build a policy without the SDK](/docs/guides/custom-policies/without-sdk/).

## Secret store

Where the secrets of an environment lie, such as a Vault. The field `secretStore` of the environment names it. spg never connects to it. Files hold only paths in it. The [agent](#agent) reads the values. See [Secrets and credentials](/docs/concepts/credentials/) and [Define environments and the secret store](/docs/guides/platform/environments-and-secrets/).

## Selector

The labels that an API must have for a binding to apply to it, such as `exposure: NotIn [internal]`. All keys must match. The selector `{}` matches every API in reach of the binding. See [How policies are enforced](/docs/concepts/policy-enforcement/).

## Service outside the pods

A service that runs the code of a policy outside the pods of the gateways, wherever the platform team deploys it. Its definition has no `local` block. Every environment that uses it names its address under `services`. See [Choose how to build a policy](/docs/guides/custom-policies/choose/#service), [Run a policy service of its own](/docs/guides/platform/services-of-their-own/) and [Environment](/reference/resources/environment/#fields).

## Settings

The values that adjust a policy, such as `requests: 100`, in the field `config` of a policy entry. The `configSchema` of its definition says which settings exist and how levels merge them. See [Policies](/docs/concepts/policies/).

## Severity

How serious a finding is: `error`, `warning` or `info`. An error makes spg exit with code 1, a warning only with `--strict`, and `info` never. See [Fix validation findings](/docs/guides/api-teams/fix-findings/) and [Findings](/reference/findings/#severities).

## Signer

A public key or a keyless identity that the field `trust` of an environment names, such as `config-pipeline-prod`. `trust` also says whose signature a bundle needs. Only a signer with a public key makes a signature valid. The pipeline signs a bundle with the private key. spg push `--existing` and the [agent](#agent) check the signature. See [Signatures and trust](/docs/concepts/signing/) and [Sign and verify bundles](/docs/guides/platform/sign-and-verify/).

## Source

An input for groups, overrides and contracts, named with `--source`. A bound source, `--source <group-path>=<path>`, accepts only the resources of that group and the groups below it. So a team can change nothing but its own. See [Configuration and inputs](/docs/concepts/configuration/).

## Standard policy

A policy that Symplegate provides, such as `spg-jwt` or `spg-rate-limit`. Your platform team imports its definition from the [policy catalog](#policy-catalog), or writes it if the catalog lacks it. Symplegate reserves the prefix `spg-` for standard policies. spg reports it in the name of any other policy definition or named policy, and in the `id` of a policy entry. See [Policies](/docs/concepts/policies/) and [Project status](/docs/overview/status/#policies).

## Tag

The name in the registry that marks the current bundle of an environment, such as `prod`. spg push moves it to a new bundle, and the [agent](#agent) follows it. Each bundle also keeps an [immutable tag](#immutable-tag), which never moves. See [spg push](/reference/cli/spg-push/), [Bundle format](/reference/bundle/#tags) and [Agent](/reference/agent/).

## Tighten

To make a setting stricter than a higher level set it, such as a lower rate limit. The definition says for each setting what stricter means, with `x-merge`: `min`, `max` or `intersect`, or `override` for any value. A setting without `x-merge` is locked. spg explain writes "narrowed from" behind a tightened setting. See [How policies are enforced](/docs/concepts/policy-enforcement/).

## Time slice

A period in which the policies and contracts of an environment stay the same. The next one starts when a contract or an exemption expires, or after the last day of an API with `afterSunset: gone`. spg validate checks every slice from the reference date on. spg explain lists the changes at later dates. A bundle holds every later slice, and the [agent](#agent) begins the next one by itself. See [Contracts and plans](/docs/concepts/contracts-and-plans/#time-slices), [See which policies apply to an API](/docs/guides/api-teams/explain-policies/) and [Bundle format](/reference/bundle/#time-slices).

## Validate

`spg validate` checks a configuration against the resource model and the rules of the platform, without network access. It reports every finding in one run. See [spg validate](/reference/cli/spg-validate/) and [Fix validation findings](/docs/guides/api-teams/fix-findings/).

## Version

The version of a policy definition, `MAJOR.MINOR.PATCH` in `metadata.version`, such as `1.3.0`. The reference `spg-jwt@1` takes the highest version 1.x, and `spg-jwt@1.2.3` exactly that one. The version of an API is part of its name. An incompatible version is an API of its own, such as `invoices-v2`. spg puts the version into the built-in label `symplegate.org/version`: `v2` for `invoices-v2`, `v1` for a name without suffix. See [Policies](/docs/concepts/policies/).

## Workload

What a cluster runs for one bundle of a gateway: the pod with Envoy, the agent and the local services, and around it a ServiceAccount, a Service and a NetworkPolicy. spg workload render writes it from the platform. With [Docker Compose](/reference/cli/spg-workload-render/#docker-compose), it is the same containers on one machine. See [Gateways and workloads](/docs/concepts/gateways/) and [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/).
