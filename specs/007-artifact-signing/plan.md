# 007 Plan

How signing and verification are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Packages

```text
internal/trust/           # Environment.spec.trust: checks (built with spec 001), signer loading, mode per class
internal/bundle/sign      # verify Sigstore bundles against keys and keyless identities, list and read signature referrers (registry and OCI layout); no signing code
internal/bundle/push      # --hold, --existing with verification, PUSH_* codes (spec 005)
internal/agent/verify     # bundle and Wasm verification, state re-check, metric (spec 004)
internal/agent/status     # sign status records with the key from the secret store (V1, I-14)
internal/workload/        # admission policy output, trust in the agent configuration (later spec)
```

`gwr` and `gwr-agent` share `internal/trust` and `internal/bundle/sign`, so both verify the same way. The plans of specs 004 and 005 and the concept name the package `internal/bundle/sign`; it also verifies Wasm modules, status records and files. `internal/bundle` itself must not import it, because that package stays without dependencies (`make guard-imports`). `gwr` never signs (decided, open decision 20). The agent signs only its own status records (V1), with a key from the secret store, so neither binary needs KMS client libraries.

## Libraries

Assessed, to be confirmed before implementation:

| Purpose | Candidate |
| --- | --- |
| Sigstore bundle verification | `github.com/sigstore/sigstore-go`; for key signatures the standard library is enough, see below |
| OCI referrers in a registry | `oras.land/oras-go/v2` (already planned for spec 005) |
| OCI referrers in a layout | none: `internal/bundle/ocilayout` reads it (spec 005, plan) (decided, Andreas, 2026-12-27) |
| In-memory registry with referrers for tests | `github.com/google/go-containerregistry/pkg/registry`, if its referrers support is sufficient; otherwise a `zot` binary in the end-to-end tests |
| Interoperability tests | `cosign` CLI in a pinned version 3.x, 3.1.7 or later |

**A key signature needs no Sigstore library.** The bundle is JSON. The signed bytes are the pre-authentication encoding of DSSE: `DSSEv1`, the length of the payload type, the payload type, the length of the payload and the payload, separated by one space each. `crypto/ecdsa` and `crypto/rsa` verify them with the hash of the key type (spec, What cosign writes). This was tested with `openssl` against the bundles of cosign 3.1.7. Whether the MVP uses `sigstore-go` or this code is decided at implementation; keyless verification needs `sigstore-go` (assessed).

Checked on 2026-12-27 with cosign 3.1.7, zot 2.1.24 and oras 1.5.0; the results are in the spec:

- The flags for signing without the public Sigstore services: an empty signing configuration.
- What `cosign sign` signs: a statement with the digest and without the repository. A bundle copied to another repository still verifies, and the verifier compares the digest.
- zot answers the referrers request, filters by `artifactType` and says so in the header `OCI-Filters-Applied`.

Still to check:

- In `sigstore-go`: verification of a key-based signature without a transparency log entry or a signed timestamp (assessed only).
- Whether the registry of `go-containerregistry` serves referrers.

## Trust in the agent

`gwr workload render` writes the classes `bundle` and `wasm` of `trust` into `GWR_AGENT_CONFIG` as JSON, with every `trustedRoot` embedded as a JSON value instead of a path (spec 011). The agent hashes the trust configuration; cached verification results in the state carry this hash and are discarded when it changes.

To verify the stored bundle after a restart, the state keeps the bytes of the bundle's OCI manifest and of `bundle.json` next to the signature. The chain runs from the signature to the statement, to the digest of the manifest, to the descriptor of the config blob, to `bundle.json` and to the SHA-256 of every stored file. The layer blob is not needed.

## Signature lookup

1. `GET /v2/<repo>/referrers/<digest>?artifactType=application/vnd.dev.sigstore.bundle.v0.3+json`. A registry that filters says so in the header `OCI-Filters-Applied`; without the header the caller filters by `artifactType` itself (documented, [distribution spec](https://github.com/opencontainers/distribution-spec/blob/main/spec.md#listing-referrers)).
2. Fetch at most 16 candidate signatures per digest, each at most 64 KiB, so a flood of referrers cannot slow the agent down. Every `cosign sign` adds a referrer, so a bundle that is signed again and again collects them; the newest come first, by the annotation `org.opencontainers.image.created` (proposal).
3. Verify each against the class's signers; stop at the first valid one. `publicKey.hint` in the bundle names the key and saves the attempts with the other signers.

In an OCI image layout, `index.json` lists the signature manifests with their `artifactType` and without their `subject`. The reader opens each of them and takes those whose `subject` is the digest (tested with a layout that `oras cp -r` wrote).

## Release workflow

- GitHub Actions workflow `release.yml`, triggered by the tags in concept, "Versions and Releases".
- Signing with `cosign` 3 in the workflow. Keyless needs an identity token (`id-token: write`) and a Sigstore instance: GitHub's own instance for private repositories needs GitHub Enterprise Cloud (documented); otherwise a KMS key.
- A last job verifies every published artifact with `cosign verify` against the identity documented in the release notes (acceptance criterion 13).

## Testing

- **Unit tests** for trust parsing and every `TRUST_*` finding with one fixture each.
- **Interoperability:** sign with the pinned `cosign` CLI, once per key type, verify with `push --existing` and the agent's code (acceptance criterion 1). Test fixtures are signed with `cosign` or with `sigstore-go` in test code only.
- **Registry tests** against an in-memory registry with referrers: valid, missing, wrong key, the signature of another digest as referrer, a statement with another predicate type, too many referrers.
- **Agent tests** with a recording registry and a recording file writer for modes, rotation, Wasm cache and state re-check.
- **No network:** all tests except the release check run without network access; keyless verification uses a test trusted root and test certificates created in the test.
