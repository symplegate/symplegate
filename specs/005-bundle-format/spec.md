# 005 Bundle Format

Status: draft

A bundle is the complete Envoy configuration of one gateway in one environment, without secrets, as a signed OCI artifact. `gwr render` writes it as a directory, `gwr bundle` packs it, `gwr push` signs and uploads it, and the agent loads and applies it. This spec defines the rendered directory, the manifest, placeholders for credentials, the OCI mapping, tags, the push receipt and the rules the agent follows when it applies a bundle. It is the contract between the renderer (spec 003) and the agent (spec 004).

Background: [docs/concept.md](../../docs/concept.md), sections "Delivery" and "Components and Repository Structure".

## Requirements covered

| ID | Requirement | Covered here |
| --- | --- | --- |
| C-02 | `render` | rendered directory and manifest |
| C-04 | `push` | OCI mapping, tags, signature, receipt |
| C-11 | `bundle` | packing into an OCI image layout |
| C-12 | Scope selection | partial bundles |
| G-08 | Rollback | immutable tags, moving the environment tag back |
| G-12 | Promotion rules | receipt and `--promoted-from` |
| E-06 | Checksums are mandatory | digests for every file and artifact |
| E-07 | Verify signatures | signature on every bundle |
| R-05 | Last valid configuration stays active | apply rules of the agent |
| R-06 | Changes without restart | per-file updates |
| S-01, S-06 | References instead of values, no secrets in outputs | placeholders |

## Scope

In scope:

- Layout of the rendered directory and of the bundle.
- The manifest `bundle.json`.
- Placeholders for credentials.
- Mapping to an OCI artifact, tags, signature.
- Push receipt and promotion check.
- What the agent checks and in which order it writes files, as far as the bundle determines it.
- Reproducibility.

Out of scope:

- How the renderer produces Envoy resources (spec 003).
- Agent internals: polling, secret store authentication, metrics, status endpoint (spec 004).
- Which APIs a gateway serves (`Gateway` kind, later spec).
- Where `push --wait` reads the agents' status from (open).

## Overview

```text
gwr render --gateway main --env prod -o out/        # directory, no network
gwr bundle out/ --revision 3f2c1ab9e0d4 -o bundle/  # OCI image layout, no network
gwr push bundle/ --to registry.internal/gatewright/bundles/main [--promoted-from <dir>]
```

`render` and `bundle` never access the network. `push` contacts only the registry given in `--to`. None of the three reads Git or a secret store.

## Rendered directory

```text
out/
├── bundle.json                    # manifest
├── envoy/
│   ├── lds.yaml
│   ├── cds.yaml
│   ├── rds/<route-config>.yaml    # one resource per file
│   ├── ecds/<filter-config>.yaml  # one resource per file
│   └── sds/<secret>.yaml          # one resource per file
└── files/<domain>/<path>          # validator data referenced via x-type: file
```

