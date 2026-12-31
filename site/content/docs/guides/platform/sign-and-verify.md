---
title: "Sign and verify bundles"
description: "Let the gateway accept only what your pipeline signed."
weight: 10
---

Sign every [bundle](/docs/overview/terms/#bundle) in your pipeline, and let the gateway apply only bundles with a valid signature. gwr holds no key: cosign signs, and gwr push and the [agents](/docs/overview/terms/#agent) check.

Here the pipeline signs the bundles of the gateway `main` in `prod` as the [signer](/docs/overview/terms/#signer) `config-pipeline-prod`. The gateway runs already, with the bundle of the commit `3f2c1ab9`, which nobody signed. So the agents of `prod` first only warn about a missing signature. Once the tag `prod` names a signed bundle, you switch `prod` to `enforce`. From then on, the agents refuse an unsigned bundle.

## What you need

- cosign 3 in the pipeline. gwr is tested with cosign 3.1.7. The options of cosign differ between releases.
- A pipeline that delivers with [gwr render](/reference/cli/gwr-render/), gwr bundle and gwr push, as [From Git to the gateway](/docs/concepts/delivery/) shows.
- A login that may push to the repository of the gateway's bundles, here `registry.example.com/gateway/bundles/main`. cosign needs it too, because it stores the signature in that repository.
- A way to roll out the pods of the gateway, such as [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/).
- Access to port 8081 of the pods.

## Steps

{{% steps %}}

### Make a key pair

```sh
cosign generate-key-pair
```

cosign asks for a password, or reads it from `COSIGN_PASSWORD`. It writes the private key, encrypted with the password, to `cosign.key`, and the public key to `cosign.pub`. Keep `cosign.key` and its password in the secrets of the pipeline, never in Git.

In a key management service (KMS), the private key never leaves the service:

```sh
cosign generate-key-pair --kms awskms:///alias/config-pipeline-prod
```

The command creates the key in AWS KMS and writes its public key to `cosign.pub`. For Google Cloud and Azure, the URI starts with `gcpkms://` or `azurekms://`. For a Transit key in Vault, it starts with `hashivault://`. cosign contacts the KMS whenever it signs.

- gwr accepts ECDSA keys on the curves P-256 and P-384, and RSA keys of at least 2048 bits. It refuses an Ed25519 key, because cosign does not verify its own Ed25519 signatures.
- gwr and the agents accept only signatures made with a key, not those that cosign makes with the identity of a CI job.
- Make one key pair per environment. The key of `test` then cannot sign a bundle for `prod`.
- Sign nothing but bundles with the key. `cosign sign-blob` signs a file as it is. A file can hold the bytes that `cosign sign` signs for a bundle. Its signature would then count as a signature of that bundle.

### Name the signer in the environment

Add `trust` to the [environment](/reference/resources/environment/), with the content of `cosign.pub` as `publicKey`:

{{< example "sign-and-verify/platform/environments/prod.yaml" >}}

- `signers` gives each public key a name. A public key is no secret, so it belongs in Git.
- `verify.bundle.signers` names the signers whose signature a bundle needs. One valid signature from any of them is enough.
- `mode: warn` lets the agents apply a bundle without a valid signature, and report it. In `enforce`, the default, a new pod does not become ready while the [tag](/docs/overview/terms/#tag) of `prod` names an unsigned bundle. The rollout that brings the signers would stall. [Modes](/docs/concepts/signing/#modes) compares all three.

In `warn`, gwr render does not mark the bundles as needing a signature, so the pipeline delivers as before until you change it. For an environment whose gateways do not run yet, leave `mode` out, and skip the step [Switch to enforce](#switch-to-enforce).

### Validate

{{< output "sign-and-verify/validate" >}}

gwr validate checks the form of `trust`, for example:

- `TRUST_SIGNER_INVALID`: gwr does not accept the key, such as an Ed25519 key.
- `TRUST_SIGNER_UNKNOWN`: `verify.bundle.signers` names a signer that `signers` lacks, such as one with a typo.
- `TRUST_SIGNER_UNUSED`, a warning: no class under `verify` names the signer.

[Environment](/reference/resources/environment/#findings) lists every code. Merge the change in a pull request.

### Give the agents the signers

The agent does not read the environment. [gwr workload render](/reference/cli/gwr-workload-render/) copies `trust` into its [settings](/reference/agent/#settings), so the change needs new pods. Render the workload of each bundle again and apply it, as on [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/#render-the-workload-of-each-bundle).

The new pods apply the bundle that `prod` names, the unsigned one of `3f2c1ab9`. Each agent logs a warning for it:

```json
{"time":"2026-12-29T13:56:42.128609385Z","level":"warning","message":"the bundle has no signature; it needs one from config-pipeline-prod for sha256:7100af0a1718870c8da110968bb077f87b07bed812fdbdf13273f8886aa83dde","code":"AGENT_SIGNATURE","digest":"sha256:7100af0a1718870c8da110968bb077f87b07bed812fdbdf13273f8886aa83dde","revision":"3f2c1ab9e0d47a5c8b6e1f2d3c4b5a6978e0f1a2"}
{"time":"2026-12-29T13:56:46.785710263Z","level":"info","message":"the agent has applied the bundle","digest":"sha256:7100af0a1718870c8da110968bb077f87b07bed812fdbdf13273f8886aa83dde","revision":"3f2c1ab9e0d47a5c8b6e1f2d3c4b5a6978e0f1a2","slice":"0"}
```

The lines of the agent on this page come from runs with a real Wasm module, so their digests differ from those that the commands print.

### Sign in the pipeline

Replace the one call of gwr push in the pipeline with two calls, and let cosign sign between them. Here the pipeline delivers the next commit, `8d41c07b`.

First, gwr push `--hold` uploads the bundle and sets only its [immutable tag](/docs/overview/terms/#immutable-tag):

{{< output "sign-and-verify/hold" >}}

No agent sees the bundle yet, because the tag `prod` has not moved.

Then cosign signs the [digest](/docs/overview/terms/#digest) that gwr push printed:

```sh
cosign signing-config create --out signing-config.json
cosign sign --yes --key "$KEY" --signing-config signing-config.json \
  registry.example.com/gateway/bundles/main@sha256:1a2e8921b31ba16215f06b4b199915d73ded69688a2d5e93d4f5631ac328b77f
```

- `$KEY` is `cosign.key`, or the URI of the key in the KMS.
- The empty signing configuration keeps cosign away from the public Sigstore services, which it contacts by default. With it, cosign contacts only the registry, and the KMS if the key lies there.
- Sign the digest, not a tag, so that nobody can swap the bundle in between. `gwr push --hold --format json` gives the digest in the field `digest`.

Last, gwr push `--existing` checks the signature against the signers of `prod` and moves the tag:

{{< output "sign-and-verify/existing" >}}

`--platform` names the platform of the main branch, where gwr push finds `prod` and its signers. In `warn`, gwr push also moves the tag without a valid signature, and reports `PUSH_SIGNATURE_INVALID` as a warning. In `enforce`, it moves no tag and ends with exit code 1.

At its next look at the tag, each agent checks the signature before it reads the bundle. It logs nothing about a valid signature, only that it has applied the bundle:

```json
{"time":"2026-12-29T13:57:13.341445053Z","level":"info","message":"the agent has applied the bundle","digest":"sha256:b793456f54aa566a2bb62741865a63417aee298f2914f08bedf0395785f1c8c1","revision":"8d41c07b5e2f9a3c6d1e0b7f4a2c9e58d3b6a1f0","slice":"0"}
```

The metric `gwr_agent_signature_checks_total` counts each check: `missing` for the bundle of `3f2c1ab9`, `valid` for this one.

```text
# HELP gwr_agent_signature_checks_total Checks of signatures.
# TYPE gwr_agent_signature_checks_total counter
gwr_agent_signature_checks_total{class="bundle",result="missing"} 1
gwr_agent_signature_checks_total{class="bundle",result="valid"} 1
```

`lastError` in `/status` still names `AGENT_SIGNATURE`. It is the last code that the agent reported, not a state of the bundle that runs.

### Switch to enforce

Once the tag `prod` names a signed bundle, remove `mode: warn`:

{{< change "sign-and-verify/validate-enforce/platform/environments/prod.yaml" >}}

{{< output "sign-and-verify/validate-enforce" >}}

Merge the change and roll out the pods again. From then on:

- gwr render marks every bundle of `prod` as needing a signature, and gwr push without `--hold` refuses it with `PUSH_SIGNATURE_REQUIRED`. Your pipeline stays as it is.
- gwr push `--existing` moves no tag without a valid signature.
- The agents refuse a bundle without one. See [When a bundle has no valid signature](#when-a-bundle-has-no-valid-signature).
- A bundle from before the signatures needs one before you can return to it. See [Roll back to a bundle from before signatures](#roll-back-to-a-bundle-from-before-signatures).

{{% /steps %}}

## Check that it works

Ask the agent of each pod for its status:

```sh
curl http://localhost:8081/status
```

In `applied`, `digest` is the one that gwr push `--existing` printed, and `inSync` is `true`. `/status` has no field for the signature. In `enforce`, the agent applies no bundle without a valid signature, so the bundle in `applied` has passed the check.

The metrics of a new pod count the check:

```sh
curl -s http://localhost:8081/metrics | grep signature_checks
```

```text
# HELP gwr_agent_signature_checks_total Checks of signatures.
# TYPE gwr_agent_signature_checks_total counter
gwr_agent_signature_checks_total{class="bundle",result="valid"} 1
```

## When a bundle has no valid signature

Whoever can push to the repository can also move the tag past gwr, for example with `oras tag`. The run here differs from the steps above. A pod under `enforce` runs a signed bundle of `3f2c1ab9`. Then the tag `prod` moves to an unsigned bundle of `8d41c07b`. Under `enforce`, gwr render [marks each bundle](/docs/concepts/signing/#the-flag-in-the-manifest), so the bundle of a commit has another digest than under `warn`.

The agent refuses the unsigned bundle before it reads its content. The gateway keeps running `3f2c1ab9`. The agent logs the refusal once, with the level `error`:

```json
{"time":"2026-12-29T13:55:58.025308587Z","level":"error","message":"the bundle has no signature; it needs one from config-pipeline-prod for sha256:1b3b9d92714b62201ed6ea1c5bc4e84dd207dc3c3be7ccb09a1ae3d83251054b","code":"AGENT_SIGNATURE","digest":"sha256:1b3b9d92714b62201ed6ea1c5bc4e84dd207dc3c3be7ccb09a1ae3d83251054b"}
```

The line has no `revision`, because the agent has not loaded the bundle. If a key that `prod` does not list signed the bundle, the message is `the bundle has no valid signature from config-pipeline-prod; checked 1, the newest: no listed key made it`. gwr push `--existing` gives the same reason.

The answer of `/status`, shortened with `…`:

```json
{
  "gateway": "main",
  "environment": "prod",
  "desired": {
    "digest": "sha256:1b3b9d92714b62201ed6ea1c5bc4e84dd207dc3c3be7ccb09a1ae3d83251054b"
  },
  "applied": {
    "digest": "sha256:f3a32dc9d134a2b3443e3749548f53366235fe634913738e55e95df1f9abd172",
    "revision": "3f2c1ab9e0d47a5c8b6e1f2d3c4b5a6978e0f1a2",
    "at": "2026-12-29T13:55:28Z",
    "slice": {
      "index": 0
    }
  },
  "inSync": false,
  …
  "lastError": {
    "code": "AGENT_SIGNATURE",
    "at": "2026-12-29T13:55:58Z"
  }
}
```

`desired` has no `revision` either, and `inSync` is `false`. `gwr_agent_in_sync` is 0, so the [alert on a gateway that is behind](/docs/guides/operations/metrics/#alert-on-a-gateway-that-is-behind) fires.

A signature that comes late still counts. Once a listed key signs the digest, the agent applies the bundle at its [next try](/docs/concepts/signing/#when-the-agent-refuses-a-bundle). To make it try at once, [tell the agent to look now](/docs/guides/operations/status-and-health/#apply-a-change-at-once).

A new pod does not become ready while the tag names such a bundle. The pods that run keep serving.

## Change the key

Each agent takes the signers from its own settings, so it learns of a new key only with a new pod. Change the key in this order:

1. Make the new key pair, as in the first step.
2. List the new signer next to the old one, under `signers` and under `verify.bundle.signers`. An excerpt of `trust`, with the keys shortened:

   ```yaml
     trust:
       signers:
         - name: config-pipeline-prod
           publicKey: |
             -----BEGIN PUBLIC KEY-----
             …
         - name: config-pipeline-prod-2027
           publicKey: |
             -----BEGIN PUBLIC KEY-----
             …
       verify:
         bundle:
           signers: [config-pipeline-prod, config-pipeline-prod-2027]
   ```

   Validate, merge and roll out the pods. Each agent then accepts a signature of either key.
3. Once every pod runs with both signers, give the pipeline the new private key. In `enforce`, an agent without the new signer refuses a bundle that only the new key signed.
4. Once the tag `prod` names a bundle that the new key signed, remove the old signer from both places, then validate, merge and roll out once more. A signer left under `signers` alone gives the warning `TRUST_SIGNER_UNUSED`.

From then on, gwr push `--existing` and the agents refuse a bundle that only the old key signed. So keep the old signer as long as you may roll back to such a bundle. Or sign the digests of those bundles with the new key, as the next section shows, and remove the old signer sooner.

## Roll back to a bundle from before signatures

The new backend of `8d41c07b` fails, and you return to `3f2c1ab9`, as on [Roll back a change](/docs/guides/platform/rollback/). The pipeline delivered that bundle before `prod` had signers. gwr push `--existing` checks the signature before it moves the tag, and finds none:

{{< output "sign-and-verify/rollback" >}}

The tag stays where it was. The gateway keeps running `8d41c07b`.

The finding names the digest. Sign it with the key of a signer that `prod` lists:

```sh
cosign signing-config create --out signing-config.json
cosign sign --yes --key "$KEY" --signing-config signing-config.json \
  registry.example.com/gateway/bundles/main@sha256:149ab9dd1edde0190db14f3a105c9fce44294d7dac05a999bcae5f75db3aacc9
```

The signature does not change the bundle, so its digest and its immutable tag stay. Run the same command again:

{{< output "sign-and-verify/rollback-signed" >}}

gwr push goes by the signers that `prod` lists now, not by the [flag in the manifest](/docs/concepts/signing/#the-flag-in-the-manifest). The same steps work for a bundle that only a removed signer signed.

Then [let the gateway load it](/docs/guides/platform/rollback/#let-the-gateway-load-it).

## Related pages

{{< next-steps "docs/concepts/signing" "docs/concepts/delivery" "docs/guides/platform/rollback" "reference/cli/gwr-push" "reference/agent" >}}
