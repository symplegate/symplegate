# 007 Plan

How signing and verification are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Packages

```text
internal/trust/           # Environment.spec.trust types, signer loading, mode per class, validation findings
internal/sign/            # sign and verify Sigstore bundles; key file, KMS and keyless signers
internal/sign/oci         # list referrers, read and write signature referrers (registry and OCI layout)
internal/bundle/push      # sign options, self-check, PUSH_* codes (spec 005)
internal/agent/verify     # bundle and Wasm verification, state re-check, metric (spec 004)
internal/workload/        # admission policy output, trust in the agent configuration (later spec)
```

`gwr` and `gwr-agent` share `internal/trust` and `internal/sign`, so producer and consumer use one implementation. The agent links only the verification half; signer code for KMS and keyless stays out of its binary, so its image does not grow by the KMS client libraries (assessed).

## Libraries

Assessed, to be confirmed before implementation:

| Purpose | Candidate |
| --- | --- |
| Sigstore bundle, signing and verification | `github.com/sigstore/sigstore-go` |
| KMS signers | `github.com/sigstore/sigstore/pkg/signature/kms` with the providers that are needed |
| OCI referrers, registry and layout | `oras.land/oras-go/v2` (already planned for spec 005) |
| In-memory registry with referrers for tests | `github.com/google/go-containerregistry/pkg/registry`, if its referrers support is sufficient; otherwise a `zot` container in the end-to-end tests |
| Interoperability tests | `cosign` CLI in a pinned version 3.x |

Points to check in `sigstore-go`:

- Verification of a key-based signature without a transparency log entry or a signed timestamp (cosign 3.0.4 does this offline, documented in its changelog; the matching option in `sigstore-go` is assessed only).
- Whether the bundle written by `cosign sign` for an OCI image signs the manifest digest directly or a payload that names the repository. If it names the repository, a bundle copied to another registry or repository must still verify; the agent then checks the digest, not the repository name.

## Trust in the agent

`gwr workload render` writes `trust` into `GWR_AGENT_CONFIG` as JSON, with every `trustedRoot` embedded as a JSON value instead of a path. The agent hashes the trust configuration; cached verification results in the state carry this hash and are discarded when it changes.

## Signature lookup

1. `GET /v2/<repo>/referrers/<digest>?artifactType=application/vnd.dev.sigstore.bundle.v0.3+json`.
2. Fetch at most 16 candidate signatures per digest, each at most 64 KiB, so a flood of referrers cannot slow the agent down.
3. Verify each against the class's signers; stop at the first valid one.

## Release workflow

- GitHub Actions workflow `release.yml`, triggered by the tags in concept, "Versions and Releases".
- Signing with `cosign` 3 in the workflow. Keyless needs an identity token (`id-token: write`) and a Sigstore instance: GitHub's own instance for private repositories needs GitHub Enterprise Cloud (documented); otherwise a KMS key.
- A last job verifies every published artifact with `cosign verify` against the identity documented in the release notes (acceptance criterion 13).

## Testing

- **Unit tests** for trust parsing and every `TRUST_*` finding with one fixture each.
- **Interoperability:** sign with `gwr`, verify with `cosign`; sign with `cosign`, verify with the agent's code (acceptance criterion 1).
- **Registry tests** against an in-memory registry with referrers: valid, missing, wrong key, wrong digest, too many referrers.
- **Agent tests** with a recording registry and a recording file writer for modes, rotation, Wasm cache and state re-check.
- **No network:** all tests except the release check run without network access; keyless verification uses a test trusted root and test certificates created in the test.
