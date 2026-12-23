# 007 Artifact Signing and Verification

Status: draft

Every artifact that Gatewright produces or loads can be signed, and every component that uses an artifact can verify its signature first. Both are optional: per environment and per artifact class, the platform team decides whether a missing or invalid signature blocks the artifact (`enforce`), is only reported (`warn`) or is not checked (`off`). This spec lists the artifacts, defines one signature format and one trust model for all of them, and states who signs, who verifies and what happens when verification fails.

The requirement comes from Andreas (2026-12-21): all artifacts must be signable and verifiable, optionally. Bundle signing was already planned (C-04, E-07, spec 005); Wasm modules, container images, validator data, the catalog and the `gwr` releases were only pinned by digest or not covered at all.

Background: [docs/concept.md](../../docs/concept.md), sections "Delivery" and "Signatures". The bundle format is in [spec 005](../005-bundle-format/spec.md) and the agent in spec 004 (draft in pull request #6). This spec owns everything about signatures; "Changes needed in other specs" lists what those specs need to adopt.

## Requirements covered

The phase column is a proposal.

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| I-01 | Every artifact class can be signed and verified, with one signature format | inventory, signature format | MVP for the format |
| I-02 | Verification is opt-in per environment and artifact class: `enforce`, `warn`, `off` | trust configuration, modes | MVP |
| I-03 | Trusted signers per environment: public keys or keyless identities, several at once for rotation | trust configuration | MVP keys, V1 keyless |
| I-04 | The pipeline signs the bundle with cosign between `gwr push --hold` and `gwr push --existing`; `gwr` only verifies | signing bundles | MVP |
| I-05 | The agent verifies the bundle signature before reading content, also when it restarts from its state | agent: bundles | MVP |
| I-06 | The agent verifies Wasm module signatures before writing a module | agent: Wasm modules | V1 |
| I-07 | The tool repository signs all release artifacts: binaries, images, Wasm modules, catalog, Helm chart | release artifacts | V1 |
| I-08 | Admission policy for container images, generated from the environment's trust | container images | V1 |
| I-09 | Verification works offline: signatures travel with the artifact, trust roots with the configuration | offline verification | MVP |
| I-10 | Catalog import verifies the catalog signature | catalog | V1, depends on open decision 12 |
| I-11 | Signed push receipts for promotion | receipts | Later |
| I-12 | Build provenance and SBOM as signed attestations | open questions | Later |
| I-13 | Protection against moving the environment tag back to an older, validly signed bundle | open questions | Later |
| I-14 | The agent can sign its status records; `push --wait` verifies them | status records | V1 |
| I-15 | The pipeline can sign the workload output; the deploy step verifies it | workload output | V1 |
| C-04 | `push` uploads and moves tags; `--hold` and `--existing` around the signing step | signing bundles | MVP |
| E-06 | Checksums are mandatory | digests stay the basis; signatures sign digests | MVP |
| E-07 | Verify signatures, approved sources only | all verification points | see I-05, I-06 |
| G-11 | Pipeline templates | verify `gwr` before running it | V1 |

## Scope

In scope:

- Inventory of all artifacts, with producer, signer and verification point.
- Signature format and where signatures are stored.
- Trust configuration in `Environment` and its validation.
- Signing in `gwr push` and in the release pipeline of the tool repository.
- Verification in the agent, in `gwr push`, in catalog import and in the pipeline templates.
- Generated admission policies for container images.
- Findings, status codes and metrics.

Out of scope:

- Running an admission controller; Gatewright only generates its policy.
- Key management beyond referencing a key: creating, storing and rotating private keys is done outside Gatewright, like secrets (decided, concept).
- Signed Git commits in configuration repositories: `gwr` reads no Git (decided). Git hosting rules can require them; the bundle's `revision` links the bundle to the commit.
- TLS (terminated at the load balancer, decided) and credentials (S-01 to S-06).

## Terms

- **Artifact class:** artifacts with the same producer and the same verification point: `bundle`, `wasm`, `image`, `release`, `receipt`, `status`.
- **Signer:** a named trust anchor, either a public key or a keyless identity (OIDC issuer and subject of a CI job).
- **Trust:** `Environment.spec.trust`, the signers and the verification mode per class.

## Inventory

| Artifact | Class | Produced by | Signed by | Verified by |
| --- | --- | --- | --- | --- |
| Bundle: manifest, xDS files, validator data, time slices | `bundle` | `gwr push` | pipeline of the configuration repository, with cosign | agent, before reading content; `gwr push --existing` |
| Files inside the bundle: LDS, CDS, RDS, ECDS, SDS, OAS, WSDL, XSD, `schedule/` | – | `gwr render` | covered by the bundle signature: the signed manifest lists the SHA-256 of every file (spec 005) | agent, with the bundle |
| Wasm policy modules | `wasm` | release pipeline of the tool repository, or the platform's own module pipeline | that pipeline | agent, before writing the module |
| Container images: `gwr-agent`, local services such as validators, `gwr` for pipelines | `image` | release pipeline of the tool repository | that pipeline | admission controller of the cluster (I-08); deploy step outside Kubernetes |
| Envoy image | `image` | upstream | the platform, after mirroring (see Release artifacts) | as above |
| `gwr` binaries, checksum file, catalog archive, Helm chart | `release` | release pipeline of the tool repository | that pipeline | pipeline templates before running `gwr`; catalog import; deploy step |
| Push receipt | `receipt` | `gwr push` | the pipeline, with `cosign sign-blob` | `gwr push --promoted-from` |
| Status records (spec 004, optional) | `status` | agent | the agent, with a key per environment from the secret store | `gwr push --wait` |
| Workload output: Envoy bootstrap, Helm values, manifests | – | `gwr workload render` | the pipeline, with cosign | the deploy step or the GitOps tool |

No artifact is exempt (I-01). Two are signed by a different party than the rest: status records by the agent (I-14), the workload output by the pipeline that deploys it (I-15).

## Signature format

Decided (Andreas, 2026-12-21, open decision 18): Sigstore.

- **One format for all classes:** a Sigstore bundle (media type `application/vnd.dev.sigstore.bundle.v0.3+json`), as written by cosign 3.
- **OCI artifacts** (bundle, Wasm modules, images, Helm chart): the signature is stored as an OCI 1.1 referrer whose `subject` is the signed manifest. This is the default of cosign 3 ([cosign changelog](https://github.com/sigstore/cosign/blob/main/CHANGELOG.md), documented). Registries must support the OCI 1.1 referrers API; cosign's new format does not fall back to the tag schema (documented in the Sigstore documentation on OCI referrers). Which registries in use support it is assessed only.
- **Files** (binaries, checksum file, catalog archive, receipt): a detached file `<file>.sigstore.json` next to the file.
- **What is signed:** the digest of the OCI manifest, or the SHA-256 of the file. A signature on an OCI artifact therefore covers its config blob and all layers.
- **Interoperability:** cosign writes every signature, and `gwr`, the agent, admission controllers and humans verify the same format (acceptance criterion 1).
- **No public transparency log by default.** Artifacts are private, and a keyless certificate names the repository and workflow. No Gatewright component contacts a Sigstore service; the pipeline configures cosign accordingly (see Bundles). Keyless signing then needs a timestamp authority or a transparency log of a private Sigstore instance; GitHub's own instance for private repositories has no transparency log and needs GitHub Enterprise Cloud ([GitHub documentation](https://docs.github.com/en/actions/concepts/security/artifact-attestations), documented).

Why Sigstore and not Notation (Notary Project), as compared before the decision:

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

Decided (Andreas, 2026-12-21, open decision 19): verification is opt-in for every class, the bundle included. An environment without `trust`, or a class not listed under `verify`, is not verified, and `gwr validate` does not warn about it. That production has a `trust` block is therefore up to the platform team's review of `platform/` (CODEOWNERS).

```yaml
# platform/environments/prod.yaml
apiVersion: gatewright.org/v1alpha1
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
      - name: gatewright-release
        keyless:
          issuer: https://token.actions.githubusercontent.com
          subjectRegexp: ^https://github\.com/andreaseri/gatewright/\.github/workflows/release\.yml@refs/tags/.+$
          trustedRoot: ../files/trusted-roots/github.json   # relative to this file (spec 001)
      - name: envoy-mirror
        publicKey: |
          -----BEGIN PUBLIC KEY-----
          ...
          -----END PUBLIC KEY-----
    verify:
      bundle: { signers: [config-pipeline-prod] }
      wasm:   { signers: [gatewright-release] }
      image:  { signers: [gatewright-release, envoy-mirror], mode: warn }
      release: { signers: [gatewright-release] }
```

```yaml
# platform/environments/dev.yaml
apiVersion: gatewright.org/v1alpha1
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
| `signers[].publicKey` | one PEM block of type `PUBLIC KEY`: ECDSA P-256 or P-384, Ed25519, or RSA with at least 2048 bits |
| `signers[].keyless.issuer` | OIDC issuer URL, compared exactly |
| `signers[].keyless.subject`, `subjectRegexp` | exactly one of the two; `subject` is compared exactly, `subjectRegexp` is RE2 and must start with `^` and end with an unescaped `$` |
| `signers[].keyless.trustedRoot` | path of a Sigstore trusted root (JSON), relative to the file of the `Environment` and inside its input (spec 001, Files); required, because no component fetches trust roots at runtime |
| signer | exactly one of `publicKey` and `keyless` |
| `verify.<class>` | class is one of `bundle`, `wasm`, `image`, `release`, `receipt`, `status` |
| `verify.<class>.mode` | `enforce` (default), `warn` or `off` |
| `verify.<class>.signers` | required unless `mode: off`; names from `signers`; one valid signature from any listed signer is enough |
| no `trust`, or a class not listed | the class is not verified, as with `mode: off` (decided) |

Modes:

| Mode | Missing or invalid signature | Use |
| --- | --- | --- |
| `enforce` | the artifact is refused; error | production |
| `warn` | the artifact is used; warning and metric | introducing signatures without blocking |
| `off` | nothing is checked, nothing is requested from the registry | switching a class off for a while without removing its signers; leaving the class out has the same effect |

A signature is valid if it verifies against one of the listed signers and signs exactly the artifact's digest; for keyless signers, the certificate's issuer and subject also match and its timestamp lies within the certificate's validity.

Rules:

- **Trust never comes from the artifact it protects.** The agent receives trust through the workload (`GWR_AGENT_CONFIG`, spec 004), never through a bundle. A trust change is a platform pull request followed by a pod rollout.
- **Rotation:** list the new signer next to the old one, switch signing, then remove the old one.
- **One key per environment** (recommended): a test pipeline key then cannot sign prod bundles. Together with the manifest's `environment` check (spec 005), a test bundle cannot be moved to prod.
- **No secrets in Git:** public keys and identities are not secret and belong in Git. Private keys never appear in Git or in any resource, and `gwr` never handles them: cosign in the pipeline signs (S-01).
- `gwr workload render` copies `trust` into the agent configuration and embeds the trusted roots it references.

## Signing

### Bundles (I-04)

Decided (Andreas, 2026-12-21, open decision 20): `gwr` does not sign. The pipeline signs with cosign between two calls of `gwr push`, and `gwr` only verifies.

```sh
REPO=registry.internal/gatewright/bundles/main
gwr push bundle/ --to $REPO --hold --format json     # upload, immutable tag only; prints digest and tag
cosign sign --yes --key "$KEY" $REPO@sha256:...      # any cosign method, see below
gwr push --existing prod-3f2c1ab9e0d4 --to $REPO --platform platform/   # verify, then move "prod"
```

| `--key` of cosign | Private key | Hosts cosign contacts besides the registry |
| --- | --- | --- |
| a file, e.g. `cosign.key` from `cosign generate-key-pair` | file from the pipeline's secrets, password in `COSIGN_PASSWORD` | none |
| `awskms://...`, `gcpkms://...`, `azurekms://...` | in the cloud KMS; it never leaves the KMS | the KMS |
| `hashivault://<key>` | Vault Transit key | Vault |
| none (keyless) | none; a short-lived certificate for the CI job's identity | Fulcio and a timestamp authority or transparency log |

- **`push --hold`** runs every check of spec 005 (partial bundle, revision, tag conflict, promotion), uploads blobs and manifest and sets the immutable tag. It does not move the environment tag and writes no receipt. It prints the digest and the immutable tag.
- **cosign** signs the digest, never a tag, so nothing can be swapped in between the steps. It stores the Sigstore bundle as a referrer in the same repository.
- **`push --existing <tag> --platform <path>`** resolves the tag, reads `trust.verify.bundle` from the `Environment` of the bundle's environment among the platform inputs (spec 001) and verifies the referrers against its signers. Only if one signature is valid does it move the environment tag and write the receipt; otherwise `PUSH_SIGNATURE_INVALID`. Without `verify.bundle`, or with `mode: off`, it moves the tag without checking. The same call serves rollback (spec 005).
- **Required signature:** `gwr render` sets `signature.required: true` in the manifest when `verify.bundle.mode` is `enforce`. `push` without `--hold` then fails with `PUSH_SIGNATURE_REQUIRED` before uploading anything, because it would move the environment tag to an unsigned bundle. Without `signature.required`, a single `push` uploads and moves the tag as before.
- **No keys in `gwr`:** `gwr` has no signing option, holds no private key and contacts only the registry. It never contacts a KMS, Vault or a Sigstore service; the pipeline does that through cosign.
- **Public transparency log:** cosign 3 uses the public Sigstore services by default. For private artifacts the pipeline must sign without them, with a signing configuration (`--signing-config`) that names only private services or none. `--tlog-upload` is deprecated since cosign 3.0.3 (documented, cosign changelog); the exact flags are to be confirmed (plan).
- **Pipeline templates** (G-11) contain the three steps and install cosign in a pinned version, verified like `gwr`.

### Release artifacts (I-07)

The release workflow of the tool repository signs everything it publishes:

| Artifact | Signature |
| --- | --- |
| images `gwr`, `gwr-agent`, validators | referrer on the image digest |
| Wasm modules | referrer on the module digest |
| Helm chart as OCI artifact | referrer on the chart digest |
| `gwr` binaries | one `checksums.txt` listing their SHA-256, signed as `checksums.txt.sigstore.json` |
| catalog archive | `catalog-<version>.tar.gz.sigstore.json` |

- **Signer:** the keyless identity of the release workflow, or a KMS key if no private Sigstore instance is available. The release notes name the identity, so platform teams can copy it into `trust.signers`.
- **Wasm modules of the platform:** modules built outside the tool repository are signed by their own pipeline; the platform lists that signer under `verify.wasm.signers`.
- **Envoy image:** no signature of the official Envoy images was found in Envoy's documentation (not verified). Proposal: the platform copies the pinned Envoy image into its own registry, scans it and signs the copy as signer `envoy-mirror`. Copying the manifest unchanged keeps the digest (assessed), so `Gateway.spec.envoy.digest` stays the same.

## Verification

### Agent: bundles (I-05)

Spec 005 refers to this section in "Signature" and in step 2 of "Applying a bundle":

1. Resolve the environment tag to a digest (unchanged).
2. Unless `verify.bundle.mode` is `off`: list the referrers of the digest, take those with the Sigstore bundle artifact type, and verify them against the bundle signers until one is valid. Only then read the config blob.
   - `enforce`: no valid signature refuses the bundle with `AGENT_SIGNATURE`; no file changes.
   - `warn`: the agent continues, reports `AGENT_SIGNATURE` as a warning and counts it in the metric.
3. The agent stores the valid signature with the bundle in its state (`/var/lib/gwr/`) and verifies the stored bundle again after a container restart, before it uses the state. If that fails, it reports `AGENT_STATE_SIGNATURE`, discards the state and loads from the registry; `/ready` stays 503 until then.

With `bundle.layout` (local OCI image layout, spec 004) the agent reads the referrers from the layout's index the same way.

### Agent: Wasm modules (I-06)

- For every module in the manifest's `artifacts`, after checking the digest and before writing the file: unless `verify.wasm.mode` is `off`, verify the module's referrers against the `wasm` signers.
- A failure under `enforce` refuses the whole bundle with `AGENT_ARTIFACT_SIGNATURE`, like a missing module (spec 004). Under `warn` the module is written and the warning reported.
- The result is kept in the state per module digest and trust configuration, so a module is verified once, not on every poll.
- **Why, in addition to the digest:** the signed bundle manifest pins the module's digest, so integrity is already covered (spec 004). The module signature adds origin: it proves that the release pipeline built the module. A reviewer of a `PolicyDefinition` approves a digest but cannot tell a good one from a bad one by looking at it.

### Container images (I-08)

- The agent does not verify the images of its own pod: they start before or next to it, and the agent does not talk to the Kubernetes API (decided). Verification is the job of the cluster's admission controller.
- `gwr workload render --format admission-policy --engine <kyverno|policy-controller>` writes a policy that requires a valid signature from the `image` signers for exactly the images the workload names (Envoy, agent, local services), by digest. `warn` maps to the engine's audit mode (assessed per engine).
- Outside Kubernetes (Compose, VMs), the deploy step runs `cosign verify` for each image. The pipeline templates (G-11) contain this step.
- `gwr workload verify` (C-10) keeps checking offline that every image is pinned by digest. It does not check signatures, because it has no network access.

### Pipelines: `gwr` itself (I-07, G-11)

- The pipeline templates download `gwr` in a pinned version, verify `checksums.txt.sigstore.json` with `cosign verify-blob` against the release identity, and check the binary's SHA-256 against `checksums.txt` before running it. `gwr` cannot verify itself.
- The `gwr` image for pipelines is pinned by digest and verified with `cosign verify` in the same step.

### Catalog (I-10)

If the catalog is copied into configuration repositories by a command (open decision 12), the command reads a signed catalog archive and verifies its detached signature against `--trust-key <file>` or `--trust-identity <issuer>=<subject>` before writing any file. Failure: `CATALOG_SIGNATURE`. The catalog is not tied to an environment, so it does not use `Environment.trust`.

### Receipts (I-11, Later)

The pipeline signs `push-receipt.json` with `cosign sign-blob` and stores `push-receipt.json.sigstore.json` next to it. `gwr render` copies the public material of the target environment's `receipt` signers into the manifest's `promotion` block, and `push --promoted-from` verifies the receipt against it. This matters when test and prod are pushed by separate pipelines that do not trust each other's files.

### Status records (I-14, V1)

Decided (Andreas, 2026-12-22): status records are optional, written only if the agent has `status.repository` (spec 004), and so is their signature: the agent signs only if its configuration also has `status.signingKey`.

- **Key:** one key pair per environment, created outside Gatewright like the credentials. The private key is a PEM value `{"value": "<PEM>"}` in the secret store at the full path given in `status.signingKey`; the agent reads and refreshes it with the other secret-store values (spec 004), never from Git or from the bundle. The public key is a signer in `Environment.spec.trust`, listed under `verify.status`.
- **Signing:** the agent uploads the status record by digest, signs the digest, uploads the Sigstore bundle as a referrer and sets the tag last, so `push --wait` never sees a record before its signature. If the key cannot be read, the agent writes the record unsigned and reports `AGENT_STATUS_SIGN`; the mode on the verifying side decides whether it counts.
- **Verification:** `gwr render` copies the mode and the public material of the environment's `status` signers into the manifest (`status`), like the receipt signers into `promotion`, so `push --wait` needs no `--platform`. Under `enforce`, `push --wait` counts only records with a valid signature, neither as `applied` nor as `rejected`, and reports every other one as `PUSH_STATUS_SIGNATURE`. Under `warn` it counts them and reports the warning. The number of agents written into the receipt counts only verified records under `enforce`.
- **Why:** promotion (G-12) may require that agents in `test` applied a bundle. A forged record could then promote a bundle to `prod` that never ran in `test`. The separate status repository limits who can write (spec 004); the signature also shows which environment's agents wrote the record, because each environment has its own key.
- **Only keys:** keyless signing by the agent, e.g. with its Kubernetes service account token, would need Fulcio at runtime and contradict I-09. This is the only place where a Gatewright binary signs; `gwr` never signs (decided, open decision 20).

### Workload output (I-15, V1)

`gwr workload render` writes container fragments with the Envoy bootstrap, Helm values, kustomize patches or manifests. No Gatewright component loads them, so `gwr` neither signs nor verifies them, in line with open decision 20.

- **Signing:** the pipeline signs the files with `cosign sign-blob` and keeps `<file>.sigstore.json` next to each, or it pushes them as an OCI artifact, e.g. a Helm chart, and signs that with `cosign sign`.
- **Verification:** the deploy step runs `cosign verify-blob` before `helm upgrade` or `kubectl apply`. Flux verifies cosign signatures of an `OCIRepository` and of Helm charts from OCI registries itself, via `spec.verify` (documented, [Flux OCIRepository](https://fluxcd.io/flux/components/source/ocirepositories/)).
- **Templates:** the pipeline templates (G-11) contain both steps as options. The signer is configured in the deploy pipeline, not in `Environment.spec.trust`, because no Gatewright component verifies.
- The images the output names are verified separately at admission (I-08).

### Offline verification (I-09)

- No verification contacts Fulcio, Rekor, a timestamp authority or a TUF repository. Signatures come with the artifact (referrer or detached file), trust roots with the configuration. The agent thus still contacts only the registry, the secret store and the admin socket (spec 004, acceptance criterion 15).
- Key-based signatures without a transparency log entry are verified against the key alone; cosign 3.0.4 also verifies them offline without a trusted root (documented, cosign changelog). Keyless signatures need the timestamp in the Sigstore bundle and the trusted root from `keyless.trustedRoot`.

## Envoy

- **Envoy checks no signature and no checksum of files it reads via file-based xDS.** `PathConfigSource` has only `path` and `watched_directory` (documented, [config_source.proto](https://github.com/envoyproxy/envoy/blob/v1.36.2/api/envoy/config/core/v3/config_source.proto) in v1.36.2). The agent is therefore the last point where signatures are checked; after that, the files are protected only by the permissions of the volume (spec 004).
- **Envoy could fetch Wasm code itself** via `vm_config.code.remote`, which requires a `sha256` but has no field for a signature (documented, `RemoteDataSource` in [base.proto](https://github.com/envoyproxy/envoy/blob/v1.36.2/api/envoy/config/core/v3/base.proto) in v1.36.2). Gatewright does not use it: the agent fetches and verifies the module and writes it as a local file (concept, Wasm Artifacts).

## Findings, status codes and metrics

| Code | Where | Rule |
| --- | --- | --- |
| `TRUST_SIGNER_INVALID` | `validate`, error | `publicKey` is not one PEM block of type `PUBLIC KEY` holding an ECDSA P-256 or P-384, Ed25519 or RSA key of at least 2048 bits; both or neither of `publicKey` and `keyless`; both or neither of `subject` and `subjectRegexp`; a regexp that does not compile or does not start with `^` and end with an unescaped `$`; or a signer name used twice in one environment, at the later `name` |
| `TRUST_SIGNER_UNKNOWN` | `validate`, error | `verify.<class>.signers` names a signer not in `signers`; checked in every class, also with `mode: off` |
| `TRUST_SIGNERS_MISSING` | `validate`, error | `mode` is `enforce` or `warn`, also by default, but `signers` is missing or empty |
| `TRUST_ROOT_MISSING` | `validate`, error | `keyless.trustedRoot` names no existing file, or the file is not a Sigstore trusted root (a JSON object whose `mediaType` starts with `application/vnd.dev.sigstore.trustedroot` and that has a non-empty `certificateAuthorities` list); a path that is absolute or leads outside the input of the `Environment` produces `FILE_LOCATION` (spec 001) |
| `TRUST_SIGNER_UNUSED` | `validate`, warning | a signer no class refers to, whatever the class's `mode` |
| `PUSH_SIGNATURE_REQUIRED` | `push`, error | the manifest requires a signature and `push` is called without `--hold` |
| `PUSH_SIGNATURE_INVALID` | `push --existing`, `push --promoted-from`, error | no valid signature from the environment's signers |
| `PUSH_STATUS_SIGNATURE` | `push --wait`, warning | a status record without a valid signature from the `status` signers; not counted under `enforce` (V1) |
| `AGENT_SIGNATURE` | agent | bundle signature missing or invalid; error under `enforce`, warning under `warn` (code already in spec 004) |
| `AGENT_ARTIFACT_SIGNATURE` | agent | Wasm module signature missing or invalid; severity as above |
| `AGENT_STATE_SIGNATURE` | agent, error | the stored bundle fails verification after a restart |
| `CATALOG_SIGNATURE` | catalog import, error | catalog archive signature missing or invalid |
| `AGENT_STATUS_SIGN` | agent, warning | `status.signingKey` is set but the key cannot be read or used; the record is written unsigned (V1) |

Metric of the agent: `gwr_agent_signature_checks_total` with labels `class` (`bundle`, `wasm`, `state`) and `result` (`valid`, `invalid`, `missing`).

Exit codes and output formats follow spec 001.

## Acceptance criteria

1. A bundle uploaded with `gwr push --hold` and signed with `cosign sign --key` is accepted by `gwr push --existing` and by the agent. The same holds for a Wasm module signed with cosign, and, with a test Fulcio and a test timestamp authority, for keyless signatures (V1).
2. With `bundle` in `enforce`, the agent refuses an unsigned bundle, a bundle signed with a key not listed and a bundle whose signature belongs to another digest; it reports `AGENT_SIGNATURE`, and no file on the gateway changes.
3. With `bundle` in `warn`, the same three bundles are applied, `AGENT_SIGNATURE` is reported as a warning, and `gwr_agent_signature_checks_total{class="bundle",result=~"invalid|missing"}` increases.
4. With no `trust` block, and with `bundle: { mode: off }`, a recording registry shows no referrers request.
5. Rotation: with signers `old` and `new` listed, bundles signed by either are applied; after `old` is removed and the pod is rolled out, a bundle signed only by `old` is refused.
6. With `wasm` in `enforce`, a bundle that references a module without a valid signature from the `wasm` signers is refused with `AGENT_ARTIFACT_SIGNATURE`; a module verified once is not verified again on the next poll.
7. `gwr push` without `--hold` for a manifest with `signature.required: true` fails with `PUSH_SIGNATURE_REQUIRED` and uploads no blob; with `--hold` it sets only the immutable tag, and the environment tag stays where it was.
8. `gwr push --existing` refuses a bundle without a valid signature from the environment's bundle signers with `PUSH_SIGNATURE_INVALID` and moves no tag.
9. With networking limited to a test registry, `push --hold`, `push --existing` and the agent's verification succeed and contact no other host.
10. A state volume changed between two container restarts leads to `AGENT_STATE_SIGNATURE`; the agent loads the bundle from the registry again and `/ready` is 503 until it is applied.
11. `gwr validate` reports `TRUST_SIGNER_INVALID`, `TRUST_SIGNER_UNKNOWN`, `TRUST_SIGNERS_MISSING`, and `TRUST_ROOT_MISSING` for one fixture each; an environment without `trust` passes without findings.
12. `gwr workload render --format admission-policy --engine kyverno` for the example gateway names the Envoy, agent and validator images by digest with the `image` signers, and the policy is accepted by a test cluster with Kyverno (end-to-end, V1).
13. For every release, CI verifies each published artifact with `cosign verify` or `cosign verify-blob` against the documented release identity.
14. `gwr` has no option and reads no environment variable that takes a private key.
15. Status records (V1): with `status.signingKey` set, every status record has a signature referrer before its tag exists. With `status` in `enforce`, `push --wait --min-agents 1` ignores a record signed with another environment's key, reports `PUSH_STATUS_SIGNATURE` and times out; with a correctly signed record it succeeds.
16. Workload output (V1): in the example pipeline, a Helm values file signed with `cosign sign-blob` passes `cosign verify-blob` in the deploy step, and a changed file fails it.

## Changes needed in other specs

| Spec | Change | State |
| --- | --- | --- |
| 001 | `Environment.spec.trust` in the example, the `TRUST_*` findings under "Trust", `keyless.trustedRoot` in the Files table, `files/trusted-roots/` in the example arrangement, acceptance criterion 24 | done in this pull request |
| 005 | format; manifest field `signature.required`; `push --hold`; `PUSH_SIGNATURE_REQUIRED`, `PUSH_SIGNATURE_INVALID`; `push --existing --platform` verifies against the environment and moves the tag; receipt written by the call that moves the tag; verification modes in step 2 | done in this pull request; receipt signature later |
| 004 | `trust` in `GWR_AGENT_CONFIG` is a copy of `Environment.spec.trust` with embedded trusted roots; mode handling; Wasm signature check (replaces "No separate module signature"); signature stored in the state and checked after restarts; `bundle.layout` verifies only unless `mode: off`; new codes and metric | adopted in pull request #6 |
| 004 | status records (V1): agent setting `status.signingKey`, signing before the tag is set, `AGENT_STATUS_SIGN` (I-14) | adopted in pull request #6 |
| 005 | manifest field `status` with mode and signers for `push --wait` (I-14); open question on `push --wait` removed | done in this pull request |
| 003 | `gwr render` sets `signature.required` in the manifest; later `promotion.signers` and `status` | adopted in spec 003 |
| 011 | trust and trusted roots in the agent configuration | adopted in spec 011 |
| 011 | `--format admission-policy` (I-08, V1) | not in spec 011, added with V1 |

## Open questions

1. Registries without the OCI 1.1 referrers API: should the agent also read cosign's older tag format (`sha256-<digest>.sig`)? Proposal: no.
2. Rollback protection (I-13): anyone who can push to the bundle repository can move the environment tag to an older bundle that is validly signed. Idea: the pipeline adds a fresh signature with a trusted timestamp before `push --existing`, and the agent refuses a bundle whose newest signature is older than the applied one. Needs a timestamp authority, so it does not work with plain keys.
3. Should `trust` be able to require build provenance (SLSA) or an SBOM as signed attestations, e.g. for Wasm modules and images (I-12)?
4. Which admission engine is generated first, Kyverno or the Sigstore policy-controller?
5. Who refreshes the trusted roots that the environments name, e.g. in `platform/files/trusted-roots/` of the example arrangement, when a Sigstore instance rotates its keys? Proposal: a scheduled pipeline job in the configuration repository opens a pull request.
