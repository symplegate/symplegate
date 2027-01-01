---
title: "From Git to the gateway"
description: "Render, bundle, push and the agent in detail."
weight: 8
---

After the merge, four commands of gwr and an agent in every pod bring a change to the gateway. Each step does one thing, and the next step checks its result. Of the four commands, only gwr push needs the network. Only the [agent](/docs/overview/terms/#agent) sees secrets.

| Step | Runs in | Reads | Result |
| --- | --- | --- | --- |
| [gwr gateway list](/reference/cli/gwr-gateway-list/) | the pipeline | the platform and the groups | the bundles to render |
| [gwr render](/reference/cli/gwr-render/) | the pipeline | the platform and the groups | the files for Envoy, without secrets |
| [gwr bundle](/reference/cli/gwr-bundle/) | the pipeline | the files of gwr render | a bundle and its [digest](/docs/overview/terms/#digest) |
| [gwr push](/reference/cli/gwr-push/) | the pipeline | the bundle | the bundle and its tags in the registry |
| [agent](/reference/agent/) | every pod of the gateway | the registry and the secret store | the files that Envoy reads |

[How it works](/docs/overview/how-it-works/) shows the way from the pull request on. This page follows the commit `3f2c1ab9` of the sample organization to the gateway `main` in `prod`.

## Which bundles to render

The pipeline asks gwr gateway list which gateways to render in which environment:

{{< output "delivery/gateway-list" >}}

Each line is one [bundle](/docs/overview/terms/#bundle). The pipeline renders one per line, so a new gateway or environment needs no change to the pipeline.

## Render

gwr render turns the configuration of one gateway in one environment into the files that Envoy reads:

{{< output "delivery/render" >}}

gwr render found no error, so it wrote the files. The summary line names the gateway and the environment.

- **It checks first.** gwr render repeats the checks of gwr validate for everything it renders. If they find an error, it writes nothing. It also stops if the bundle would need a newer agent than the one that the `Gateway` names.
- **The files hold no secrets.** Where Envoy needs one, such as the hash of the secret of `orders-app`, a file holds a placeholder, and the manifest names its path in the [secret store](/docs/overview/terms/#secret-store). The agent puts in the value. So no secret lies in the pipeline or in the registry.
- **The dates ahead are in it.** gwr render writes the files for the [reference date](/docs/overview/terms/#reference-date), and the files that change on each later date when a [time slice](/docs/overview/terms/#time-slice) begins. The gateway changes on that date without a run of the pipeline.
- **The same commit gives the same files.** The pipeline passes the date of the commit as `--now`. A release of gwr then writes the same bytes for the same commit, on any day.

The directory `out/` holds the files and the manifest `bundle.json`, which lists each file with its SHA-256. [Bundle format](/reference/bundle/) describes both. gwr render needs no network, no Git and no secret store. With `--validation-dir`, it also writes one file per time slice that `envoy --mode validate` can check, so Envoy sees the configuration in the pipeline before a gateway gets it.

## Bundle

gwr bundle checks the directory that gwr render wrote and packs it with the [revision](/docs/overview/terms/#revision) into `bundle/`, an OCI image layout:

{{< output "delivery/bundle" >}}

- **It packs only what gwr render wrote.** Each file must match its SHA-256 in the manifest, and no other file may lie in the directory. A file that changed or appeared since, such as a `.DS_Store`, stops it.
- **The revision comes from the pipeline.** gwr reads no Git, so the pipeline names the commit with `--revision`. The agent shows it in its status, so you see which commit a gateway runs.
- **The digest names the bundle.** gwr push uploads the bundle under it, cosign signs it, and the agent checks it. [Bundle format](/reference/bundle/#digest) says when it changes.
- **The layout holds what the registry gets.** gwr push uploads its parts as they are. An agent can also read the layout from a directory, once you copy the Wasm modules of the bundle into it, as [Agent](/reference/agent/#settings) shows.

[gwr bundle](/reference/cli/gwr-bundle/) lists the checks.

## Push

gwr push uploads the bundle to the repository of the gateway and sets two tags:

{{< output "delivery/push" >}}

- **The [immutable tag](/docs/overview/terms/#immutable-tag)**, `prod-3f2c1ab9e0d4`, is the environment and the first 12 characters of the revision. It never moves, so every bundle stays in reach for a rollback.
- **The [tag](/docs/overview/terms/#tag) of the environment**, `prod`, names the bundle that the gateway should run. The agents follow it. gwr push moves it last, once the bundle is complete in the registry.

gwr push does not upload a bundle that the registry holds already. It only moves the tag. If the immutable tag names a bundle with other content, such as one that another release of gwr packed for the same commit, gwr push stops with `PUSH_TAG_CONFLICT`. It refuses a [preview](/docs/overview/terms/#preview), such as a bundle rendered with `--group`, with `BUNDLE_PARTIAL`: the agent replaces the whole configuration, so the gateway would lose every other group.

The last push wins. A registry cannot move a tag on a condition, and a revision does not say whether it is newer. So the pipeline pushes to one environment one run after the other, in the order of the commits.

Only gwr push needs a login, and the pipeline runs it only after the merge. It speaks only with the registry that `--to` names and the hosts that this registry names in its answers. [gwr push](/reference/cli/gwr-push/#registry-access) explains the login.

### Signatures

An [environment](/reference/resources/environment/) can require signed bundles with `trust.verify.bundle`. gwr holds no key, so the pipeline signs with cosign, between two runs of gwr push. A signed bundle reaches `prod` like this:

- **gwr render marks the bundle** if the mode is `enforce`, the default. gwr push without `--hold` then refuses it with `PUSH_SIGNATURE_REQUIRED`.
- **gwr push `--hold` uploads it** and sets only the immutable tag. No agent sees the bundle yet, because the tag `prod` has not moved.
- **cosign signs the digest,** never a tag, so nothing can take the place of the bundle in between.
- **gwr push `--existing prod-3f2c1ab9e0d4` moves `prod`.** It first checks that one of the signers of the environment signed the bundle. With `mode: enforce`, it moves no tag without a valid signature.

The agents [check the signature again](/docs/concepts/signing/#who-checks), against the signers in their own settings. [Sign and verify bundles](/docs/guides/platform/sign-and-verify/) shows the commands.

## The registry

The registry keeps the bundles of a gateway in one repository. `spec.bundle.repository` of the `Gateway` names it, here `registry.example.com/gateway/bundles/main`. For a gateway with `bundles`, each bundle has a repository of its own below it, such as `.../bundles/main/finance`.

In the repository, gwr push adds an immutable tag for each bundle and moves the tag of the environment:

```mermaid
flowchart LR
  push["gwr push"] -->|sets| tag["prod-3f2c1ab9e0d4"]
  push -->|moves| prod["prod"]
  agent["agent in each pod"] -->|follows| prod
  tag --> current["bundle of 3f2c1ab9"]
  prod --> current
  older["prod-… of earlier commits"] --> earlier["earlier bundles"]
```

gwr never overwrites an immutable tag, but only the registry can stop two pushes that set the same tag at the same moment. A registry can close that gap: it refuses to overwrite any tag but the tags of the environments, which have to move. ECR calls this `IMMUTABLE_WITH_EXCLUSION`, and Harbor has immutability rules that exclude tags.

## Apply

An agent runs next to Envoy in every pod of the gateway. By default, it asks the registry every 30 seconds which bundle `prod` names. If the digest differs from the bundle it runs, it applies the new one in this order:

1. **It checks the signature**, if its settings name signers, before it reads anything else. It takes the signers from its own settings, never from a bundle, so a bundle cannot vouch for itself.
2. **It checks the bundle:** that it is for this gateway and environment, that it is no preview, that the agent and its Envoy are new enough, and that every file matches its SHA-256.
3. **It fetches the Wasm modules** by their digest, and checks that every [local service](/docs/overview/terms/#local-service) that the bundle needs runs in the pod.
4. **It reads the secrets,** also those that only a later time slice needs, and puts them into the files.
5. **It writes the files in stages,** so that nothing refers to a piece that is not there yet: the connections to the backends before the routes that use them, and the routes before the listeners that lead to them. Envoy confirms each stage before the next one begins, and loads the files without a restart.
6. **It goes back** if Envoy refuses a file. It writes the previous files again, so the disk and Envoy hold the same configuration, and it reports both digests.
7. **It removes** what the new files no longer need, after [`drainTime`](/reference/agent/#settings). A request that still runs then and needs a removed piece can fail.

If a check of steps 1 to 4 fails, the agent writes nothing, and the gateway keeps what it runs. A missing or malformed hash of a client's secret is the exception: the agent applies the bundle and denies only that client. The agent checks every time slice in advance, so none of these checks can fail when a later slice begins. It then writes the files of that slice by itself, in the same stages, and fetches nothing.

[Secrets and credentials](/docs/concepts/credentials/) explains what the agent reads from the secret store, and [what happens when a value is missing](/docs/concepts/credentials/#when-a-value-is-missing). [Agent](/reference/agent/) lists its settings and status codes. [Check status and health](/docs/guides/operations/status-and-health/) shows which bundle a gateway runs, and [Troubleshooting](/docs/guides/operations/troubleshooting/#a-change-does-not-reach-the-gateway) what to do if a change does not arrive.

## Roll back

Every bundle keeps its immutable tag, so a rollback renders nothing. gwr push with `--existing` and the immutable tag of an earlier bundle moves `prod` back to it, and the agents follow. The revert in Git comes after it. [Roll back a change](/docs/guides/platform/rollback/) shows how.

## Related pages

{{< next-steps "docs/guides/platform/rollback" "docs/guides/platform/sign-and-verify" "docs/concepts/signing" "reference/cli/gwr-push" "reference/bundle" "reference/agent" >}}
