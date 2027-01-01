---
title: "Import and adapt the policy catalog"
description: "Bring the policies of a release into your repository."
weight: 4
---

Copy the definitions of the [standard policies](/docs/overview/terms/#standard-policy) into your repository, so that APIs and bindings can use them. spg carries these definitions but reads only those in your repository. A new version of spg therefore changes no policy until you import its definitions and merge them. For a policy that someone else publishes, see [Adopt a policy from another repository](/docs/guides/platform/adopt-a-policy/).

Here the API `invoices` uses [`spg-jwt`](/policies/spg-jwt/) and [`spg-size-limit`](/policies/spg-size-limit/):

{{< example "policy-catalog/groups/billing/group.yaml" >}}

The platform has no definition of either:

{{< output "policy-catalog/before" >}}

## What you need

- A configuration repository with the platform in a directory of its own, here `platform/`. See [Set up a configuration repository](/docs/guides/platform/configuration-repository/).
- The version of spg that your pipeline runs. The definitions belong to it.

## Steps

{{% steps %}}

### Import the definitions

Name the policies that you want with `--policy`, and the directory for them with `--to`:

{{< output "policy-catalog/import" >}}

Without `--policy`, spg imports every policy of the catalog. Two of them run as [local services](/docs/overview/terms/#local-service): [`spg-oas-validation`](/policies/spg-oas-validation/) and [`spg-wsdl-validation`](/policies/spg-wsdl-validation/). With their definitions on the platform, every pod of every gateway runs both, whether an API uses them or not. In each pod, `spg-oas-validation` takes 1 CPU and 512 MiB of memory, and `spg-wsdl-validation` 1 CPU and 1 GiB. Envoy needs a quarter of their memory on top. See [Memory and CPU](/docs/guides/platform/deploy-kubernetes/#memory-and-cpu).

If you have no SOAP API, leave out `spg-wsdl-validation`: name the policies that you want with `--policy`, in every run. Or list in [`policyContainers`](/reference/resources/gateway/#spec) of each gateway the other policies that run as a local service, such as `spg-oas-validation`. The pods then run only their services. See [Add a service to the pod of the gateway](/docs/guides/platform/services-in-the-pod/).

[`spg-contract-rate-limit`](/policies/spg-contract-rate-limit/) needs the client that [`spg-client-contract`](/policies/spg-client-contract/) identifies, so import both. Otherwise spg validate warns with [`DEF_FACT_UNPROVIDED`](/reference/findings/#DEF_FACT_UNPROVIDED).

`spg-client-contract` runs as a Wasm module, which the agent loads from the repository that the definition names. Add `ghcr.io/symplegate/policies` to `bundle.allowedSources` of each [gateway](/reference/resources/gateway/) that uses the policy. Otherwise spg validate reports [`GATEWAY_SOURCE`](/reference/findings/#GATEWAY_SOURCE). See [Run Wasm policies](/docs/guides/platform/run-wasm-policies/).

If your gateways pull images only from your own registry, add `--mirror` with its name. spg then writes your registry into each definition that names an image, and `bundle.allowedSources` needs that name too. A policy that uses a built-in filter names none. See [spg catalog import](/reference/cli/spg-catalog-import/#options).

Kubernetes pulls the images of the two validators when it starts a pod. If their registry or your mirror needs a login, name a Secret of type `kubernetes.io/dockerconfigjson` in [`kubernetes.registrySecret`](/reference/resources/gateway/#spec-kubernetes) of the gateway. See [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/#give-the-agent-its-secrets). With Docker Compose, Docker pulls them with the login of the machine.

### Check the configuration

{{< output "policy-catalog/validate" >}}

### Commit the files

Open a pull request with the new files. Teams can use the policies once you merge it. Before a team uses a validator, roll out the new workload, as [Install new local services first](#install-new-local-services-first) explains.

Do not edit an imported file. The next version from the catalog would not have your change.

{{% /steps %}}

## Adapt a policy

To change a standard policy, copy its definition under a name of your own. This one is `spg-size-limit` with a maximum of 5 MiB instead of 100 MiB, and with a default:

{{< example "policy-catalog/platform/policy-definitions/upload-limit/1.0.0.yaml" >}}

- Choose a name without the prefix `spg-`, which belongs to the standard policies.
- Start with version `1.0.0`. The versions of your policy are your own.
- An API uses it as `upload-limit@1`. Once no API uses `spg-size-limit` any more, forbid it in a [binding](/docs/guides/platform/require-and-forbid/), so that none goes back to it.

The import never touches your copy. When a new version of the standard policy arrives, compare the two files and take over what you need.

If someone edits an imported file instead, the next import warns:

{{< output "policy-catalog-modified/import" >}}

Move the change to a policy of your own. Then delete the edited file and import again. spg writes the original back, unless you hold a higher version.

## Take over a new release

{{% steps %}}

### Raise the version of spg

Change the version in your pipeline and import with the options of the last run, in the same pull request. An older spg may reject a new definition, because it does not know one of its settings.

### Review what changes

The import adds a new version next to the one that you hold. An entry such as `spg-jwt@1` takes the highest version 1.x, so the new file changes every API that uses it. In the pull request, spg validate checks every API against the new definitions, and [spg explain](/reference/cli/spg-explain/) shows which version an entry takes.

A new major version changes no API until its entry names it, such as `spg-jwt@2`. [`spg-rate-limit`](/policies/spg-rate-limit/) is the exception: spg checks the limits in [plans and contracts](/docs/concepts/contracts-and-plans/) against its highest version.

### Install new local services first

A policy that runs as a [local service](/docs/overview/terms/#local-service) needs its container before a bundle uses it. If the new files hold a `local` block, roll out the [workload](/reference/cli/spg-workload-render/) before you deliver the bundle. See [Workload and bundle together](/docs/guides/platform/deploy-kubernetes/#workload-and-bundle-together).

### Remove old versions

Delete a version once no gateway runs a bundle with it and no entry takes it, neither by its exact version nor as the highest of its major version. Delete the oldest first: the import adds a deleted version again if you still hold a lower one with the same major version.

{{% /steps %}}

## Related pages

{{< next-steps "reference/cli/spg-catalog-import" "docs/concepts/policies" "docs/guides/platform/require-and-forbid" "docs/guides/custom-policies/policy-definition" >}}
