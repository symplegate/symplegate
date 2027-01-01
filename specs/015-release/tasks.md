# 015 Tasks

Work through in order, after the tasks of specs 004, 010, 011 and 014. Tick off each task when its tests pass. Tasks marked "owner" are steps of the owner of the repository, not code.

## Builds

- [x] `spg --version` (spec 001 first) and `spg-agent --version` (spec 004 first)
- [x] One place for the flags of a release build; `make build` uses it
- [x] Test: two clones in two directories give the same module, image and archives (criterion 3)
- [x] `make release-test`, and its step in the CI job `smoke`

## Wasm modules

- [x] `scripts/oras-release.txt` and the download with its checksum, as for cosign
- [x] `scripts/release-module.sh`: build with the date of the commit; the pod test loads this module (criterion 1)
- [x] `scripts/release-artifact.sh`: push, same tag with another digest fails (criteria 1 and 2)

## Images

- [x] `LICENSE`, `NOTICE` and the notices of third-party code (tasks of spec 013); they go into every image and module
- [x] Root certificates of the agent; test in the image, which holds no certificate files
- [x] `scripts/release-image.sh`: index with amd64 and arm64, labels (criterion 8)
- [x] The cluster test of spec 011 builds its images with this script

## `spg`

- [x] `scripts/release-spg.sh`: four archives and `checksums.txt` (criterion 7), the same from two clones (criterion 3)
- [x] Notes of a release from the catalog and the table of manifest features
- [ ] Before the second release: the notes say whether the bootstrap has changed since the release before (spec 011)

## Workflow

- [x] `scripts/release-check.sh` with its table of tags (criteria 4 and 6)
- [x] `scripts/catalog-digests.sh` (criterion 5; the open task of spec 014)
- [x] `release.yml`: a job for modules and validators and one for `spg`, a draft release that is published last, actions pinned by commit
- [x] `scripts/release-publish.sh` compares the files on GitHub with the build before it publishes the draft
- [x] The job after a candidate (criterion 9)
- [x] The tag family `chart/v…` (spec 016)
- [x] The tag family `sdk/v…` (criterion 11; spec 019)
- [x] A failed copy into the registry is repeated (criterion 2)
- [x] A gateway may run the agent of a candidate (specs 004, 005 and 011 first)
- [ ] (owner) Two rulesets, one for creating and one for moving and deleting (spec 013), for the tags `v*`, `wasm/**/*`, `validators/**/*`, `chart/*` and `sdk/*`, once the repository is public. There, `*` does not match a slash (documented, [GitHub Docs](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/creating-rulesets-for-a-repository))

## The first release

- [x] A candidate of the module of `spg-client-contract`, before the rename; then its definition in the catalog (the open task of spec 014)
- [x] The candidates of the two validators, before the rename, and their definitions (tasks of spec 010)
- [x] `v0.1.0-rc.1`, and `chart/v0.1.0-rc.1` (tasks of spec 016)
- [ ] (owner) After the rename (spec 013): new candidates of every artifact, in the order of spec 019 (plan, Release)
- [ ] After `v0.1.0-rc.2`: `README.md` and the pages Install spg and Project status name the new candidates, and their sentences about the old name go
- [ ] (owner) Once spec 019 is built: `sdk/v0.1.0`, the tags of the module and the validators as `1.0.0`, one pull request with their digests in the catalog and the new version of the SDK in the examples, `chart/v0.1.0`, then `v0.1.0`
- [ ] Set status in `spec.md` to "implemented"

## Documentation

- [x] Its pages on the documentation site (spec 012): Install spg downloads a release, Project status names the candidates
