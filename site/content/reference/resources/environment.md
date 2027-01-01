---
title: "Environment"
description: "A stage such as test or prod, with its secret store, its trust and the addresses of policy services."
weight: 4
---

An `Environment` describes a stage in which your APIs run, such as `test` or `prod`. spg checks every group once per environment, with the overrides for it. The environment names its secret store, where the secrets of its clients and policies lie. It also gives the address of each policy service that runs outside the pods. [Environments and overrides](/docs/concepts/environments/) explains how one configuration serves several environments.

| Property | Value |
| --- | --- |
| `apiVersion` | `symplegate.org/v1alpha1` |
| `kind` | `Environment` |
| Identity | `metadata.name`, such as `prod` |
| Input | `--platform`; in the arrangement of these pages `platform/environments/<env>.yaml` |
| Schema | [environment.json](/schemas/v1alpha1/environment.json) |

## Example

The environment `prod` keeps its secrets in a Vault:

{{< example "resource-environment/platform/environments/prod.yaml" >}}

## Fields

The type of the secret store decides which other fields it takes:

| `secretStore.type` | Takes |
| --- | --- |
| `vault` | `address`, `auth` and `pathPrefix`, all required |
| `file` | `pathPrefix`, required |
| `env` | no other field |

Every credential path in groups, policies and `services` is relative to `pathPrefix`, so the same path works in every environment. spg never connects to the store. [Define environments and the secret store](/docs/guides/platform/environments-and-secrets/) connects a Vault.

`trust` is optional. It declares the signers, each with a public key or a keyless identity. spg validate checks its form. [spg push](/reference/cli/spg-push/#push-a-bundle-that-needs-a-signature) `--existing` checks the signature of a bundle against it. Only a signer with a public key makes a signature valid, for spg push and for the agent. [Signatures and trust](/docs/concepts/signing/#the-trust-of-an-environment) explains the fields and the [modes](/docs/concepts/signing/#modes). [Sign and verify bundles](/docs/guides/platform/sign-and-verify/) adds `trust` to an environment whose gateways run already.

The agent does not read this resource. spg workload render copies `secretStore` and `trust` into its [settings](/reference/agent/#settings), so a change to them needs new pods. Without `trust` the agent checks no signature.

`services` is optional. It gives an address to each [service outside the pods](/docs/overview/terms/#service-outside-the-pods), whose definition has no `local`. The key is the `service` of its [policy definition](/reference/resources/policy-definition/), of type `extProc`. `tls` is allowed only with an `https` URL. It takes `ca` and `clientCertificate`, as `upstreamTls` of an [API](/reference/resources/group/) does. Envoy calls the service at that address over HTTP/2. An environment without the entry cannot use the policy: spg reports [`RENDER_SERVICE_ADDRESS`](/reference/findings/#RENDER_SERVICE_ADDRESS).

The environment `test` of the example policies gives the address of `word-filter`. The gateway checks the certificate of the service against the CA in `ca`, whose path is relative to the file of the environment:

{{< example "policies/configuration/platform/environments/test.yaml" >}}

With `https`, the gateway also checks the certificate against the host of the URL. Without `ca`, it trusts the CAs of the Envoy image. An `http` URL is allowed, but the bodies of requests then cross the network unencrypted. [Run a policy service of its own](/docs/guides/platform/services-of-their-own/) deploys such a service.

A change to `services` needs a new bundle, but no new pods. A new address, other certificates in `ca`, or a client certificate that is added or removed changes the routes of each group that uses the service. The rate limit counters of these groups start again, and their Wasm modules load again. A call to the service that began before such a change and is still open after [`drainTime`](/reference/agent/#settings) breaks off, as if the service had failed. `onFailure` then decides. Once part of a body that the service reads has arrived at the gateway, the client gets `503` either way.

{{% fields "environment" %}}

## Findings

spg validate reports these codes for an environment. Any resource can also get `SCHEMA` when it breaks the JSON Schema of its kind. Any file can also get `LOAD_YAML`.

| Code | Severity | Meaning |
| --- | --- | --- |
| `LOAD_NAME` | error | `metadata.name` is not a valid name, or it ends like the [immutable tag](/reference/bundle/#tags) of a bundle: `-` and 12 characters from `0-9` and `a-f`. |
| `LOAD_DUPLICATE` | error | Another environment has the same name. |
| `SOURCE_KIND` | error | A source holds the environment; only a platform input may. |
| `TRUST_SIGNER_INVALID` | error | A signer has both or neither of `publicKey` and `keyless`, a `publicKey` that is no supported public key, both or neither of `subject` and `subjectRegexp`, a `subjectRegexp` that does not compile or does not run from `^` to `$`, or the name of another signer. |
| `TRUST_SIGNER_UNKNOWN` | error | A class under `verify` names a signer that `signers` does not define. |
| `TRUST_SIGNERS_MISSING` | error | A class under `verify` asks for signatures, with `mode` `enforce` or `warn` or by default, but lists no signer. |
| `TRUST_ROOT_MISSING` | error | `keyless.trustedRoot` names no file, or the file is no Sigstore trusted root. |
| `ENV_SERVICE_TLS` | error | A service has `tls` with an `http` URL, a certificate version below 1 or in a store other than `vault`, or a `ca` that is no file of CA certificates. |
| `FILE_LOCATION` | error | `keyless.trustedRoot` or `tls.ca` of a service starts with `/`, holds `://` or a backslash, leads out of the platform input, or goes through a symbolic link or a name that starts with `.`. |
| `POLICY_FILE_NOT_FOUND` | error | `tls.ca` of a service names no file. |
| `ENV_SERVICE_UNUSED` | warning | No policy definition without `local` names the service, so its address has no effect. |
| `TRUST_SIGNER_UNUSED` | warning | `trust` declares the signer but uses it nowhere. |
| `TRUST_CLASS_UNVERIFIED` | warning | A class other than `bundle` asks for signatures, which this release of spg does not check. |

Other kinds get a finding when they name an environment that does not exist, such as `OVERRIDE_ENVIRONMENT` and `CONTRACT_ENVIRONMENT`. A `credential.version` in a group needs a `vault` store, or it is `CLIENT_CREDENTIAL_VERSION`.

## Related kinds

{{< next-steps "reference/resources/group-override" "reference/resources/contract" "reference/resources/policy-binding" >}}