- `envoy/` corresponds to `/etc/envoy/generated/` on the gateway, without the bootstrap (written from the workload) and without `wasm/` (fetched by the agent, see artifacts). `files/` corresponds to `/etc/gwr/files/`.
- File names are the resource names. RDS, ECDS and SDS files hold exactly one resource each, because Envoy rejects such files with more than one (see concept, chapter 5 revisions).
- **Names:** resource names and file names (without `.yaml`) use only `a-z`, `0-9` and `-`, so they appear unchanged in Envoy's statistic names, which the agent reads (spec 004).
- **File content:** every xDS file is a `DiscoveryResponse` with `resources` and without `version_info`. The agent sets `version_info` to a hash of the final content after substitution and uses it to confirm that Envoy took the file (spec 004).
- Only regular files; no symbolic links, no absolute paths, no `..`.
- **Canonical YAML:** keys sorted, no anchors or aliases, UTF-8, LF line endings, a final newline. The renderer re-encodes Envoy resources instead of writing the output of `protojson` directly, because that output is deliberately not stable across builds (documented, [protojson](https://pkg.go.dev/google.golang.org/protobuf/encoding/protojson)).

## Manifest

```json
{
  "formatVersion": 1,
  "gateway": "main",
  "environment": "prod",
  "revision": "3f2c1ab9e0d4",
  "partial": false,
  "generator": { "name": "gwr", "version": "0.1.0" },
  "envoy": { "version": "1.36.2" },
  "promotion": { "after": ["test"] },
  "files": [
    { "path": "envoy/lds.yaml", "type": "lds", "sha256": "..." },
    { "path": "envoy/ecds/billing-client-contract.yaml", "type": "ecds", "sha256": "..." },
    { "path": "files/billing/invoices.oas.yaml", "type": "data", "sha256": "..." }
  ],
  "artifacts": [
    { "type": "wasm", "name": "client-contract",
      "image": "registry.internal/gateway/policies/client-contract",
      "digest": "sha256:4b1e...", "path": "wasm/client-contract-4b1e....wasm" }
  ],
  "services": [
    { "name": "oas", "image": "registry.internal/gateway/validators/oas", "digest": "sha256:9c2f..." }
  ],
  "credentials": [
    { "id": "billing.billing-app", "path": "billing/billing-app", "format": "sha256-hex-list",
      "files": ["envoy/ecds/billing-client-contract.yaml"] }
  ]
}
```

| Field | Rule |
| --- | --- |
| `formatVersion` | integer, incremented on every incompatible change; the agent refuses versions it does not know |
| `gateway`, `environment` | the agent refuses a bundle for another gateway or environment than it is configured for |
| `revision` | source revision, set by `gwr bundle --revision`; opaque string; required by `push` |
| `partial` | `true` if rendered with `--domain`, `--changed-files` or `-f` (spec 001); `push` and the agent refuse partial bundles |
| `generator`, `envoy` | informational; `envoy.version` is the version the pipeline validated against |
| `promotion` | copied from the `Environment`; lets `push` check promotion without reading the repository |
| `files` | every file under `envoy/` and `files/` with type and SHA-256 of its content as rendered, i.e. with placeholders; the list is sorted by `path` and complete |
| `artifacts` | Wasm modules with image and digest, and the path below `/etc/envoy/generated/` where the agent puts them; the path contains the digest, so a new module never overwrites one an active ECDS file still references |
| `services` | local `ext_proc` services the bundle expects in the pod; the agent checks that `/var/run/gwr/proc/<name>.sock` exists before it applies the bundle |
| `credentials` | one entry per placeholder: id, secret path relative to the environment's `pathPrefix`, value format, files containing it; never a value |

The manifest is written as canonical JSON: keys sorted, no insignificant whitespace, UTF-8.

## Placeholders

- **Syntax:** a YAML scalar whose entire value is `${gwr:credential:<id>}`. A placeholder never is part of a longer string and never a map key.
- **Replacement:** the agent replaces the whole node with the value encoded according to `format`.

| Format | Replacement |
| --- | --- |
| `string` | string scalar |
| `sha256-hex` | string scalar, 64 lowercase hex characters |
| `sha256-hex-list` | sequence of one or two such strings, for rotation |

- **Only where Envoy does not check the format.** Placeholders appear only in configuration that Envoy passes on unchecked: Wasm plugin `configuration`, gRPC initial metadata and generic secrets in SDS files. This keeps `envoy --mode validate` working with placeholders in place. The renderer guarantees this (spec 003). Which fields Envoy leaves unchecked is assessed, not verified.
- `render` never writes a credential value. Literal values in policy configuration are already rejected by `POLICY_CREDENTIAL_LITERAL` (spec 001).
- The secret store's address and authentication are not part of the bundle. The agent gets them from the workload (`Environment.secretStore`).

## OCI artifact

The bundle follows the artifact guidelines of the OCI image specification 1.1 for an artifact with files and a config blob (documented, [manifest.md](https://github.com/opencontainers/image-spec/blob/main/manifest.md)):

| Part | Value |
| --- | --- |
| `artifactType` | `application/vnd.gatewright.bundle.v1` |
| `config` | media type `application/vnd.gatewright.bundle.config.v1+json`, content: `bundle.json` |
| `layers` | exactly one layer, media type `application/vnd.gatewright.bundle.content.v1.tar+gzip`, containing `envoy/` and `files/` |
| annotations | `org.opencontainers.image.revision`, `org.gatewright.gateway`, `org.gatewright.environment` |

- The agent can read the manifest from the config blob without downloading the layer.
- No creation timestamp, neither as annotation nor in the tar. Tar entries are sorted by path, with mode 0644 for files and 0755 for directories, owner 0, modification time 0; the gzip header carries no name and no time.
- `gwr bundle` writes an OCI image layout (`oci-layout`, `index.json`, `blobs/`) into the output directory.

## Tags

| Tag | Example | Behavior |
| --- | --- | --- |
| immutable | `prod-3f2c1ab9e0d4` | `<environment>-<revision>`, revision shortened to 12 characters; never moved |
| environment | `prod` | points to the current bundle of the environment; the agent follows this tag |

- The repository is given by `--to`, one repository per gateway.
- `push` uploads blobs, the manifest and the signature first, then sets the immutable tag and moves the environment tag last. Agents therefore see only complete, signed bundles.
- An existing immutable tag with a different digest is an error (`PUSH_TAG_CONFLICT`). With the same digest, nothing is uploaded and only the environment tag is moved.
- **Rollback:** `gwr push --existing prod-<revision>` verifies the signature of the already pushed bundle and moves the environment tag to it. The Git revert (G-08) follows as the permanent fix.

## Signature

- `push` signs the digest of the bundle manifest and attaches the signature as an OCI referrer (`subject` points to the bundle).
- Key-based or keyless signing is a choice of the pipeline; the format is Sigstore-compatible (assessed, see plan).
- The agent verifies the signature against keys or identities from its configuration before it reads any content. Unsigned bundles or invalid signatures are refused.

## Receipt and promotion

After a successful push, `push` writes `push-receipt.json` next to the layout. It is not part of the bundle and does not change its digest.

```json
{
  "repository": "registry.internal/gatewright/bundles/main",
  "digest": "sha256:...",
  "tags": ["test-3f2c1ab9e0d4", "test"],
  "gateway": "main",
  "environment": "test",
  "revision": "3f2c1ab9e0d4",
  "pushedAt": "2026-12-21T17:00:00Z"
}
```

`gwr push <bundle> --promoted-from <dir>` checks, without network access, that `<dir>` holds a receipt whose environment is listed in the bundle's `promotion.after`, whose gateway is the same and whose revision is the same. If `promotion.after` is set, `--promoted-from` is required.

## Applying a bundle

The agent (spec 004) applies a bundle in this order. Any failure before step 7 leaves the gateway unchanged.

1. Resolve the environment tag to a digest. If it equals the applied digest, stop.
2. Verify the signature. Read the config blob; check `formatVersion`, `gateway`, `environment` and `partial`.
3. Fetch the layer. Check every file against `files`: path rules, SHA-256, no unlisted files.
4. Fetch every artifact by digest and verify it.
5. Check that every socket listed in `services` exists.
6. Resolve every entry in `credentials`. A missing or malformed value refuses the whole bundle (fail closed).
7. Write files that changed after substitution, each by atomic rename, in stages so that referenced resources exist before the resources that reference them:

   | Stage | Files | Reason |
   | --- | --- | --- |
   | 1 | Wasm modules, data files | referenced by ECDS |
   | 2 | SDS, CDS | clusters are referenced by routes and by `ext_proc` filters |
   | 3 | ECDS, RDS | referenced by listeners |
   | 4 | LDS | |

   Each stage is confirmed via Envoy's statistics before the next one starts (spec 004).
8. Delete files no longer listed, and Wasm modules no ECDS file references.
9. If Envoy rejects an update, rewrite the files of the previous bundle and report both digests.

The staged order and the rollback in step 9 are assessed: file-based xDS applies each file on its own, so a bundle cannot be switched atomically as a whole.

## Findings and exit codes

| Code | Command | Rule |
| --- | --- | --- |
| `BUNDLE_PATH` | `bundle` | absolute path, `..`, symbolic link or file outside `envoy/` and `files/` |
| `BUNDLE_NAME` | `bundle` | an xDS resource or file name with characters other than `a-z`, `0-9` and `-`, or a file in `envoy/` with `version_info` |
| `BUNDLE_UNLISTED_FILE` | `bundle` | file in the directory but not in `files` |
| `BUNDLE_DIGEST` | `bundle` | content does not match the SHA-256 in `files` |
| `BUNDLE_FORMAT` | `bundle`, `push` | unknown `formatVersion` or invalid manifest |
| `BUNDLE_PARTIAL` | `push` | `partial: true` |
| `BUNDLE_REVISION_MISSING` | `push` | empty `revision` |
| `PUSH_TAG_CONFLICT` | `push` | immutable tag exists with a different digest |
| `PROMOTION_REQUIRED` | `push` | `promotion.after` set but no `--promoted-from` |
| `PROMOTION_RECEIPT` | `push` | no readable receipt in `--promoted-from` |
| `PROMOTION_ENVIRONMENT` | `push` | receipt environment not in `promotion.after`, or another gateway |
| `PROMOTION_REVISION` | `push` | receipt revision differs |

Exit codes and output formats follow spec 001: 0 success, 1 at least one error, 2 usage error or unreadable input.

## Acceptance criteria

1. Rendering the example repository of spec 001 twice produces byte-identical directories; bundling both with the same revision produces the same manifest digest.
2. No credential value appears in any rendered file. Every credential is a placeholder that is a whole scalar, and every placeholder is listed in `credentials`.
3. Adding a file to the rendered directory makes `gwr bundle` fail with `BUNDLE_UNLISTED_FILE`; changing a file makes it fail with `BUNDLE_DIGEST`.
4. A bundle rendered with `--domain billing` has `partial: true`, and `gwr push` refuses it with `BUNDLE_PARTIAL` and exit code 1.
5. The OCI layout has `artifactType`, the config media type and exactly one layer, carries `org.opencontainers.image.revision` and has no creation timestamp.
6. Against a local test registry, `push` sets `prod-<revision>` and `prod`. Pushing the same bundle again uploads no blob. Pushing a different bundle under the same immutable tag fails with `PUSH_TAG_CONFLICT`.
7. `push --existing prod-<revision>` moves `prod` to the earlier bundle after verifying its signature.
8. With `promotion.after: [test]`, `--promoted-from` a test receipt with the same revision passes; another revision fails with `PROMOTION_REVISION`, a receipt from `dev` with `PROMOTION_ENVIRONMENT`, no option with `PROMOTION_REQUIRED`.
9. `render` and `bundle` pass with networking disabled; `push` contacts no host other than the registry in `--to`.
10. Together with spec 004: a bundle with an invalid signature, another gateway or environment, `partial: true`, an unknown `formatVersion`, a missing socket or a missing credential is not applied, and the files on the gateway stay unchanged.

## Open questions

- Signature format: Sigstore bundle via OCI referrers, or Notation? Both are assessed only.
- Should validator data get its own layer per domain, so a large OAS change does not re-transfer everything?
- Which Envoy fields are really passed on unchecked, so placeholders can stand there? To be verified per filter in spec 003 and in the end-to-end tests.
- Where does `push --wait` read the agents' status from? Spec 004 (PR 6) proposes status records in a separate registry repository.
- Should a missing client hash block only that client instead of refusing the whole bundle (step 6)? Asked in spec 004 (PR 6).
