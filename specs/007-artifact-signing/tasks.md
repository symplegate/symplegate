# 007 Tasks

Work through in order. Tick off each task when its tests pass. Tasks that depend on specs 004 and 005 start once those specs are approved.

## Trust configuration

- [ ] Types for `Environment.spec.trust` in `internal/trust`, JSON Schema extension of `Environment` (spec 001 built both: the types as `model.Trust` and `model.Signer` in `internal/model`, the schema in `schemas/v1alpha1/environment.json`, and the key, regexp and trusted-root checks in `internal/trust`; left for this spec: moving the types if `internal/trust` needs them)
- [ ] Load `platform/files/trusted-roots/*.json` as trusted roots; count them as used for `FILE_UNUSED` (spec 001 resolves `keyless.trustedRoot` as a named file, checks it with `TRUST_ROOT_MISSING` and counts it as used; loading the roots for verification is left)
- [ ] Findings `TRUST_SIGNER_INVALID`, `TRUST_SIGNER_UNKNOWN`, `TRUST_SIGNERS_MISSING`, `TRUST_ROOT_MISSING`, `TRUST_SIGNER_UNUSED` (spec 001 built all five in `gwr validate`)

## Sign and verify

- [ ] Test helper: sign fixtures with `sigstore-go` or the `cosign` CLI (test code only)
- [ ] Verify a Sigstore bundle against a public key, offline
- [ ] Read signature referrers from a registry and from an OCI image layout
- [ ] Interoperability tests: signed with `cosign` 3, verified by `gwr` and the agent

## Push (spec 005)

- [ ] `push --hold`: upload and immutable tag only, print digest and tag
- [ ] Manifest field `signature.required`, set by `render`; `PUSH_SIGNATURE_REQUIRED` for `push` without `--hold`
- [ ] `push --existing --platform <dir>` verifies against the environment's bundle signers, then moves the tag and writes the receipt; `PUSH_SIGNATURE_INVALID`

## Agent (spec 004)

- [ ] Bundle verification with modes `enforce`, `warn`, `off`; `AGENT_SIGNATURE`; metric `gwr_agent_signature_checks_total`
- [ ] Signature stored in the state, verified after a restart; `AGENT_STATE_SIGNATURE`
- [ ] Wasm module verification with cache per digest and trust hash; `AGENT_ARTIFACT_SIGNATURE` (V1)
- [ ] Limits for referrers: count and size

## V1

- [ ] Keyless verification with an embedded trusted root
- [ ] Release workflow: sign images, Wasm modules, Helm chart, `checksums.txt`, catalog archive; final verification job
- [ ] Pipeline templates: verify `gwr` and `cosign` before running them; `push --hold`, `cosign sign`, `push --existing`; cosign configured without public Sigstore services
- [ ] `gwr workload render --format admission-policy` for Kyverno
- [ ] Catalog import verifies the archive signature (after open decision 12)
- [ ] Status records: agent signs with `status.signingKey`, signature before tag, `AGENT_STATUS_SIGN`; `push --wait` verifies against the manifest's `status` signers, `PUSH_STATUS_SIGNATURE`
- [ ] Pipeline templates: optional `cosign sign-blob` for the workload output and `cosign verify-blob` in the deploy step

## Later

- [ ] Receipts signed with `cosign sign-blob`, verified by `--promoted-from` against `promotion.signers`
- [ ] Attestations for provenance and SBOM
- [ ] Rollback protection with timestamps

## Documentation

- [ ] Its pages on the documentation site (spec 012): Signatures and trust, Sign and verify bundles
