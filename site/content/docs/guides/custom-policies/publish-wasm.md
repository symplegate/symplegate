---
title: "Publish a Wasm module"
description: "Push the module, pin it by its digest, sign it and write its definition."
weight: 4
---

Publish your Wasm module so that platform teams can run it: push it to a registry, pin it by its digest, sign it and write its definition. Here you publish `country-allow-list` from [Build a Wasm policy](/docs/guides/custom-policies/wasm/).

## What you need

- The file `policy.wasm` that `build.sh` wrote, in a Git clone at the commit that you publish.
- [oras](https://oras.land/docs/installation), to push the module.
- cosign 3 and a key pair of your own, to sign it. The options of cosign differ between releases.
- A repository in an OCI registry that the gateways reach, such as `registry.example.com/gateway/policies`, and the right to push to it.

## Steps

{{% steps %}}

### Push the module

The agent of a gateway loads a module as an OCI artifact with exactly one layer of the type `application/wasm`. `pack.sh` pushes `policy.wasm` in that form:

{{< example "policies/country-allow-list/pack.sh" >}}

- Give the script the repository and the tag, as its comment shows. The tag is the version of the definition.
- The configuration of the artifact is the empty JSON object `{}`.
- oras prints the digest of the manifest, in the line `Digest`. `oras resolve` with the tag returns it later too.
- Any tool that pushes this form will do.

The agent refuses a module larger than its [`limits.wasmBytes`](/reference/agent/#settings), 32 MiB by default. Keep the module small. Whenever the routes of a group change, Envoy reads the module again for every Wasm policy on these routes. With 200 of them and a module of 5 MB, that took 3 seconds.

### Pin the digest

- The definition names the digest of the manifest, not the checksum of the file.
- The agent pulls the module as `image@digest`. The tag does not count.
- oras writes the time of the push into the manifest, so two pushes of the same file give two digests. The annotation `org.opencontainers.image.created` fixes the time. `pack.sh` sets it to the date of the commit, so one commit gives one digest.
- A released version never changes. A fix gets a new version, with a new digest.
- `oras cp` copies the artifact into another registry and keeps the digest. A platform team that mirrors your module changes only `image` in its copy of the definition.

### Sign the module

Sign the digest with your key, so that platform teams can check that the module is yours:

{{< example "policies/country-allow-list/sign.sh" >}}

- Give the script the digest that `pack.sh` printed, never a tag.
- cosign stores the signature as a referrer of the module, in the same repository. `oras cp` with `--include-referrers` copies it along.
- cosign also writes an entry into the public log of Sigstore, which anyone can read. To keep a private policy out of it, pass `--signing-config` with a signing configuration that names no service. The subcommand `signing-config create` of cosign writes one. cosign then contacts only the registry.
- A signature without an entry in that log passes `cosign verify` only with `--rekor-threshold=0`. Tell platform teams which way you signed.

The agent checks no signature of a module. A platform team checks yours by hand, with `cosign.pub`, when it [adopts the policy](/docs/guides/platform/adopt-a-policy/). The gateway then runs the bytes that the team checked: the digest in the definition pins them, and the signed bundle pins the digest.

### Write the definition

Describe the policy in one file per version, as `<name>/<version>.yaml` next to the code. A platform team copies this file into its platform inputs:

{{< example "policies/country-allow-list/definition/country-allow-list/1.0.0.yaml" >}}

- `implementation.type` is `wasm`. `image` names the repository and the tag that you pushed, `digest` the digest that `pack.sh` printed.
- `interface` tells teams what the policy is for, what it can do and which settings it takes. [Write a policy definition](/docs/guides/custom-policies/policy-definition/) explains each field.
- Declare every capability that applies. The gateway does not hold a module to its capabilities, so platform teams read the code. Here `can-reject` holds only while `reject` is `true`.
- The name is free, but the prefix `spg-` belongs to the standard policies. A platform team may give its copy another name.
- A module reads no data files. spg reports a setting with `x-type: file` as [`DEF_ADAPTER_SCHEMA`](/reference/findings/#DEF_ADAPTER_SCHEMA).

### Say how you built it

Tell platform teams, next to the module and the definition:

- the commit of the source and the version of Go. A platform team that builds the same commit with the same Go and `build.sh` gets the same file, and can compare it with yours;
- the version of the SDK, which `go.mod` names;
- how you tested the module. `test.sh` runs the log test against the code and against the file.

{{% /steps %}}

## Check that it works

spg validate accepts the definition among the platform inputs of the examples. They hold one gateway, which allows the repository of the module in `bundle.allowedSources`, and an API that uses all five example policies:

{{< output "external-policies/validate" >}}

A platform team checks the signature with your public key, as this script does:

{{< example "policies/configuration/verify.sh" >}}

[Run Wasm policies](/docs/guides/platform/run-wasm-policies/) shows what a platform team then sets up.

## Related pages

{{< next-steps "docs/guides/custom-policies/wasm" "docs/guides/custom-policies/policy-definition" "docs/guides/platform/adopt-a-policy" "docs/guides/custom-policies/logging" "reference/custom-policy-contract" >}}
