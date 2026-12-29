# 015 Tasks

Work through in order, after the tasks of specs 004, 010, 011 and 014. Tick off each task when its tests pass. Tasks marked "owner" are steps of the owner of the repository, not code.

## Builds

- [x] `gwr --version` (spec 001 first) and `gwr-agent --version` (spec 004 first)
- [x] One place for the flags of a release build; `make build` uses it
- [x] Test: two clones in two directories give the same module and binaries (criterion 3); the archives follow with `scripts/release-gwr.sh`
- [x] `make release-test`, and its step in the CI job `smoke`

## Wasm modules

- [x] `scripts/oras-release.txt` and the download with its checksum, as for cosign
- [x] `scripts/release-module.sh`: build with the date of the commit; the pod test loads this module (criterion 1)
- [x] `scripts/release-artifact.sh`: push, same tag with another digest fails (criteria 1 and 2)

## Images

- [ ] `build/gwr-agent/Dockerfile` and `build/validator/Dockerfile`: binary, `LICENSE`, `NOTICE`, the notices of spec 013
- [ ] Root certificates of the agent; test with an image that holds no certificate files
- [ ] `scripts/release-image.sh`: index with amd64 and arm64, labels, same tag with another digest fails (criterion 8)
- [ ] The cluster test of spec 011 builds its images with this script

## `gwr`

- [ ] `scripts/release-gwr.sh`: four archives and `checksums.txt` (criterion 7), the same from two clones (criterion 3)
- [ ] Notes of a release from the catalog and the table of manifest features

## Workflow

- [ ] `scripts/release-check.sh` with its table of tags (criteria 4 and 6)
- [ ] `scripts/catalog-digests.sh` (criterion 5; the open task of spec 014)
- [ ] `release.yml`: one job per tag family, a draft release that is published last, actions pinned by commit
- [ ] The job after a candidate (criterion 9)
- [ ] (owner) A ruleset for the tags `v*`, `wasm/*` and `validators/*`

## The first release

- [ ] Tag `wasm/gwr-client-contract/v1.0.0-rc.1`; then its definition in the catalog (the open task of spec 014)
- [ ] The candidates of the two validators and their definitions (tasks of spec 010)
- [ ] `v0.1.0-rc.1`
- [ ] (owner) Once the names are final (spec 013, F-09): the tags of the module and the validators as `1.0.0`, their digests in the catalog, then `v0.1.0`
- [ ] Set status in `spec.md` to "implemented"

## Documentation

- [ ] Its pages on the documentation site (spec 012): Install gwr downloads a release, Project status names the candidates
