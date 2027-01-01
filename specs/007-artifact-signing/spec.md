# 007 Artifact Signing and Verification

Status: draft

Every artifact that Symplegate produces or loads can be signed, and every component that uses an artifact can verify its signature first. Both are optional: per environment and per artifact class, the platform team decides whether a missing or invalid signature blocks the artifact (`enforce`), is only reported (`warn`) or is not checked (`off`). This spec lists the artifacts, defines one signature format and one trust model for all of them, and states who signs, who verifies and what happens when verification fails.

The requirement comes from Andreas (2026-12-21): all artifacts must be signable and verifiable, optionally. Bundle signing was already planned (C-04, E-07, spec 005); Wasm modules, container images, validator data, the catalog and the `spg` releases were only pinned by digest or not covered at all.

Background: [docs/concept.md](../../docs/concept.md), sections "Delivery" and "Signatures". The bundle format is in [spec 005](../005-bundle-format/spec.md) and the agent in [spec 004](../004-agent/spec.md). This spec owns everything about signatures; "Changes needed in other specs" lists what those specs need to adopt.

## Requirements covered

The phase column is a proposal.

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| I-01 | Every artifact class can be signed and verified, with one signature format | inventory, signature format | MVP for the format |
| I-02 | Verification is opt-in per environment and artifact class: `enforce`, `warn`, `off` | trust configuration, modes | MVP |
| I-03 | Trusted signers per environment: public keys or keyless identities, several at once for rotation | trust configuration | MVP keys, V1 keyless |
| I-04 | The pipeline signs the bundle with cosign between `spg push --hold` and `spg push --existing`; `spg` only verifies | signing bundles | MVP |
| I-05 | The agent verifies the bundle signature before reading content, also when it restarts from its state | agent: bundles | MVP |
| I-06 | The agent verifies Wasm module signatures before writing a module | agent: Wasm modules | V1 |
| I-07 | The tool repository signs all release artifacts: binaries with the catalog they carry, images, Wasm modules, Helm chart | release artifacts | V1 |
| I-08 | Admission policy for container images, generated from the environment's trust | container images | V1 |
| I-09 | Verification works offline: signatures travel with the artifact, trust roots with the configuration | offline verification | MVP |
| I-10 | The signature of `spg` covers the catalog that it carries; `spg catalog import` (C-17) verifies nothing of its own | catalog | V1, with I-07 |
| I-11 | Signed push receipts for promotion | receipts | Later |
| I-12 | Build provenance and SBOM as signed attestations | open questions | Later |
| I-13 | Protection against moving the environment tag back to an older, validly signed bundle | open questions | Later |
| I-14 | The agent can sign its status records; `push --wait` verifies them | status records | V1 |
| I-15 | The pipeline can sign the workload output; the deploy step verifies it | workload output | V1 |
| C-04 | `push` uploads and moves tags; `--hold` and `--existing` around the signing step | signing bundles | MVP |
| E-06 | Checksums are mandatory | digests stay the basis; signatures sign digests | MVP |
| E-07 | Verify signatures, approved sources only | all verification points | see I-05, I-06 |
| G-11 | Pipeline templates | verify `spg` before running it | V1 |

## Scope

In scope:

- Inventory of all artifacts, with producer, signer and verification point.
- Signature format and where signatures are stored.
- Trust configuration in `Environment` and its validation.
- Signing in `spg push` and in the release pipeline of the tool repository.
- Verification in the agent, in `spg push` and in the pipeline templates.
- Generated admission policies for container images.
- Findings, status codes and metrics.

Out of scope:

- Running an admission controller; Symplegate only generates its policy.
- Key management beyond referencing a key: creating, storing and rotating private keys is done outside Symplegate, like secrets (decided, concept).
- Signed Git commits in configuration repositories: `spg` reads no Git (decided). Git hosting rules can require them; the bundle's `revision` links the bundle to the commit.
- TLS (terminated at the load balancer, decided) and credentials (S-01 to S-06).

## Terms

- **Artifact class:** artifacts with the same producer and the same verification point: `bundle`, `wasm`, `image`, `receipt`, `status`.
- **Signer:** a named trust anchor, either a public key or a keyless identity (OIDC issuer and subject of a CI job).
- **Trust:** `Environment.spec.trust`, the signers and the verification mode per class.

## Inventory

| Artifact | Class | Produced by | Signed by | Verified by |
| --- | --- | --- | --- | --- |
| Bundle: manifest, xDS files, validator data, time slices | `bundle` | `spg bundle`; `spg push` uploads it | pipeline of the configuration repository, with cosign | agent, before reading content; `spg push --existing` |
| Files inside the bundle: LDS, CDS, RDS, SDS, OAS, WSDL, XSD, `schedule/` | – | `spg render` | covered by the bundle signature: the signed manifest lists the SHA-256 of every file (spec 005) | agent, with the bundle |
| Wasm policy modules | `wasm` | release pipeline of the tool repository, the platform's own module pipeline, or the pipeline of an external author (spec 019) | that pipeline | agent, before writing the module |
| Container images: `spg-agent`, local services such as validators, `spg` for pipelines | `image` | release pipeline of the tool repository; for the service of an external policy, the pipeline of its author (spec 019) | that pipeline | admission controller of the cluster (I-08); deploy step outside Kubernetes |
| Envoy image | `image` | upstream | the platform, after mirroring (see Release artifacts) | as above |
| `spg` binaries with the catalog they carry, checksum file, Helm chart | – | release pipeline of the tool repository | that pipeline | pipeline templates before running `spg`; deploy step |
| Push receipt | `receipt` | `spg push` | the pipeline, with `cosign sign-blob` | `spg push --promoted-from` |
| Status records (spec 004, optional) | `status` | agent | the agent, with a key per environment from the secret store | `spg push --wait` |
| Workload output: Envoy bootstrap, Helm values, manifests | – | `spg workload render` | the pipeline, with cosign | the deploy step or the GitOps tool |

