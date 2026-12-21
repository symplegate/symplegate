# 007 Tasks

Work through in order. Tick off each task when its tests pass. Tasks that depend on specs 004 and 005 start once those specs are approved.

## Trust configuration

- [ ] Types for `Environment.spec.trust` in `internal/trust`, JSON Schema extension of `Environment`
- [ ] Load `platform/files/trusted-roots/*.json` as trusted roots; count them as used for `FILE_UNUSED`
- [ ] Findings `TRUST_SIGNER_INVALID`, `TRUST_SIGNER_UNKNOWN`, `TRUST_SIGNERS_MISSING`, `TRUST_ROOT_MISSING`, `TRUST_SIGNER_UNUSED`

## Sign and verify

- [ ] `internal/sign`: sign a digest with a key file, write a Sigstore bundle
- [ ] Verify a Sigstore bundle against a public key, offline
- [ ] Read and write signature referrers in a registry and in an OCI image layout
- [ ] Interoperability tests with `cosign` 3 in both directions

## Push (spec 005)

- [ ] `--sign-key`, `GWR_SIGN_KEY_PASSWORD`, self-check before setting tags
- [ ] Manifest field `signature.required`, set by `render`; `PUSH_SIGNATURE_REQUIRED`
- [ ] `push --existing --platform <dir>` verifies against the environment's bundle signers; `PUSH_SIGNATURE_INVALID`

## Agent (spec 004)

- [ ] Bundle verification with modes `enforce`, `warn`, `off`; `AGENT_SIGNATURE`; metric `gwr_agent_signature_checks_total`
- [ ] Signature stored in the state, verified after a restart; `AGENT_STATE_SIGNATURE`
- [ ] Wasm module verification with cache per digest and trust hash; `AGENT_ARTIFACT_SIGNATURE` (V1)
- [ ] Limits for referrers: count and size

## V1

- [ ] Keyless verification with an embedded trusted root
- [ ] `--sign-kms` and `--sign-keyless` (after open decision 20)
- [ ] Release workflow: sign images, Wasm modules, Helm chart, `checksums.txt`, catalog archive; final verification job
- [ ] Pipeline templates: verify `gwr` before running it
- [ ] `gwr workload render --format admission-policy` for Kyverno
- [ ] Catalog import verifies the archive signature (after open decision 12)

## Later

- [ ] Signed push receipts and `promotion.signers`
- [ ] Attestations for provenance and SBOM
- [ ] Rollback protection with timestamps
