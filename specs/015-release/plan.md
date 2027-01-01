# 015 Plan

How releases are built and published. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Tools

| Purpose | Tool | Notes |
| --- | --- | --- |
| OCI artifacts | `oras` 1.5.0 | pinned by its SHA-256 in `scripts/oras-release.txt`, for Linux and macOS. Writes a module with its config and layer type into a layout, asks the registry for a tag, copies an artifact |
| Helm chart | Helm 4 | pinned in `scripts/helm-release.txt`, for Linux and macOS. Packs the archive; `oras` writes the manifest (spec 016, plan) |
| Images | `scripts/release-image.sh` with `scripts/release` and `oras` | `scripts/release` writes the layer, the script the configuration, `oras` the manifests and the index. No step runs a file of the image, so the arm64 image needs no emulation |
| Archives | `scripts/release`, a small Go program | writes the `tar.gz` files: owner 0, the date of the commit, no name of a user. `tar` and `gzip` write other bytes on macOS than on Linux |
| GitHub release | `gh` of the runner | `gh release create --draft`, then `gh api` publishes the draft |

One new Go dependency: the root certificates below.

## Layout

```text
.github/workflows/release.yml     # a job for modules, validators and the chart, one for the SDK, one for spg, one after a candidate
LICENSE, NOTICE                   # as spec 013 describes them
scripts/build.sh                  # one binary or module, with the flags of a release
scripts/release-source.sh         # a clone with one tag, in which a release is built
scripts/release-check.sh          # the checks before anything is published
scripts/release-artifact.sh       # build what a tag releases, push it, print its image and digest
scripts/release-module.sh         # a Wasm module as an OCI artifact, in a layout
scripts/release-image.sh          # an image for two architectures, in a layout
scripts/release-chart.sh          # the Helm chart as an OCI artifact, in a layout (spec 016)
scripts/release/                  # the Go program: tar.gz files, notices, sections of a Wasm module, the config of a chart, notes
third_party/notices/              # licenses that a module does not hold
scripts/release-sdk.sh            # a tag of the SDK, checked before the push and again in the workflow
scripts/release-spg.sh            # archives and checksums.txt
scripts/catalog-digests.sh        # every image of the catalog exists under its digest (spec 014)
scripts/release-publish.sh        # the release on GitHub: a draft, published last
scripts/release-verify.sh         # a published release used as a platform would (criterion 9)
scripts/oras.sh                   # oras: $ORAS, or the release in scripts/oras-release.txt
scripts/helm.sh                   # Helm: $HELM3 or $HELM4, or a release in scripts/helm-release.txt
test/ci/                          # the tests of release-check.sh and release.yml
test/release/                     # the tests of the other scripts, run by make release-test
```

The workflow only calls scripts, so `make release-test` runs the same steps against the registry for tests (`scripts/pod-images.txt`). `release-artifact.sh` takes the tag and reads the prefix from `catalog/catalog.go`; a registry as its second argument takes the place of the host. `release-module.sh` and `release-image.sh` build from the current tree, so the pod test and the cluster test use them without a tag.

## Notes on the implementation

