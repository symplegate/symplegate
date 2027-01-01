# 005 Bundle Format

Status: implemented

A bundle is the complete Envoy configuration of one gateway in one environment, without secrets, as an OCI artifact that can be signed. `spg render` writes it as a directory, `spg bundle` packs it, `spg push` uploads it, cosign in the pipeline signs it if the environment requires it, and the agent loads and applies it. This spec defines the rendered directory, the manifest, the schedule of later time slices, placeholders for credentials, the OCI mapping, tags, the push receipt and the rules the agent follows when it applies a bundle. It is the contract between the renderer (spec 003) and the agent (spec 004).

Background: [docs/concept.md](../../docs/concept.md), sections "Delivery" and "Components and Repository Structure".

## Requirements covered

| ID | Requirement | Covered here |
| --- | --- | --- |
| C-02 | `render` | rendered directory and manifest |
| C-04 | `push` | OCI mapping, tags, signature, receipt |
| C-11 | `bundle` | packing into an OCI image layout |
| C-12 | Scope selection | partial bundles |
| G-08 | Rollback | immutable tags, moving the environment tag back |
| G-12 | Promotion rules | receipt; `--promoted-from` in V1 |
| E-06 | Checksums are mandatory | digests for every file and artifact |
| E-07 | Verify signatures | signature on the bundle; whether it is required and verified is set per environment (spec 007) |
| R-05 | Last valid configuration stays active | apply rules of the agent |
| R-06 | Changes without restart | per-file updates |
| S-01, S-06 | References instead of values, no secrets in outputs | placeholders |

## Scope

In scope:

- Layout of the rendered directory and of the bundle.
- The manifest `bundle.json`.
- The schedule: how later time slices and their instants are stored (spec 002 defines the slices).
- Placeholders for credentials.
- Mapping to an OCI artifact, tags, signature.
- Push receipt and promotion check.
- What the agent checks and in which order it writes files, as far as the bundle determines it.
- Reproducibility.

Out of scope:

- How the renderer produces Envoy resources (spec 003).
- Agent internals: polling, secret store authentication, metrics, status endpoint, and how it times the switch to a later slice (spec 004).
- Which APIs a gateway serves ([spec 003](../003-renderer/spec.md)) and the `Gateway` kind ([spec 011](../011-workload/spec.md)).
- The status records that `push --wait` reads (spec 004).

## Overview

```text
spg render --platform platform/ --source groups/ \
           --gateway main --env prod --now 2027-01-15 -o out/   # directory, no network
spg bundle out/ --revision 3f2c1ab9e0d4 -o bundle/              # OCI image layout, no network
spg push bundle/ --to registry.internal/symplegate/bundles/main [--hold]
         # V1: [--promoted-from <dir>] [--status <repository> [--wait] [--check-agents]]
cosign sign --yes --key "$KEY" registry.internal/symplegate/bundles/main@sha256:...   # only with --hold
spg push --existing prod-3f2c1ab9e0d4 --to registry.internal/symplegate/bundles/main --platform platform/
```

`render` and `bundle` never access the network. `push` contacts only the registry given in `--to` and the hosts that it names (see Registry access). Signing is done by cosign in the pipeline, between `push --hold` and `push --existing` (decided, spec 007). None of the three reads Git or a secret store. The pipeline passes the commit date of the revision as `--now` (spec 002), so the output does not depend on the day the pipeline runs.

## Rendered directory

```text
out/
├── bundle.json                    # manifest
├── envoy/
│   ├── lds.yaml
│   ├── cds.yaml
│   ├── rds/<route-config>.yaml    # one resource per file
│   ├── ecds/<filter-config>.yaml  # one resource per file; not generated at present (spec 003)
│   └── sds/<secret>.yaml          # one resource per file
├── files/<group-path>/@<digest>/<path>   # validator data referenced via x-type: file, also with x-from; <path>: see Validator data
└── schedule/<n>/envoy/...         # files that change at boundary n (see Schedule)
```

