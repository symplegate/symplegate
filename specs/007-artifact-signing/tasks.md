# 007 Tasks

Work through in order. Tick off each task when its tests pass. Tasks that depend on specs 004 and 005 start once those specs are approved.

The MVP part of this spec has no milestone of its own. The trust configuration came with spec 001. The groups Sign and verify and Push come with the Push milestone of spec 005, because `push --existing` verifies a signature. The group Agent comes with spec 004.

## Trust configuration

- [ ] Types for `Environment.spec.trust` in `internal/trust`, JSON Schema extension of `Environment` (spec 001 built both: the types as `model.Trust` and `model.Signer` in `internal/model`, the schema in `schemas/v1alpha1/environment.json`, and the key, regexp and trusted-root checks in `internal/trust`; left for this spec: moving the types if `internal/trust` needs them)
- [ ] Load the files that `keyless.trustedRoot` names as trusted roots; count them as used for `FILE_UNUSED` (spec 001 resolves `keyless.trustedRoot` as a named file, checks it with `TRUST_ROOT_MISSING` and counts it as used; loading the roots for verification is left, with keyless in V1)
- [ ] Findings `TRUST_SIGNER_INVALID`, `TRUST_SIGNER_UNKNOWN`, `TRUST_SIGNERS_MISSING`, `TRUST_ROOT_MISSING`, `TRUST_SIGNER_UNUSED` (spec 001 built all five in `gwr validate`)
- [x] Decisions of 2026-12-27: an Ed25519 key is `TRUST_SIGNER_INVALID`; no class `release` in the schema; `TRUST_CLASS_UNVERIFIED` for a class this release does not verify (tasks of spec 001 as well, group Trust decisions; tick them in both lists)

## Sign and verify

- [x] Test helper: sign fixtures with the `cosign` CLI in a pinned version, or with test code that writes the same bundles (test code only)
- [x] Verify the Sigstore bundle of an OCI artifact against a public key, offline: envelope, statement, predicate type and digest of the subject; ECDSA P-256 and P-384, RSA
- [x] Read signature referrers from a registry, with and without the referrers API
- [x] Read signature referrers from an OCI image layout (with spec 004)
- [x] Interoperability tests: signed with `cosign` 3, once per key type, verified by the code that `gwr` and the agent share (`make cosign`)

## Push (spec 005)

The first three are tasks of spec 005 as well; tick them in both lists.

- [x] `push --hold`: upload and immutable tag only, print digest and tag
- [x] Manifest field `signature.required`, set by `render` (built with spec 003); `PUSH_SIGNATURE_REQUIRED` for `push` without `--hold`
- [x] `push --existing --platform <path>...` verifies against the environment's bundle signers, then moves the tag and writes the receipt; `PUSH_SIGNATURE_INVALID`
- [x] `push --existing` under `warn`: the tag moves, `PUSH_SIGNATURE_INVALID` is a warning
- [x] `push --existing` without `--platform`, or without the `Environment` of the bundle: exit code 2; an `Environment` with an error: exit code 1

## Agent (spec 004)

- [x] Bundle verification with modes `enforce`, `warn`, `off`; `AGENT_SIGNATURE`; metric `gwr_agent_signature_checks_total`
- [x] Signature stored in the state, verified after a restart; `AGENT_STATE_SIGNATURE`
- [ ] Wasm module verification with cache per digest and trust hash; `AGENT_ARTIFACT_SIGNATURE` (V1)
- [x] Limits for referrers: count and size

## V1

- [ ] Keyless verification with an embedded trusted root
- [ ] Release workflow (spec 015 builds it without signatures): sign images, Wasm modules, Helm chart, `checksums.txt`; final verification job
- [ ] Pipeline templates: verify `gwr` and `cosign` before running them; `push --hold`, `cosign sign`, `push --existing`; cosign configured without public Sigstore services
- [ ] `gwr workload render --format admission-policy` for Kyverno
- [ ] Verify the Sigstore bundle of a file (`messageSignature`), for receipts (I-11, Later); `gwr catalog import` needs none (spec 014)
- [ ] Status records: agent signs with `status.signingKey`, signature before tag, `AGENT_STATUS_SIGN`; `push --wait` verifies against the manifest's `status` signers, `PUSH_STATUS_SIGNATURE`
- [ ] `TRUST_SIGNER_KEYLESS` for a keyless signer under `verify.status`
- [ ] `wasm`, `image` and `status` leave the list of `TRUST_CLASS_UNVERIFIED`, each with the task that builds its reader
- [ ] Pipeline templates: optional `cosign sign-blob` for the workload output and `cosign verify-blob` in the deploy step

## Later

- [ ] Receipts signed with `cosign sign-blob`, verified by `--promoted-from` against `promotion.signers`; `receipt` leaves the list of `TRUST_CLASS_UNVERIFIED`
- [ ] Attestations for provenance and SBOM
- [ ] Rollback protection with timestamps

## Documentation

- [x] Its pages on the documentation site (spec 012): Signatures and trust, Sign and verify bundles
