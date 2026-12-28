---
title: "Bundle format"
description: "What a bundle contains."
weight: 8
---

A [bundle](/docs/overview/terms/#bundle) holds the files that Envoy needs for one gateway in one environment, without secrets. gwr render writes it as a directory. [gwr bundle](/reference/cli/gwr-bundle/) packs the directory into an OCI image layout, and [gwr push](/reference/cli/gwr-push/) uploads it to a registry. The [agent](/docs/overview/terms/#agent) loads it from there.

## Rendered directory

The contract of `orders-app` expires on 2027-03-31, so the bundle of this example holds a second [time slice](/docs/overview/terms/#time-slice):

{{< example "bundle-format/groups/billing/contracts/sales/orders/orders-app.invoices.yaml" >}}

gwr render writes the bundle of the gateway `main` for `prod` into `out/`, for the [reference date](/docs/overview/terms/#reference-date) 2027-01-15:

{{< output "bundle-format/render" >}}

It writes this directory:

```text
out/
├── bundle.json
├── envoy/
│   ├── cds.yaml
│   ├── lds.yaml
│   └── rds/
│       ├── billing.yaml
│       └── gwr---ingress.yaml
└── schedule/
    └── 1/
        └── envoy/
            └── rds/
                └── billing.yaml
```

`bundle.json` is the [manifest](#manifest). Every other file has a type, which follows from its path:

| Path | Type | Holds |
| --- | --- | --- |
| `envoy/lds.yaml` | `lds` | the listeners of Envoy |
| `envoy/cds.yaml` | `cds` | the clusters, through which Envoy reaches the backends |
| `envoy/rds/<name>.yaml` | `rds` | the routes of one group, or in `gwr---ingress.yaml` those of the public listener |
| `envoy/sds/<name>.yaml` | `sds` | the client certificate for one backend, as [placeholders](#placeholders) |
| `files/<group-path>/@<digest>/<path>` | `data` | a document that a policy reads, such as an OpenAPI document, with the files that it refers to |
| `schedule/<n>/envoy/...` | as below `envoy/` | the files that change when time slice n begins, see [Time slices](#time-slices) |

- The directory holds only regular files, no links.
- The name of a file below `rds/` or `sds/` is the name of the one resource that it holds, with only `a-z`, `0-9` and `-`. Every time slice has `envoy/cds.yaml` and `envoy/lds.yaml`.
- `files/` holds only documents that a policy uses. `<digest>` is the start of a SHA-256 over the paths and the hashes of the files in its directory, so a changed document gets a new path. Below it, the document keeps its relative paths to the files that it refers to. A group name cannot hold `@`, so the files of `sales/orders` never share a path with those of `sales`.
- gwr writes every file for Envoy in one form of YAML, with sorted keys and every string in double quotes. The same configuration gives the same bytes.

## Manifest

`bundle.json` says where the bundle belongs and lists every file with its SHA-256. This excerpt shows `out/bundle.json` with spaces and line breaks added and the hashes shortened. gwr writes it on one line:

```json
{
  "agent": { "minVersion": "0.1.0" },
  "artifacts": [
    {
      "digest": "sha256:4b1e00000000…",
      "image": "registry.example.com/gateway/policies/gwr-client-contract:1.3.0",
      "name": "gwr-client-contract",
      "path": "wasm/gwr-client-contract-4b1e00000000….wasm",
      "type": "wasm"
    }
  ],
  "credentials": [
    {
      "files": ["envoy/rds/billing.yaml"],
      "format": "sha256-hex-list",
      "id": "sales.orders.orders-app",
      "path": "sales/orders/orders-app"
    }
  ],
  "environment": "prod",
  "envoy": { "version": "1.40.2" },
  "files": [
    { "path": "envoy/cds.yaml", "sha256": "91adb19601c4…", "type": "cds" },
    { "path": "envoy/lds.yaml", "sha256": "c62f7a1a5771…", "type": "lds" },
    { "path": "envoy/rds/billing.yaml", "sha256": "02181324313f…", "type": "rds" },
    { "path": "envoy/rds/gwr---ingress.yaml", "sha256": "6b216ffe0647…", "type": "rds" }
  ],
  "formatVersion": 1,
  "gateway": "main",
  "generator": { "name": "gwr" },
  "partial": false,
  "referenceTime": "2027-01-15T00:00:00Z",
  "schedule": [
    {
      "at": "2027-04-01T00:00:00Z",
      "files": [
        { "path": "schedule/1/envoy/rds/billing.yaml", "sha256": "013c5eae924d…", "type": "rds" }
      ],
      "remove": [],
      "slice": 1
    }
  ],
  "services": [],
  "signature": { "required": false }
}
```

| Field | Meaning |
| --- | --- |
| `formatVersion` | The version of the format, `1`. The agent refuses a version that it does not know. |
| `gateway` | The gateway. |
| `bundle` | The name of the bundle, if the gateway has `bundles`. |
| `environment` | The environment. The agent refuses a bundle for another gateway, bundle or environment than its own. |
| `revision` | The hash of the commit, as `gwr bundle --revision` gave it. The rendered directory has none. |
| `partial` | `true` for a [preview](/docs/overview/terms/#preview). gwr push and the agent refuse it. |
| `generator` | `name` is `gwr`, and `version` its release. A gwr that is no release, such as one built from a branch, writes no `version`. Information only. |
| `agent.minVersion` | The oldest agent that understands every part of the bundle. An older agent refuses it. gwr render stops with `BUNDLE_AGENT_VERSION` if the agent in `agent.image` of the gateway is older. |
| `envoy.version` | The version of Envoy in `envoy.image` of the gateway, for which gwr rendered the bundle. The agent refuses a bundle for a newer minor version than its own Envoy. |
| `signature.required` | `true` if `trust.verify.bundle` of the environment has the mode `enforce`, which is the default. gwr push then uploads the bundle only with `--hold`. |
| `status` | The mode and the signers with a public key from `trust.verify.status` of the environment. Missing without it or with `mode: off`. |
| `referenceTime` | Midnight UTC of the reference date. Time slice 0 holds from then on. Information only. |
| `files` | Every file below `envoy/` and `files/`, sorted by `path`, with its `type` and the SHA-256 of its content. |
| `artifacts` | The Wasm modules that a policy uses in any time slice, sorted by `path`. Each has the type `wasm`, the `name` of its policy definition, `image` and `digest` from it, and the `path` where the agent puts it. The path holds the digest, so a new module never replaces one that Envoy still uses. |
| `services` | The services in the pod that a policy uses in any time slice, sorted by `name`, with `image` and `digest`. The agent applies the bundle only if the socket of each one exists. |
| `credentials` | One entry for each placeholder, see [Placeholders](#placeholders). |
| `schedule` | The later time slices, see [Time slices](#time-slices). |

Only `bundle`, `revision`, `status`, `generator.version` and the `version` of a credential can be missing. A list without entries is `[]`, and no field is `null`.

gwr writes the manifest as canonical JSON: no spaces, the keys of every object sorted, only printable ASCII, and nothing after the last `}`. gwr bundle adds `revision` and writes it again in the same form. gwr bundle and gwr push refuse a manifest in another form, or with a field that they do not know, with `BUNDLE_FORMAT`. The agent ignores such a field and warns with `AGENT_FORMAT_UNKNOWN_FIELD`. gwr push with `--existing` ignores the field and the form, so that a rollback works with a bundle of an older or a newer gwr.

## Time slices

Contracts and exemptions expire. So that an expiry takes effect at its instant, even if no pipeline runs that day, the bundle holds every later time slice. The agent switches to the next one by itself.

`envoy/` holds slice 0, the state on the reference date. `schedule/<n>/envoy/` holds each file of slice n that is new or differs from slice n−1, whole. `schedule` in the manifest has one entry for each later slice:

| Field | Meaning |
| --- | --- |
| `slice` | The number of the slice: 1, 2 and so on, without gaps. |
| `at` | When the slice begins: a midnight UTC, later than `referenceTime` and than `at` of the entry before. |
| `files` | The files below `schedule/<n>/`, with type and SHA-256. |
| `remove` | The files of the slice before that this slice does not have, sorted, by their path such as `envoy/rds/billing.yaml`. |

Here the contract of `orders-app` holds until the end of 2027-03-31. So slice 1 begins at `2027-04-01T00:00:00Z`, and only the routes of `billing` change: from then on, they no longer accept `orders-app`.

To find the files for a point in time, the agent starts with `envoy/` and takes the entries whose `at` has passed, in order. The files of each entry take their place below `envoy/`, and the files that `remove` names drop out. Envoy gets only the result, so an expired contract is not active even for a moment. A bundle that the agent loads after a slice has begun is still right.

A slice that changes no file of this bundle has an entry with two empty lists, and no directory. `files/`, `artifacts`, `services` and `credentials` cover every slice. The agent fetches and checks all of them when it loads the bundle, so the start of a slice only replaces files and cannot fail on a missing module or secret.

## Placeholders

No file of a bundle holds a secret. Where Envoy needs one, a file holds a placeholder:

```text
${gwr:credential:<id>}
```

The agent puts the value from the [secret store](/docs/overview/terms/#secret-store) in its place before it writes the file for Envoy. [Secrets and credentials](/docs/concepts/credentials/) explains what the store holds.

A placeholder is a whole value: a whole string in YAML, or a whole string in the JSON settings of a Wasm policy. It is never part of a longer text and never a key. Placeholders stand only in the settings of Wasm policies and in the files below `envoy/sds/`. Here the routes of `billing` hold `${gwr:credential:sales.orders.orders-app}` where the policy `gwr-client-contract` needs the hash of the secret of `orders-app`.

`credentials` in the manifest has one entry for each id, sorted by `id`:

| Field | Meaning |
| --- | --- |
| `id` | The id in the placeholder. |
| `path` | The path in the secret store, below its `pathPrefix`. For a client it is `<group-path>/<client>`, unless the client sets `credential.path`. |
| `version` | The version of the value in Vault, if the client sets `credential.version`, or the API `upstreamTls.clientCertificate.version`. |
| `format` | How the agent writes the value, see below. |
| `files` | Every file that holds the placeholder, sorted, also below `schedule/`. |

| Format | The agent writes |
| --- | --- |
| `string` | the value as a string |
| `sha256-hex-list` | a list of one or two hashes of 64 lower-case hex characters: the hash of a client's secret, and the previous one while the secret changes |
| `pem-certificate` | a certificate chain in PEM, the leaf first |
| `pem-private-key` | the private key of that certificate, in PEM |

The agent replaces placeholders only in the files that `credentials` lists. A file below `files/` holds data for a policy, and nobody replaces anything in it.

## OCI artifact

gwr bundle packs the bundle as an OCI artifact, which gwr push uploads as it is:

| Part | Value |
| --- | --- |
| `artifactType` | `application/vnd.gatewright.bundle.v1` |
| `config` | the manifest `bundle.json` with its revision, of the media type `application/vnd.gatewright.bundle.config.v1+json` |
| `layers` | one layer of the media type `application/vnd.gatewright.bundle.content.v1.tar+gzip`: the files below `envoy/`, `files/` and `schedule/` as a tar archive, compressed with gzip |
| `annotations` | `org.opencontainers.image.revision`, `org.gatewright.gateway`, `org.gatewright.environment`, and `org.gatewright.bundle` if the gateway has `bundles` |

- The agent reads the manifest from the config, without the layer.
- The annotations are for people and for the pages of a registry. gwr and the agent read these values only from `bundle.json`.
- Neither the archive nor the OCI manifest holds a time. The archive has one entry for each file, sorted by path, with the mode 0644, the owner 0 and the time 0.
- An artifact with this `artifactType` has this config and exactly one such layer. gwr push and the agent refuse any other.

## Layout

gwr bundle writes the artifact as an OCI image layout:

```text
bundle/
├── oci-layout
├── blobs/
│   └── sha256/
│       ├── <digest of the layer>
│       ├── <digest of bundle.json>
│       └── <digest of the OCI manifest>
└── index.json
```

- `oci-layout` names the version of the layout, `1.0.0`.
- Each blob has the hex characters of its SHA-256 as its name.
- `index.json` has one entry: the OCI manifest of the bundle, with its `artifactType` and the annotation `org.opencontainers.image.ref.name`. Its value is the environment, here `prod`. It stands for the tag of the environment, so an agent whose setting [`bundle.layout`](/reference/agent/#settings) names the directory finds the bundle without the setting `bundle.tag`.
- gwr push uploads the only bundle of a layout. Signatures and other names can stand in the same `index.json`. gwr push uploads none of them.

## Tags

gwr push gives a bundle two tags in the repository of its gateway:

| Tag | Example | Behaviour |
| --- | --- | --- |
| immutable | `prod-3f2c1ab9e0d4` | The environment, a hyphen and the first 12 characters of the revision. It names this bundle for good, and gwr never moves it. |
| environment | `prod` | The [tag](/docs/overview/terms/#tag) that names the current bundle of the environment. gwr push moves it, and the agent follows it. |

- `--to` of gwr push names the repository, which `spec.bundle.repository` of the `Gateway` names too, such as `registry.example.com/gateway/bundles/main`. For a gateway with `bundles`, each bundle has a repository of its own below it, such as `registry.example.com/gateway/bundles/main/finance`.
- Two revisions that share their first 12 characters get the same immutable tag, and so do the whole hash of a commit and a shortened one. gwr push refuses the second with `PUSH_TAG_CONFLICT`. [gwr bundle](/reference/cli/gwr-bundle/#pass-the-whole-revision) says which revision to pass.
- No environment may have a name that ends like an immutable tag, with a hyphen and 12 characters `0-9` and `a-f`, because moving its tag could replace the immutable tag of another environment. gwr validate refuses such a name with `LOAD_NAME`, and gwr push such a bundle with `BUNDLE_FORMAT`.
- To roll back, you move the tag of the environment to an earlier immutable tag. [Roll back a change](/docs/guides/platform/rollback/) shows how.
- When gwr push moves the tag of the environment, it writes a [receipt](/reference/cli/gwr-push/#receipt), `push-receipt.json`. It is not part of the bundle.

## Digest

The digest of a bundle is the SHA-256 of its OCI manifest, such as `sha256:aa5f5b96…` on the page [gwr bundle](/reference/cli/gwr-bundle/#examples). gwr bundle prints it, gwr push uploads the bundle under it, cosign signs it, and the agent shows it in [`/status`](/docs/guides/operations/status-and-health/).

- One release of gwr gives the same digest for the same rendered directory and the same revision, on every run and every platform.
- Another revision gives another digest, because the manifest holds the revision.
- Another release of gwr gives another digest, because the manifest names it in `generator.version`. A build of the same release with another release of Go can compress the layer differently, and then gives another digest too.

gwr render writes the same files for one commit only with the same reference date. So the pipeline passes the date of the commit as `--now`. A second run for the commit then gives the same bundle, and gwr push only moves the tag. With another date, the bundle differs, and gwr push refuses it with `PUSH_TAG_CONFLICT`.

## Limits

| What | Most | Checked by |
| --- | --- | --- |
| the files of a bundle together, without `bundle.json` | 64 MiB | gwr render, with `BUNDLE_SIZE`, and the agent, by its setting `limits.bundleBytes` |
| the number of files, without `bundle.json` | 10,000 | gwr render, with `BUNDLE_SIZE`, and the agent, by its setting `limits.files` |
| `bundle.json` | 16 MiB | gwr bundle, with `BUNDLE_FORMAT`. gwr push and the agent do not read a longer one. |
| names and values in `bundle.json` | 1,000,000 | gwr bundle and gwr push, with `BUNDLE_FORMAT`, and the agent |
| the OCI manifest | 64 KiB | gwr push and the agent, which treat a longer one as no bundle. gwr writes one of less than 1 KiB. |

gwr render keeps to the defaults of the agent, also if you raise the [limits](/reference/agent/#settings) of the agent.

## Related pages

{{< next-steps "reference/cli/gwr-bundle" "reference/cli/gwr-push" "docs/concepts/delivery" "reference/agent" >}}
