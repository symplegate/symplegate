# 005 Tasks

Work through in order. Tick off each task when its tests pass.

The group Manifest and directory is built with `gwr render` (spec 003), including the effective state at an instant, because the test of the slices needs it. The rules for paths, names, the schedule and placeholders are functions of `internal/bundle`; in `render` a violation is an internal error, and the codes `BUNDLE_PATH`, `BUNDLE_NAME`, `BUNDLE_UNLISTED_FILE`, `BUNDLE_DIGEST`, `BUNDLE_SCHEDULE` and `BUNDLE_FORMAT` come with `gwr bundle`. The groups Bundle and Push follow as their own milestone, directly after it. They read a rendered directory and change nothing in it but `revision`. The agent takes `Decode`, `Check`, `Effective`, the table of features and the reader of a layout from the same package (decided, Andreas, 2026-12-27).

## Manifest and directory

- [x] Manifest types, canonical JSON, `formatVersion` 1
- [x] Path rules and complete, sorted file list with SHA-256
- [x] Validator data with all referenced files under a path with digest (spec 009)
- [x] Canonical YAML writer for Envoy resources, as `DiscoveryResponse` without `version_info` (`internal/canonical` and `internal/render/encode.go`, with spec 003)
- [x] Name rule `a-z`, `0-9`, `-` for resources and files
- [x] Placeholder syntax and `credentials` entries; check that placeholders are whole scalars
- [x] `referenceTime` and `schedule`: differences between the slices of spec 002 under `schedule/<n>/`
- [x] Effective state at an instant, shared with the agent
- [x] Table of features for `agent.minVersion`
- [x] `BUNDLE_AGENT_VERSION`, `BUNDLE_AGENT_BEHIND`, `BUNDLE_SIZE`

## Bundle

- [x] `gwr bundle <dir> --revision <rev> -o <dir>`: verify directory, set revision, write OCI image layout
- [x] Deterministic tar+gzip, no timestamps
- [x] Findings `BUNDLE_PATH`, `BUNDLE_NAME`, `BUNDLE_UNLISTED_FILE`, `BUNDLE_DIGEST`, `BUNDLE_SCHEDULE`, `BUNDLE_FORMAT`

## Push

- [x] Upload, immutable tag, environment tag last; `PUSH_TAG_CONFLICT`; skip upload for identical digests
- [x] `--hold`: immutable tag only; `signature.required` and `PUSH_SIGNATURE_REQUIRED` (spec 007)
- [x] `--existing --platform <dir>` verifies the cosign signature against the environment's bundle signers, then moves the tag and writes the receipt; `PUSH_SIGNATURE_INVALID`. The code that verifies is in the tasks of spec 007, groups Sign and verify and Push
- [x] Receipt `push-receipt.json`
- [x] Refuse `partial: true` (`BUNDLE_PARTIAL`) and a missing revision (`BUNDLE_REVISION_MISSING`)

## Acceptance

- [x] Determinism test of the directories
- [x] Determinism test of the manifest digest
- [x] Slice test against full renders at each boundary date
- [x] Golden tests for the spec 001 example repository
- [x] Registry tests against an in-memory registry
- [x] Tests with networking disabled for `render`
- [x] Tests with networking disabled for `bundle`
- [x] Set status in `spec.md` to "implemented". Criteria 10 and 13 need the agent and are tested with spec 004

## V1

- [ ] `promotion.after` in the `Environment` (spec 001) and in the manifest, `--promoted-from`, and the findings `PROMOTION_REQUIRED`, `PROMOTION_RECEIPT`, `PROMOTION_ENVIRONMENT`, `PROMOTION_REVISION`

## Documentation

- [x] Its pages on the documentation site (spec 012): Bundle format, `gwr bundle`, `gwr push`, From Git to the gateway, Roll back a change
