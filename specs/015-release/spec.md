# 015 Releases

Status: draft

A release publishes what a platform needs to run a gateway: the `spg` binaries, the image of the agent, the images of the validators, the Wasm modules of the standard policies and the reference Helm chart. It also publishes the SDK, with which others build policies ([spec 019](../019-external-policies/spec.md)). This spec defines these artifacts, their names, the order of a release, and the workflow that builds and publishes them. The SDK is the exception: its tag is its release (see The SDK).

Background: [docs/concept.md](../../docs/concept.md), sections "Versions and Releases" and "Components and Repository Structure". The catalog and its digests are in [spec 014](../014-catalog-import/spec.md), the validators in [spec 010](../010-validators/spec.md), the signatures of a release in [spec 007](../007-artifact-signing/spec.md), the name and the owner of the project in [spec 013](../013-open-source-release/spec.md).

Until now no spec gave the MVP a release. Spec 014 needs one: a definition of the catalog states the digest of a published artifact. Spec 007 describes a release workflow, but under V1, because it signs. This spec moves the workflow into the MVP and leaves the signatures where they are. Andreas asked for it on 2026-12-29. Its content is a proposal.

Statements are marked. **Tested** means tried on 2026-12-29 with Go 1.27.5, oras 1.5.0 and the tree of `main`. **Documented** refers to the documentation of a project. **Assessed** is neither.

## Requirements covered

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| R-15 | Releases of the tool repository | the artifacts, their names, the order and the workflow | MVP |
| E-03 | Policy catalog | the digests that the definitions of the first release state | with the MVP (spec 014) |
| F-02 | Every release artifact carries the licenses of the third-party code it contains | where the files go; their content is in spec 013 | MVP |
| F-09 | Names are final before the first public release | what waits for them, see Candidates | MVP |
| I-07 | Signed release artifacts | nothing: spec 007 adds its steps to this workflow | V1 |

## Scope

In scope:

- What a release holds, and under which names and tags.
- How each artifact is built, so that two builds of one commit give the same bytes.
- The order of a release, and what the workflow checks before it publishes.
- Who can read what a release publishes.

Out of scope:

- Signatures, provenance and SBOM (spec 007; I-07, I-12).
- What the reference Helm chart holds, how it is packaged, and the Compose setup (R-03, [spec 016](../016-helm-and-compose/spec.md)). This workflow publishes the chart.
- An image of `spg` for pipelines, and pipeline templates (G-11, V1). See Open questions.
- Documentation per release (D-07, V1).
- The Envoy image. A `Gateway` names the official one (spec 011).

## Overview

```text
tag wasm/<name>/v1.0.0 ───────► module ──► <prefix>/policies/<name>:1.0.0   ─┐
tag validators/<name>/v1.0.0 ─► image  ──► <prefix>/validators/<name>:1.0.0 ─┤ digests
                                                                             ▼
                          pull request: catalog/policy-definitions/<name>/1.0.0.yaml
                                                                             │ merged
tag v0.1.0 ─► checks ─► spg binaries, checksums.txt ──► GitHub release       ▼
                     └► image ──► <prefix>/spg-agent:0.1.0

tag chart/v0.1.0 ──► chart ──► <prefix>/charts/symplegate:0.1.0

tag sdk/v0.1.0 ──► checks in the clone ──► push: the tag is the release
```

A definition names an artifact by its digest, so the artifact comes first. `spg` carries the catalog, so its tag comes last.

## What a release publishes

| Artifact | Source | Published as | Tag in Git |
| --- | --- | --- | --- |
| `spg` | `cmd/spg` | files of a GitHub release: one archive per system, and `checksums.txt` | `v0.1.0` |
| agent | `cmd/spg-agent` | image `<prefix>/spg-agent:0.1.0` | `v0.1.0`, the same tag |
| Wasm module of a standard policy | `wasm/policies/<name>/` | OCI artifact `<prefix>/policies/<name>:1.0.0` | `wasm/<name>/v1.0.0` |
| validator | `cmd/<name>` | image `<prefix>/validators/<name>:1.0.0` | `validators/<name>/v1.0.0` |
| Helm chart | `deploy/helm/symplegate/` | OCI artifact `<prefix>/charts/symplegate:0.1.0` (spec 016) | `chart/v0.1.0` |
| SDK | `sdk/` | the Go module `github.com/<organization>/<project>/sdk` in version `v0.1.0`, which `go` fetches from the repository | `sdk/v0.1.0` |