No artifact is exempt (I-01). Two are signed by a different party than the rest: status records by the agent (I-14), the workload output by the pipeline that deploys it (I-15). The module or the image of an external policy is built by someone else: its author signs it, or the platform does after mirroring it, as for the Envoy image (spec 019).

## Signature format

Decided (Andreas, 2026-12-21, open decision 18): Sigstore.

- **One format for all classes:** a Sigstore bundle (media type `application/vnd.dev.sigstore.bundle.v0.3+json`), as written by cosign 3.
- **OCI artifacts** (bundle, Wasm modules, images, Helm chart): the signature is stored as an OCI 1.1 referrer whose `subject` is the signed manifest. This is the default of cosign 3 ([cosign changelog](https://github.com/sigstore/cosign/blob/main/CHANGELOG.md), documented). A registry lists the referrers of a digest through the referrers API of OCI 1.1.
- **Registries without the referrers API.** If the registry answers the request for the list with `400` or `404`, cosign 3.1.7 keeps the list itself, as an index under the tag `sha256-<the 64 hex digits of the digest>`, the referrers tag schema of OCI 1.1 (tested; the Sigstore documentation says otherwise). `spg` and the agent read it there after the same answers, and also after `406` and after `200` with another content type than that of an OCI index, because other tools write the tag then. cosign does not: after `406` it fails, and after such a `200` it reports success and keeps no list, so that its signature cannot be found (tested). The tag needs no protection, because every signature in the list is verified. A missing tag, or one that holds no index, is an empty list. An answer for the tag that is no JSON by its content type and does not state its digest can be the page of a login, and is an error of the registry. Any other status, and an answer with the type of an index that cannot be read as one, is an error of the registry and not a missing signature. The older format of cosign, under the tag `sha256-<digest>.sig`, is not read (decided, Andreas, 2026-12-27).
- **Files** (binaries, checksum file, receipt): a detached file `<file>.sigstore.json` next to the file.
- **What is signed:** for an OCI artifact a statement that names the digest of its manifest, for a file the hash of the file (tested, see What cosign writes). A signature on an OCI artifact covers its config blob and all layers, because the manifest names their digests.
- **Interoperability:** cosign writes every signature, and `spg`, the agent, admission controllers and humans verify the same format (acceptance criterion 1).
- **No public transparency log by default.** Bundles, modules of the platform, receipts and status records are private, and a keyless certificate names the repository and workflow. No Symplegate component contacts a Sigstore service; the pipeline configures cosign accordingly (see Bundles). Keyless signing then needs a timestamp authority or a transparency log of a private Sigstore instance; GitHub's own instance for private repositories has no transparency log and needs GitHub Enterprise Cloud ([GitHub documentation](https://docs.github.com/en/actions/concepts/security/artifact-attestations), documented).

### What cosign writes

Tested on 2026-12-27 with cosign 3.1.7, the newest release, against the registry zot 2.1.24. `spg` and the agent verify exactly this.

- **OCI artifact.** `cosign sign` pushes a manifest with the `artifactType` `application/vnd.dev.sigstore.bundle.v0.3+json`. Its `subject` is the signed manifest, and its one layer is the Sigstore bundle. Every call adds such a referrer, also with the same key, because the manifest carries its creation time.
- **Statement.** The bundle holds a DSSE envelope with the payload type `application/vnd.in-toto+json`. The payload is an in-toto statement (`https://in-toto.io/Statement/v1`) with one subject, whose `digest.sha256` is the digest of the signed manifest, the predicate type `https://sigstore.dev/cosign/sign/v1` and an empty predicate. The signature covers the payload type and the payload.
- **No repository.** The statement names no repository. A signature therefore stays valid when the artifact and its referrers are copied to another repository or registry.
- **File.** `cosign sign-blob --bundle <file>.sigstore.json` writes a bundle with a `messageSignature`: the hash of the file and the signature over the file.
- **Key.** With a key, `verificationMaterial` holds only `publicKey.hint`, the SHA-256 of the key in DER form, in base64. The bundle has no log entry and no timestamp.
- **Key types.** A signature with an ECDSA P-256 key uses SHA-256, one with a P-384 key SHA-384, and one with an RSA key PKCS #1 v1.5 with SHA-256. cosign verifies all three.
- **Ed25519 does not work.** cosign writes a signature and then refuses it itself. `cosign sign` signs with the variant Ed25519ph, and `cosign verify` finds no valid signature. `cosign sign-blob` leaves the hash of the file out of the bundle, and `cosign verify-blob` stops at that. An Ed25519 key is therefore no valid signer, and `spg validate` reports it as `TRUST_SIGNER_INVALID` (decided, Andreas, 2026-12-27). Accepting Ed25519ph in `spg` and the agent was the alternative; they would then accept signatures that cosign refuses. The rule can go once a release of cosign verifies its own Ed25519 signatures.

### Why not Notation

Sigstore and Notation (Notary Project), as compared before the decision:

| | Sigstore (cosign) | Notation |
| --- | --- | --- |
| Keys | key file, KMS, keyless CI identity | X.509 certificates from a PKI |
| Files | `cosign sign-blob` | `notation blob`, part of Notation 2.0; 2.0.0-alpha.1 was announced in March 2025 (documented, Notary Project blog), the current status is to be checked |
| Go library | `sigstore-go` for signing and verification | `notation-go` |
| Kyverno | `SigstoreBundle` verification type ([documentation](https://kyverno.io/docs/policy-types/cluster-policy/verify-images/sigstore/)), cosign key and keyless in `ImageValidatingPolicy` | `notary` attestor in `ImageValidatingPolicy` ([documentation](https://kyverno.io/docs/policy-types/image-validating-policy/)) |
| Fits | CI pipelines without a PKI | organizations with an existing PKI |

Sigstore covers keys, KMS and CI identities in one format and one library. An organization with its own PKI can still use it: cosign can sign with a key whose certificate comes from that PKI (assessed). Whether `trust` then needs an `x509` signer kind is left for later; it would not change the rest of this spec.

## Trust configuration

`Environment` gets an optional `trust` block. It holds only public material.

Decided (Andreas, 2026-12-21, open decision 19): verification is opt-in for every class, the bundle included. An environment without `trust`, or a class not listed under `verify`, is not verified, and `spg validate` does not warn about it. That production has a `trust` block is therefore up to the platform team's review of `platform/` (CODEOWNERS).

```yaml
# platform/environments/prod.yaml
apiVersion: symplegate.org/v1alpha1
kind: Environment
metadata:
  name: prod
spec:
  secretStore: { ... }
  trust:
    signers:
      - name: config-pipeline-prod
        publicKey: |
          -----BEGIN PUBLIC KEY-----
          MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE...
          -----END PUBLIC KEY-----
      - name: symplegate-release
        keyless:
          issuer: https://token.actions.githubusercontent.com
          subjectRegexp: ^https://github\.com/symplegate/symplegate/\.github/workflows/release\.yml@refs/tags/.+$
          trustedRoot: ../files/trusted-roots/github.json   # relative to this file (spec 001)
      - name: envoy-mirror
        publicKey: |
          -----BEGIN PUBLIC KEY-----
          ...
          -----END PUBLIC KEY-----
    verify:
      bundle: { signers: [config-pipeline-prod] }
      # wasm and image are verified from V1 on; until then spg validate warns (TRUST_CLASS_UNVERIFIED)
      wasm:   { signers: [symplegate-release] }
      image:  { signers: [symplegate-release, envoy-mirror], mode: warn }
```

```yaml
# platform/environments/dev.yaml
apiVersion: symplegate.org/v1alpha1
kind: Environment
metadata:
  name: dev
spec:
  secretStore: { type: file, pathPrefix: /secrets }
  # no trust block: nothing is verified
```

| Field | Rule |
| --- | --- |
| `signers[].name` | name pattern of spec 001, unique within the environment; a duplicate is `TRUST_SIGNER_INVALID` |
| `signers[].publicKey` | one PEM block of type `PUBLIC KEY`: ECDSA P-256 or P-384, or RSA with at least 2048 bits; no Ed25519 (see What cosign writes) |
| `signers[].keyless.issuer` | OIDC issuer URL, compared exactly |
| `signers[].keyless.subject`, `subjectRegexp` | exactly one of the two; `subject` is compared exactly, `subjectRegexp` is RE2 and must start with `^` and end with an unescaped `$` |
| `signers[].keyless.trustedRoot` | path of a Sigstore trusted root (JSON), relative to the file of the `Environment` and inside its input (spec 001, Files); required, because no component fetches trust roots at runtime |
| signer | exactly one of `publicKey` and `keyless` |
| `verify.<class>` | class is one of `bundle`, `wasm`, `image`, `receipt`, `status`; any other key is `SCHEMA` |
| `verify.<class>.mode` | `enforce` (default), `warn` or `off` |
| `verify.<class>.signers` | required unless `mode: off`; names from `signers`; one valid signature from any listed signer is enough; under `status` only signers with a `publicKey` count (spec 005) |
| no `trust`, or a class not listed | the class is not verified, as with `mode: off` (decided) |

Modes:

| Mode | Missing or invalid signature | Use |
| --- | --- | --- |
| `enforce` | the artifact is refused; error | production |
| `warn` | the artifact is used; warning and metric | introducing signatures without blocking |
| `off` | nothing is checked, nothing is requested from the registry | switching a class off for a while without removing its signers; leaving the class out has the same effect |

A signature on an OCI artifact is valid if all of this holds:

- the signature of the envelope verifies against one of the listed signers;
- the payload is an in-toto statement with the predicate type `https://sigstore.dev/cosign/sign/v1`;
- one subject of the statement has exactly the artifact's digest.

The Sigstore bundle must be of version 0.3 and hold one signature. Nothing else in it counts, neither the hint nor a certificate, a timestamp or a log entry, because the key does not sign them (decided, Andreas, 2026-12-27).

The `subject` of the referrer is not signed. It finds candidates and proves nothing, so a signature that was copied from another artifact fails at the third point. A statement with another predicate type, e.g. an SBOM that the same key attests, is no signature (proposal).

`spg` and the agent check the newest signatures first, by the annotation `org.opencontainers.image.created`, and stop at the first valid one. They check at most 16. Attestations, which the annotation `dev.sigstore.bundle.predicateType` tells apart, do not count towards the 16. A manifest or a Sigstore bundle with more than 64 KiB is no signature. The registry gives the list in any order, so only the whole list shows which signatures are the newest. A list with more than 1000 signatures and attestations, with more than 100 pages or with a page of more than 4 MiB is an error of the registry. So whoever can push to the repository can hide a valid signature behind 16 newer false ones or make the list too long, until somebody deletes these, but cannot make a false one count (decided, Andreas, 2026-12-27).

`cosign sign-blob` signs a file as it is, and a file can hold the bytes that `cosign sign` signs. The key that signs bundles should therefore sign no files that others can write (recommended).

A signature on a file is valid if it verifies against one of the listed signers and the hash in the bundle is the hash of the file. For keyless signers, the certificate's issuer and subject also match and its timestamp lies within the certificate's validity.

Who reads a class:

| Class | Read by | Phase |
| --- | --- | --- |
| `bundle` | `spg render` for `signature.required`, `spg push --existing`, agent | MVP |
| `wasm` | agent | V1 |
| `image` | `spg workload render --format admission-policy` | V1 |
| `status` | `spg render` for the manifest field `status`, `spg push --wait` | V1; `render` writes the field already |
| `receipt` | `spg render`, `spg push --promoted-from` | Later |

A class takes effect once its reader exists. Until then nothing verifies it, and `spg validate` says so (decided, Andreas, 2026-12-27). A class whose `mode` is `enforce` or `warn`, also by default, gets the warning `TRUST_CLASS_UNVERIFIED` if this release of `spg` knows no reader for it. In the MVP that is every class except `bundle`. `spg` holds the list: `wasm`, `image` and `status` leave it with their readers in V1, `receipt` with `push --promoted-from`. A platform that prepares a class before its phase sets `mode: off` and gets no warning. The name of the code is a proposal.

There is no class `release` (decided, Andreas, 2026-12-27). The pipeline templates verify `spg` before it runs, and with it the catalog that it carries, and the deploy step verifies the Helm chart. Neither reads an `Environment`, so the class could never verify anything. `verify.release` is an unknown key and gets `SCHEMA`.

Under `verify.status` a keyless signer never counts, because an agent signs only with a key (spec 005). From V1 on, `spg validate` reports such a signer at its item in `verify.status.signers` as `TRUST_SIGNER_KEYLESS` (decided, Andreas, 2026-12-27; name and severity are a proposal). It comes with V1 because `push --wait` verifies status records from then on.

Rules:

- **Trust never comes from the artifact it protects.** The agent receives trust through the workload (`SPG_AGENT_CONFIG`, spec 004), never through a bundle. A trust change is a platform pull request followed by a pod rollout.
- **Rotation:** list the new signer next to the old one, switch signing, then remove the old one. From then on a bundle that only the old signer signed is refused, by the agent and by `push --existing`. Remove the old signer only when no such bundle is a rollback target any more.
- **Introducing `enforce`:** sign first, enforce second. A new pod whose agent enforces signatures does not become ready while the environment tag points to an unsigned bundle, and the rollout that brings the trust stalls (specs 004 and 011). So list the signers with `mode: warn`, let the pipeline sign, and switch to `enforce` once the current bundle of the environment is signed.
- **One key per environment** (recommended): a test pipeline key then cannot sign prod bundles. Together with the manifest's `environment` check (spec 005), a test bundle cannot be moved to prod.
- **No secrets in Git:** public keys and identities are not secret and belong in Git. Private keys never appear in Git or in any resource, and `spg` never handles them: cosign in the pipeline signs (S-01).
- `spg workload render` copies the classes `bundle` and `wasm` with their signers into the agent configuration and embeds the trusted roots they reference (spec 011). The configuration is one environment variable of at most 128 KiB (`WORKLOAD_ENV_SIZE`), which limits the trusted roots.

## Signing

### Bundles (I-04)

Decided (Andreas, 2026-12-21, open decision 20): `spg` does not sign. The pipeline signs with cosign between two calls of `spg push`, and `spg` only verifies.

```sh
REPO=registry.internal/symplegate/bundles/main
spg push bundle/ --to $REPO --hold --format json     # upload, immutable tag only; prints digest and tag
cosign sign --yes --key "$KEY" --signing-config signing-config.json $REPO@sha256:...   # any cosign method, see below
spg push --existing prod-3f2c1ab9e0d4 --to $REPO --platform platform/   # verify, then move "prod"
```

| `--key` of cosign | Private key | Hosts cosign contacts besides the registry |
| --- | --- | --- |
| a file, e.g. `cosign.key` from `cosign generate-key-pair` | file from the pipeline's secrets, password in `COSIGN_PASSWORD` | none |
| `awskms://...`, `gcpkms://...`, `azurekms://...` | in the cloud KMS; it never leaves the KMS | the KMS |
| `hashivault://<key>` | Vault Transit key | Vault |
| none (keyless) | none; a short-lived certificate for the CI job's identity | Fulcio and a timestamp authority or transparency log |

- **`push --hold`** runs every check of spec 005 (partial bundle, revision, tag conflict; promotion in V1), uploads blobs and manifest and sets the immutable tag. It does not move the environment tag and writes no receipt. It prints the digest and the immutable tag.
- **cosign** signs the digest, never a tag, so nothing can be swapped in between the steps. It stores the Sigstore bundle as a referrer in the same repository.
- **`push --existing <tag> --platform <path>...`** resolves the tag and reads the environment from the bundle's manifest. It reads `trust.verify.bundle` from the `Environment` of that name among the platform inputs (spec 001) and verifies the referrers against its signers. Only if one signature is valid does it move the environment tag and write the receipt; otherwise `PUSH_SIGNATURE_INVALID`. Without `verify.bundle`, or with `mode: off`, it moves the tag without checking. The same call serves rollback (spec 005).
- **Under `warn`** `push --existing` moves the tag also without a valid signature and reports `PUSH_SIGNATURE_INVALID` as a warning, as the agent does with `AGENT_SIGNATURE`. Otherwise an environment in `warn` could not roll back to a bundle from the time before signatures (proposal).
- **The platform is required** with `--existing`, as for `spg validate`: without `--platform` the call ends with exit code 2. So does a bundle whose environment has no `Environment` among the platform inputs; the message lists the names that exist, as for an unknown `--env` (spec 011). `--source` is accepted and not read. If that `Environment` has an error under the rules of spec 001, `push` reports the findings and ends with exit code 1. In none of these cases does a tag move (proposal).
- **What the finding says.** The message of `PUSH_SIGNATURE_INVALID` names the tag and the signers. Without any signature it also names the digest that has to be signed; otherwise it says how many signatures were checked and why the newest is not valid (decided, Andreas, 2026-12-27).
- **If the registry does not give the signatures,** neither the list nor one of them, e.g. with `405` or because the list is too long, nothing is known about them. Under `enforce` `push` ends with exit code 2 and moves no tag, and the agent reports `AGENT_REGISTRY` and tries again. Under `warn` both go on, because `warn` never blocks: `push` moves the tag and reports `PUSH_SIGNATURE_INVALID` as a warning with the reason, and the agent applies the bundle and reports `AGENT_SIGNATURE` as a warning (decided, Andreas, 2026-12-27). If the registry asks to wait, the agent does so after that time, without a second question for the signatures (decided, Andreas, 2026-12-28).
- **Keyless signers before V1.** Until V1, `push` and the agent verify only signatures made with a key. A signer with `keyless` makes no signature valid, and the other signers of the class count as usual. If no signature is valid, the message names the keyless signers (decided, Andreas, 2026-12-27).
- **Only the `Environment` decides.** `signature.required` in the manifest is the state at the time of `render` and plays no part in `push --existing`. So under `enforce` a rollback to a bundle from the time before signatures is refused, by `spg` as by the agent. The way out is to sign its digest with a listed key and to repeat the call (decided, Andreas, 2026-12-27).
- **Required signature:** `spg render` sets `signature.required: true` in the manifest when `verify.bundle.mode` is `enforce`. `push` without `--hold` then fails with `PUSH_SIGNATURE_REQUIRED` before uploading anything, because it would move the environment tag to an unsigned bundle. Without `signature.required`, a single `push` uploads and moves the tag as before.
- **No keys in `spg`:** `spg` has no signing option and holds no private key, and `push` contacts only the registry and the hosts that it names (spec 005, Registry access). No command contacts a KMS, Vault or a Sigstore service; the pipeline does that through cosign. `spg ai`, the other command with network access (open decision 31), reads no trust and signs nothing.
- **No Sigstore services:** cosign 3 uses the public Sigstore services by default, also with a key. `cosign sign --key` first fetches a signing configuration from `tuf-repo-cdn.sigstore.dev` and fails without it (tested with cosign 3.1.7). For private artifacts the pipeline signs with a signing configuration that names only private services or none:
  - `cosign signing-config create --out signing-config.json` without a service writes an empty one. With `--signing-config signing-config.json`, `cosign sign --key` contacts only the registry (tested).
  - `--tlog-upload=false` works only together with `--use-signing-config=false`, and both are deprecated (tested).
  - The development branch of cosign has `--no-signing-config` instead (documented, [cosign_sign.md](https://github.com/sigstore/cosign/blob/main/doc/cosign_sign.md)). No release up to 3.1.7 has it.
- **Pipeline templates** (G-11) contain the three steps and the empty signing configuration, and install cosign in a pinned version, verified like `spg`. The flags above differ between releases of cosign, so the templates name the version they were tested with.

### Release artifacts (I-07)

The release workflow of the tool repository signs everything it publishes. The workflow and its artifacts belong to the MVP and are in [spec 015](../015-release/spec.md); the signatures are further steps of it and stay in V1:

| Artifact | Signature |
| --- | --- |
| images `spg`, `spg-agent`, validators | referrer on the image digest |
| Wasm modules | referrer on the module digest |
| Helm chart as OCI artifact | referrer on the chart digest |
| `spg` binaries | one `checksums.txt` listing their SHA-256, signed as `checksums.txt.sigstore.json` |

- **Signer:** the keyless identity of the release workflow, or a KMS key if no private Sigstore instance is available. The release notes name the identity, so platform teams can copy it into `trust.signers`.
- **Public repository:** once Symplegate is open source (open decision 8), its release artifacts are public. The reason against the public Sigstore instance then no longer holds for them, and the release workflow can sign keyless with it; platforms list its trusted root (proposal, to be settled with open decision 8).
- **Wasm modules of the platform:** modules built outside the tool repository are signed by their own pipeline; the platform lists that signer under `verify.wasm.signers`.
- **Envoy image:** no signature of the official Envoy images was found in Envoy's documentation (not verified). Proposal: the platform copies the pinned Envoy image into its own registry, scans it and signs the copy as signer `envoy-mirror`. Copying the manifest unchanged keeps the digest (assessed), so `Gateway.spec.envoy.digest` stays the same.

## Verification

### Agent: bundles (I-05)

Spec 005 refers to this section in "Signature" and in step 2 of "Applying a bundle":

1. Resolve the environment tag to a digest (unchanged).
2. Unless `verify.bundle.mode` is `off`: list the referrers of the digest, take those with the Sigstore bundle artifact type, and verify them against the bundle signers until one is valid. Only then read the config blob.
   - `enforce`: no valid signature refuses the bundle with `AGENT_SIGNATURE`; no file changes.
   - `warn`: the agent continues, reports `AGENT_SIGNATURE` as a warning and counts it in the metric.
3. The agent stores the valid signature with the bundle in its state (`/var/lib/spg/`) and verifies the stored bundle again after a container restart, before it uses the state. If that fails under `enforce`, it reports `AGENT_STATE_SIGNATURE`, discards the state and loads from the registry; until then `spg_agent_in_sync` is 0. An Envoy that runs keeps serving (spec 004, Startup). Under `warn` it reports `AGENT_SIGNATURE` and keeps the state, as it would apply the bundle from the registry (decided, Andreas, 2026-12-28).

With `bundle.layout` (local OCI image layout, spec 004) the agent reads the referrers from the layout's index: `index.json` lists the signature manifests with their `artifactType` but without their `subject`, so the agent reads each of them and takes those whose `subject` is the bundle. A signature whose manifest is missing or damaged is no signature (decided, Andreas, 2026-12-28).

A signed layout comes from a registry. `spg bundle` writes a layout without signatures, and cosign signs only in a registry. `oras cp -r <repository>@<digest> --to-oci-layout <dir>:<tag>` copies the bundle with its referrers into a layout of this form (tested with oras 1.5.0). `cosign save` does not list the signatures in `index.json` (tested with cosign 3.1.7), so the agent would not find them.

### Agent: Wasm modules (I-06)

- For every module in the manifest's `artifacts`, after checking the digest and before writing the file: unless `verify.wasm.mode` is `off`, verify the module's referrers against the `wasm` signers.
- A failure under `enforce` refuses the whole bundle with `AGENT_ARTIFACT_SIGNATURE`, like a missing module (spec 004). Under `warn` the module is written and the warning reported.
- The result is kept in the state per module digest and trust configuration, so a module is verified once, not on every poll.
- **Why, in addition to the digest:** the signed bundle manifest pins the module's digest, so integrity is already covered (spec 004). The module signature adds origin: it proves that the release pipeline built the module. A reviewer of a `PolicyDefinition` approves a digest but cannot tell a good one from a bad one by looking at it.

### Container images (I-08)

- The agent does not verify the images of its own pod: they start before or next to it, and the agent does not talk to the Kubernetes API (decided). Verification is the job of the cluster's admission controller.
- `spg workload render --format admission-policy --engine <kyverno|policy-controller>` writes a policy that requires a valid signature from the `image` signers for exactly the images the workload names (Envoy, agent, local services), by digest. `warn` maps to the engine's audit mode (assessed per engine).
- Outside Kubernetes (Compose, VMs), the deploy step runs `cosign verify` for each image. The pipeline templates (G-11) contain this step.
- `spg workload verify` (C-10) keeps checking offline that every image is pinned by digest. It does not check signatures, because it has no network access.

### Pipelines: `spg` itself (I-07, G-11)

- The pipeline templates download `spg` in a pinned version, verify `checksums.txt.sigstore.json` with `cosign verify-blob` against the release identity, and check the binary's SHA-256 against `checksums.txt` before running it. `spg` cannot verify itself.
- The `spg` image for pipelines is pinned by digest and verified with `cosign verify` in the same step.

### Catalog (I-10)

Decided (Andreas, 2026-12-29; [spec 014](../014-catalog-import/spec.md)): `spg` carries the catalog of its release, and `spg catalog import` (C-17) copies from it. The signature of `spg` therefore covers the catalog. Whoever verifies `checksums.txt` and the binary before running it has verified the definitions. The command verifies nothing of its own and has no option for a signer, and the release publishes no catalog archive.

Replaced: a signed catalog archive that the command verifies against `--trust-key` or `--trust-identity`, with the finding `CATALOG_SIGNATURE` (proposal until 2026-12-29).

### Receipts (I-11, Later)

The pipeline signs `push-receipt.json` with `cosign sign-blob` and stores `push-receipt.json.sigstore.json` next to it. `spg render` copies the public material of the target environment's `receipt` signers into the manifest's `promotion` block, and `push --promoted-from` verifies the receipt against it. `render` writes no `promotion` until `push --promoted-from` exists (spec 003), so the signers come with it or later. This matters when test and prod are pushed by separate pipelines that do not trust each other's files.

### Status records (I-14, V1)

Decided (Andreas, 2026-12-22): status records are optional, written only if the agent has `status.repository` (spec 004), and so is their signature: the agent signs only if its configuration also has `status.signingKey`.

- **Key:** one key pair per environment, created outside Symplegate like the credentials. The private key is a PEM value `{"value": "<PEM>"}` in the secret store at the full path given in `status.signingKey`; the agent reads and refreshes it with the other secret-store values (spec 004), never from Git or from the bundle. The public key is a signer in `Environment.spec.trust`, listed under `verify.status`.
- **Signing:** the agent uploads the status record by digest, signs a statement in the form that `cosign sign` writes (see What cosign writes), uploads the Sigstore bundle as a referrer and sets the tag last, so `push --wait` never sees a record before its signature. `push --wait` then verifies a record with the code that verifies a bundle, and `cosign verify --key` can check one by hand (proposal). If the key cannot be read, the agent writes the record unsigned and reports `AGENT_STATUS_SIGN`; the mode on the verifying side decides whether it counts.
- **Verification:** `spg render` copies the mode and the public material of the environment's `status` signers into the manifest (`status`), like the receipt signers into `promotion`, so `push --wait` needs no `--platform`. It copies only signers with a `publicKey`, and under `mode: off` it writes no field (spec 005). Under `enforce`, `push --wait` counts only records with a valid signature, neither as `applied` nor as `rejected`, and reports every other one as `PUSH_STATUS_SIGNATURE`. Under `warn` it counts them and reports the warning. The number of agents written into the receipt counts only verified records under `enforce`.
- **Why:** promotion (G-12) may require that agents in `test` applied a bundle. A forged record could then promote a bundle to `prod` that never ran in `test`. The separate status repository limits who can write (spec 004); the signature also shows which environment's agents wrote the record, because each environment has its own key.
- **Only keys:** keyless signing by the agent, e.g. with its Kubernetes service account token, would need Fulcio at runtime and contradict I-09. This is the only place where a Symplegate binary signs; `spg` never signs (decided, open decision 20).

### Workload output (I-15, V1)

`spg workload render` writes container fragments with the Envoy bootstrap, Helm values, kustomize patches or manifests. No Symplegate component loads them, so `spg` neither signs nor verifies them, in line with open decision 20.

- **Signing:** the pipeline signs the files with `cosign sign-blob` and keeps `<file>.sigstore.json` next to each, or it pushes them as an OCI artifact, e.g. a Helm chart, and signs that with `cosign sign`.
- **Verification:** the deploy step runs `cosign verify-blob` before `helm upgrade` or `kubectl apply`. Flux verifies cosign signatures of an `OCIRepository` and of Helm charts from OCI registries itself, via `spec.verify` (documented, [Flux OCIRepository](https://fluxcd.io/flux/components/source/ocirepositories/)).
- **Templates:** the pipeline templates (G-11) contain both steps as options. The signer is configured in the deploy pipeline, not in `Environment.spec.trust`, because no Symplegate component verifies.
- The images the output names are verified separately at admission (I-08).

### Offline verification (I-09)

- No verification contacts Fulcio, Rekor, a timestamp authority or a TUF repository. Signatures come with the artifact (referrer or detached file), trust roots with the configuration. The agent thus still contacts only the registry with the hosts that it names, the secret store and the admin socket (spec 004, acceptance criterion 15).
- Key-based signatures without a transparency log entry are verified against the key alone. Keyless signatures need the timestamp in the Sigstore bundle and the trusted root from `keyless.trustedRoot`.
- **By hand:** `cosign verify --key cosign.pub` asks the public Sigstore instance for its trusted root and fails without it. With `--rekor-threshold=0` it verifies against the key alone and contacts only the registry; `cosign verify-blob` takes the same option. `--private-infrastructure`, `--insecure-ignore-tlog` and `--offline` are deprecated (all tested with cosign 3.1.7).

## Envoy

- **Envoy checks no signature and no checksum of files it reads via file-based xDS.** `PathConfigSource` has only `path`, `watched_directory` and `poll_interval` (documented, [config_source.proto](https://github.com/envoyproxy/envoy/blob/v1.40.2/api/envoy/config/core/v3/config_source.proto) in v1.40.2). The agent is therefore the last point where signatures are checked; after that, the files are protected only by the permissions of the volume (spec 004).
- **Envoy could fetch Wasm code itself** via `vm_config.code.remote`, which requires a `sha256` but has no field for a signature (documented, `RemoteDataSource` in [base.proto](https://github.com/envoyproxy/envoy/blob/v1.40.2/api/envoy/config/core/v3/base.proto) in v1.40.2). Symplegate does not use it: the agent fetches and verifies the module and writes it as a local file (concept, Wasm Artifacts).

## Findings, status codes and metrics

| Code | Where | Rule |
| --- | --- | --- |
| `TRUST_SIGNER_INVALID` | `validate`, error | `publicKey` is not one PEM block of type `PUBLIC KEY` holding an ECDSA P-256 or P-384 key or an RSA key of at least 2048 bits, so an Ed25519 key is invalid; both or neither of `publicKey` and `keyless`; both or neither of `subject` and `subjectRegexp`; a regexp that does not compile or does not start with `^` and end with an unescaped `$`; or a signer name used twice in one environment, at the later `name` |
| `TRUST_SIGNER_UNKNOWN` | `validate`, error | `verify.<class>.signers` names a signer not in `signers`; checked in every class, also with `mode: off` |
| `TRUST_SIGNERS_MISSING` | `validate`, error | `mode` is `enforce` or `warn`, also by default, but `signers` is missing or empty |
| `TRUST_ROOT_MISSING` | `validate`, error | `keyless.trustedRoot` names no existing file, or the file is not a Sigstore trusted root (a JSON object whose `mediaType` starts with `application/vnd.dev.sigstore.trustedroot` and that has a non-empty `certificateAuthorities` list); a path that is absolute or leads outside the input of the `Environment` produces `FILE_LOCATION` (spec 001) |
| `TRUST_SIGNER_UNUSED` | `validate`, warning | a signer no class refers to, whatever the class's `mode` |
| `TRUST_CLASS_UNVERIFIED` | `validate`, warning | a class with `mode` `enforce` or `warn`, also by default, that nothing in this release reads; at the key of the class |
| `TRUST_SIGNER_KEYLESS` | `validate`, error | `verify.status.signers` names a keyless signer; at the item (V1) |
| `PUSH_SIGNATURE_REQUIRED` | `push`, error | the manifest requires a signature and `push` is called without `--hold` |
| `PUSH_SIGNATURE_INVALID` | `push --existing`, `push --promoted-from`, error | no valid signature from the environment's signers; for `push --existing` a warning under `warn` (proposal) |
| `PUSH_STATUS_SIGNATURE` | `push --wait`, warning | a status record without a valid signature from the `status` signers; not counted under `enforce` (V1) |
| `AGENT_SIGNATURE` | agent | bundle signature missing or invalid; error under `enforce`, warning under `warn` (code already in spec 004) |
| `AGENT_ARTIFACT_SIGNATURE` | agent | Wasm module signature missing or invalid; severity as above |
| `AGENT_STATE_SIGNATURE` | agent, error | the stored bundle fails verification under `enforce` after a restart, or the state is damaged |
| `AGENT_STATUS_SIGN` | agent, warning | `status.signingKey` is set but the key cannot be read or used; the record is written unsigned (V1) |

Metric of the agent: `spg_agent_signature_checks_total` with labels `class` (`bundle`, `wasm`, `state`) and `result` (`valid`, `invalid`, `missing`).

Exit codes and output formats follow spec 001.

## Acceptance criteria

1. A bundle uploaded with `spg push --hold` and signed with `cosign sign --key`, once each with an ECDSA P-256, an ECDSA P-384 and an RSA key, is accepted by `spg push --existing` and by the agent. The same holds for a Wasm module signed with cosign, and, with a test Fulcio and a test timestamp authority, for keyless signatures (V1).
2. With `bundle` in `enforce`, the agent refuses an unsigned bundle, a bundle signed with a key not listed and a bundle whose signature belongs to another digest; it reports `AGENT_SIGNATURE`, and no file on the gateway changes.
3. With `bundle` in `warn`, the same three bundles are applied, `AGENT_SIGNATURE` is reported as a warning, and `spg_agent_signature_checks_total{class="bundle",result=~"invalid|missing"}` increases.
4. With no `trust` block, and with `bundle: { mode: off }`, a recording registry shows no referrers request.
5. Rotation: with signers `old` and `new` listed, bundles signed by either are applied; after `old` is removed and the pod is rolled out, a bundle signed only by `old` is refused.
6. With `wasm` in `enforce`, a bundle that references a module without a valid signature from the `wasm` signers is refused with `AGENT_ARTIFACT_SIGNATURE`; a module verified once is not verified again on the next poll.
7. `spg push` without `--hold` for a manifest with `signature.required: true` fails with `PUSH_SIGNATURE_REQUIRED` and uploads no blob; with `--hold` it sets only the immutable tag, and the environment tag stays where it was.
8. `spg push --existing` refuses a bundle without a valid signature from the environment's bundle signers with `PUSH_SIGNATURE_INVALID` and moves no tag. This holds for an unsigned bundle, for one signed with a key not listed, and for one whose only referrer is the signature of another bundle. With `bundle` in `warn`, the same three calls move the tag and report the code as a warning.
9. With networking limited to a test registry, `push --hold`, `cosign sign --key` with an empty signing configuration, `push --existing` and the agent's verification succeed and contact no other host.
10. A state volume changed between two container restarts leads to `AGENT_STATE_SIGNATURE`; the agent loads the bundle from the registry again and `spg_agent_in_sync` is 0 until it is applied.
11. `spg validate` reports `TRUST_SIGNER_INVALID`, `TRUST_SIGNER_UNKNOWN`, `TRUST_SIGNERS_MISSING`, and `TRUST_ROOT_MISSING` for one fixture each; an environment without `trust` passes without findings.
12. `spg workload render --format admission-policy --engine kyverno` for the example gateway names the Envoy, agent and validator images by digest with the `image` signers, and the policy is accepted by a test cluster with Kyverno (end-to-end, V1).
13. For every release, CI verifies each published artifact with `cosign verify` or `cosign verify-blob` against the documented release identity.
14. `spg` has no option and reads no environment variable that takes a private key.
15. Status records (V1): with `status.signingKey` set, every status record has a signature referrer before its tag exists. With `status` in `enforce`, `push --wait --min-agents 1` ignores a record signed with another environment's key, reports `PUSH_STATUS_SIGNATURE` and times out; with a correctly signed record it succeeds.
16. Workload output (V1): in the example pipeline, a Helm values file signed with `cosign sign-blob` passes `cosign verify-blob` in the deploy step, and a changed file fails it.
17. `spg push --existing` without `--platform`, and for a bundle whose environment has no `Environment` among the platform inputs, ends with exit code 2 and moves no tag.
18. `spg validate` reports an Ed25519 public key as `TRUST_SIGNER_INVALID` and `verify.release` as `SCHEMA`. It reports `wasm: { signers: [...] }` as `TRUST_CLASS_UNVERIFIED`, but not `wasm: { mode: off }` and not a `bundle` class.

## Changes needed in other specs

| Spec | Change | State |
| --- | --- | --- |
| 001 | `Environment.spec.trust` in the example, the `TRUST_*` findings under "Trust", `keyless.trustedRoot` in the Files table, `files/trusted-roots/` in the example arrangement, acceptance criterion 24 | done (pull request #8) |
| 005 | format; manifest field `signature.required`; `push --hold`; `PUSH_SIGNATURE_REQUIRED`, `PUSH_SIGNATURE_INVALID`; `push --existing --platform` verifies against the environment and moves the tag; receipt written by the call that moves the tag; verification modes in step 2 | done (pull request #8); receipt signature later |
| 004 | `trust` in `SPG_AGENT_CONFIG` is a copy of `Environment.spec.trust`, reduced to the classes `bundle` and `wasm`, with embedded trusted roots; mode handling; Wasm signature check (replaces "No separate module signature"); signature stored in the state and checked after restarts; `bundle.layout` verifies only unless `mode: off`; new codes and metric | adopted in spec 004 |
| 004 | status records (V1): agent setting `status.signingKey`, signing before the tag is set, `AGENT_STATUS_SIGN` (I-14) | adopted in spec 004 |
| 005 | manifest field `status` with mode and signers for `push --wait` (I-14); open question on `push --wait` removed | done (pull request #8); spec 005 since decided which signers it lists and when it is missing |
| 003 | `spg render` sets `signature.required` and `status` in the manifest; later `promotion.signers` | adopted in spec 003 and built |
| 011 | the classes `bundle` and `wasm` and their trusted roots in the agent configuration; `WORKLOAD_ENV_SIZE` | adopted in spec 011 |
| 011 | `--format admission-policy` (I-08, V1) | not in spec 011, added with V1 |
| 005 | `PUSH_SIGNATURE_INVALID` is a warning under `warn`; exit code 2 for `push --existing` without `--platform` or without the `Environment` of the bundle | proposal, in the pull request of the review of 2026-12-27 |
| 001 | an Ed25519 key is `TRUST_SIGNER_INVALID`; no class `release`; `TRUST_CLASS_UNVERIFIED` | adopted in spec 001 (decided, Andreas, 2026-12-27) |
| 001 | `TRUST_SIGNER_KEYLESS` for a keyless signer under `verify.status` (V1) | named in spec 001, added with V1 |

## Open questions

1. Rollback protection (I-13): anyone who can push to the bundle repository can move the environment tag to an older bundle that is validly signed. Idea: the pipeline adds a fresh signature with a trusted timestamp before `push --existing`, and the agent refuses a bundle whose newest signature is older than the applied one. Needs a timestamp authority, so it does not work with plain keys.
2. Should `trust` be able to require build provenance (SLSA) or an SBOM as signed attestations, e.g. for Wasm modules and images (I-12)?
3. Which admission engine is generated first, Kyverno or the Sigstore policy-controller?
4. Who refreshes the trusted roots that the environments name, e.g. in `platform/files/trusted-roots/` of the example arrangement, when a Sigstore instance rotates its keys? Proposal: a scheduled pipeline job in the configuration repository opens a pull request.
