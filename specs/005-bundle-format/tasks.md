# 005 Tasks

Work through in order. Tick off each task when its tests pass.

## Manifest and directory

- [ ] Manifest types, canonical JSON, `formatVersion` 1
- [ ] Path rules and complete, sorted file list with SHA-256
- [ ] Validator data with all referenced files under a path with digest (spec 009)
- [x] Canonical YAML writer for Envoy resources, as `DiscoveryResponse` without `version_info` (`internal/canonical` and `internal/render/encode.go`, with spec 003)
- [ ] Name rule `a-z`, `0-9`, `-` for resources and files; finding `BUNDLE_NAME`
- [ ] Placeholder syntax and `credentials` entries; check that placeholders are whole scalars
- [ ] `referenceTime` and `schedule`: differences between the slices of spec 002 under `schedule/<n>/`, finding `BUNDLE_SCHEDULE`
- [ ] Effective state at an instant, shared with the agent

## Bundle

- [ ] `gwr bundle <dir> --revision <rev> -o <dir>`: verify directory, set revision, write OCI image layout
- [ ] Deterministic tar+gzip, no timestamps
- [ ] Findings `BUNDLE_PATH`, `BUNDLE_UNLISTED_FILE`, `BUNDLE_DIGEST`, `BUNDLE_FORMAT`

## Push

- [ ] Upload, immutable tag, environment tag last; `PUSH_TAG_CONFLICT`; skip upload for identical digests
- [ ] `--hold`: immutable tag only; `signature.required` and `PUSH_SIGNATURE_REQUIRED` (spec 007)
- [ ] `--existing --platform <dir>` verifies the cosign signature against the environment's bundle signers, then moves the tag and writes the receipt; `PUSH_SIGNATURE_INVALID`
- [ ] Receipt `push-receipt.json`
- [ ] `--promoted-from` and findings `PROMOTION_REQUIRED`, `PROMOTION_RECEIPT`, `PROMOTION_ENVIRONMENT`, `PROMOTION_REVISION`
- [ ] Refuse `partial: true` (`BUNDLE_PARTIAL`) and empty revision (`BUNDLE_REVISION_MISSING`)

## Acceptance

- [ ] Determinism test
- [ ] Slice test against full renders at each boundary date
- [ ] Golden tests for the spec 001 example repository
- [ ] Registry tests against an in-memory registry
- [ ] Tests with networking disabled for `render` and `bundle`
- [ ] Set status in `spec.md` to "implemented"