- **`<prefix>`** is the release prefix of the catalog, `ghcr.io/<organization>` (specs 013 and 014). `catalog/catalog.go` states it once, and the workflow reads it there.
- **The tag of an image is the version without the `v`.** A `Gateway` names the agent as `<prefix>/spg-agent:0.1.0`, and `spg render` reads the version of the agent from this tag (spec 004).
- **`spg` and the agent share one version**, modules, validators, the chart and the SDK have their own (concept, Versions and Releases).
- **Systems.** The archives of `spg` are built for Linux and macOS, each on amd64 and arm64. The images are built for Linux on amd64 and arm64, as the official Envoy image is. A Wasm module is the same file on every system.
- **The first release** holds `spg` and the agent in version 0.1.0, the module `spg-client-contract` in 1.0.0, the validators `spg-oas-validation` and `spg-wsdl-validation` in 1.0.0, the chart in 0.1.0 and the SDK in 0.1.0. The other standard policies are adapters inside `spg` (spec 014, The first release).

## Builds

Two builds of one commit give the same bytes. Then anyone can build a release again and compare it with what the registry holds, which helps until release artifacts are signed (I-07, V1).

- **One tool chain.** The Go version is the one in `.tool-versions`, as in every other build.
- **Flags.** Every binary is built with `-trimpath` and `CGO_ENABLED=0`, from a clean checkout of the tagged commit. `make build` uses the same flags.
- **Why `-trimpath`.** Without it, the module `spg-client-contract` built in two directories gave two different files. With it, both builds were the same file, and so were `spg` and `spg-agent` built from two clones (tested). A build on macOS and one on Linux gave the same files, too (tested).
- **A clone with one tag.** The version that Go records depends not on the commit alone, but also on the other version tags on it and on the commits before it. With a tag `v0.0.9` on an older commit, the same commit gave another `spg`. With `v0.1.0-rc.1` and `v0.1.0` on one commit, both gave `v0.1.0` (tested). So each artifact is built in a fresh clone that holds only its own tag.
- **Not with `GOPROXY=off`.** Go then takes the version from its module cache, where an earlier build of the commit may have left another one (tested). The scripts refuse to build with this setting.
- **Without the settings of the machine.** Variables such as `GOFLAGS`, `GOARM64` and `GOFIPS140`, the file of `go env -w` and the Git configuration of the user can change a binary (tested). `SOURCE_DATE_EPOCH` and the Git attributes of the user can change the chart (tested, 2026-12-31). The scripts switch them off.
- **The commit is part of the file.** Go records the commit and whether the tree had changes. With `-buildvcs=false` the module was another file (tested). A build from a changed tree is therefore no release.
- **The version comes from the tag.** Go records the tag of the commit as the version of the main module. An `spg` built at the tag `v0.1.0-rc.1` held `v0.1.0-rc.1` (tested), which is what `internal/version` reads. No flag sets the version of `spg` and the agent. The script compares the recorded version with the tag and fails if they differ. This happens from `v2.0.0` on, until the path of the module ends in `/v2` (tested).
- **The version of a validator is set by a flag.** Its tag, such as `validators/spg-wsdl-validation/v1.0.0`, is no version of the Go module, so Go does not record it. The image is therefore built with `-ldflags "-X main.version=1.0.0"`, and the validator writes this version into its first log line and its metrics (spec 010).
- **Other systems.** `spg` builds for Linux on arm64 and for macOS on arm64 without a C compiler (tested).
- **`spg --version` and `spg-agent --version`** print the version, e.g. `spg v0.1.0`. A build that is no release prints `spg (no release)` and the commit (specs 001 and 004).

## Wasm modules

A module is published as an OCI artifact in the form that the agent and `spg render --wasm-dir` accept: a manifest with exactly one layer of the type `application/wasm` (spec 004).

```json
{
  "schemaVersion": 2,
  "mediaType": "application/vnd.oci.image.manifest.v1+json",
  "artifactType": "application/vnd.wasm.config.v0+json",
  "config": { "mediaType": "application/vnd.wasm.config.v0+json", "digest": "sha256:ca3d…", "size": 3 },
  "layers": [
    { "mediaType": "application/wasm", "digest": "sha256:a98b…", "size": 5011499,
      "annotations": { "org.opencontainers.image.title": "spg-client-contract.wasm" } }
  ],
  "annotations": {
    "org.opencontainers.image.created": "2026-12-29T10:21:08Z",
    "org.opencontainers.image.source": "https://github.com/symplegate/symplegate",
    "org.opencontainers.image.version": "1.0.0",
    "org.opencontainers.image.revision": "3f2c1ab9…"
  }
}
```

