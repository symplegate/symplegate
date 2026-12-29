# 015 Plan

How releases are built and published. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Tools

| Purpose | Tool | Notes |
| --- | --- | --- |
| OCI artifacts | `oras` 1.5.0 | pinned by its SHA-256 in `scripts/oras-release.txt`, for Linux and macOS. Writes a module with its config and layer type into a layout, asks the registry for a tag, copies an artifact |
| Images | `scripts/release-image.sh` with `scripts/release` and `oras` | `scripts/release` writes the layer, the script the configuration, `oras` the manifests and the index. No step runs a file of the image, so the arm64 image needs no emulation |
| Archives | `scripts/release`, a small Go program | writes the `tar.gz` files: owner 0, the date of the commit, no name of a user. `tar` and `gzip` write other bytes on macOS than on Linux |
| GitHub release | `gh` of the runner | `gh release create --draft`, then `gh release edit --draft=false` |

One new Go dependency: the root certificates below.

## Layout

```text
.github/workflows/release.yml     # one job per tag family
LICENSE, NOTICE                   # as spec 013 describes them
scripts/build.sh                  # one binary or module, with the flags of a release
scripts/release-source.sh         # a clone with one tag, in which a release is built
scripts/release-check.sh          # the checks before anything is published
scripts/release-artifact.sh       # build what a tag releases, push it, print its image and digest
scripts/release-module.sh         # a Wasm module as an OCI artifact, in a layout
scripts/release-image.sh          # an image for two architectures, in a layout
scripts/release/                  # the Go program: tar.gz files, notices, sections of a Wasm module, notes
third_party/notices/              # licenses that a module does not hold
scripts/release-gwr.sh            # archives and checksums.txt
scripts/catalog-digests.sh        # every image of the catalog exists under its digest (spec 014)
scripts/oras.sh                   # oras: $ORAS, or the release in scripts/oras-release.txt
test/release/                     # the tests of these scripts, run by make release-test
```

The workflow only calls scripts, so `make release-test` runs the same steps against the registry for tests (`scripts/pod-images.txt`). `release-artifact.sh` takes the tag and reads the prefix from `catalog/catalog.go`; a registry as its second argument takes the place of the host. `release-module.sh` and `release-image.sh` build from the current tree, so the pod test and the cluster test use them without a tag.

## Notes on the implementation

- **Build flags in one place.** `make build`, `make wasm` and the release scripts build with `scripts/build.sh`, so a local build has the flags of a release.
- **The clone of a release.** `scripts/release-source.sh` makes it: a clone of the repository at the tag, without any other tag. It also switches off the settings of the machine that change a binary, and refuses another version of Go than `.tool-versions` names. The release scripts read it and then work in the clone.
- **Root certificates of the agent.** `cmd/gwr-agent` imports `golang.org/x/crypto/x509roots/fallback`. The package embeds the Mozilla roots, and Go uses them when the system has none (documented, [package fallback](https://pkg.go.dev/golang.org/x/crypto/x509roots/fallback)). `x509.SystemCertPool()`, which `internal/registry` reads for `caBundle`, then returns them too. `TestRoots` checks both; `go test` runs it with the certificates of the system switched off, and `make release-test` runs it in the image.
- **Notices.** `release notices <package>` asks `go list -deps` for the packages of a binary on one system. It prints the license files of their modules and of Go, and the comments of their source files that hold a license, such as the BSD license of Google in the types of protobuf. `third_party/notices/<package>.txt` holds what a module does not, such as the origin of the root certificates. The comments of the W3C schemas that the WSDL validator embeds come last (`third_party/README.md`). A module without a license file ends the build, and so does a package of others that embeds files and has no text in `third_party/notices/`. Tables made from data of Unicode, as in `golang.org/x/text`, carry no license in their files and are not covered.
- **Date of an artifact.** The scripts take the date of the tagged commit for the files of an archive and of a layer, for the configuration of an image and for the annotations of a module and an image.
- **Asking for a tag.** `oras resolve <image>:<tag>` gives the digest or fails. Any failure other than "not found" ends the run: a registry that does not answer must not look like a free tag. How `ghcr.io` answers for a package that does not exist yet is assessed; if it refuses instead, the first run of each package fails and pushes nothing.
- **Result of `ci`.** `gh api repos/<repository>/commits/<sha>/check-runs`, filtered by the workflow `ci`. A commit that changes only documents runs only the job `smoke`; the jobs that were skipped count as passed, because the commit before it ran them.
- **The cluster test** (`scripts/cluster.sh`) builds its images with `scripts/release-image.sh`, for the architecture of the machine only.
- **Notes of a release.** `scripts/release` writes them from the catalog that it embeds and from the table of manifest features (`internal/bundle`, spec 004). So it runs in the tree of the tag.

## Testing

- **Reproducible builds:** a test clones the repository twice into two directories and compares the module, both binaries and the archives. The second clone also has other tags, changed files and other settings for Go. The clones hold the state of the working tree, so the test needs no commit first.
- **Against the registry for tests:** the criteria 1, 2, 5 and 8 of the spec. No test reaches `ghcr.io`.
- **The checks** of `release-check.sh` get a table of tags and repositories made in the test: a commit beside `main`, a missing golden bundle, a wrong form.
- **After a candidate:** one job with the network, criterion 9. It is part of `release.yml`, not of `ci`.

## Minutes of GitHub Actions

A release starts no job of `ci`. Assessed from the builds in a thread container with two cores: a module tag takes 2 minutes, a validator tag 3, a tag of `gwr` 5, and the job after a candidate 3.