- **Build flags in one place.** `make build`, `make wasm` and the release scripts build with `scripts/build.sh`, so a local build has the flags of a release.
- **The clone of a release.** `scripts/release-source.sh` makes it: a clone of the repository at the tag, without any other tag. It also switches off the settings of the machine that change a binary, and refuses another version of Go than `.tool-versions` names. The release scripts read it and then work in the clone.
- **Root certificates of the agent.** `cmd/spg-agent` imports `golang.org/x/crypto/x509roots/fallback`. The package embeds the Mozilla roots, and Go uses them when the system has none (documented, [package fallback](https://pkg.go.dev/golang.org/x/crypto/x509roots/fallback)). `x509.SystemCertPool()`, which `internal/registry` reads for `caBundle`, then returns them too. `TestRoots` checks both; `go test` runs it with the certificates of the system switched off, and `make release-test` runs it in the image.
- **Notices.** `release notices <package>` asks `go list -deps` for the packages of a binary on one system. It prints the license files of their modules and of Go, and the comments of their source files that hold a license, such as the BSD license of Google in the types of protobuf. `third_party/notices/<package>.txt` holds what a module does not, such as the origin of the root certificates. The comments of the W3C schemas that the WSDL validator embeds come last (`third_party/README.md`). A module without a license file ends the build, and so does a package of others that embeds files and has no text in `third_party/notices/`. Tables made from data of Unicode, as in `golang.org/x/text`, carry no license in their files and are not covered.
- **Date of an artifact.** The scripts take the date of the tagged commit for the files of an archive and of a layer, for the configuration of an image and for the annotations of a module and an image.
- **Asking for a tag.** `oras resolve <image>:<tag>` gives the digest or fails. Any failure other than "not found" ends the run: a registry that does not answer must not look like a free tag. For a package that does not exist yet, `ghcr.io` answers "not found" too (tested with the first candidate).
- **Result of `ci`.** `gh api repos/<repository>/actions/workflows/ci.yml/runs?head_sha=<sha>&event=push&branch=main` gives the run of a commit, and `…/actions/runs/<id>/jobs` its jobs. If one was skipped, the script asks for the first parent, too.
- **The release before.** `scripts/catalog-unchanged.sh` compares with the newest release and takes the tag of the run as an argument, to leave it out. Otherwise the check for `v0.2.0` would compare that release with itself.
- **A release is found by its number.** `gh release view <tag>` says "release not found" also if GitHub fails to answer one of its two requests (its source). So `release-publish.sh` reads the list of releases, deletes every draft of the tag and publishes the new one by its number.
- **The files of a release.** The API of GitHub gives the state and the SHA-256 of each file of a release (read on `v0.1.0-rc.1`). `release-publish.sh` compares them with the files of the build: before it publishes a draft, and when a repeated run finds the release published.
- **Two notes on the workflow.** The steps that the jobs share are YAML anchors (documented, [GitHub Docs](https://docs.github.com/en/actions/reference/workflows-and-actions/reusing-workflow-configurations#yaml-anchors-and-aliases)). A second run of a tag waits for the first (`concurrency`).
- **The SDK by its tag.** `scripts/consumer.sh` packs `sdk/` of the working tree, or takes a tag. With a tag, `go` fetches the module as from GitHub, and a setting of Git puts the clone in the place of the repository there (`url.<clone>.insteadOf`). `scripts/release-sdk.sh` runs it in the clone that `scripts/release-source.sh` makes, so the scripts and the examples are those of the tag.
- **The cluster test** (`scripts/cluster.sh`) builds its images with `scripts/release-image.sh`, for the architecture of the machine only.
- **Notes of a release.** `scripts/release` writes them from the catalog that it embeds and from the table of manifest features (`internal/bundle`, spec 004). So it runs in the tree of the tag.

## Testing

- **Reproducible builds:** a test clones the repository twice into two directories and compares the module, both binaries and the archives. The second clone also has other tags, changed files and other settings for Go. The clones hold the state of the working tree, so the test needs no commit first.
- **Against the registry for tests:** the criteria 1, 2, 5 and 8 of the spec. No test reaches `ghcr.io`.
- **The checks** of `release-check.sh` get a table of tags and repositories made in the test: a commit beside `main`, a missing golden bundle, a wrong form. A program named `gh` answers with the runs of the table.
- **The release on GitHub:** the same way. A stand-in for `gh` keeps the releases in a directory, and the test publishes a candidate, repeats it and verifies it. The stand-in can also damage or lose a file, and the release must then stay a draft.
- **The SDK:** a clone with the tag, in which a later change breaks the working tree. The stand-in for `gh` says that `ci` has passed.
- **After a candidate:** one job with the network, criterion 9. It is part of `release.yml`, not of `ci`.

## The first release

It waits for the public repository (spec, Candidates). Spec 013 names the steps before it. The builds were tried on 2027-01-01 with the commit `31f45cc2` in a throwaway clone, without a push: the consumer check passed for `sdk/v0.1.0`, every artifact built under its final version, and the `spg` of the archive imported its catalog and validated it without a finding. Not tried: `release-check.sh` with these tags.

**Three checks before the first tag.** Run them in a fresh clone of `main`.

```sh
git diff --stat v0.1.0-rc.2 HEAD -- cmd internal sdk wasm deploy schemas third_party go.mod go.sum LICENSE
mv testdata/bundles/0.1.0 "$(mktemp -d)" && sh scripts/golden-bundle.sh 0.1.0 && git status --short testdata/bundles
go list -m golang.org/x/crypto/x509roots/fallback@latest && grep x509roots go.mod
```

1. The first command may list only tests. All candidates have the same source as `v0.1.0-rc.2` in these directories (compared). If it lists code, a further candidate comes first.
2. The second makes the golden bundle again. Git then lists no file if the stored one is current. Otherwise a pull request brings the new one before the first tag.
3. The third prints the newest root certificates and those in `go.mod`. If they differ, a pull request takes the newer ones.

**Two rounds of tags.** Each tag is checked in the clone and pushed on its own (spec, Order of a release).

| Round | Commit | Tags | The next step waits for |
| --- | --- | --- | --- |
| 1 | one commit of `main` | `sdk/v0.1.0`. Once its run has passed: the module and both validators, whose runs may overlap | all four runs |
| 2 | the merge commit of the pull request with the digests | `chart/v0.1.0`, then `v0.1.0`; their runs may overlap | the run of `v0.1.0`, because the pages name the digest of its agent |

The builds are reproducible. So the digests of a round are known from a build in the clone before its tags are pushed, and the pull request after it can be prepared. They hold only for that commit.

**The message of `sdk/v0.1.0`.** It is that of the candidate, `git tag -l --format='%(contents)' sdk/v0.1.0-rc.1`, with these changes:

| In the candidate | In the release |
| --- | --- |
| `SDK v0.1.0-rc.1:` and `sdk@v0.1.0-rc.1` | `SDK v0.1.0:` and `sdk@v0.1.0` |
| The first candidate of the SDK. … Every exported name is new. | The first release of the SDK. … No exported name has changed since v0.1.0-rc.1. |
| While the repository is private, you need access to it and GOPRIVATE=… | gone |
| a version of spg after v0.1.0-rc.1 | spg 0.1.0 or newer |
| Names can still change before v0.1.0, and after it with a new minor version. | Before v1.0.0, a new minor version can change a name. |

Check the second line with `git diff sdk/v0.1.0-rc.1 HEAD -- sdk`. It was empty on `31f45cc2`.

**The check after `v0.1.0`.** The workflow verifies only candidates, so a maintainer runs the script. `gh` keeps its login, because `gh release view` refuses to work without one (tested). An empty configuration of Docker shows that the packages are public:

```sh
DOCKER_CONFIG=$(mktemp -d) sh scripts/release-verify.sh v0.1.0
```

**The introduction of the notes** (proposal; the owner sees it with the question for `v0.1.0`):

> Symplegate is a GitOps-driven API gateway built on Envoy, and this is its first release. [Install spg](https://symplegate.org/docs/get-started/install/) shows how to download and check it. [Project status](https://symplegate.org/docs/overview/status/) says what works today and what is planned.

It does not say that everything may still change: the promises of the spec hold from `v0.1.0` on. The links work once the site is online, so it is added then. `gh release view v0.1.0 --json body --jq .body` prints the notes, and `gh release edit v0.1.0 --notes-file <file>` writes them. A repeated run of the workflow leaves them as they are.

## Minutes of GitHub Actions

A release starts no job of `ci`. Assessed from the builds in a thread container with two cores: a module tag takes 2 minutes, a validator tag 3, a tag of the SDK 2, a tag of `spg` 5, and the job after a candidate 3.
