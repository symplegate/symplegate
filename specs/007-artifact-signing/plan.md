# 007 Plan

How signing and verification are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Packages

```text
internal/trust/           # Environment.spec.trust: checks (built with spec 001)
internal/bundle/sign      # verify Sigstore bundles against keys, find the signatures of an artifact; no signing code; keyless identities with V1
internal/bundle/sign/signtest  # signs as cosign does, for tests only
internal/registry         # lists referrers for internal/bundle/sign (spec 005)
internal/bundle/push      # --hold, --existing with verification, PUSH_* codes (spec 005)
internal/agent/source     # verification of a bundle, also of the stored one, and the metric (spec 004); Wasm modules (V1)
internal/agent/status     # sign status records with the key from the secret store (V1, I-14)
internal/workload/        # admission policy output, trust in the agent configuration (later spec)
```

`gwr` and `gwr-agent` share `internal/trust` and `internal/bundle/sign`, so both verify the same way. The plans of specs 004 and 005 and the concept name the package `internal/bundle/sign`; it also verifies Wasm modules, status records and files. `internal/bundle` itself must not import it, because that package stays without dependencies (`make guard-imports`). `gwr` never signs (decided, open decision 20). The agent signs only its own status records (V1), with a key from the secret store, so neither binary needs KMS client libraries.

`sign.Class` holds what an environment demands of one class: the mode, the signers with a key and the names of the keyless ones. `push` fills it from the `Environment`, the agent from `GWR_AGENT_CONFIG`. Its method decides for both what a missing or a wrong signature means under each mode, so that the two locks cannot drift apart (decided, Andreas, 2026-12-27).

`internal/bundle/sign` depends on nothing but the standard library, and `make guard-imports` holds this. It reads artifacts through an interface that the registry client implements, and with spec 004 the OCI layout (decided, Andreas, 2026-12-27).

## Libraries

| Purpose | Library |
| --- | --- |
| Signatures with a key | none, see below (decided, Andreas, 2026-12-27) |
| Keyless signatures (V1) | `github.com/sigstore/sigstore-go` (assessed) |
| OCI referrers in a registry | none of its own: `internal/registry` (spec 005, plan) (decided, Andreas, 2026-12-27) |
| OCI referrers in a layout | none: `internal/bundle/ocilayout` reads it (spec 005, plan) (decided, Andreas, 2026-12-27) |
| Registry with referrers for tests | none: `internal/registry/registrytest` (spec 005, plan). The registry of go-containerregistry 0.22.1 lists signatures under a wrong type (tested) (decided, Andreas, 2026-12-27) |
| Interoperability tests | `cosign` CLI in a pinned version 3.x, 3.1.7 or later |

**A key signature needs no Sigstore library.** The bundle is JSON. The signed bytes are the pre-authentication encoding of DSSE: `DSSEv1`, the length of the payload type, the payload type, the length of the payload and the payload, separated by one space each. `crypto/ecdsa` and `crypto/rsa` verify them with the hash of the key type (spec, What cosign writes). This was tested with `openssl` against the bundles of cosign 3.1.7. The MVP therefore does without `sigstore-go`, which brings 66 modules, `os/exec` and `net/http` with it (tested with 1.4.2), and which accepts attestations unless the caller looks at the statement. Keyless verification needs that library: certificate chains, timestamps and proofs of a log (assessed) (decided, Andreas, 2026-12-27).

Checked on 2026-12-27 with cosign 3.1.7, zot 2.1.24 and oras 1.5.0; the results are in the spec:

- The flags for signing without the public Sigstore services: an empty signing configuration.
- What `cosign sign` signs: a statement with the digest and without the repository. A bundle copied to another repository still verifies, and the verifier compares the digest.
- zot answers the referrers request, filters by `artifactType` and says so in the header `OCI-Filters-Applied`.

## Trust in the agent

`gwr workload render` writes the classes `bundle` and `wasm` of `trust` into `GWR_AGENT_CONFIG` as JSON, with every `trustedRoot` embedded as a JSON value instead of a path (spec 011). The agent hashes the trust configuration; cached verification results in the state carry this hash and are discarded when it changes.

To verify the stored bundle after a restart, the state keeps the parts of the bundle as the registry gave them, each under its digest, next to the signature. The chain runs from the signature to the statement, to the digest of the manifest, and to the descriptors of the config blob and the layer. The agent goes it again as for a bundle from a registry (spec 004, Artifacts and state).

## Signature lookup

1. `GET /v2/<repo>/referrers/<digest>?artifactType=application/vnd.dev.sigstore.bundle.v0.3+json`. A registry that filters says so in the header `OCI-Filters-Applied`; without the header the caller has to filter by `artifactType` itself (documented, [distribution spec](https://github.com/opencontainers/distribution-spec/blob/main/spec.md#listing-referrers)). The client always does. Of the address of the next page, in a header `Link` by RFC 8288, the client uses only the query. So a registry cannot send it elsewhere, and one behind a proxy may give its internal name. The path must be that of the same list; any other is an error of the registry. Of an entry the client keeps the digest, the time and the predicate type, each cut to 100 characters. Otherwise the annotations of a stranger could fill the memory of the agent. Which answers lead to the tag is what the library of cosign does, too: go-containerregistry 0.22.1 reads the tag after the same answers (read in its source).
2. Fetch the signatures one after the other, the newest first, within the limits of the spec, so a flood of referrers cannot slow the agent down. Every `cosign sign` adds a referrer, so a bundle that is signed again and again collects them.
3. Verify each against all signers of the class; stop at the first valid one. `publicKey.hint` could save attempts, but a class has few signers.

In an OCI image layout, `index.json` lists the signature manifests with their `artifactType` and without their `subject`. The reader opens each of them and takes those whose `subject` is the digest (tested with a layout that `oras cp -r` wrote).

## Release workflow

- The GitHub Actions workflow `release.yml` of spec 015, triggered by the tags in concept, "Versions and Releases". This spec adds the steps below to it.
- Signing with `cosign` 3 in the workflow. Keyless needs an identity token (`id-token: write`) and a Sigstore instance: GitHub's own instance for private repositories needs GitHub Enterprise Cloud (documented); otherwise a KMS key.
- A last job verifies every published artifact with `cosign verify` against the identity documented in the release notes (acceptance criterion 13).

## Testing

- **Unit tests** for trust parsing and every `TRUST_*` finding with one fixture each.
- **Interoperability:** `make cosign` pushes a bundle with `gwr push --hold`, signs it with the pinned `cosign` CLI, once per key type, and verifies it (acceptance criterion 1). cosign gets a proxy that fails the test if it is asked for any host (acceptance criterion 9). The binary comes from `$COSIGN` or is the release that `scripts/cosign-release.txt` pins by its SHA-256. It is no part of `make check`; the CI job `smoke` runs it. Only there the registry for tests listens on 127.0.0.1 (decided, Andreas, 2026-12-27).
- **Fixtures:** `internal/bundle/sign/testdata/` holds a signature by cosign 3.1.7 for each kind of key. A test that needs a signature of its own artifact makes it with `internal/bundle/sign/signtest` (decided, Andreas, 2026-12-27).
- **Registry tests** against the registry for tests (spec 005, plan): valid, missing, wrong key, the signature of another digest as referrer, a statement with another predicate type, too many referrers.
- **Agent tests** with a recording registry and a recording file writer for modes, rotation, Wasm cache and state re-check.
- **No network:** all tests except the release check run without network access; keyless verification uses a test trusted root and test certificates created in the test.