- **Build:** `GOOS=wasip1 GOARCH=wasm go build -trimpath -buildmode=c-shared`, in `wasm/`, as `make wasm` builds it today. The module of `spg-client-contract` has 4.9 MB, and 5.0 MB with its licenses (tested).
- **Push:** `oras push` with the config type and the layer type above, into an OCI image layout first. So the digest is known before the registry is asked for the tag, and `oras cp` then copies the finished artifact. `spg render --wasm-dir` read the result from an OCI image layout and wrote the digest of the manifest into the bundle (tested). The agent checks a module with the same function (its source, `ocilayout.ModuleDigest`).
- **The digest of a definition is the digest of this manifest,** not of the file (spec 003).
- **A fixed date.** `oras` writes the time of the push into the manifest, so two pushes of one file gave two digests. With the annotation `org.opencontainers.image.created` set, two pushes gave the same digest (tested). The workflow sets it to the date of the tagged commit.
- **Licenses.** The artifact has room for one file only. So the module carries `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES` itself, as three custom sections of these names. Engines skip a custom section (documented, [WebAssembly](https://webassembly.github.io/spec/core/appendix/custom.html)), and Envoy loads the module with them (tested).
- **A copy keeps the digest.** `oras cp` from one layout into another kept it (tested). A mirror of a platform and a move to another owner therefore need no new definition, only another `image` (spec 014, Mirror).

## Images

- **Content.** An image holds one binary in its root, which is its entry point, and `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES` in `/licenses/` (F-02, spec 013). It has no base image, so it holds no shell and no package manager.
- **Root certificates.** The agent reaches the registry and the secret store over TLS (spec 004, `caBundle`), and the image has no certificate file. So the public root certificates are part of the binary, through the Go module `golang.org/x/crypto/x509roots/fallback`. Go uses them if the system has none (tested in the image). They are as old as the entry in `go.mod`, which is renewed before a release (see Order of a release). A validator opens no connection and needs none.
- **No Docker.** A script packs the binary and the license files into the layer, and `oras` writes the manifests. Two builds of one commit then give the same image (tested). Docker would write other bytes with each version of its builder (assessed).
- **User and file system** are set by the pod (spec 011). The image need not name a user, and every binary runs with a read-only root file system.
- **Health check.** The configuration of an image states `/<name> --probe` as its health check, with which Docker Compose waits for a container ([spec 016](../016-helm-and-compose/spec.md)). Kubernetes ignores it.
- **Two architectures under one tag.** The tag names an index with one image for amd64 and one for arm64. The digest in a `Gateway` or in a definition is that of the index, so one configuration serves both.
- **Labels.** `org.opencontainers.image.source` names the repository, `org.opencontainers.image.version` the version and `org.opencontainers.image.revision` the commit. The first label connects the image to the repository (documented, [GitHub Docs](https://docs.github.com/en/packages/learn-github-packages/connecting-a-repository-to-a-package)), and a connected package takes the access rules of that repository (documented, [GitHub Docs](https://docs.github.com/en/packages/learn-github-packages/configuring-a-packages-access-control-and-visibility)). A module carries the same three as annotations of its manifest, and an image also as annotations of its index. The workflow published the module, the three images and the chart as candidates, and GitHub connected all five packages to the repository (tested, 2026-12-31).
- **The same build in CI.** The cluster test of spec 011 runs the agent from an image of this build, so the image of a release is not the first of its kind that runs.

## The SDK

Nothing is built for the SDK. `go` finds a module in a subdirectory by a tag with the directory in front (documented, [versions and tags](https://go.dev/ref/mod#vcs-version)), so the tag is the release. Once the repository is public, Go's module mirror can keep a version even after its tag is deleted (documented, same page), and it removes none on request (documented, [module mirror](https://proxy.golang.org)). A check that fails after the push comes too late.

- **The checks run before the push.** A maintainer creates the tag in a clone, checks it there and pushes it only then:

  ```sh
  git fetch origin
  git tag -a sdk/v0.1.0 <commit on main>
  sh scripts/release-sdk.sh sdk/v0.1.0 && git push origin sdk/v0.1.0
  ```

  The last line pushes only what has passed. If the check fails, delete the tag in the clone with `git tag -d`. A later `git push --tags` would take it along.

- **What the script checks.** The tag has a message. Its form, its commit and the result of `ci` are right, as for every tag (see The workflow). Then the consumer check of spec 019 runs against the tag: `go` fetches the version from the clone by its tag, and the five examples build outside the clone and pass their tests, three of them with this version (tested, 2027-01-01).
- **The workflow repeats the script and publishes nothing.** It fails for a bad tag that was pushed unchecked. The next version then corrects the mistake, and a `retract` line in its `sdk/go.mod` marks the wrong one. Go tells this to a user who looks for updates or runs `go get`, but not in a build (documented, [retract directive](https://go.dev/ref/mod#go-mod-file-retract)).
- **The notes are the message of the tag.** It names each exported name that has changed (spec 019, Versions). `git tag -a` asks for it. GitHub gets no release for the SDK, because that would need a job with the right to write releases.

## The release of `spg`

| File | Content |
| --- | --- |
| `spg_0.1.0_linux_amd64.tar.gz`, `…_linux_arm64…`, `…_darwin_amd64…`, `…_darwin_arm64…` | `spg`, `LICENSE`, `NOTICE`, `THIRD_PARTY_NOTICES` |
| `checksums.txt` | the SHA-256 of every archive, one line each, as `sha256sum` writes them |

- **The archives are reproducible too:** the files in a fixed order, with the date of the commit, without the name of a user.
- **The notes** name the agent image with its digest, and the modules and validators that the catalog of this release names, each with version and digest. They say which agents read the bundles of this `spg` (`agent.minVersion`, spec 004) and how to check a download. Those of a candidate add that a release includes its candidates. From the second release on they also say whether the bootstrap of Envoy has changed, because such a release restarts every gateway pod (spec 011, Rollout and bundle).
- **No changelog.** The notes on GitHub are the record of what a release changes (decided, Andreas, 2027-01-01). The title and the notes of an immutable release can still be edited (documented, [GitHub Docs](https://docs.github.com/en/code-security/supply-chain-security/understanding-your-software-supply-chain/immutable-releases)). So the first release gets an introduction on top of its notes (plan, The first release).
- **The agent has no archive.** It runs in a pod. Binaries for VMs follow with R-04 (V1).
- **The site** tells a user to download a release instead of building `spg` (spec 012, Install spg).

## Order of a release

1. **Modules and validators.** A maintainer tags each one that has changed, e.g. `wasm/spg-client-contract/v1.0.0`. The workflow publishes it and prints its `image` and `digest`, as the lines of a definition. Each tag is pushed on its own, because GitHub starts no workflow for a push of more than three tags (documented, [GitHub Docs](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#push)).
2. **Catalog.** A pull request adds a definition for each new artifact, with these lines (spec 014, rule 7: as a new version, never as a change). It states whether the version is a patch, a minor or a major one.
3. **Golden bundle and root certificates.** The same or another pull request adds `testdata/bundles/<version>/` with `scripts/golden-bundle.sh` (spec 004, Upgrades and versions). It also takes the newest root certificates of the agent, with `go get golang.org/x/crypto/x509roots/fallback@latest`. The module has no tagged versions. Dependabot takes a version of `golang.org/x/crypto` for one and fails (tested), so its list leaves the module out (spec 013, Repository settings).
4. **`spg`.** A maintainer tags the merge commit, e.g. `v0.1.0`. The workflow checks, builds and publishes.
5. **The site.** A pull request names the new version on the pages Install spg and Project status. `README.md` names none: the tag holds it as it stood before the release, and nobody can correct it there. The pull request also writes the image and the digest of the new agent into the gateways of the examples `local-gateway` and `kubernetes`. With an older agent, `spg render` warns the reader with `BUNDLE_AGENT_BEHIND` (spec 005), and the tutorials do not show that. Nothing checks this, because the site is built without the releases.

**The chart** stands outside this order, because no definition names it. A maintainer tags it when it has changed. A chart that knows a new key of the values is published before the `spg` that writes this key (spec 016, Schema). After its tag, a pull request names the new version on the pages Project status, Helm chart, Deploy to Kubernetes and Deploy a first gateway to Kubernetes.

**The SDK** stands outside this order, too. Its tag comes before the policies that name the new version in their `go.mod`, such as the examples of spec 019. After the tag, a pull request writes that version into them. In the first release, the pull request with the digests does this, too. The modules and validators of this repository need no tag of the SDK: they build with `sdk/` of the same commit.

**Before the push of a tag**, the maintainer checks it in the clone, as for the SDK. Once the repository is public, a ruleset lets nobody move or delete a tag (see The workflow). A check that fails after the push then comes too late.

```sh
git fetch origin
git checkout --detach <commit on main>
git tag v0.1.0
sh scripts/release-check.sh v0.1.0 && sh scripts/catalog-digests.sh && git push origin v0.1.0
```

The first script needs a login with `gh`. Only a tag `v…` needs the second, which compares the checked-out catalog with the registry. If a check refuses the tag, delete it in the clone with `git tag -d`.

Step 1 is skipped if no module and no validator has changed. A release of a module alone ends with step 2: platforms get the new definition with the next `spg`.

## The workflow

One workflow, `release.yml`, starts for a tag of one of the five forms. Its steps are scripts, so tests run the same steps against the registry for tests.

**Before it publishes anything**, the workflow checks:

| Check | Tags |
| --- | --- |
| the tag has the form of its family, and its version is a semantic version | all |
| the commit lies on `main` | all |
| the workflow `ci` has run every job on this commit and ended with success | all |
| the name is a directory below `wasm/policies/`, or a command below `cmd/` | modules, validators |
| the commit holds the chart | `chart/v…` |
| the tag has a message, the commit holds the script that checks the SDK, and the five examples build outside the clone and pass their tests, three of them with this version | `sdk/v…` |
| every image that the catalog names exists in the registry under the digest that its definition states, and every image of a local service holds amd64 and arm64 (spec 014, Check at the release) | `v…` |
| `testdata/bundles/<version>/` exists | `v…` without a pre-release part |
| no definition has changed since the release before (`scripts/catalog-unchanged.sh`) | `v…` |

- **No second run of the tests.** `ci` has run every check for the commit when it was merged. The workflow asks GitHub for the result instead of repeating 20 minutes of jobs.
- **A commit that changes only documents** runs only the first job of `ci`, and the others are skipped (spec 001, plan). `ci` then ends with success even if the commit before it failed (tested on `main`). So the workflow goes back to the newest commit for which no job was skipped, and every commit on the way must have passed.
- **A tag is never overwritten.** The registry lets a workflow move a tag. Before a push, the workflow asks for the tag. If it exists with the digest it is about to push, the step is done, so a run can be repeated. If it exists with another digest, the run fails.
- **Rights.** The workflow may write packages and releases and read the runs of `ci` (`packages: write`, `contents: write`, `actions: read`), and nothing else. Only the job for `spg` may write releases, and the job for the SDK may write nothing. The workflow reads no secret other than the token of its run. Its actions are pinned by commit (spec 013), and it reads no cache, because the other workflows can write one.
- **Order inside a run.** Everything is built before the first push. The GitHub release is created as a draft and published last, so a failed run leaves no release that looks complete. Before it publishes the draft, the run compares the files that GitHub holds with those it has built. From an immutable release (spec 013, Repository settings), nobody can take a file back.
- **A run can be repeated.** It replaces a draft that an earlier run has left. A published release stays as it is: the run passes if the release has the same archives, and fails otherwise. A run that is repeated late does not make an older version the latest release. Never publish a draft by hand: it can lack files.
- **A repeat is possible for 30 days**, and always with the same commit (documented, [GitHub Docs](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/re-run-workflows-and-jobs)). If the mistake lies in the commit, the version is lost, and the next one follows.
- **A tag `v1.2.3` freezes the catalog, even without a release.** `scripts/catalog-unchanged.sh` knows only tags and takes it for the newest release. To correct a definition then takes a new version of it (tested). Until the run has pushed the agent, the owner may delete the tag instead (proposal): switch off the ruleset that protects it, delete it, switch the ruleset on again. The next tag takes the next number, because Go's module mirror can keep the commit of the old one.
- **A failed copy is repeated.** `oras` sends the manifests of amd64 and arm64 at the same time. On the first push of a validator, ghcr.io took one and denied the other. The same run, started again, pushed the rest (observed, 2026-12-31). According to a report about the same error, the registry creates a package with its first manifest and denies others until the repository has access to it ([NVIDIA/aicr #3518](https://github.com/NVIDIA/aicr/pull/3518)). So the workflow copies up to four times, with 30 seconds of waiting in all. A copy skips what the registry already holds.
- **Who may tag** is a setting of the repository: one ruleset lets only maintainers create tags of the five forms, and a second lets nobody move or delete one (spec 013, Repository settings). GitHub offers rulesets for a private repository only in a paid plan (tested: its API refuses one). While the repository was private, everyone with write access could set and move a tag.
- **Signatures** are further steps of this workflow, after the push and before the release is published (spec 007, V1).

## Candidates

A version with a pre-release part, such as `v0.1.0-rc.1` or `wasm/spg-client-contract/v1.0.0-rc.1`, is a candidate. The workflow publishes it like a release, and GitHub marks a candidate of `spg` as a pre-release.

- **The agent of a candidate runs.** A `Gateway` may name `spg-agent:0.1.0-rc.1` (spec 011), and this agent applies the bundles of its `spg` (spec 004, Upgrades and versions). So a candidate can be tried on a gateway before the release.
- **A candidate does not freeze the catalog.** Rule 7 of spec 014 counts from the newest tag of the form `v1.2.3`, and `scripts/catalog-unchanged.sh` skips every other tag (its source). A definition may still change after a candidate.
- **The service name of a validator candidate leaves out the pre-release part** (decided, Andreas, 2026-12-30). The tag `validators/spg-oas-validation/v1.0.0-rc.1` gives the image `spg-oas-validation:1.0.0-rc.1`, and its service is `spg-oas-validation-1-0-0` (spec 010, Releases). A gateway therefore runs one candidate of a version at a time: `1.0.0-rc.2` replaces `1.0.0-rc.1` under the same name, and `1.0.0` replaces the last candidate.
- **Everything before `v0.1.0` is a candidate.** The owner, the project and the short name stand in every `image` of the catalog, in every `Gateway`, in what platforms import and in the path of the SDK, which every policy built with it imports. `v0.1.0` fixes them. Until then `spg`, the modules, the validators, the chart and the SDK get candidates only, and the definition `1.0.0.yaml` of a policy names its newest candidate.
- **Spec 019 needs new candidates.** It moves code of the module and the validators into the SDK, which changes their bytes, and `spg` learns the service of its own. Its plan names the order of all candidates after the rename: the SDK, the module and the validators, the chart, then `spg`.
- **The rename needs new candidates, too** (spec 013, What the rename changes). The names stand in the bytes of every artifact, so no artifact can be copied to the new prefix. Those published before the rename are deleted before the repository becomes public (decided, Andreas, 2027-01-01; spec 013, Order of the steps).
- **The first release** then tags `sdk/v0.1.0` first (decided, Andreas, 2027-01-01), publishes each module and validator as `1.0.0`, writes their digests into the catalog and tags `chart/v0.1.0` and `v0.1.0`. The plan names the steps.
- **The first release comes after the repository and its packages are public** (decided, Andreas, 2027-01-01). No date is set: the repository becomes public with the candidates (spec 013, Order of the steps). Three promises start with `v0.1.0`: no definition of the catalog changes any more (spec 014, rule 7), every later agent reads its bundles (spec 004, Upgrades and versions), and the contract for custom policies only grows (spec 019, Versions). Before the switch they would bind the project, and nobody could download the release. Until then `v0.1.0-rc.2` is the newest version. If code changes after it, a further candidate comes before the first release (proposal).

## Private and public

- **A package starts private.** A package takes the access rules of the repository it is connected to, but not its visibility (documented, GitHub Docs as above). So the first package of a new policy needs the owner, who makes it public. Until then the agent pulls the module with `registry.authFile` (spec 004) and the cluster the image with `pod.imagePullSecrets` (spec 011).
- **Public is for good.** A public package can be pulled without a login, and it cannot be made private again (documented, as above). The workflow never changes the visibility. The owner does it, for the packages of the candidates on the day on which the repository becomes public (spec 013, Order of the steps).

## Acceptance criteria

Criteria 1 to 8 run against the registry for tests, without the network.

1. The steps for a tag `wasm/spg-client-contract/v1.0.0` publish a manifest of the form above. `spg render --wasm-dir` accepts a layout copied from the registry, and the agent of the pod test loads the module from it.
2. Run twice for the same tag, the steps push once and report the same digest twice. If the tag exists in the registry with another digest, they fail and push nothing. If the registry denies a manifest once, they copy again and pass. If it denies every copy, they fail.
3. Two clones of one commit, in two directories, give the same module, the same `spg`, the same `spg-agent` and the same archives, byte for byte.
4. A tag on a commit that is not on `main`, a tag `wasm/nope/v1.0.0`, a tag `v0.1` and a tag whose commit `ci` has not passed each fail before anything is built.
5. With a catalog that names an image the registry lacks, or under another digest, the steps for `v0.1.0` fail and name the definition. So do those for a local service whose image lacks arm64.
6. `v0.1.0` fails without `testdata/bundles/0.1.0/`. `v0.1.0-rc.1` passes without it.
7. Every archive holds `spg`, `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES`, and `sha256sum -c checksums.txt` passes. The `spg` of the archive for this system prints `spg v0.1.0` for `--version`.
8. The image of the agent holds its binary and the three license files, and nothing else. In it the agent trusts the public root certificates. The index holds amd64 and arm64. The cluster test of spec 011 passes with this image.
9. After a candidate is published, a job pulls every artifact that the release notes name by its digest, and `spg catalog import` followed by `spg validate` passes on an empty platform with the `spg` of the release. This job needs the network.
10. `scripts/catalog-unchanged.sh` passes for a changed definition after `v0.1.0-rc.1` and fails for one after `v0.1.0`.
11. `scripts/release-sdk.sh` passes for a tag `sdk/v0.1.0-rc.1` that exists only in the clone, whatever else the working tree holds. It fails for a tag `sdk/v2.0.0`, because the path of the module does not end in `/v2`. It also fails for a tag without a message, for one on a commit beside `main`, and for the tag of another family.

## Alternatives considered

| Alternative | Why not |
| --- | --- |
| Run every check of `ci` again in the release workflow | about 20 minutes for each tag, for a commit that has passed them |
| One tag for everything, modules and validators with the version of `spg` | a new `spg` would give every module a new digest and every validator a new service name (spec 010, Releases), without a change in them |
| A release on GitHub for each version of the SDK | its job would need the right to write releases, for a text that the tag can hold |
| The workflow writes the digests into the catalog and opens the pull request | the pull request states what a change means for a configuration (spec 014), which a person decides; the workflow would need the right to write to the repository |
| Publish from a maintainer's machine | no record of what ran, and the artifacts depend on that machine |
| Set the version of `spg` and the agent with `-ldflags` | Go records it from the tag already, and `internal/version` reads it |
| A base image with root certificates, pinned by its digest | the image would hold files that nobody needs, and a reader could not see from `go.mod` how old the certificates are |
| Build the images with `docker buildx` | the bytes depend on the version of the builder, and the default builder of a machine cannot write one index for two architectures (assessed) |
| Wait with every release until name and owner are decided | nothing could be tested end to end before; candidates do not bind the names |

## Changes needed in other specs

| Spec | Change | State |
| --- | --- | --- |
| concept | feature R-15; Versions and Releases names the tags of images and the candidates; the layout of the tool repository gets `release.yml` and the release scripts | in this pull request |
| 014 | The first release and its two open tasks point here for the order and the check | in this pull request |
| 007 | its release workflow is the one of this spec; spec 007 adds the signing steps (V1) | in this pull request |
| 010 | the task for the images of the validators points here | open: a CLI session is changing the files of spec 010 |
| 013 | the first release of its step 9 is `v0.1.0`; candidates come before; the notices go into every archive and image as described here | in this pull request |
| 004, 005, 011 | a `Gateway` may name the agent of a candidate, and `agent.minVersion` of a release stands for its candidates too | with the implementation |
| 001 | `spg --version` | with the implementation |
| 004 | `spg-agent --version` | with the implementation |
| 011 | the cluster test uses the image build of this spec | with the implementation |
| 012 | Install spg downloads a release; Project status names the candidates | with the implementation |

## Open questions

1. **An image of `spg` for pipelines.** The concept lists one. A GitLab job needs a shell in its image, so this image would need a base system that must be kept up to date. Proposal: none in the MVP; a pipeline downloads the archive and compares its checksum.
2. **Windows.** `spg` compiles for it (tested), but no test runs there, and some tests are for Unix only. Proposal: no archive for Windows until someone needs one.
