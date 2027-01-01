---
title: "Signatures and trust"
description: "What can be signed, who signs and who verifies."
weight: 11
---

A signature shows that your pipeline signed a bundle with cosign, and that nobody has changed the bundle since. spg push `--existing` and the [agent](/docs/overview/terms/#agent) check the signature against the [signers](/docs/overview/terms/#signer) of the [environment](/reference/resources/environment/), before the gateway gets the bundle. spg holds no private key and signs nothing.

```mermaid
flowchart LR
  key["private key<br>in the pipeline"] --> cosign["cosign sign"]
  hold["spg push --hold"] -->|bundle| registry["registry"]
  cosign -->|signature| registry
  registry --> existing["spg push --existing"]
  registry --> agent["agent"]
  env["Environment<br>public keys"] --> existing
  env -->|spg workload render| agent
  agent --> envoy["Envoy"]
```

The private key stays in the pipeline. The public keys stand in Git, in the environment. They reach the agent through its [settings](/reference/agent/#settings), never through a bundle.

## What is signed

Symplegate checks the signatures of [bundles](/docs/overview/terms/#bundle), and of nothing else. cosign signs the [digest](/docs/overview/terms/#digest) of a bundle. The digest covers all of it, because the [manifest](/reference/bundle/#manifest) lists every file with its SHA-256 and every Wasm module with its digest. Change a file or name another module, and the bundle gets another digest, which nobody has signed.

- **The signature lies next to the bundle,** in the same repository of the registry.
- **It names the digest, not the repository.** It stays valid when you copy the bundle with its signatures into another registry.
- **It covers no secret.** The bundle holds only the paths of the secrets. The agent reads their values from the [secret store](/docs/concepts/credentials/).

## Who signs

Your pipeline signs, between two runs of spg push. spg push `--hold` uploads the bundle and sets only its [immutable tag](/docs/overview/terms/#immutable-tag). No agent sees the bundle yet. cosign then signs the digest that spg push printed, never a tag: a tag could name another bundle by the time cosign reads it. Last, spg push `--existing` moves the [tag](/docs/overview/terms/#tag) of the environment. [Sign in the pipeline](/docs/guides/platform/sign-and-verify/#sign-in-the-pipeline) shows the commands.

## Who checks

Two programs check the signature:

- **spg push `--existing`** checks before it moves the tag of the environment. It takes the signers from the `Environment` of the bundle among its `--platform` inputs.
- **The agent** checks each bundle that the tag names before it reads its manifest or any of its files. It takes the signers from its own settings, which [spg workload render](/reference/cli/spg-workload-render/) copies from the environment. So a bundle cannot vouch for itself.

Both look at the newest signatures first and stop at the first valid one. A change to `trust` reaches spg push with the merge, and an agent only with a new pod. [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/#workload-and-bundle-together) lists the changes that replace the pods.

### When the agent refuses a bundle

Under `enforce`, the default [mode](#modes), the agent refuses a bundle without a valid signature and keeps the one it runs. Here somebody has moved the tag without spg push, to a bundle that nobody has signed:

```json
{"time":"2026-12-29T13:55:58.025308587Z","level":"error","message":"the bundle has no signature; it needs one from config-pipeline-prod for sha256:1b3b9d92714b62201ed6ea1c5bc4e84dd207dc3c3be7ccb09a1ae3d83251054b","code":"AGENT_SIGNATURE","digest":"sha256:1b3b9d92714b62201ed6ea1c5bc4e84dd207dc3c3be7ccb09a1ae3d83251054b"}
```

- **The line names no revision.** The revision stands in the manifest, and the agent has not read it. `desired` in [`/status`](/docs/guides/operations/status-and-health/) has no revision either.
- **The agent logs the refusal once, but tries again:** after 1 second, then each time after twice as long, up to 5 minutes. A signature that comes late counts at the next try. [`POST /sync`](/docs/guides/operations/status-and-health/#apply-a-change-at-once) starts a try at once.
- **A new pod has no bundle to keep.** It does not become ready until the tag names a bundle with a valid signature. Its agent tries again at least every 30 seconds.

The metric `spg_agent_signature_checks_total` counts every check. About 12 seconds after the line above, it shows four checks of the unsigned bundle and one of the bundle that the gateway keeps:

```text
# HELP spg_agent_signature_checks_total Checks of signatures.
# TYPE spg_agent_signature_checks_total counter
spg_agent_signature_checks_total{class="bundle",result="missing"} 4
spg_agent_signature_checks_total{class="bundle",result="valid"} 1
```

`result` is `missing` for a bundle without a signature, and `invalid` for one whose signatures fail, such as one signed with a key that the environment does not list. A valid signature leaves no line in the log. Only this counter shows it.

### After a restart

The agent keeps the bundle and its signature in its own volume. When its container restarts, it checks the stored signature again before it uses the stored bundle. If the check fails, it discards its state and loads the bundle from the registry again. Envoy keeps serving meanwhile. Here one byte of the stored signature has changed:

```json
{"time":"2026-12-29T13:58:28.904444587Z","level":"error","message":"the agent discards its state: AGENT_SIGNATURE: the bundle has no valid signature from config-pipeline-prod; checked 1, the newest: it is missing, too long or has another digest","code":"AGENT_STATE_SIGNATURE","digest":"sha256:f3a32dc9d134a2b3443e3749548f53366235fe634913738e55e95df1f9abd172"}
```

`spg_agent_signature_checks_total` counts this check with `class="state"`. `spg_agent_in_sync` is 0 until the agent has applied the bundle again. Under `warn`, the agent reports `AGENT_SIGNATURE` as a warning and keeps its state.

## The trust of an environment

The field `trust` of an [environment](/reference/resources/environment/) says whose signature counts and what gets checked. Here `prod` trusts one signer for its bundles:

{{< example "signing/platform/environments/prod.yaml" >}}

- **`signers`** names each signer with its public key: ECDSA with P-256 or P-384, or RSA with at least 2048 bits. An Ed25519 key does not work, because cosign cannot verify its own signatures with one. spg validate reports it as `TRUST_SIGNER_INVALID`. A public key is no secret and belongs in Git.
- **`verify`** lists the classes of artifacts to check. Each class names the signers whose signature counts. One valid signature from one of them is enough.
- **`mode`** says what happens to a missing or invalid signature. Without it, the mode is `enforce`. [Modes](#modes) explains all three.

Without `trust`, spg push `--existing` and the agent check no signature, and spg validate does not warn. Whoever reviews the changes to `platform/` decides whether `prod` needs signatures.

### Classes

`verify` knows the classes `bundle`, `wasm`, `image`, `receipt` and `status`. Only `bundle` is checked. spg validate warns about every other class whose mode is `enforce` or `warn`. Here `prod` also names a signer `policy-pipeline` under `verify.wasm`:

{{< output "signing/validate-wasm" >}}

The agent warns about `verify.wasm` as well, with `AGENT_CONFIG` at its start, and checks no module. A class with `mode: off` gets no warning.

A signer with `keyless` makes no signature valid, neither for spg push nor for the agent. See [Project status](/docs/overview/status/#being-built).

## Modes

The mode of a class decides what a missing or invalid signature does:

| Mode | spg push without `--hold` | spg push `--existing` | agent |
| --- | --- | --- | --- |
| `enforce`, the default | refuses the bundle: `PUSH_SIGNATURE_REQUIRED` | moves no tag: `PUSH_SIGNATURE_INVALID` | refuses the bundle: `AGENT_SIGNATURE` |
| `warn` | moves the tag, without a warning | moves the tag and warns: `PUSH_SIGNATURE_INVALID` | applies the bundle and warns: `AGENT_SIGNATURE` |
| `off` | moves the tag | moves the tag without a check | checks nothing and asks the registry for no signature |

- **`warn` never blocks.** spg push `--existing` and the agent go on with a warning, even when the registry does not give the signatures. Under `enforce`, spg push `--existing` then ends with exit code 2. The agent reports `AGENT_REGISTRY` and tries again.
- **Under `warn`, a late signature changes nothing.** Once the agent has applied a bundle, it does not look for its signature again.
- **`off` stops the checks of a class and keeps its signers.** Leaving the class out also stops the checks.

An environment whose gateways already run unsigned bundles starts with `warn`. Under `enforce`, a new pod would not become ready, so the rollout that brings `trust` to the pods would stall. Once the tag names a signed bundle, you switch the environment to `enforce`. [Sign and verify bundles](/docs/guides/platform/sign-and-verify/) shows the order.

## The flag in the manifest

Under `enforce`, [spg render](/reference/cli/spg-render/) sets `signature.required: true` in the [manifest](/reference/bundle/#manifest). spg push without `--hold` refuses such a bundle, so no run of the pipeline can move the tag to it before cosign signs it.

- **The flag changes the digest.** The same commit gives one bundle under `enforce` and another under `warn` or `off`.
- **Only the environment decides what is checked.** spg push `--existing` and the agent do not read the flag. Under `enforce`, they also refuse a bundle from the time before signatures, such as one you roll back to. Once you sign its digest with a listed key, it counts.

## What a signature proves

A valid signature proves that the holder of a listed key signed this digest.

- **A signature belongs to one digest.** One that someone copies from another bundle does not count.
- **A key for each environment** keeps the key of `test` from signing a bundle for `prod`. The agent also refuses a bundle that was rendered for another environment.

A signature does not prove:

- **That the bundle is the newest.** Whoever can push to the repository of the bundles can move the tag back to an older bundle with a valid signature, and the agents follow it.
- **That anybody reviewed the change.** spg reads no Git. The [revision](/docs/overview/terms/#revision) in the bundle is what the pipeline passed to spg bundle. Your Git host decides who may merge. It can also require signed commits.
- **That the pod is what you expect.** The agent checks no image of its pod. Envoy checks no signature. Once the agent has written the files for Envoy, only the permissions of their volume protect them.

Whoever can push to the repository of the bundles can also hide a valid signature. spg push and the agent check at most the 16 newest signatures. A false one never counts, but 16 newer false ones keep a bundle out until somebody deletes them.

## Several signers and a new key

A class can name several signers. So you can change a key without losing the bundles that the old key signed. While the environment lists both signers, both count:

{{< change "signing/existing-rotation/platform/environments/prod.yaml" >}}

With this environment, spg push `--existing` still moves `prod` to the bundle that `config-pipeline-prod` signed. The order of a change matters, because an agent learns of a new signer only with a new pod. An agent that knows only the old key refuses what the new key signs. Once the old signer is gone, spg push and the agents refuse a bundle that only it signed:

{{< output "signing/existing-new-key" >}}

spg push finds one signature, made by a key that `prod` no longer lists. A second signature with the new key makes the bundle count again. [Change the key](/docs/guides/platform/sign-and-verify/#change-the-key) gives the order of the steps.

## Related pages

{{< next-steps "docs/guides/platform/sign-and-verify" "reference/cli/spg-push" "reference/resources/environment" "reference/agent" "docs/concepts/delivery" "docs/guides/platform/rollback" "docs/guides/operations/troubleshooting" >}}
