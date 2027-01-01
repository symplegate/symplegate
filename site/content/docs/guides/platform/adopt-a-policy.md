---
title: "Adopt a policy from another repository"
description: "Review a policy that someone else publishes, and copy its definition into your platform inputs."
weight: 5
---

Let your gateways run a policy that someone else builds and publishes. You review it, copy its definition into your platform inputs and give the gateways access to it. Here you adopt `country-allow-list`, a Wasm module that lets in only callers from the countries on its list. No step needs a new version of spg.

## What you need

- What the author publishes: the module or the image in an OCI registry, one definition file per version, and a statement of what the policy was built for and how it was tested. [Publish a Wasm module](/docs/guides/custom-policies/publish-wasm/) and [Publish a service image](/docs/guides/custom-policies/publish-service/) show the side of the author.
- The public key of the author, such as `cosign.pub`, if the author signs.
- cosign 3, to check a signature, and [oras](https://oras.land/docs/installation), to copy a module or an image.
- Write access to the platform inputs of your configuration repository. spg reads definitions only from `--platform`, so no team and no author can add a policy on their own.

## Steps

{{% steps %}}

### See how the policy runs

The `type` of the definition says how the gateway runs the policy. The author chooses between a module and a service. You choose where a service runs. Each way asks something else of you:

| | Wasm module | Local service | Service outside the pods |
| --- | --- | --- | --- |
| The definition holds | `type: wasm`, `image` and `digest` | `type: extProc`, `service`, `needs`, `timeout`, `onFailure`, and `local` with `image` and `digest` | the same without `local` |
| The artifact is pinned by | `digest`, the digest of its manifest | `local.digest` | your deployment |
| The signature is checked by | you, before you adopt it | you, before you adopt it, and an admission controller of your cluster, if it has one | you, when you deploy it |
| You set | its repository in `bundle.allowedSources` | the definition in `policyContainers`, if the gateway lists them | its address in `services` of each environment |
| The policy gets | a JSON document, as the configuration of the module, with the values of its credentials | the JSON document with every call; from the pod three variables, a directory for its socket, and the data files | the JSON document with every call |

[Run Wasm policies](/docs/guides/platform/run-wasm-policies/), [Add a service to the pod of the gateway](/docs/guides/platform/services-in-the-pod/) and [Run a policy service of its own](/docs/guides/platform/services-of-their-own/) take each way further. `country-allow-list` is a Wasm module.

### Review the policy

The review checks what nothing else does:

- **The source at a commit, and how it was built.** The `build.sh` of `country-allow-list` builds with `-trimpath`, which gives the same module from two clones. So you can build it again from that commit and compare.
- **The capabilities.** The gateway holds a service to its capabilities as far as it can, and a Wasm module not at all. Read the code, and check that the definition declares everything it does. `country-allow-list` rejects callers, so it declares `can-reject` while its setting `reject` is `true`.
- **The logs.** spg cannot see whether a policy writes its lines. A policy on the [SDK](/reference/sdk/) shows a passing log test. Any other shows its lines from a run. See [Log from a policy](/docs/guides/custom-policies/logging/).
- **The rules for a service built without the SDK.** It never answers with `StreamedImmediateResponse`, and it changes no body without `modifies-body`. See [Rules for a service](/reference/custom-policy-contract/#rules-for-a-service).
- **The signature.** Check it with the public key of the author. This script takes the key and the image with the digest of the definition:

{{< example "policies/configuration/verify.sh" >}}

cosign fails if no signature of that key holds. If the author signed without an entry in the public log of Sigstore, add `--rekor-threshold=0`.

The agent checks no signature of a module. The digest in the definition pins the bytes, and a [signed bundle](/docs/guides/platform/sign-and-verify/) pins the digest. So check the signature once for each digest that you adopt.

### Copy the definition

Copy the file of the author into your platform inputs and commit it, such as `platform/policy-definitions/country-allow-list/1.0.0.yaml`:

{{< example "policies/country-allow-list/definition/country-allow-list/1.0.0.yaml" >}}

- The name of a definition belongs to you. You may change it, but not to one with the prefix `spg-`, which belongs to the standard policies.
- Keep the rest as it is, except `image` if you mirror the module. A released version never changes. The next one comes as a file of its own.
- The examples on these pages keep each definition in the directory of its author, and name each directory with one more `--platform`.

[Write a policy definition](/docs/guides/custom-policies/policy-definition/) explains each field.

### Mirror the artifact, if you want

Copy the module into your own registry, so that your gateways do not depend on the registry of the author. This script copies it with its signature:

{{< example "policies/configuration/mirror.sh" >}}

The digest stays, and `verify.sh` accepts the copy with the key of the author. The definition needs only the new `image`, and the gateways need your registry in `bundle.allowedSources`. [Load modules from a mirror](/docs/guides/platform/run-wasm-policies/#load-modules-from-a-mirror) shows both changes. The script copies the image of a service the same way. If the author has not signed the artifact, sign your copy with a key of your own.

### Give the gateways access

- **A module:** name its repository, or its host, in `bundle.allowedSources` of each [gateway](/reference/resources/gateway/) whose APIs use it. Otherwise spg validate reports [`GATEWAY_SOURCE`](/reference/findings/#GATEWAY_SOURCE), because the agent would refuse the bundle. The agent gets the sources with its settings, so a new source needs new pods before the bundle.
- **A private registry:** add one entry per host to the Secret that `kubernetes.registrySecret` of the gateway names. The agent reads it for the modules, and Kubernetes for the images.
- **Docker Compose:** the agent reads its login from `compose.registryAuthFile`, and Docker pulls the images with the login of the machine.

### Place a service

Skip this step for a module.

- **In the pod:** keep `local`, name the definition in `policyContainers` if the gateway lists them, and roll out the pods before the bundle. See [Add a service to the pod of the gateway](/docs/guides/platform/services-in-the-pod/).
- **Outside the pods:** remove `local` from every version with that `service`, deploy the service, and name its address in each environment. See [Run a policy service of its own](/docs/guides/platform/services-of-their-own/).

### Validate

Teams name the policy in their entries, as `country-allow-list@1`. Here the API `invoices` uses it together with four other policies:

{{< example "policies/configuration/groups/billing/group.yaml" >}}

{{< output "external-policies/validate" >}}

spg checks every definition, even one that no API uses. To let Envoy check the real module as well, render with `--validation-dir` and `--wasm-dir`, as [Check the files with Envoy](/reference/cli/spg-render/#check-the-files-with-envoy) shows.

{{% /steps %}}

## Check that it works

Deliver the bundle as for any change. A caller from a country off the list then gets `403` with the code `country_not_allowed`:

{{< example "external-policies/trial/answers/another-country.http" >}}

The policy writes one line for each request into the log of Envoy. This is its line for a caller from `DE`, whom it let pass:

{{< example "external-policies/trial/lines/country-allow-list.json" >}}

[Lines of policies](/reference/log-formats/#lines-of-policies) explains the fields.

## Related pages

{{< next-steps "docs/guides/platform/run-wasm-policies" "docs/guides/platform/services-in-the-pod" "docs/guides/platform/services-of-their-own" "docs/guides/custom-policies/policy-definition" >}}