- `envoy/` corresponds to `/etc/envoy/generated/` on the gateway, without the bootstrap (written from the workload) and without `wasm/` (fetched by the agent, see artifacts). `files/` corresponds to `/etc/spg/files/` and holds only documents that a resolved policy uses; an OpenAPI document that only rulesets read (spec 008) stays out.
- **Validator data:** a document goes into the bundle with every file it references, directly or indirectly (`$ref` in OpenAPI, `import` and `include` in WSDL and XSD). `<path>` is the path relative to the lowest directory that holds the document and every file it references, so relative references keep working and the bundle does not depend on how the configuration arranges its directories (spec 001). `<digest>` is the first 12 hex characters of the SHA-256 over one line per file, sorted by path byte by byte: the path, a NUL byte, the SHA-256 of the content as 64 lower-case hex characters, and a line feed (decided, Andreas, 2026-12-27). The `@` in front of it cannot stand in the name of a group, so a file of the group `sales/orders` never has the path of one of the group `sales` (decided, Andreas, 2026-12-27). Changed content gets a new path, and the configuration that points to it changes in the same bundle (spec 009).
- File names are the resource names. RDS, ECDS and SDS files hold exactly one resource each, because Envoy rejects such files with more than one (see concept, chapter 5 revisions).
- **Names:** listeners, clusters, route configurations, virtual hosts and secrets, their `stat_prefix` and file names (without `.yaml`) use only `a-z`, `0-9` and `-`, so they appear unchanged in Envoy's statistic names, which the agent reads (spec 004). Names of routes are not restricted, because Envoy uses them in no statistic that the agent reads (decided, Andreas, 2026-12-26).
- **File content:** every xDS file is a `DiscoveryResponse` with `resources` and without `version_info`. The agent sets `version_info` to a hash of the final content after substitution and uses it to confirm that Envoy took the file (spec 004).
- `envoy/` holds slice 0, the state at the reference date. `schedule/<n>/` holds what changes at later boundaries. Every slice has `envoy/cds.yaml` and `envoy/lds.yaml`, because the bootstrap names both (spec 011) (decided, Andreas, 2026-12-27).
- Only regular files, no symbolic links. A path has segments separated by `/`, none of them empty, `.` or `..`, and is valid UTF-8 without backslashes and control characters (U+0000 to U+001F, U+007F to U+009F). No path of a file is the directory of another one (decided, Andreas, 2026-12-27). The type of a file follows from its path: `lds`, `cds`, `rds`, `ecds` and `sds` below `envoy/`, `data` below `files/<group-path>/@<digest>/`; below `schedule/<n>/` stand only files of `envoy/`. The `path` of an artifact is always `wasm/<name>-<64 hex characters of its digest>.wasm`, because the agent writes to it (decided, Andreas, 2026-12-27).
- **Canonical YAML:** block style with two spaces per level, list items indented below their key, an empty map as `{}` and an empty list as `[]`. The keys of a map are sorted byte by byte. Every string, also a key, stands in double quotes on one line: `"` and `\` get a backslash, a line break is `\n`, and every other character that cannot be printed is `\uXXXX` or `\UXXXXXXXX` in upper-case hex. A key has at most 1024 characters with its quotes and escapes, the limit of YAML for a key on one line; a longer one is an error, and nothing is written (decided, Andreas, 2026-12-27). Numbers, booleans and `null` have no quotes; 64-bit integers are strings, as in the JSON form of Protobuf. No comments, no document markers, no anchors or aliases, no tags; UTF-8, LF line endings, a final newline. "Can be printed" is `unicode.IsPrint` of Go (decided, Andreas, 2026-12-26). A reader accepts a character above U+00FF in both forms, because a later release of Go can print more characters, and nothing else that differs from this form (decided, Andreas, 2026-12-27). The renderer re-encodes Envoy resources instead of writing the output of `protojson` directly, because that output is deliberately not stable across builds (documented, [protojson](https://pkg.go.dev/google.golang.org/protobuf/encoding/protojson)).

## Manifest

```json
{
  "formatVersion": 1,
  "gateway": "main",
  "environment": "prod",
  "revision": "3f2c1ab9e0d4",
  "partial": false,
  "generator": { "name": "spg", "version": "0.1.0" },
  "agent": { "minVersion": "0.1.0" },
  "envoy": { "version": "1.40.2" },
  "promotion": { "after": ["test"] },
  "signature": { "required": true },
  "status": { "mode": "enforce", "signers": [ { "name": "agents-prod", "publicKey": "..." } ] },
  "referenceTime": "2027-01-15T00:00:00Z",
  "files": [
    { "path": "envoy/lds.yaml", "type": "lds", "sha256": "..." },
    { "path": "envoy/rds/billing.yaml", "type": "rds", "sha256": "..." },
    { "path": "files/billing/@9f2c4e1ab03d/openapi.yaml", "type": "data", "sha256": "..." }
  ],
  "artifacts": [
    { "type": "wasm", "name": "spg-client-contract",
      "image": "registry.internal/gateway/policies/spg-client-contract",
      "digest": "sha256:4b1e...", "path": "wasm/spg-client-contract-4b1e....wasm" }
  ],
  "services": [
    { "name": "spg-oas-validation-1-0-0", "image": "registry.internal/gateway/validators/spg-oas-validation", "digest": "sha256:9c2f..." }
  ],
  "credentials": [
    { "id": "billing.billing-app", "path": "billing/billing-app", "format": "sha256-hex-list",
      "files": ["envoy/rds/sales--orders.yaml", "schedule/2/envoy/rds/sales--orders.yaml"] },
    { "id": "sales.orders.orders-app", "path": "sales/orders/orders-app", "version": 8, "format": "sha256-hex-list",
      "files": ["envoy/rds/billing.yaml"] }
  ],
  "schedule": [
    { "slice": 1, "at": "2027-04-01T00:00:00Z",
      "files": [
        { "path": "schedule/1/envoy/rds/billing.yaml", "type": "rds", "sha256": "..." }
      ],
      "remove": [] },
    { "slice": 2, "at": "2027-07-01T00:00:00Z",
      "files": [
        { "path": "schedule/2/envoy/rds/sales--orders.yaml", "type": "rds", "sha256": "..." }
      ],
      "remove": [] }
  ]
}
```

`files` is shortened here. The credentials follow the contracts: the hash of `orders-app` stands in the routes of `billing`, whose API it calls, and is missing from slice 1 on, because its contract has expired.

| Field | Rule |
| --- | --- |
| `formatVersion` | integer, starts at 1 and matches the version in the media types; raised only if the manifest changes so much that an older agent could not read `agent.minVersion`, never for a new feature; the agent refuses versions it does not know and keeps reading all earlier ones (spec 004, Upgrades and versions) |
| `agent` | `minVersion`: the lowest agent version that understands every feature the bundle uses, from a table in `spg`; a release stands for its candidates too (decided, Andreas, 2026-12-29). `spg render` fails with `BUNDLE_AGENT_VERSION` if the agent in `Gateway.spec.agent.image` of the environment is older; an older agent refuses the bundle and keeps running; unknown fields are ignored with a warning (decided, Andreas, 2026-12-22; spec 004) |
| `gateway`, `bundle`, `environment` | the agent refuses a bundle for another gateway, name or environment than it is configured for; `bundle` is the name of the bundle and missing if the gateway has only one without a name (decided, Andreas, 2026-12-23, spec 011) |
| `revision` | the hash of the commit that was rendered, set by `spg bundle --revision`: 12 to 64 of the characters `0-9` and `a-f`, as Git writes it, whole or shortened. The manifest keeps it as given. `push` requires it and refuses another form with `BUNDLE_FORMAT`; the agent only shows it and does not check the form (decided, Andreas, 2026-12-27) |
| `partial` | `true` if rendered with `--group`, `--changed-files`, `-f` or `--context platform` (spec 001); `push` and the agent refuse partial bundles |
| `generator` | informational |
| `envoy` | `version`: the Envoy version the bundle was rendered and validated for, from `Gateway.spec.envoy`. The agent refuses a bundle for a newer minor version than its own Envoy (decided, spec 004) |
| `promotion` | V1: copied from the `Environment`; lets `push` check promotion without reading the repository |
| `signature.required` | `true` if the environment's `trust.verify.bundle.mode` is `enforce` (spec 007); `push` then uploads only with `--hold`, and the environment tag moves only through `push --existing`, which verifies the signature |
| `status` | only if the environment lists `status` under `trust.verify`: its `mode` and the public material of its signers (spec 007, I-14), so `push --wait` verifies status records without reading the repository |
| `referenceTime` | midnight UTC of the reference date (`spg render --now`, spec 002); slice 0 holds from then on; informational |
| `files` | every file under `envoy/` and `files/` with type and SHA-256 of its content as rendered, i.e. with placeholders; the list is sorted by `path` and complete |
| `artifacts` | Wasm modules with image and digest, and the path below `/etc/envoy/generated/` where the agent puts them; the path contains the digest, so a new module never overwrites one that an active configuration still references; covers every slice |
| `services` | local `ext_proc` services the bundle expects in the pod; the agent checks that `/var/run/spg/proc/<name>.sock` exists before it applies the bundle; covers every slice |
| `credentials` | one entry per placeholder: id, secret path relative to the environment's `pathPrefix`, optional `version`, value format, bundle paths of the files containing it, including files under `schedule/`; never a value |
| `schedule` | later time slices, see Schedule; an empty list if no expiry lies ahead |

**Missing fields.** `bundle` is missing if the gateway has no `bundles`, `revision` until `spg bundle` sets it, `promotion` if the `Environment` has none, which is always so until `push --promoted-from` exists (spec 003), `status` if the environment does not list `status` under `trust.verify` or gives it `mode: off`, `version` of a credential if the resource pins none, and `generator.version` if this `spg` was not built from a version tag. Every other field always stands in the manifest: a list without entries is `[]`, and `partial` and `signature.required` are `true` or `false`. No field is `null` or an empty text. `generator.version` is the version of the tag without `v`, also of a pre-release, e.g. `1.4.0-rc.1`. The signers in `status` are those with a `publicKey`, each once, in the order in which `verify.status.signers` first names them, with the text of the key as the resource states it; a signer with `keyless` is left out, because an agent signs only with a key (spec 007) (decided, Andreas, 2026-12-27).

**`artifacts` and `services`.** `artifacts` has one entry per Wasm module that a policy uses in any slice, sorted by `path`. Two digests of one definition are two entries with the same `name`, and two definitions with the same digest are two entries as well, because the path holds the name and the digest. `image` is the image as the definition states it, also with its tag; the agent pulls by `digest` and ignores the tag. `services` has one entry per service in the pod that a policy uses in any slice, sorted by `name`, with `image` and `digest` of `local`; a service that runs in the pods but that no policy of the bundle uses is not listed (decided, Andreas, 2026-12-27).

**`credentials`** has one entry per `id`, sorted by `id`, for the placeholders of all slices. `path` is relative to the environment's `pathPrefix`: the path that the resource states, for a client without `credential.path` its default `<group-path>/<client>` (spec 001). It has the form of a credential path (spec 001); in any other form it is `BUNDLE_FORMAT`, and `AGENT_FORMAT` in the agent, because it could leave `pathPrefix` (decided, Andreas, 2026-12-28). `version` comes from the client's `credential.version`, for the client certificate of an API from `upstreamTls.clientCertificate.version` and for that of a policy service from `services.<name>.tls.clientCertificate.version` of the `Environment`; `format` is the value format; `files` lists every file with the placeholder, sorted, also below `schedule/`. A value never stands there. One path can have several entries: two clients with the same `credential.path` have one each, with a `version` of their own, and a certificate and its key have two with the same `path` and `version`. If one id would get two paths, versions or formats, also in two slices, `render` stops with an internal error (decided, Andreas, 2026-12-27).

The manifest is written as canonical JSON in the form of the document of a custom policy (spec 003, Form): no spaces, the keys of every object sorted byte by byte, only printable ASCII, every other character escaped as stated there. Nothing follows the last `}`, also no line break. `spg bundle` adds `revision` and writes the manifest again in the same form; these bytes are the config blob (decided, Andreas, 2026-12-27).

## Schedule

Contracts and exemptions expire. So that an expiry takes effect on the gateway at its instant, even if no pipeline runs that day, spec 002 resolves one complete state per time slice, and the agent switches between them by itself (decided). The bundle stores slice 0 under `envoy/` and, for every later slice, only the files that change, together with the instant from which they apply.

- **Entries:** one per boundary of spec 002, sorted by `at`. `slice` is the number of the slice in spec 002, so the numbers are 1, 2, … without gaps and mean the same date in every bundle of the environment. A boundary that changes no file of this gateway or bundle has an entry with an empty list `files` and an empty list `remove`, and no directory `schedule/<n>/`; the agent then writes nothing and only records the new slice (decided, Andreas, 2026-12-27). Every `at` is later than `referenceTime` and than the `at` of the entry before it. Boundaries are midnights UTC, because `expires: 2027-03-31` holds until `2027-04-01T00:00:00Z` (spec 002).
- **`files`:** the files of this slice that are new or differ from the previous slice, each with its full content. `path` is the path in the bundle, `schedule/<n>/<target>`; the target is the path without the `schedule/<n>/` prefix and always lies under `envoy/`. Directories use the slice number, not the instant, because `:` is not allowed in file names on every system.
- **`remove`:** targets that the previous slice has and this slice does not have, sorted.
- **Effective state** at an instant *t*: slice 0, then every entry with `at` ≤ *t* in order, writing its files to their targets and deleting its `remove` paths. The result equals the complete slice of spec 002; the entries only carry the difference.
- **Everything is loaded up front.** Validator data under `files/`, `artifacts`, `services` and `credentials` cover every slice, so the agent fetches and checks all of them when it loads the bundle. Reaching a boundary then only replaces files and cannot fail on a missing module, socket or secret.
- **Same revision, same bundle:** `render` has no time-dependent output other than what follows from `--now`. With the commit date as `--now`, one release of `spg` always gives the same bundle for the same revision, so time passing never causes `PUSH_TAG_CONFLICT` (decided, Andreas, 2026-12-27). A bundle that is pushed or loaded after some of its boundaries is still correct: the agent applies the slices whose instant has passed at once.

## Placeholders

- **Syntax:** `${spg:credential:<id>}` as the entire value of a YAML scalar. A placeholder never is part of a longer string and never a map key.
- **Inside JSON (spec 003):** the configuration of a Wasm policy is a JSON document stored in one YAML string. There a placeholder is the entire value of a JSON string. A scalar that contains `${spg:credential:` without being a placeholder itself must therefore be a JSON document in the form of spec 003 (Form), which also excludes a key that occurs twice, otherwise the bundle is refused. A string that spells the text with escapes is no placeholder, and nobody replaces it (decided, Andreas, 2026-12-27).
- **Replacement:** the agent replaces the whole YAML node or JSON value with the value encoded according to `format`. For JSON it parses the document, replaces the value and writes it again as compact JSON with sorted keys, so a value can never break out of its position; every other value stays as it is, also all digits of a number (decided, Andreas, 2026-12-27).

| Format | Replacement |
| --- | --- |
| `string` | string scalar |
| `sha256-hex-list` | sequence of one or two strings of 64 lowercase hex characters, for rotation |
| `pem-certificate` | string scalar, PEM certificate chain, leaf first (S-07) |
| `pem-private-key` | string scalar, PEM private key matching that leaf (S-07) |

- **Only where Envoy does not check the format.** Placeholders appear only in configuration that Envoy passes on unchecked: Wasm plugin `configuration` (tested) and generic secrets in SDS files (assessed). Metadata for `ext_proc` services never contains any, because these services receive no secrets. The renderer guarantees this (spec 003).
- **Exception for certificates (S-07):** `pem-certificate` and `pem-private-key` stand in `certificate_chain.inline_string` and `private_key.inline_string` of an SDS `tls_certificate`, which Envoy parses as PEM when it builds the TLS context. The two entries share `path` and `version`, so the agent fills both from one read, in a form of its own (spec 004). The pipeline validates a copy with a test certificate (spec 003).
- **Only in Envoy's files.** These rules hold for the files below `envoy/` and `schedule/`. The agent replaces placeholders only in the files that `credentials` lists. A file below `files/` is copied byte by byte; it may hold the same text, and nobody replaces it there (decided, Andreas, 2026-12-27).
- `render` never writes a credential value. Literal values in policy configuration are already rejected by `POLICY_CREDENTIAL_LITERAL` (spec 001).
- The secret store's address and authentication are not part of the bundle. The agent gets them from the workload (`Environment.secretStore`).

## OCI artifact

The bundle follows the artifact guidelines of the OCI image specification 1.1 for an artifact with files and a config blob (documented, [manifest.md](https://github.com/opencontainers/image-spec/blob/main/manifest.md)):

| Part | Value |
| --- | --- |
| `artifactType` | `application/vnd.symplegate.bundle.v1` |
| `config` | media type `application/vnd.symplegate.bundle.config.v1+json`, content: `bundle.json` |
| `layers` | exactly one layer, media type `application/vnd.symplegate.bundle.content.v1.tar+gzip`, containing `envoy/`, `files/` and `schedule/`. It also holds the validator data, so any change transfers the whole layer again. The layer is small: 278 KB for 50 groups with 100 APIs and 3 slices (measured) (decided, Andreas, 2026-12-27) |
| annotations | `org.opencontainers.image.revision`, `org.symplegate.gateway`, `org.symplegate.environment`, and `org.symplegate.bundle` for a named bundle (decided, Andreas, 2026-12-27) |

- The agent can read the manifest from the config blob without downloading the layer.
- The OCI manifest is written in the form of `bundle.json`, canonical JSON without a line feed at the end. It has the keys `schemaVersion` (2), `mediaType` (`application/vnd.oci.image.manifest.v1+json`), `artifactType`, `config`, `layers` and `annotations`, and no `subject`. A descriptor has `mediaType`, `digest` and `size`. The annotations are for people and for the pages of a registry: `spg` and the agent read these values only from the config blob (decided, Andreas, 2026-12-27).
- An artifact is a bundle if its manifest has the `artifactType` above. It then has the config type above and exactly one layer of the type above. Anything else is refused before the config blob is read: by `push` with exit code 2, by the agent with `AGENT_FORMAT` (decided, Andreas, 2026-12-27); for a layout see spec 004, Status codes.
- No creation timestamp, neither as annotation nor in the tar. The tar has one entry per file and none for directories, which follow from the paths. The entries are sorted by path byte by byte, with mode 0644, owner and group 0 without names, and modification time 0. The format is USTAR; a path that does not fit into it, because it is too long or not ASCII, stands in a PAX record. The gzip header carries no name and no time (decided, Andreas, 2026-12-27).
- **Same digest:** the same directory and the same revision give the same digest with every run of one release of `spg`, on every platform. Another release gives another digest, because the manifest names it in `generator.version`. A build of the same release with another Go can compress the layer differently (tested: 1.25 and 1.27) and then gives another digest as well; the published binaries are all built with the Go of `.tool-versions` (decided, Andreas, 2026-12-27).

### Layout

- `spg bundle` writes an OCI image layout into the output directory: `oci-layout`, three files below `blobs/sha256/` and `index.json`. `index.json` has one entry, the descriptor of the OCI manifest with `artifactType` and the annotation `org.opencontainers.image.ref.name`, whose value is the environment. It stands for the environment tag, so an agent with `bundle.layout` finds the bundle without further settings. Both files are canonical JSON; the digest of the bundle does not depend on them (decided, Andreas, 2026-12-27).
- **Reading a layout.** Signatures and further tags can stand in the same `index.json`, and other programs leave out `artifactType` there or write another one. Whether an entry is a bundle is therefore read from its manifest. A key counts only as the OCI specification writes it, and a file in which a key stands twice is refused, because two programs could read different values. `push` takes the only bundle of the layout, which may stand there under several names; none or two different ones are exit code 2. The agent takes the bundle whose `ref.name` is `bundle.tag`; it refuses a layout that gives this name to no bundle or to two different ones, also if the layout holds only one bundle without a name. The size and the digest of every blob are checked (decided, Andreas, 2026-12-27).
- **Unpacking.** The agent unpacks the layer in memory, with a function that it shares with `spg`. The function accepts regular files only, each path once, and nothing behind the end of the archive. It stops as soon as the contents or the number of the files exceed the limits (spec 004, `limits`). The headers have a limit of their own, 8 KiB for each file that `limits` allows, so a small layer cannot expand without bound. The packed layer may have at most the sum of the two limits and is not read further. None of its files is written before the paths, the hashes and the lists are checked against the manifest, so no path of the archive ever reaches the file system unchecked (decided, Andreas, 2026-12-27). The packed layer itself may lie in the agent's own volume, under its digest. Held in memory, it did not fit into the 256 MiB that the agent had at first, with the largest bundles. On the disk, 64 MiB in 10,000 files with a manifest of 10 MiB fit (tested with a prototype; spec 004, Artifacts and state) (decided, Andreas, 2026-12-28).
- **Manifest.** A manifest of a bundle has at most 16 MiB. `spg bundle` refuses a longer one with `BUNDLE_FORMAT`. `push` and the agent do not read a longer one: exit code 2 and `AGENT_CONTENT` (decided, Andreas, 2026-12-27). It has at most 1,000,000 names and values, because an entry of three bytes, `{},`, needs 80 bytes in memory; a manifest that `spg` writes stays below that at 16 MiB. `spg bundle` and `push` refuse more with `BUNDLE_FORMAT` and the agent with `AGENT_FORMAT` (decided, Andreas, 2026-12-28). They refuse in the same way a manifest that is not valid UTF-8, that holds half of a surrogate pair such as `"\ud800"`, or in which a known field stands twice in its object: two programs could read different values from it (decided, Andreas, 2026-12-28).
- **OCI manifest.** An artifact whose OCI manifest has more than 64 KiB is no bundle and no module. That of `spg` has less than 1 KiB. The agent decodes it before it looks at the signature, and 4 MiB of nothing but empty layers would need more memory than the agent has (tested) (decided, Andreas, 2026-12-28).

## Tags

| Tag | Example | Behavior |
| --- | --- | --- |
| immutable | `prod-3f2c1ab9e0d4` | `<environment>-<revision>`, revision shortened to 12 characters; never moved |
| environment | `prod` | points to the current bundle of the environment; the agent follows this tag |

- The repository is given by `--to`, one repository per gateway, and one below it per named bundle, e.g. `.../bundles/main/finance` (decided, Andreas, 2026-12-23, spec 011).
- `--to` has the form `<host>[:<port>]/<path>`: that of `Gateway.spec.bundle.repository` (spec 011), but always with the host, and with a port from 1 to 65535. As for Docker and cosign, the first segment is a host only if it has a dot or a port or is `localhost`. A missing host, a scheme, a tag, a digest, an upper-case letter in the path or a `/` at the end is exit code 2. The line does not quote the value, because it can hold a login. If the manifest has `bundle`, the last segment of the path must be this name; otherwise `push` ends with exit code 2 and moves no tag, and without `--existing` it sends nothing. `push` compares no more, because the manifest does not hold the repository. The agent refuses a bundle of another gateway, name or environment (decided, Andreas, 2026-12-27).
- `push` first asks for the manifest of the immutable tag and compares its SHA-256 (decided, Andreas, 2026-12-27):
  - The tag does not exist: `push` uploads the config blob and the layer, each only if the repository lacks it. It asks for the tag once more, sets the manifest under it, and moves the environment tag last.
  - The tag has the same digest: `push` uploads nothing and only moves the environment tag, also if that points to this bundle already.
  - The tag has another digest: `PUSH_TAG_CONFLICT`, and `push` sends nothing more.
- An environment whose name ends with `-` and 12 characters `0-9` and `a-f` would have a tag in the form of an immutable one, and moving it could replace the immutable tag of another environment. `spg validate` refuses such a name (`LOAD_NAME`, spec 001), and `push` refuses such a bundle (`BUNDLE_FORMAT`) (decided, Andreas, 2026-12-27).
- With `--hold` it stops after the immutable tag; the pipeline signs, and `push --existing` moves the environment tag. Agents therefore never see a bundle before its signature.
- A run that ended early can be repeated as it is. Until the last request the environment tag has not moved. If the answer to that request is missing, the tag may have moved, and the line on standard error says so. If a registry refuses the manifest or a media type, `push` ends with exit code 2 and tries no other form (decided, Andreas, 2026-12-27).
- **Several pushes.** The last push wins. Registries offer no condition for moving a tag, and a revision does not say whether it is newer, so an older pipeline that ends last moves the environment tag back. The pipeline therefore runs the pushes to one environment one after another, in the order of the commits (decided, Andreas, 2026-12-27).
- `spg` never overwrites an immutable tag that it finds. If two pushes set the same new tag at the same moment, only the registry can stop the second. Set it to refuse the overwriting of tags, and exclude the names of the environments, which have to move. ECR calls this `IMMUTABLE_WITH_EXCLUSION`, Harbor has an immutability rule that excludes tags (documented) (decided, Andreas, 2026-12-27).
- **Two revisions with the same first 12 characters** get the same immutable tag. Their manifests differ, so the second push ends with `PUSH_TAG_CONFLICT`. The same holds for one commit that is given once whole and once shortened. A pipeline therefore always passes the hash in the same length (decided, Andreas, 2026-12-27).
- A revision that was pushed once cannot be pushed with another content, also not with another version of `spg`. A pipeline that runs again with a newer `spg` for an old revision gets `PUSH_TAG_CONFLICT`. `push --existing` moves the environment tag to the bundle that exists, and a new commit gets a new tag. There is no option to overwrite, because the immutable tag promises never to move (decided, Andreas, 2026-12-27).
- **Rollback:** `spg push --existing prod-<revision> --platform <path>` verifies the already pushed bundle against the bundle signers of the bundle's `Environment` among the platform inputs (specs 001 and 007) and moves the environment tag to it; without `trust.verify.bundle` it moves the tag without checking. The Git revert (G-08) follows as the permanent fix.

## Registry access

- **Hosts.** `push` contacts the registry given in `--to` and the hosts that this registry names in its answers: the service that issues its tokens, and the storage to which it redirects a download. If the environment names a proxy, the connections go through it; if `spg` cannot read its address, that is exit code 2. `push` sends the bundle to no host but the registry. It sends a password or token of the user to none but the registry and its token service. If the registry wants an upload or a changing request at another address, `push` ends with exit code 2 (decided, Andreas, 2026-12-27).
- **Credentials.** `push` reads them from the file that `docker login` writes and cosign reads: `config.json` in the directory that `DOCKER_CONFIG` names, by default `~/.docker`. It takes the entry of `auths` whose key is the host of `--to` with its port. If there is none, it takes the first one, sorted by key, that names this host with a scheme in front or a path behind it. It reads `auth`, `username` with `password`, `identitytoken` and `registrytoken`. Without the file or the entry it logs in without a name. A file that cannot be read, or an entry that is not valid, is exit code 2, and so is an entry without a user name and a password if the registry asks for them. There is no option and no variable for a password (decided, Andreas, 2026-12-27).
- **No credential helper.** A helper is a foreign program that reads a secret store and contacts other hosts, so `spg` starts none. If the registry refuses the login, the line names the file and says whether it has an entry for the host or names a helper. No output holds a credential. If a slip puts an address with a login into another argument, the line on standard error writes `***@` in its place (decided, Andreas, 2026-12-27).
- **Connection.** `spg` speaks TLS with every host and checks its certificate. Only a registry at `localhost` or at an address in `127.0.0.0/8` is contacted without TLS, and then also a token service or a storage at such an address. No option extends this. A request that would go to any other host without TLS is not sent, and `spg` ends with exit code 2. `spg` trusts the CA certificates of the system, or those that `SSL_CERT_FILE` and `SSL_CERT_DIR` name instead. `HTTPS_PROXY` and `NO_PROXY` hold as for other programs (decided, Andreas, 2026-12-27).
- **Limits and repeats.** Connecting may take 30 seconds, the start of TLS as long again and the whole run 10 minutes. A request ends when nothing arrives or leaves for 60 seconds. After `429`, a status from 500 on except `501`, or a request that gets no answer or only a part of it, `spg` repeats the step up to five times. It treats a proxy, the token service and the storage like the registry. It waits 1, 2, 4, 8 and 16 seconds, or longer if `Retry-After` says so, as a number or as a date. It gives up if the run may not take that long. Before it repeats a step, it looks whether the registry already has the blob or the tag, because a request without an answer can have worked. If it ends without knowing whether a tag moved, the line says so. An unknown host, a refused connection, a certificate that is not trusted and any other refusal end the run at once with exit code 2 (decided, Andreas, 2026-12-27).

## Signature

Signing and verification are optional and set per environment (decided). Details are in [spec 007](../007-artifact-signing/spec.md).

- **Format (decided):** a Sigstore bundle as written by cosign 3 over the digest of the bundle manifest, stored as an OCI 1.1 referrer whose `subject` is the bundle.
- **Signing (decided):** `spg` does not sign. The pipeline runs `push --hold`, signs the printed digest with `cosign sign`, using a key file, a KMS key, Vault Transit or keyless, and then runs `push --existing <tag> --platform <path>`. That call verifies the signature against `trust.verify.bundle` of the bundle's `Environment` among the platform inputs and only then moves the environment tag; failure: `PUSH_SIGNATURE_INVALID`. Under `warn` it moves the tag and reports the code as a warning; without `--platform`, or without that `Environment` among the inputs, it ends with exit code 2 (proposal, spec 007).
- **Required:** if the manifest has `signature.required: true`, `push` without `--hold` fails with `PUSH_SIGNATURE_REQUIRED` before uploading anything. Otherwise a single `push` uploads and moves the tag, unsigned.
- **Verification:** the agent verifies the signature before it reads any other content, against the signers and with the mode of `trust.verify.bundle` in its configuration: `enforce` refuses a bundle without a valid signature, `warn` applies it and reports a warning, and without `trust.verify.bundle` or with `mode: off` nothing is checked.
- A signed receipt follows later (spec 007, I-11).

## Receipt and promotion

The call that moves the environment tag, `push` without `--hold` or `push --existing`, writes `push-receipt.json` next to the layout, in the directory that holds it, or in the current directory for `--existing`. It is not part of the bundle and does not change its digest. For a named bundle it also has `bundle` (spec 011).

```json
{
  "repository": "registry.internal/symplegate/bundles/main",
  "digest": "sha256:...",
  "tags": ["test-3f2c1ab9e0d4", "test"],
  "gateway": "main",
  "environment": "test",
  "revision": "3f2c1ab9e0d4",
  "pushedAt": "2026-12-21T17:00:00Z"
}
```

- **Form.** The file has the layout of every JSON output (spec 001), with `bundle` after `gateway`, and the mode 0644 less the umask of the process. `tags` holds the immutable tag and the environment tag. `pushedAt` is the UTC time to the second, taken after the environment tag has moved (decided, Andreas, 2026-12-27).
- **Writing.** `push` replaces a receipt that is already there as a whole and does not follow a link of this name. Before the first request it makes sure that it can create a file there and that no directory has the name of the receipt; if not, it ends with exit code 2. While it speaks with the registry, no file of it lies in the directory. If the receipt cannot be written later, the environment tag has already moved. `push` then ends with exit code 2 and says so, and the same call writes the receipt once nothing prevents it. After any other error it writes no receipt, and an older one stays (decided, Andreas, 2026-12-27).

`spg push <bundle> --promoted-from <dir>` checks, without network access, that `<dir>` holds a receipt whose environment is listed in the bundle's `promotion.after`, whose gateway and bundle name are the same and whose revision is the same. If `promotion.after` is set, `--promoted-from` is required.

**V1.** The check follows in V1 (G-12), together with `promotion` in the `Environment` (spec 001). Until then `push` does not have the option, no manifest has `promotion`, and none of the codes `PROMOTION_*` is reported. The receipt is written from the start (decided, Andreas, 2026-12-27).

## Applying a bundle

The agent (spec 004) applies a bundle in this order. Any failure before step 8 leaves the gateway unchanged.

1. Resolve the environment tag to a digest. If it equals the applied digest, stop.
2. Verify the signature, unless the environment's trust switches it off (see Signature). Read the config blob; check `formatVersion`, `agent.minVersion`, `gateway`, `bundle`, `environment`, `partial` and `envoy.version`.
3. Fetch the layer. Check every file against `files` and `schedule`: path rules, SHA-256, no unlisted files.
4. Fetch every artifact by digest and verify it.
5. Check that every socket listed in `services` exists.
6. Resolve every entry in `credentials`, including those that only later slices use. A missing or malformed value of format `sha256-hex-list` (a client's hash) becomes an empty list, so only that client is denied; any other missing or malformed value refuses the whole bundle (fail closed). An unreachable store never counts as missing, and neither does one that knows none of several paths: then nothing is written (decided, Andreas, 2026-12-22, the second 2026-12-28; spec 004, Missing values).
7. Compute the effective state for the current time (see Schedule).
8. Write files of the effective state that changed after substitution, each by atomic rename, in the stages of spec 004, so that referenced resources exist before the resources that reference them. Each stage is confirmed via Envoy's statistics before the next one starts.
9. Remove what is not needed any more, once requests that began with the old files have ended (spec 004, Stages).
10. If Envoy refuses a file in step 8, go back to the files of the previous state and report both digests, and at a boundary the slice.

At every later `at` of the applied bundle, the agent runs steps 7 to 10 again with the bundle it has already verified; it fetches nothing. How it times this and what it does after a restart is defined in spec 004.

The staged order and the rollback in step 10 are tested (spec 004). File-based xDS applies each file on its own, so a bundle cannot be switched atomically as a whole.

## Command: spg bundle

```text
spg bundle <dir> --revision <rev> -o <dir> [--format text|json|junit]
```

`spg bundle` checks a directory that `spg render` wrote, sets the revision and packs it. It changes nothing in `<dir>`. It needs no network, no Git and no secret store (decided, Andreas, 2026-12-27).

- **Options.** `<dir>`, `--revision` and `-o` (long form `--output`) are required, and an empty value of one of them is invalid. `--format` defaults to `text`. There is no other option: gateway, bundle, environment and date stand in the manifest (decided, Andreas, 2026-12-27).
- **Order of usage errors:** as in spec 001. In step 1 a missing, empty or second `<dir>` counts as the positional argument, before the options, which come in the order `--format`, `--revision`, `-o`. In step 2, `<dir>` must be a directory that can be read and that holds `bundle.json` as a regular file; `.` and `..` in its path are resolved in the text, as in `-o`. In step 3, `-o` must not exist or must be empty, and it must not lie in `<dir>`, both judged as for `spg render` (spec 003, Directories). In step 4, a directory below `<dir>` cannot be read. A file that the manifest lists and that cannot be read comes last: `spg bundle` opens these files only if the entries of the directory and the form of the manifest gave no finding. Each of these is exit code 2 (decided, Andreas, 2026-12-27).
- **Reading.** `spg bundle` lists the whole directory and follows no link below it; `<dir>` itself may be a link. It reads every file that the manifest lists once, and what it checks are the bytes that it packs. A file that changes during the run can thus never enter a bundle unchecked. The content of a file that is not listed is not read (decided, Andreas, 2026-12-27).
- Names are compared byte by byte with those that the directory lists, also on a file system that ignores the letter case. No name is ignored: a file such as `.DS_Store` is `BUNDLE_UNLISTED_FILE`. An empty directory is no error, because a bundle holds only files. The modes do not matter, as long as the files can be read, because many pipelines lose them between two jobs (decided, Andreas, 2026-12-27).
- `spg bundle` has no limit for the size of the files: `render` has checked it (`BUNDLE_SIZE`), and a directory with other files fails with another finding (decided, Andreas, 2026-12-27).
- **Findings.** A finding points to line 1, column 1 of the file that is wrong, or of `bundle.json` if the manifest is wrong or a listed file is missing. The message names paths, fields and the names of resources, and quotes nothing else from a file. The checks run in four steps: links and special files, the form of the manifest, its fields and the paths and hashes of the files, and then what the files hold. A step runs only if the one before found nothing, so a changed file is reported once and not again for what it holds. There is no limit for the number of findings (decided, Andreas, 2026-12-27).
- **Output.** The findings go to standard output in the format of `--format`, as in spec 001, also if there are none. `files` counts the files and other entries of the directory, with `bundle.json`. After a run without an error the parenthesis of the summary line says what was packed, with `bundle` and `partial` as for `spg render`; after an error it is missing:

  ```text
  0 errors, 0 warnings in 8 files (gateway: main; environment: prod; revision: 3f2c1ab9e0d4; digest: sha256:e0f0...)
  ```

  JSON gets the key `digest` after `summary`, only after a run without an error. The JUnit suite and its test cases have the name `spg bundle`; JUnit does not show the digest. `digest` is that of the bundle, which `push` uploads and cosign signs. The tags are named by `push`, because only `push` sets them (decided, Andreas, 2026-12-27).
- **Writing.** With exit code 1 or 2 nothing is written. Otherwise the files are written as by `spg render`, `index.json` as the last one, and removed again if one of them or the report cannot be written (decided, Andreas, 2026-12-27).
- **Previews.** A directory with `partial: true` is packed like any other, so that two previews can be compared and criterion 4 can be tested; `push` refuses it (decided, Andreas, 2026-12-27).

## Command: spg push

```text
spg push <layout> --to <repository> [--hold] [--format text|json|junit]
spg push --existing <tag> --to <repository> --platform <path>... [--format text|json|junit]
```

`spg push` uploads the bundle of an OCI image layout and moves the tag of its environment. With `--existing` it takes a bundle that is in the registry, checks its signature and moves the tag (decided, Andreas, 2026-12-27).

- **Options.** `<layout>` or `--existing` is required, but not both, and so is `--to`. An empty value is invalid. `--existing` does not go together with `--hold`. It needs `--platform`; `--source` is accepted, so that a pipeline can use the same options for every command, but its files are not read. Without `--existing` both are refused, because they would have no effect (decided, Andreas, 2026-12-27). `--status`, `--wait`, `--check-agents` and `--promoted-from` are unknown options until V1: an option that is accepted and does nothing would hide that nobody checks (decided, Andreas, 2026-12-27).
- **Order of usage errors:** as in spec 001. In step 1 a missing, empty or second `<layout>`, or one next to `--existing`, comes first, then `--format`, `--to`, `--platform`, `--source`, `--existing` and `--hold`. The layout or the platform inputs follow, and then the findings, which need no request. Only if none of them is an error come a `--to` that does not fit the bundle, a receipt that cannot be written, the file with the credentials and the registry. With `--existing` only the registry shows the bundle. So its findings and a `--to` that does not fit it come after the first two requests, but before the signature and before a tag moves (decided, Andreas, 2026-12-27).
- **Checks.** Before the first request `push` reads the whole layout (see Reading a layout). It ignores other manifests in the index, e.g. signatures, and does not upload them. Then it checks the manifest of the bundle: its form, its fields and the form of `revision` (`BUNDLE_FORMAT`). If they are right, it reports `BUNDLE_PARTIAL`, `BUNDLE_REVISION_MISSING` and `PUSH_SIGNATURE_REQUIRED` together. With any of them it sends nothing. It does not unpack the layer: `spg bundle` has checked the files, the digests cover them, and the agent checks them again (decided, Andreas, 2026-12-27).
- **`--existing`** takes the immutable tag of a bundle and nothing else. `push` asks for the tag once and goes on with the digest that it got. It reads the manifest of the bundle, refuses what no reader accepts (see Layout, Manifest) and otherwise checks only `formatVersion`, the names, the form of `revision` (`BUNDLE_FORMAT`), `partial` (`BUNDLE_PARTIAL`) and whether there is a `revision` (`BUNDLE_REVISION_MISSING`). It ignores a field that it does not know, because a rollback must work with a bundle of an older or a newer `spg`. The tag must be the one that `push` gives this bundle. Otherwise a bundle for `test` under a tag `prod-...` could move to an environment that nobody meant. The tag of an environment, a tag that does not exist and one that names something else are exit code 2 (decided, Andreas, 2026-12-27).
- **The `Environment`** comes from the platform inputs (spec 007, Bundles). `push` reports the findings that `spg validate` has for it, and no others: a mistake in another resource must not stop a rollback. `ENV_SERVICE_UNUSED` is left out, because it depends on the definitions, and `push` checks only the `Environment`. A file among these inputs that is no valid YAML can hold the `Environment`, and then a copy without signers in another file would count. So `push` reports its `LOAD_YAML` as well and moves no tag; a run that names only the file of the `Environment` does not see it (decided, Andreas, 2026-12-27).
- **Places.** A finding points to line 1, column 1 of `<layout>`, written like a path in spec 001, and with `--existing` to line 1, column 1 of `<repository>:<tag>`. The manifest lies in a blob with a hash as its name, which nobody recognizes. `PUSH_SIGNATURE_INVALID` points to the key `bundle` in `trust.verify` of the `Environment`, because this entry demands the signature (decided, Andreas, 2026-12-27).
- **Output.** The findings go to standard output as in spec 001, and `files` is 1, the bundle. After a success the summary line states the digest and the tags that this run set or found, the immutable one first:

  ```text
  0 errors, 0 warnings in 1 file (digest: sha256:e0f0...; tags: prod-3f2c1ab9e0d4, prod)
  ```

  JSON gets the keys `digest` and `tags` after `summary`; after an error both are missing. The JUnit suite has the name `spg push` and one test case for the bundle, named like the file of its findings; the file of an `Environment` with a finding is another one (spec 001). JUnit does not show the digest. The report comes last. If it cannot be written, `push` ends with exit code 2; the tags and the receipt stay, and the same call prints it again (decided, Andreas, 2026-12-27).
- **Registry errors.** A registry that cannot be reached or that refuses a request is exit code 2: `spg: cannot push to <repository>: <reason>`. Only for the signatures under `warn` it is a warning (spec 007, Bundles). The reason is in words of `spg`, with the status and the error code of the registry, or what the operating system says about the connection. It names the host that failed: the registry, its token service, a storage or the proxy. The line quotes no other text of a server and no address, because both can hold a secret (decided, Andreas, 2026-12-27).

## Findings and exit codes

| Code | Severity | Command | Rule |
| --- | --- | --- | --- |
| `BUNDLE_PATH` | error | `bundle` | a symbolic link or another entry that is neither a file nor a directory; in the manifest, a path that is absolute, has `..` or another form that Rendered directory excludes, or lies neither below `envoy/` nor below `schedule/` nor in a directory `files/<group-path>/@<digest>/`; a path below `schedule/` in `files` (decided, Andreas, 2026-12-27) |
| `BUNDLE_NAME` | error | `bundle` | a name or file name with characters other than `a-z`, `0-9` and `-` (see Names), another path below `envoy/` that Rendered directory does not name, e.g. `envoy/x.yaml` (decided, Andreas, 2026-12-27), a file below `rds/`, `ecds/` or `sds/` that does not hold exactly the resource with its name, or a file in `envoy/` with `version_info` |
| `BUNDLE_UNLISTED_FILE` | error | `bundle` | a file in the directory, wherever it lies, but neither in `files` nor in `schedule` (decided, Andreas, 2026-12-27) |
| `BUNDLE_DIGEST` | error | `bundle` | a listed file is missing or its content does not match the SHA-256 in `files` or `schedule` (decided, Andreas, 2026-12-27), or the files of a directory `@<digest>` do not give this digest |
| `BUNDLE_SCHEDULE` | error | `bundle` | entries not numbered 1, 2, … in order; an `at` not after `referenceTime` or not after the previous entry; a file that does not lie below `schedule/<n>/envoy/` of its entry; a target both written and removed in one entry; a removal of a target the previous slice does not have, or of `envoy/cds.yaml` or `envoy/lds.yaml` (decided, Andreas, 2026-12-27) |
| `BUNDLE_FORMAT` | error | `bundle`, `push` | unknown `formatVersion`, a field that this `spg` does not know, a missing or invalid field, or a manifest that is not in canonical form; for `bundle` also a manifest whose `files` lack `envoy/cds.yaml` or `envoy/lds.yaml`, that already has a `revision` or that has more than 16 MiB; for `push` also an environment whose name ends like an immutable tag; `push --existing` checks less (see Command: spg push) (decided, Andreas, 2026-12-27) |
| `BUNDLE_AGENT_BEHIND` | warning | `render` | `Gateway.spec.agent.image` of the environment is older than `spg` itself; the pipeline should be upgraded only after all agents (spec 004) |
| `BUNDLE_AGENT_VERSION` | error | `render` | the bundle needs a newer agent than the version of `Gateway.spec.agent.image` in the environment; the message names the feature and the version it needs |
| `BUNDLE_SIZE` | error | `render` | the files of the bundle have more than 64 MiB together or are more than 10000, the most that the agent accepts by default (spec 004, `limits`); one finding for each of the two (decided, Andreas, 2026-12-27) |
| `BUNDLE_PARTIAL` | error | `push` | `partial: true` |
| `BUNDLE_REVISION_MISSING` | error | `push` | no `revision` |
| `PUSH_TAG_CONFLICT` | error | `push` | immutable tag exists with a different digest |
| `PUSH_SIGNATURE_REQUIRED` | error | `push` | `signature.required: true` but no `--hold`; not with `--existing` (spec 007) |
| `PUSH_AGENT_VERSION` | error | `push --check-agents` | an agent with a recent presence record is older than the bundle's `agent.minVersion` (optional check, spec 004, Status records) |
| `PUSH_SIGNATURE_INVALID` | error or warning | `push --existing` | the existing bundle has no valid signature from the environment's bundle signers; a warning under `warn` (proposal, spec 007), also if the registry does not give the signatures (decided, Andreas, 2026-12-27) |
| `PUSH_STATUS_SIGNATURE` | warning | `push --wait` | a status record has no valid signature from the `status` signers; under `enforce` it does not count (V1, spec 007) |
| `PROMOTION_REQUIRED` | error | `push` | `promotion.after` set but no `--promoted-from` |
| `PROMOTION_RECEIPT` | error | `push` | no readable receipt in `--promoted-from` |
| `PROMOTION_ENVIRONMENT` | error | `push` | receipt environment not in `promotion.after`, or another gateway or bundle name |
| `PROMOTION_REVISION` | error | `push` | receipt revision differs |

`BUNDLE_AGENT_VERSION`, `BUNDLE_AGENT_BEHIND`, `RENDER_SUBSCRIPTIONS` (spec 003) and `BUNDLE_SIZE` need the finished bundle. `render` therefore reports them after all other checks and only if none of them found an error, also for a preview, and before anything of the bundle is written. The first two point to the value of `agent.image` in the `Gateway` or in the override that sets it. The message names the feature that needs the newest agent, and only the first finding is reported if both apply. An `spg` that was not built from a version tag has no version and does not report `BUNDLE_AGENT_BEHIND`. This warning uses the order of semantic versioning, so an agent `0.4.0-rc.1` is older than `spg` `0.4.0`. `BUNDLE_AGENT_VERSION` does not: if a bundle needs `0.4.0`, this agent is new enough (decided, Andreas, 2026-12-29; spec 004, Upgrades and versions). The messages of these four codes end with the environment, as `<env>/<bundle>` if the gateway has `bundles`, also if `--bundle` is left out (decided, Andreas, 2026-12-27).

Before it writes, `render` checks the whole directory with the function that `spg bundle` and the agent use: paths, types, names, hashes, the digests in the paths of validator data, sorted and complete lists, the paths of artifacts, the order of the schedule and its removals, no `version_info`, and that every placeholder is a whole value (see Placeholders) and listed in `credentials` with exactly its files. A fault is an internal error, because only `spg` wrote the files; `BUNDLE_PATH`, `BUNDLE_NAME`, `BUNDLE_UNLISTED_FILE`, `BUNDLE_DIGEST`, `BUNDLE_SCHEDULE` and `BUNDLE_FORMAT` never come from `render`. The check does not prove that Envoy accepts the files (spec 003, Validation with Envoy) (decided, Andreas, 2026-12-27).

The agent ignores a field that it does not know (spec 004) and does not check the form, because the digest already covers the bytes (decided, Andreas, 2026-12-27).

Exit codes and output formats follow spec 001: 0 success, 1 at least one error, 2 usage error or unreadable input.

## Acceptance criteria

1. Rendering the example repository of spec 001 twice with the same `--now`, also on different days, produces byte-identical directories; bundling both with the same revision produces the same manifest digest.
2. No credential value appears in any rendered file. Every credential is a placeholder that is a whole YAML scalar or a whole JSON string value in a Wasm configuration, and every placeholder is listed in `credentials`.
3. Adding a file to the rendered directory makes `spg bundle` fail with `BUNDLE_UNLISTED_FILE`; changing a file makes it fail with `BUNDLE_DIGEST`.
4. A bundle rendered with `--group billing` has `partial: true`, and `spg push` refuses it with `BUNDLE_PARTIAL` and exit code 1.
5. The OCI layout has `artifactType`, the config media type and exactly one layer, carries `org.opencontainers.image.revision` and has no creation timestamp.
6. Against a local test registry, `push` sets `prod-<revision>` and `prod`. Pushing the same bundle again uploads no blob. Pushing a different bundle under the same immutable tag fails with `PUSH_TAG_CONFLICT`.
7. `push --existing prod-<revision> --platform <path>` moves `prod` to the earlier bundle after verifying its signature against the bundle signers of `prod`; under `enforce` a bundle without a valid signature fails with `PUSH_SIGNATURE_INVALID` and no tag moves.
8. V1: with `promotion.after: [test]`, `--promoted-from` a test receipt with the same revision passes; another revision fails with `PROMOTION_REVISION`, a receipt from `dev` with `PROMOTION_ENVIRONMENT`, no option with `PROMOTION_REQUIRED`.
9. `render` and `bundle` pass with networking disabled; `push`, also with `--hold` and `--existing`, contacts no host other than the registry in `--to` and those that it names (see Registry access) (decided, Andreas, 2026-12-27).
10. Together with spec 004: a bundle with an invalid signature under `enforce`, another gateway, bundle name or environment, `partial: true`, an unknown `formatVersion`, a newer `agent.minVersion` than the agent, a newer minor version of Envoy, a missing socket or a missing credential other than a client hash is not applied, and the files on the gateway stay unchanged. A missing client hash denies only that client, and the rest of the bundle is applied.
11. For the example in spec 002, section "Time slices" (reference date 2027-01-15), `schedule` has two entries with `at` `2027-04-01T00:00:00Z` and `2027-07-01T00:00:00Z`, each holding only the files that differ from the previous slice. The effective state at `2027-07-01T00:00:00Z` has the same files as `envoy/` rendered with `--now 2027-07-01`.
12. A schedule with a decreasing `at`, or with a removal of a target the previous slice does not have, fails with `BUNDLE_SCHEDULE`.
13. Together with spec 004: an agent that loads the bundle after `2027-04-01T00:00:00Z` writes slice 1 directly; an agent that has slice 0 applied switches to slice 1 at that instant without contacting the registry.
14. A manifest with `signature.required: true` and `push` without `--hold` fail with `PUSH_SIGNATURE_REQUIRED` and upload no blob. With `--hold`, only the immutable tag is set; after `cosign sign --key`, `push --existing --platform` verifies the signature and moves the environment tag, and without the signature it fails with `PUSH_SIGNATURE_INVALID`.

## Open questions

Answered in spec 003: placeholders stand only in Wasm configuration and SDS secrets, and `spg render --validation-dir` writes one complete configuration per slice for `envoy --mode validate`.
