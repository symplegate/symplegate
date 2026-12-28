---
title: "Roll back a change"
description: "Return to the previous version in a minute."
weight: 11
---

Move the [tag](/docs/overview/terms/#tag) of an environment back to the [bundle](/docs/overview/terms/#bundle) that it named before. The gateway runs the previous version within a minute, and nothing is rendered again.

Here the pipeline delivered two commits to the gateway `main` in `prod`. The second, `8d41c07b`, sends the requests of the API `invoices` in `prod` to a new backend:

{{< example "rollback/8d41c07b/groups/billing/group.prod.yaml" >}}

The new backend fails, and so do the requests of `orders-app`. You return to the bundle of the commit before, `3f2c1ab9`, and revert the change in Git afterwards.

## What you need

- The repository of the gateway's bundles, here `registry.example.com/gateway/bundles/main`. `spec.bundle.repository` of the `Gateway` names it. For a gateway with `bundles`, add `/` and the name of the bundle.
- A login that may push to this repository, in the file that `docker login` writes. gwr push starts no credential helper, so the file itself must hold the login. See [gwr push](/reference/cli/gwr-push/#registry-access).
- A checkout of the main branch of your configuration repository, for `--platform`.
- Access to port 8081 of the pods of the gateway.

## Steps

{{% steps %}}

### Find the previous bundle

Every bundle keeps an [immutable tag](/docs/overview/terms/#immutable-tag): the environment, a hyphen and the first 12 characters of its [revision](/docs/overview/terms/#revision). Each run of the pipeline rendered, packed and pushed its commit, and gwr push printed the tags:

{{< tabs >}}
{{< tab name="3f2c1ab9" >}}
{{< output "rollback/push-3f2c1ab9" >}}
{{< /tab >}}
{{< tab name="8d41c07b" >}}
{{< output "rollback/push-8d41c07b" >}}
{{< /tab >}}
{{< /tabs >}}

The second push moved `prod` to the bundle of `8d41c07b`. The bundle before it has the immutable tag `prod-3f2c1ab9e0d4` and the [digest](/docs/overview/terms/#digest) `sha256:aa5f5b96…`.

Two other places name the tag:

- **The [receipt](/reference/cli/gwr-push/#receipt).** gwr push writes `push-receipt.json` into the directory that holds `bundle/`. Its `tags` hold the immutable tag first. If your pipeline keeps the file of each run, `jq -r '.tags[0]' push-receipt.json` prints the tag.
- **The registry.** It lists the tags of every bundle in the repository:

  ```sh
  oras repo tags registry.example.com/gateway/bundles/main
  ```

  Each tag `prod-…` holds the first 12 characters of a revision, and `git log` shows which commit came before.

### Move the tag back

The last push wins. Wait until no run of your pipeline delivers to `prod`. A run that ends after your command moves the tag again.

Then name the immutable tag with `--existing`. On this page both commits lie side by side, in the directories `3f2c1ab9/` and `8d41c07b/`, so `--platform` names `8d41c07b/platform/`. In your checkout it is `platform/`:

{{< output "rollback/rollback" >}}

gwr push finds the bundle in the registry, uploads nothing and moves `prod` to it. The line names the digest of the first push and both tags. gwr push writes `push-receipt.json` into the current directory.

- `--platform` names the platform of the main branch. gwr push uses only the environment of the bundle from it, so a mistake in another resource does not stop the rollback. A file that is no valid YAML does, because it could hold the environment.
- If the environment sets `trust.verify.bundle`, gwr push first checks the signature of the bundle against its signers. With `mode: enforce`, the default, it moves no tag without a valid one and reports `PUSH_SIGNATURE_INVALID`. Your pipeline signed the bundle when it delivered it. The check fails for a bundle from the time before signatures, or for one whose signer you have removed since. Then [sign its digest](/reference/cli/gwr-push/#push-a-bundle-that-needs-a-signature) with the key of a listed signer, and run the command again. Keep a signer as long as one of its bundles may be the target of a rollback.
- gwr push ignores fields of the manifest that it does not know. So it also moves the tag to a bundle that another release of gwr packed.

A change can reach several gateways and environments. Each gateway has a repository of its own, and so does each bundle of a gateway with `bundles`. Each environment has a tag in it. Move every tag that got the change.

`--existing` takes the immutable tag as gwr push printed it. With the whole hash of the commit, it finds no tag and ends with exit code 2:

{{< output "rollback/rollback-whole-hash" >}}

### Let the gateway load it

The agent in each pod looks at the tag every 30 seconds, unless its settings name another interval. To load the bundle at once, [tell the agent of every pod to look now](/docs/guides/operations/status-and-health/#apply-a-change-at-once):

```sh
curl -X POST http://localhost:8081/sync
```

The agent checks the old bundle as it checks a new one, with its signature. The bundle names its Wasm modules by digest, and the agent fetches them again from their registry, so they return with it as long as the registry keeps them. It also holds its later [time slices](/docs/overview/terms/#time-slice), and the agent applies the one of today, not the one of the day the bundle was rendered.

Some things are not in the bundle and stay as they are:

- **Secrets.** The agent reads them from the [secret store](/docs/overview/terms/#secret-store), with their current values. A [pinned version](/docs/concepts/credentials/#when-a-secret-changes) is the exception: the old bundle names the old version, and the agent reads that one. So if the change raised the `version` of a client, the old secret counts again, and the new one does not. If you removed a value from the store with the change, and the old bundle needs it, write it back first. Without it, the agent refuses the bundle, or for the hash of a client denies that client.
- **The pods.** The images of Envoy, of the agent and of the services next to Envoy, and the settings of the agent, come from the deployment of the gateway. If the old bundle needs a service that the pod no longer runs, the agent refuses it with `AGENT_SERVICE_MISSING`.

### Revert the change in Git

The main branch still holds `8d41c07b`. The next run of the pipeline renders the main branch, and its push moves `prod` forward to the new backend again. So revert the commit, in a pull request like any other change:

```sh
git revert 8d41c07b5e2f9a3c6d1e0b7f4a2c9e58d3b6a1f0
```

After the merge, the pipeline delivers the revert as a bundle with an immutable tag of its own. It holds the configuration of `3f2c1ab9` again.

{{% /steps %}}

## Check that it works

Ask the agent of each pod for its status:

```sh
curl http://localhost:8081/status
```

In `applied`, `digest` is the one that gwr push printed, `sha256:aa5f5b96…`, and `revision` is `3f2c1ab9e0d47a5c8b6e1f2d3c4b5a6978e0f1a2`. `inSync` is `true`. [Check status and health](/docs/guides/operations/status-and-health/) explains the other fields.

## Related pages

{{< next-steps "docs/concepts/delivery" "reference/cli/gwr-push" "docs/guides/operations/status-and-health" >}}
