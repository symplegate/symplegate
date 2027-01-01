# 001 Resource Model and Validation

Status: implemented

`gwr validate` loads the resources that the command line names, checks them against the resource model and reports all problems in one run, without network access. It can be limited to selected groups, environments or changed files. It is the first gate in every pull request and the foundation that the renderer (spec 003) builds on.

Background: [docs/concept.md](../../docs/concept.md), sections "Resource Model", "Draft: Standard Policy Format" and "Enforcing Policies".

## Design goal: minimal configuration for teams

A team maintains one resource per group, the `Group`, for everything the group owns; the specs call it `group.yaml` after the example arrangement. Groups can be nested to mirror the organization. Only contracts are separate resources, because the providing team approves them and they have their own lifecycle. Every resource states explicitly what it is; where its file lies and what it is called is up to the organization (see Inputs). Secrets are located by convention, and defaults come from definitions and the platform.

| Team | Writes |
| --- | --- |
| Consuming team | one entry under `clients` in its group's `group.yaml`; an access request via `gwr access request`, which creates a contract file |
| Providing team | its APIs with plans and policies in its group's `group.yaml`; approves contract pull requests |
| Platform team | environments, policy definitions, platform policies, bindings and exemptions |

## Requirements covered

| ID | Requirement | Covered here |
| --- | --- | --- |
| G-01 | Versioned YAML format for APIs, policies, artifacts and credentials | all resource kinds, `apiVersion` |
| G-02 | JSON Schemas for editor autocompletion | published schemas, same ones used for validation |
| G-03 | Environments override values only, never structure | `group.<env>.yaml` |
| G-09 | Ownership per group and source | one `Group` per group, nested; a source bound to a group accepts only that group's resources |
| C-01 | `validate`: schema, references and conflicts, without network | the command |
| C-08 | JSON and JUnit output, stable exit codes | output formats |
| C-12 | Scope selection | `--group`, `--env`, `--changed-files`, `-f`, `--context` |
| C-16 | Explicit inputs | `--platform`, `--source`; no prescribed layout |
| S-01 | References instead of values | secrets located by convention, no literal secrets |
| S-06 | No secrets in logs, diffs and error messages | message rules |

## Scope

In scope:

- Loading resources from the inputs that the command line names.
- Schema validation per kind.
- Merging `group.<env>.yaml` overrides.
- Reference resolution and existence checks.
- Rules for groups, clients, APIs, plans, contracts, policies, definitions and environments.
- Checks of bindings, exemptions, label definitions and rulesets: schema, names, references, files, their policy entries and the exemption rules below. Their effect is resolved in specs 002 and 008.
- Output in text, JSON and JUnit; exit codes.
- Publishing the JSON Schemas.

Out of scope (later specs):

- Resolving the effective policy chain per API, route and environment: labels and selectors, cascade through the group tree, `require`, `forbid`, `x-merge`, conflicts between bindings, applying exemptions. This is [spec 002](../002-policy-resolution/spec.md) (policy resolution), used by `validate`, `render` and `explain`.
- Rendering Envoy configuration (spec 003).
- Resolving secrets, loading Wasm modules, the agent (spec 004).
- `gwr client create` and `gwr access request` (spec 006, CLI for teams).
- What the fields of the kinds `Gateway` and `GatewayOverride` mean and the rules about them (`GATEWAY_*`), `gwr gateway list` and `gwr workload render` ([spec 011](../011-workload/spec.md)), and `gwr workload verify` (V1). This spec treats both as platform kinds: inputs, identity, references, files and scope.

## Inputs

Decided (Andreas, 2026-12-22, open decision 27 of the concept): `gwr` prescribes no layout for the files of a configuration, because organizations differ in their structure and in their terms. The content of a file says what a resource is. The command line says which files are read and what they may define. Nothing is derived from the name or place of a file or directory. The pipeline of an organization knows its arrangement and passes it. The rules below work this decision out; where they go beyond it they are a proposal.

| Option | Reads | May define |
| --- | --- | --- |
| `--platform <path>` | a file, or a directory with everything below it; can be repeated, and at least one is required | resources of every kind |
| `--source <path>` | the same; can be repeated | `Group`, `GroupOverride` and `Contract` of any group |
| `--source <group-path>=<path>` | the same | `Group`, `GroupOverride` and `Contract` of this group and of the groups below it |

- **Platform resources** are the resources of the kinds `Environment`, `PolicyDefinition`, `Policy`, `PolicyBinding`, `Exemption`, `LabelDefinition`, `Ruleset`, `Gateway` and `GatewayOverride`. They are accepted only from a platform input; in a source they are `SOURCE_KIND`. A platform input may hold groups as well, so a configuration with a single owner needs only `gwr validate --platform <dir>`.
- **Bound sources.** With `<group-path>=`, every resource read from the source must belong to that group or to a group below it: a `Group` by `metadata.name`, a `GroupOverride` by `metadata.group`, a `Contract` by the group of its `api` if `api` has the form `<group-path>:<name>` (otherwise `REF_FORM`). Any other is `SOURCE_GROUP`. A team that approves the changes below a path, e.g. through `CODEOWNERS`, can then approve nothing but its own group: no contract for another group's API, no override of another group and no group outside its own subtree. A group may have several sources, and a source may be a single file. `<group-path>` has the form of a group path, with an optional leading `/`; it need not name a loaded group.
- **Overlapping inputs.** A file that several inputs reach is read once and belongs to the input with the longest path. `--platform teams/platform/` inside `--source teams/` is thus a platform input, and `--source sales/orders=teams/sales/orders/` inside `--source sales=teams/sales/` limits that directory to `sales/orders`. The same path in two inputs is exit code 2.
- **Paths** in options are relative to the working directory or absolute. `gwr` knows no repository root.
- **Every command that reads resources takes these options:** `validate`, `explain`, `render`, `report`, `gateway list`, `workload render` and the commands that write resources. Examples in the specs that show something else leave them out.
- **Which files are read.** A file that an input names is a resource file. Below a directory that an input names, every file ending in `.yaml` or `.yml` is read: it is a resource file if the root of its first non-empty document is a mapping with the key `apiVersion`, and a data file otherwise. Every other file is a data file and is read only when a resource names it. Below a directory, files and directories whose name starts with `.` are skipped, and symbolic links are not followed.
- **Several resources per file.** A resource file may hold several YAML documents; each is one resource. An empty document, such as the one after a trailing `---`, is ignored.
- **Identity comes from the content only:** `kind` and `metadata.name`, plus `metadata.version` for a `PolicyDefinition`; `metadata.group` and `metadata.environment` for a `GroupOverride`; `metadata.gateway`, `metadata.environment` and `metadata.bundle` for a `GatewayOverride`, where one of the last two may be missing (spec 011); `client` and `api` for a `Contract`. A file read on its own, in a diff or a log, says what it is, and moving or renaming it changes nothing. Two resources with the same identity are `LOAD_DUPLICATE`.
- **YAML without anchors, aliases, merge keys and explicit tags** (decided, Andreas, 2026-12-22). Resource files use plain YAML; `LOAD_YAML` reports these four features.
- Names (group path segments, clients, APIs, plans, environments, policies, bindings, exemptions, labels, rulesets, rules) match `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`, at most 63 characters. The name of an `Environment` must not end with `-` and 12 characters `0-9` and `a-f`: the immutable tag of another environment has this form (spec 005, Tags) (decided, Andreas, 2026-12-27).
- **An API's version is part of its name** (decided): an incompatible version is an API of its own with the suffix `-v<number>`, e.g. `invoices-v2`. A name without suffix is version 1. Rules for versions are in spec 008.

### Example arrangement

The examples in this spec and in the later ones use the arrangement below. It is an example and not a rule: the names of its files and directories carry no meaning, and any other arrangement is read the same way.

```text
<repo>/
├── platform/                                      # --platform platform/
│   ├── environments/<env>.yaml                    # kind: Environment
│   ├── policy-definitions/<name>/<version>.yaml   # kind: PolicyDefinition
│   ├── policies/<name>.yaml                       # kind: Policy (optional)
│   ├── policy-bindings/<name>.yaml                # kind: PolicyBinding (optional)
│   ├── exemptions/<name>.yaml                     # kind: Exemption (optional)
│   ├── label-definitions/<name>.yaml              # kind: LabelDefinition (optional, spec 002)
│   ├── rulesets/<name>.yaml                       # kind: Ruleset (optional, spec 008)
│   └── files/                                     # optional: data that platform resources name, see Files
│       ├── api-rules/<format>/<file>              # e.g. openapi/style.yaml (spec 008)
│       ├── policy-data/<definition>/<file>        # files named in a platform policy's config
│       └── trusted-roots/<name>.json              # Sigstore trusted roots for keyless signers (spec 007)
└── groups/<path>/                                 # --source groups/, or --source <group-path>=groups/<path>/ per owner
    ├── group.yaml                                 # kind: Group
    ├── group.<env>.yaml                           # kind: GroupOverride (optional)
    ├── contracts/<client-group-path>/<client>.<api>.yaml   # kind: Contract
    ├── files/                                     # optional: data that the group's resources name, see Files
    │   ├── api-specs/<api>/<file>                 # OpenAPI, WSDL, XSD
    │   ├── api-rules/<format>/<file>              # for the group's own rulesets (spec 008)
    │   ├── ca-certificates/<file>                 # CA certificates named by upstreamTls.ca (spec 004)
    │   └── policy-data/<definition>/<file>        # files named in a policy's config
    └── <subgroup>/                                # optional: nested group, same arrangement
```

```text
# no check of who defines what
gwr validate --platform platform/ --source groups/

# one source per owning team
gwr validate --platform platform/ \
             --source billing=groups/billing/ \
             --source sales=groups/sales/ \
             --source sales/orders=groups/sales/orders/
```

**Terms.** After this arrangement, the specs write `group.yaml` for the `Group` resource of a group and `group.<env>.yaml` for its `GroupOverride` for the environment `<env>`, whatever their files are called.

### Files

Resources name data files by path. No directory is prescribed for them.

| Field | Expects |
| --- | --- |
| `openapi` or `wsdl` of an API | an OpenAPI document (YAML or JSON) or a WSDL document, with the files it refers to, e.g. XSD (specs 008 and 009) |
| `openapi` of a rule in a `Ruleset` | rules for API documents, e.g. in the Spectral format (spec 008) |
| `upstreamTls.ca` of an API | CA certificates (PEM) that a backend's certificate must chain to (spec 004) |
| `x-type: file` in a policy's config, a plan's `rateLimit`, a contract's `overrides`, or a `default` in a `configSchema` | what the policy definition states, e.g. the rules of a WAF |
| `keyless.trustedRoot` of a signer in `Environment.spec.trust` | a Sigstore trusted root (JSON) (spec 007) |
| `agent.ca` of a `Gateway` or a `GatewayOverride` | CA certificates (PEM) of the registry and the secret store (spec 011) |
| `services.<name>.tls.ca` of an `Environment` | CA certificates (PEM) that the certificate of a service must chain to (spec 019) |

- **The field decides the type,** not the name or the place of the file. `openapi` of an API expects an OpenAPI document, `openapi` of a rule a file in the Spectral format, and a policy defines what it expects.
- **A path is relative to the file that names it,** as `$ref` is in OpenAPI, and uses `/`. A value that `group.<env>.yaml` or a `GatewayOverride` sets is relative to the file of that override. A field holds a plain path: `%`, `#` and `?` are characters of a name, and `.` and `..` segments are resolved in the text before any segment is checked, so `specs/current/../x.yaml` is `specs/x.yaml`. The paths in the block `compose` of a `Gateway` are no such files: they lie on the machine that runs the containers, and `gwr` reads none of them (spec 016). A value that starts with `/`, contains `://` or holds a backslash is `FILE_LOCATION` (decided, Andreas, 2026-12-24). A value that goes through a name with a control character or a backslash, or one that is not UTF-8, is `FILE_LOCATION` as well, because the file could not stand in a bundle (spec 005); a reference in a document to such a name names nothing (decided, Andreas, 2026-12-27).
- **In output, a named file is written from the working directory,** like `file` of a finding: in findings, in `gwr report` and in the resolved model (spec 002). A value from `group.yaml` and one from `group.<env>.yaml` thus stay distinct even if the two files lie in different directories (proposal).
- **A named file lies inside the input of its resource:** below the directory that the input names, or below the directory of the file if the input names a file. A path that is absolute or leads outside is `FILE_LOCATION`. A value with `FILE_LOCATION` gets only that one finding, whatever the number of its faults, and is not checked further (decided, Andreas, 2026-12-24). A team can therefore not pull a file of another source, or of the machine that runs the pipeline, into a bundle.
- **Nested inputs.** Where inputs are nested, a named file must also belong to the input of its resource, otherwise it is `FILE_LOCATION`. A file below the directory of a directory input belongs to it, whatever its extension, also if it lies next to a file input; below several, to the one with the longest path (see Inputs). A file below no directory input belongs to the file input with the longest directory above it; file inputs with the same directory share it. So `teams/sales/group.yaml` under `--source sales=teams/sales/ --source sales/orders=teams/sales/orders/` cannot name `orders/files/x.yaml`, and `groups/billing/group.yaml` under `--source groups/ --source billing=groups/billing/group.yaml` cannot name `files/openapi.yaml` (decided, Andreas, 2026-12-24). The location checks come before the check of what a path names: a path that leads into the directory of another input is `FILE_LOCATION` whatever it names, also `.`, a trailing `/` or a directory there, while `""` names no path and stays `POLICY_FILE_NOT_FOUND` (decided, Andreas, 2026-12-25). A path leads into the directory of another input only through segments that equal the entries of their directories exactly: one whose segment below the directory of its own input differs from the entry only in letter case names a file that does not exist, `POLICY_FILE_NOT_FOUND` with the hint on letter case, not `FILE_LOCATION`, so that a repository gives the same findings on file systems that ignore case and on those that do not (decided, Andreas, 2026-12-25). Below a directory that cannot be listed, a segment is compared with the name that the file system stores for it. Where `gwr` cannot read that name, on a file system that ignores letter case other than that of macOS, such as NTFS, the segment does not lead into another input, also when it is written exactly: the path stays in the input it lies in, where a directory that cannot be listed is exit code 2 (decided, Andreas, 2026-12-25).
- **Links and dot names.** A segment below the directory of the input that is a symbolic link is `FILE_LOCATION`, also if it points inside the input; links in the path of the input itself and above it are allowed, as when a directory input is read (see Inputs). The target of a link that a path runs through below the directory it starts from is compared like the path: each of its segments must equal the entry of its directory exactly, so a link whose target is written in another letter case names nothing, as on a file system that compares case; a link in the path of an input itself or above it is followed as the operating system resolves it (decided, Andreas, 2026-12-26). A segment whose name starts with `.` is `FILE_LOCATION` as well, so a file such as `.git/config` can never be named (decided, Andreas, 2026-12-24). A file input that is a symbolic link resolves its paths from the directory of the path the option names, not from the link's target, and that directory is its area: under `--source billing=inputs/billing.yaml`, where `inputs/billing.yaml` links to `../groups/billing/group.yaml`, `specs/x.yaml` names `inputs/specs/x.yaml` (decided, Andreas, 2026-12-25).
- **The file must exist** with exactly the name given, also on file systems that ignore case. Otherwise it is `POLICY_FILE_NOT_FOUND`, or `TRUST_ROOT_MISSING` for a trusted root. Only a regular file counts: a value that names no file (`""`, `.`, a trailing `/`), a directory, a FIFO or a device is `POLICY_FILE_NOT_FOUND` or `TRUST_ROOT_MISSING` at the value, and gwr never opens it. A regular file that cannot be read is exit code 2 (decided, Andreas, 2026-12-24). The name is checked against what each directory on the path lists, so a directory there that cannot be listed is exit code 2 as well, also next to a file input where the file itself could be opened (decided, Andreas, 2026-12-25). Only a path without a location problem is listed: one that leads into the directory of another input is `FILE_LOCATION` also through a directory there that cannot be listed, since the input a path belongs to is decided from the directories of the inputs (decided, Andreas, 2026-12-25).
- **File marks.** A value of a `config` is a path where the `configSchema` marks it `x-type: file` and draft 2020-12 applies that subschema to the value: through `properties`, `patternProperties`, `additionalProperties`, `prefixItems`, `items`, `$ref`, `$dynamicRef`, `allOf`, the `dependentSchemas` of a present key, `then` or `else` as the `if` decides, and the branches of `anyOf` and `oneOf` that the value matches, where a branch matches as for `POLICY_CONFIG` (errors of `required` and `dependentRequired` and those at or below a credential are dropped). With `rules: { anyOf: [ { type: string, x-type: file, not: { pattern: "^builtin:" } }, { type: string, pattern: "^builtin:" } ] }`, `rules: builtin:crs` is no path. Only a string is a path; another value under a mark is left to `POLICY_CONFIG`. A path with a `POLICY_CONFIG` finding of its own is still checked as a file. The check uses the definition that `POLICY_CONFIG` uses and is skipped where `POLICY_CONFIG` is skipped (decided, Andreas, 2026-12-24).
- **Other places of file marks.** In a plan's `rateLimit` and a contract's `overrides`, a value is treated as in a `config`, with the definition that `PLAN_RATE_LIMIT` and `CONTRACT_OVERRIDE` use, and skipped wherever they are skipped because of that definition; the path is resolved from the file the value comes from. A branch of an `anyOf` or `oneOf` matches there as `PLAN_RATE_LIMIT` and `CONTRACT_OVERRIDE` judge it, so one that fails because of `required` or `dependentRequired` does not match. In `overrides`, the marks are found by applying the whole `configSchema` to the `overrides` map, as for credentials, and only the value of a declared key is checked (decided, Andreas, 2026-12-24). A `default` in a `configSchema` is checked as a value of the subschema that holds it: the path is resolved from the file of the definition, must lie inside the definition's input, and is checked once, unless the `configSchema` has `DEF_SCHEMA_INVALID`; the file counts as used either way. For use, a mark in another subschema that can apply to the same value counts as well, as for credential values, because the merged configuration decides which one applies (spec 002, Files). In a list with `prefixItems`, a mark counts for every element, because merging can move an element (decided, Andreas, 2026-12-27). `const`, `enum` and `examples` name no file (decided, Andreas, 2026-12-24).
- **Credentials before files.** At or below a place that masking treats as a credential (see Messages and secrets), whichever version of a definition marks it, a value is never resolved, read, checked or counted as used (decided, Andreas, 2026-12-24).
- **Used files.** A file counts as used if a resource names it, whatever `--env` selects, or if a used document refers to it. References are followed in YAML and JSON documents (`$ref` with a relative file part), in WSDL and XSD (`location` and `schemaLocation` of `import` and `include`, and `schemaLocation` of `redefine`) and in rule files (relative entries of `extends`); the format is detected from the content. URLs are not followed. A document that cannot be parsed refers to nothing, and this spec reports nothing about its content.
- **Which documents name files.** Every parsed document of a known kind names its files for use, also one that the load stage or a `SCHEMA` finding leaves out, though no rule checks its paths: in a file that `LOAD_YAML` reports for anything but a syntax error, with a wrong `apiVersion`, with `SOURCE_KIND` or `SOURCE_GROUP`, a later copy with `LOAD_DUPLICATE`, an override for an unknown environment, or a part that a `SCHEMA` finding leaves out. Such files are read and their references followed, so one that cannot be read is exit code 2. A document of an unknown kind, and a file with a syntax error, name nothing. For use, file marks are found as masking finds credentials (see Messages and secrets): in every branch, in every definition of a name that a `ref` of the entry names, whatever its version, valid or not, and also if the load stage leaves it out; for a `rateLimit` and `overrides`, in every `gwr-rate-limit` definition (decided, Andreas, 2026-12-24). An alias is read as there (decided, Andreas, 2026-12-25).
- **A wrong path still uses its file.** A value with `FILE_LOCATION`, and a reference that leaves the input, belongs to another input or goes through a link, still use the file their text names if that file is among the files the inputs list, so one mistake gives one finding. gwr reads a file, and follows its references, only if it lies inside the input of the resource that names it, directly or through documents, belongs to that input and is reached through no link (decided, Andreas, 2026-12-24). A value through a name that a bundle cannot hold (see above) is treated the same way: its file counts as used, but gwr neither reads it nor follows its references (decided, Andreas, 2026-12-27). A resource that `-f` adds has no input: gwr reads the files it names, directly or through documents, wherever they lie (see `-f`) (decided, Andreas, 2026-12-25).
- **How references are read.** Each `$ref` with a string value counts, also inside examples, and so does each `location` and `schemaLocation` of `import` and `include` in the namespaces of WSDL 1.1, WSDL 2.0 and XML Schema, and the `schemaLocation` of `redefine` in XML Schema. Both are URI references: `#` and `?` and what follows are cut off, and `%`-escapes are decoded; a `%` that is not followed by two hex digits makes the reference name nothing. A `schemaLocation` in XML Schema is an `anyURI`, so its white space is collapsed first, as the loader of the WSDL validator does: white space at either end is dropped, and each run of it inside becomes one space (spec 010). Entries of `extends`, at the root and in the `overrides` of a rule file, are plain paths. Every reference is resolved in the text like a named path, from the file that holds it; `$id`, `$self` and `xml:base` are ignored. An XML document is read in UTF-8, UTF-16 with a byte-order mark, US-ASCII, ISO-8859-1 or windows-1252; one that declares another encoding refers to nothing (decided, Andreas, 2026-12-25). A document with a byte-order mark is read only if it declares the encoding of the mark or none, so a UTF-8 mark with `encoding="ISO-8859-1"` or a UTF-16 mark with `encoding="UTF-8"` refers to nothing, as XML 1.0 makes such a document an error (decided, Andreas, 2026-12-25). A UTF-16 label must match the byte order of the mark: `UTF-16`, `UTF-16LE`, `csUTF16` or `csUTF16LE` after a little-endian mark, `UTF-16`, `UTF-16BE`, `csUTF16` or `csUTF16BE` after a big-endian one. Labels are compared without letter case with the names and aliases of the IANA registry, so `csUTF8` is UTF-8 and `utf8` names no encoding (decided, Andreas, 2026-12-25). A reference with a scheme, a leading `//` or a backslash, or with a segment below the directory of the input whose name starts with `.`, holds a control character or a backslash or is not UTF-8, names nothing. One with a leading `/` is not followed. A reference to anything but an existing regular file, such as a directory or a FIFO, ends silently, and gwr never opens it; a regular file that cannot be read is exit code 2 (decided, Andreas, 2026-12-24). Spec 008 reports an invalid document named by `openapi` or `wsdl` (`API_DOCUMENT_INVALID`) and an invalid rule file (`RULESET_OPENAPI`).
- **Unused YAML files are reported** (`FILE_UNUSED`): a data file ending in `.yaml` or `.yml` below a directory that an input names, if it is not used. This finds documents that are left over and a resource whose key `apiVersion` is missing or misspelled. Other unused files are not reported, because `gwr` cannot tell whether they are meant for it.
- **No secrets.** Secrets appear only as references, and Wasm modules come from the registry.
- **Superseded by the decision above:** one directory `files/` with a directory per purpose, `files/ca-certificates/` for `upstreamTls.ca`, and paths of platform resources relative to the platform directory (all three from 2026-12-22). Open question 4 of spec 008 is answered by the rule that a path is relative to the file that names it.

## Common envelope

```yaml
apiVersion: gatewright.org/v1alpha1
kind: Group
metadata:
  name: billing
  labels: { team: billing }  # optional
spec: { ... }
```

- `apiVersion` must be `gatewright.org/v1alpha1`. The group follows the Kubernetes convention so the kinds can become CRDs later without renaming.
- A wrong `apiVersion` and an unknown or missing `kind` are `SCHEMA` at that field, or at the start of the document if it is missing. The document is not checked further.
- `metadata.name` is the resource's own name and required for every kind except three that have none: a `Contract`, whose identity is its `client` and `api` and which has `metadata` only for `labels`, a `GroupOverride`, which requires `metadata.group` and `metadata.environment`, and a `GatewayOverride`, which requires `metadata.gateway` and at least one of `metadata.environment` and `metadata.bundle`. `PolicyDefinition` additionally requires `metadata.version`.
- `metadata.labels` is optional (string to string) and informational only. Binding and gateway selectors use the labels of APIs (`apis.<name>.labels`), which are free as in Kubernetes; an optional `LabelDefinition` restricts the values of a label and can make it required (spec 002).
- **Reserved text.** No key and no string value of a resource may contain `${gwr:credential:`, because the agent replaces such text with a secret (spec 005). It is `SCHEMA` at the key or the value, for every kind and field, and the field counts as having a `SCHEMA` finding for all other rules; a `configSchema` with it is unknown as a whole, and so is a key of a contract's `overrides`. A name that is `LOAD_NAME` is only that (decided, Andreas, 2026-12-27).
- Unknown fields are errors everywhere (`additionalProperties: false`), except inside `config` blocks, which are checked against the definition's `configSchema`, and inside `configSchema`, `rateLimit` and contract `overrides`, which have rules of their own, and except what stands below the kind of volume in `kubernetes.credentialsVolume` of a `Gateway`, which is passed on (spec 011). `labels`, `metadata.labels` and `selector` map keys to strings; the keys of `labels` and `selector` have the name pattern, optionally with the prefix `gatewright.org/`, and `metadata.labels` takes any key.
- **Schemas check structure.** The JSON Schema of a kind checks field names, types, fixed sets of values, required fields, and value forms that have no finding code of their own, such as `apiVersion`, a digest, a URL, a version or a date (`YYYY-MM-DD`, quoted or not, existing in the calendar). Every constraint that has a code of its own, in this spec or in a later one, is checked only by that rule, so each problem is reported once. The schemas therefore accept any string as a phase (`DEF_PHASE`, `BINDING_PHASE`) and as a selector expression (`SELECTOR_SYNTAX`), a binding without `require`, `forbid` and `place` (`BINDING_EMPTY`), and every combination of `ref`, `rule`, `mode`, `replacement`, `binding` and `scope.routes` in an exemption (`EXEMPTION_FORM`), except `ref` without `mode`, which is `SCHEMA`. Numbers follow JSON Schema, so `1.0` counts as an integer. A value that cannot be represented in JSON (`.inf`, `.nan`) and an integer outside the range of a signed 64-bit integer, however it is written (`1e20` is an integer), are `SCHEMA` as well, and so is a number that a 64-bit float cannot hold: one beyond its range (`1e400`) and one so small that it would be 0 (`1e-400`) (decided, Andreas, 2026-12-27). Each problem is one finding: a field that is not allowed where it stands, by its context or as an unknown field, is one finding at its key, and nothing at or below it is reported; a value is one finding, however many constraints of its own type and form it fails, and nothing below a value of the wrong type is reported; missing and unknown fields of a map count one each. In a list whose items must differ, each item that equals an earlier one is one finding, unless one of the two has a finding of its own.

## Resource kinds

### Group

Everything a group owns, in one file. Groups can be nested; see "Groups and references" below.

```yaml
# groups/billing/group.yaml
apiVersion: gatewright.org/v1alpha1
kind: Group
metadata:
  name: billing
spec:
  owner: team-billing@example.com

  clients:                                 # billing as consumer
    billing-app: {}                        # clientId defaults to the name
    billing-batch:
      clientId: billing-batch-2024         # optional override

  apis:                                    # billing as provider
    invoices:
      description: Create and query invoices for partners
      openapi: files/api-specs/invoices/1.4.2/openapi.yaml
      host: invoices.example.com
      upstream: https://invoices.internal
      labels: { exposure: partner }
      plans:
        basic: { rateLimit: { requests: 10, per: 1s } }
        gold:  { rateLimit: { requests: 100, per: 1s } }
      policies:
        - ref: gwr-jwt@1
          config: { issuer: https://login.example.com, audiences: [invoices], jwksUri: https://login.example.com/jwks }
        - ref: gwr-oas-validation@1        # takes the document from openapi (spec 008)
      routes:
        - path: /invoices
          methods: [POST]
          policies:
            - ref: gwr-rate-limit@1
              config: { requests: 5, per: 1s }

  policies: {}                             # optional named policies of the group
  policyBindings: {}                       # optional bindings for the group's subtree
  exemptions: {}                           # optional exemptions from the group's bindings and rulesets
  rulesets: {}                             # optional rules for API definitions in the group's subtree (spec 008)
```

| Field | Required | Notes |
| --- | --- | --- |
| `owner` | top level only | a single e-mail address without display name (see Groups and references), contact for all clients and APIs of the group; inherited by subgroups that do not set it |
| `clients.<name>.clientId` | no | defaults to `<name>`; must be unique across all groups; any string that is not empty (otherwise `SCHEMA`), compared byte by byte (decided, Andreas, 2026-12-27) |
| `clients.<name>.credential.path` | no | overrides the secret location; a credential path (see Environment), otherwise `SCHEMA`; default `<group-path>/<client>` (see Environment) |
| `clients.<name>.credential.version` | no | pins the credential to one version of Vault KV version 2 (positive integer); without it the agent refreshes the newest value periodically, with it a rotation is a commit (spec 004) |
| `apis.<name>.host` | yes | a lower-case DNS name without port, at most 253 characters; unique across all groups |
| `apis.<name>.upstream` | yes | `http` or `https` URL with a host of at most 253 characters, an optional port and an optional path |
| `apis.<name>.hostHeader` | no | `rewrite` (default) or `preserve`: the `Host` header that the backend gets (spec 003, Routes); an override can change it only if `group.yaml` sets it (decided, Andreas, 2026-12-26) |
| `apis.<name>.upstreamTls` | no | only with an `https` upstream: `{ clientCertificate?: { credential: <path>, version? }, ca?: <file> }`; `clientCertificate` is the certificate and key Envoy presents to the backend (mTLS), located in the secret store like a client's credential, by a credential path (see Environment); `ca` is the path of a PEM file (see Files) that the backend's certificate must chain to; both may differ per environment (S-07, spec 004) |
| `apis.<name>.description` | no | one or two sentences |
| `apis.<name>.docs` | no | `https` URL of the documentation for people who use the API, at most 2048 characters, because it is sent in a header (spec 008) (decided, Andreas, 2026-12-27) |
| `apis.<name>.openapi`, `apis.<name>.wsdl` | no | path of an OpenAPI or WSDL document (see Files); at most one of the two (spec 008); its version gives the stage `development` or `stable` (spec 009) |
| `apis.<name>.wsdlVersion` | no | semantic version of the WSDL document, which has no version field of its own; required with `wsdl` (`DOCUMENT_VERSION`, spec 009), and `SCHEMA` without it (proposal) |
| `apis.<name>.environments` | no | environments in which the API exists, e.g. `[test]` for an API in development; default: all; `[]` is none, and a name listed twice counts once; cannot be overridden (spec 009) |
| `apis.<name>.lifecycle` | no | `{ deprecated, sunset?, successor?, afterSunset? }` (spec 008) |
| `apis.<name>.labels` | no | free labels (keys and values with the name pattern), used by binding and gateway selectors; optionally checked by a `LabelDefinition` (spec 002); keys of the form `gatewright.org/<name>` are accepted here and reported by spec 002 (`LABEL_RESERVED`) |
| `apis.<name>.plans` | no | map of plan name to `{ rateLimit }` |
| `apis.<name>.policies` | no | policy entries, see below |
| `apis.<name>.routes` | no | list of `{ path, methods?, policies?, drop? }`; `path` is a prefix and starts with `/` (further rules: `API_ROUTE_PATH`, spec 003); `methods` are unique, not empty and among the methods below; `drop` lists ids of the API's policies that the route leaves out (spec 002) |
| `policies`, `policyBindings`, `exemptions`, `rulesets` | no | maps of name to the `spec` of `Policy`, `PolicyBinding`, `Exemption`, `Ruleset`; keys are named after the kind |

**HTTP methods** (decided, Andreas, 2026-12-27). `methods` may list `ACL`, `BIND`, `CHECKOUT`, `COPY`, `DELETE`, `GET`, `HEAD`, `LINK`, `LOCK`, `MERGE`, `MKACTIVITY`, `MKCALENDAR`, `MKCOL`, `MOVE`, `MSEARCH`, `NOTIFY`, `OPTIONS`, `PATCH`, `POST`, `PROPFIND`, `PROPPATCH`, `PURGE`, `PUT`, `REBIND`, `REPORT`, `SEARCH`, `SOURCE`, `SUBSCRIBE`, `TRACE`, `UNBIND`, `UNLINK`, `UNLOCK`, `UNSUBSCRIBE`. These are the methods that Envoy's HTTP/1.1 parser accepts, without `CONNECT`. Any other one, e.g. `M-SEARCH` or `QUERY`, is `SCHEMA`: Envoy would answer it with `400` before it chooses a route (tested). The list can be widened later without breaking a configuration.

#### Groups and references

```text
groups/
├── sales/
│   ├── group.yaml               # metadata.name: sales, owner required
│   └── orders/
│       └── group.yaml           # metadata.name: sales/orders, owner inherited
└── billing/
    └── group.yaml               # metadata.name: billing
```

- **Identity is the group path.** `metadata.name` holds the full path of the group, segments separated by `/`. The path states the place in the tree: `sales/orders` lies below `sales`. Directories need not repeat it; the tree above is the example arrangement.
- **Every group has a `group.yaml`,** also when it only structures, e.g. `sales` above. For every `Group` with more than one segment, the `Group` directly above it must be among the inputs, and for every `GroupOverride` its `Group` (`GROUP_MISSING`).
- **Segments** follow the name pattern and must not contain `--`. A path has at most four segments.
- **Exactly one owning group per resource:** a client or API belongs to the group whose `group.yaml` lists it.
- **References within the own group** use the name only. **References across groups** have the form `<group-path>:<name>`, e.g. `sales/orders:orders-app`, and are allowed only in `Contract.spec.client`, `Contract.spec.api`, and `scope.api` and `scope.client` of an `Exemption` (specs 002 and 008). The group path has no leading `/`, and its segments and the name follow the name pattern.
- **Inheritance** of bindings, named policies and exemptions through the tree is resolved in spec 002. This spec checks only that `owner` is set on every top-level group, a group whose path has one segment, and that every `owner` that is set has the form of an e-mail address: ASCII only, nothing before or after it; a local part of one or more runs of letters, digits and ``!#$%&'*+/=?^_`{|}~-``, joined by single dots, at most 64 characters; `@`; and a domain of two or more labels joined by dots, each 1 to 63 letters, digits and hyphens that neither start nor end with a hyphen, the last one with at least one letter; at most 254 characters in all. Display names, angle brackets, comments, quotes, lists, IP addresses and single-label domains such as `localhost` do not have this form. A subgroup gets `GROUP_OWNER` only for an `owner` it sets itself.

### GroupOverride

Values for one environment. It can change the values that `group.yaml` sets and set the secret-store values named in the merge rules; it can never add or remove clients, APIs or plans. A list keeps its length and replaces the list of `group.yaml` as a whole: the routes and the policy entries of an API keep their number, but a route, with its `methods` and `policies`, or a policy entry can be replaced, because inside a list item only a route's `drop` is compared (see the merge rules).

```yaml
# groups/billing/group.prod.yaml
apiVersion: gatewright.org/v1alpha1
kind: GroupOverride
metadata:
  group: billing
  environment: prod
spec:
  apis:
    invoices:
      upstream: https://invoices.prod.internal
      plans:
        gold: { rateLimit: { requests: 200 } }
```

`metadata.group` is the path of the group that is changed. An override has no name of its own, so `metadata.name` is `SCHEMA`: `name` would look like one that can be chosen freely (decided, Andreas, 2026-12-23).

Merge rules: maps are merged recursively, scalars are replaced, lists are replaced as a whole and must keep their length; inside a list item nothing is compared with the base except a route's `drop`. A value keeps its kind: a map stays a map, a list a list and a single value a single value; outside `config` and `rateLimit`, whose values the schema does not type, the schema already ensures this. Every key in the override outside a list item must exist in the base. Exception: `clients.<name>.credential.path` and `clients.<name>.credential.version` may be set in an override even if the base does not set them or has no `credential`, and `apis.<name>.upstreamTls.clientCertificate.version` even if the base does not set it, because they are values of one environment's secret store, not structure.

- `spec` has the structure of `Group.spec` with no field required. The items of a list keep their required fields, because a list replaces the base list as a whole. A null value is `SCHEMA`, also inside `config` and `rateLimit`; an override cannot unset a value. That `openapi` and `wsdl` exclude each other and that `wsdlVersion` needs `wsdl` is checked in `group.yaml` only: an override can set the other one only as a key that `group.yaml` lacks (`OVERRIDE_STRUCTURE`).
- `policyBindings`, `exemptions` and `rulesets` cannot appear in an override (`SCHEMA` at the key), because they limit themselves with `environments` (decided, Andreas, 2026-12-22).
- The items of a list are not compared with the base, only its length, except a route's `drop` (compared with the `drop` of the route at the same position in the base `routes`). A route's `drop`, an API's `environments` and each field of an API's `lifecycle` are compared by value: repeating the value of `group.yaml` exactly is not a finding; any other value is, also the same names in another order. A `lifecycle` field the override leaves out keeps the value of `group.yaml`, while a route of the override without the `drop` of the route in `group.yaml` changes it. A `lifecycle` field or a `drop` that `group.yaml` lacks is a key the override adds, also `drop: []`.
- A key, list or value that breaks a merge rule is reported with `OVERRIDE_STRUCTURE` and left out; the rest of the override is merged.
- The environment of an override is its `metadata.environment`. An override for an environment that does not exist is reported with `OVERRIDE_ENVIRONMENT` at `metadata.environment` and not merged. The environments that can be merged and checked are the `Environment` resources whose name can be read and that the load stage does not leave out; `--env` selects among them. An override for a name whose every `Environment` the load stage leaves out, though their name can be read (a wrong `apiVersion`, `SOURCE_KIND`), is not merged either, without a finding. An override for a name that no `Environment` states, also because its file is left out by `LOAD_YAML` or its name cannot be read, is `OVERRIDE_ENVIRONMENT` (see Follow-up findings).

### Contract

```yaml
# groups/billing/contracts/sales/orders/orders-app.invoices.yaml
apiVersion: gatewright.org/v1alpha1
kind: Contract
spec:
  client: sales/orders:orders-app
  api: billing:invoices
  plan: gold
  environments: [test, prod]     # optional, default: all
  expires: 2027-12-31            # optional
  suspended: false               # optional, default false
  reason: Create invoices for orders   # optional; required with suspended: true
  overrides: { requests: 250 }   # optional
```

- A contract has no `metadata.name`; it is identified by `client` and `api`, both written as `<group-path>:<name>`.
- It belongs to the group in `api`, the providing group. A source bound to a group accepts only the contracts of that group and of the groups below it (`SOURCE_GROUP`), so the team that owns the path approves them.
- **Environments:** without `environments`, a contract applies in every environment in which its API exists. `[]` is none, as for an API, and a name listed twice counts once. The same holds for the `environments` of a `PolicyBinding` and an `Exemption` (decided, Andreas, 2026-12-26).
- **Suspend:** `suspended: true` blocks the client temporarily; `reason` is then required. The gateway answers `403 contract_suspended`.
- **Revoke:** deleting the contract ends access permanently. The gateway answers `403 no_contract`.
- **Expire:** `expires` holds through the end of that day in UTC; from the following midnight the contract grants no access. The gateway switches at that instant by itself, without a new push (spec 002, "Time slices"). `validate` reports a warning. Without `--strict`, expiry never fails validation, so it cannot block unrelated pull requests.

### Environment

```yaml
# platform/environments/prod.yaml
apiVersion: gatewright.org/v1alpha1
kind: Environment
metadata:
  name: prod
spec:
  secretStore:
    type: vault                  # vault, file, env
    address: https://vault.internal:8200
    auth: { method: kubernetes, role: gateway-agent }
    pathPrefix: kv/gateway
```

`secretStore` is required. `type` is `vault`, `file` or `env`; `env` is meant for local runs, such as with Docker Compose (spec 016). `vault` requires `address` (an `http` or `https` URL), `auth` (`method: kubernetes` and `role`, optionally `audience` and `mount`) and `pathPrefix`; `file` requires `pathPrefix`; `env` has no other field. `address` and `auth` are allowed only with `vault`. `role` is not empty (decided, Andreas, 2026-12-28). `audience` is a non-empty string, the audience of the token with which the agent logs in to Vault (spec 011); without it the token has the default audience of the cluster (decided, Andreas, 2026-12-26). `mount` is the path where Vault has this login method, in the form of a credential path, and `kubernetes` by default: Vault needs one for each cluster (decided, Andreas, 2026-12-28). There is no `kubernetes` type, because the agent does not talk to the Kubernetes API; a Secret mounted as a volume works with `file` (decided, Andreas, 2026-12-22; spec 004). The secret store replaces a separate `SecretProvider` resource. Every path of a credential in a resource, that is `credential.path` of a client and `credential` in the `clientCertificate` of an API or of a service and in the config of a policy, is relative to `pathPrefix`, so the same path works in every environment. A `{ credential: <path> }` in a plan's `rateLimit` or a contract's `overrides` is only validated and masked (see Plans and contracts). A client's secret hash is found at `<pathPrefix>/<group-path>/<client>` unless the client overrides `credential.path`, and then at `<pathPrefix>/<credential.path>`. An `env` store has no `pathPrefix`; it derives the name of the variable from the path alone (spec 004).

**Form of a credential path** (decided, Andreas, 2026-12-28). It has at most 1,024 characters and consists of segments joined by `/`, none of them empty, `.` or `..`. A segment has only printable ASCII characters and no backslash. A path such as `../../other/x` would leave `pathPrefix`. Vault answers a path with a character that cannot be printed, such as a no-break space, with an error (tested), and the agent would then apply no bundle at all: one team could stop the whole gateway. It keeps the two Unicode forms of `ä` as two paths (tested), and nobody sees which one a file holds. A backslash separates directories on some systems. With `vault`, `pathPrefix` has the same form, and its first segment is the mount. With `file` it is an absolute path: a `/` and then the same form. Anything else is `SCHEMA`, and in the config of a policy a literal (see Credentials).

`trust` is optional and holds the public keys or keyless identities whose signatures the environment accepts, and a verification mode per artifact class. The classes are `bundle`, `wasm`, `image`, `receipt` and `status`; any other key under `verify` is `SCHEMA`. Without `trust` nothing is verified (decided). Fields, modes and their effect are defined in [spec 007](../007-artifact-signing/spec.md); `gwr validate` checks them with the rules under Trust. The schema requires the `name` of a signer, with the name pattern, and the `issuer` and `trustedRoot` of a `keyless` identity; `issuer` is an `https` URL with a host, an optional port and an optional path.

```yaml
spec:
  trust:
    signers:
      - name: config-pipeline-prod
        publicKey: |
          -----BEGIN PUBLIC KEY-----
          ...
    verify:
      bundle: { signers: [config-pipeline-prod] }    # mode enforce by default
```

`services` is optional and holds the addresses of the policy services that run outside the pods of the gateways, by the `service` of their definition ([spec 019](../019-external-policies/spec.md), A service of its own).

```yaml
spec:
  services:
    word-filter-1-0-0:                       # implementation.service of the definition
      url: https://word-filter.policies.svc.cluster.local:8443
      tls:
        ca: certificates/policies-ca.pem     # optional, relative to this file
        clientCertificate: { credential: gateway/word-filter-client }   # optional
```

- A key has the name pattern. It names a service and defines none, so another key is `SCHEMA` and not `LOAD_NAME`.
- `url` is required. It is an `http` or `https` URL with a host of at most 253 characters and an optional port. A path, even a single `/`, a query, a fragment or a user is `SCHEMA`.
- `tls` is optional and has the fields of `upstreamTls` of an API: `ca`, and `clientCertificate` with `credential`, which is required, and `version`. `gwr validate` checks it with the rules under Services of an environment.

### PolicyDefinition

```yaml
# platform/policy-definitions/gwr-rate-limit/1.0.0.yaml
apiVersion: gatewright.org/v1alpha1
kind: PolicyDefinition
metadata:
  name: gwr-rate-limit
  version: 1.0.0
spec:
  interface:
    category: traffic
    directions: [request]
    defaultPhase: { request: custom }
    capabilities: [can-reject]
    configSchema: { type: object, ... }
  implementation:
    type: envoy
    filter: envoy.filters.http.local_ratelimit
```

- `metadata.version` has the form `MAJOR.MINOR.PATCH` with digits only, without leading zeros and without pre-release or build suffix.
- `spec.interface` and `spec.implementation` are required. `interface` requires `category`, `directions`, `capabilities` and `configSchema`, and holds the optional `defaultPhase`, `provides` and `requires`.
- `category` is one of `authentication`, `authorization`, `validation`, `traffic`, `transformation`, `logging`.
- `directions` is a non-empty subset of `request`, `response`.
- `defaultPhase` has one entry per direction. Request phases: `pre-auth`, `auth`, `post-auth`, `custom`, `pre-upstream`. Response phases: `post-upstream`, `custom`, `pre-client`. Default: `custom`. Its keys are `request` and `response`. A direction the definition does not list is `DEF_PHASE` at the key, and its phase is then not checked; a phase that does not exist for its direction is `DEF_PHASE` at the value.
- `capabilities` is required and may be empty. Its entries are either a capability name or `{ name, when?, directions? }`. Names: `reads-body`, `modifies-headers`, `modifies-body`, `logs-metadata`, `logs-headers`, `logs-body`, `reads-secrets`, `calls-external`, `can-reject`. `when` has the form `config.<property>` and must name a boolean property of `configSchema`, otherwise it is `DEF_WHEN` at the value of `when`: `<property>` is the rest of the value, taken as one name, and must be a key of `properties` at the root of `configSchema` whose schema has `type: boolean` or `type: [boolean]`; references, `allOf` and the like are not followed, and a boolean `configSchema` has no property. `directions` is a non-empty subset of `request`, `response`.
- `configSchema` is required, is a map or a boolean (`SCHEMA` otherwise), and must be a valid JSON Schema of draft 2020-12: a `$schema` other than `https://json-schema.org/draft/2020-12/schema` is not allowed, and a `$ref` must not leave the schema. Allowed extensions: `x-merge` (`intersect`, `min`, `max`, `override`), `x-type: credential`, `x-type: file`, `x-type: duration`, `x-type: cidr` and `x-from` (`api.openapi` or `api.wsdl`, only together with `x-type: file`). How `x-merge`, `duration`, `cidr` and `x-from` take effect is defined in spec 002. Any other value of these three keywords, and `x-from` without `x-type: file`, is `DEF_SCHEMA_INVALID`, the latter at the value of `x-from`. Further restrictions, each `DEF_SCHEMA_INVALID`:
  - Every key of a schema is a keyword of draft 2020-12 or one of the extensions. The keywords the 2020-12 metaschema keeps for older drafts (`definitions`, `dependencies`, `$recursiveRef`, `$recursiveAnchor`) and any other key are not allowed, so that a misspelled keyword such as `x-tpye` cannot silently switch a check off. Such a key is one finding at it, and nothing at or below it is reported.
  - Every `$schema`, also below the root, is exactly `https://json-schema.org/draft/2020-12/schema`. `$id` is not allowed.
  - A `$ref` or `$dynamicRef` is `#`, `#` followed by a JSON pointer to a schema inside `configSchema`, or `#` followed by a name that an `$anchor` or `$dynamicAnchor` declares; anything else leaves the schema or names nothing. A name declared twice is one finding at the later declaration. A reference into the value of a key that is not allowed gets no finding of its own.
  - References must not form a cycle that applies a schema to the same value again without descending into it, that is through `allOf`, `anyOf`, `oneOf`, `not`, `if`, `then`, `else` and `dependentSchemas` only. One finding per group of subschemas that refer to each other in such cycles, at its first reference in the file, whatever else is reported.
  - Patterns, in `pattern` and as keys of `patternProperties`, use the syntax of Go's `regexp` package (RE2), with which gwr checks configs; lookarounds and backreferences are not allowed.
  - `x-type: credential` and `x-type: file` mark no value below `not`, `if`, `contains`, `propertyNames`, `unevaluatedProperties`, `unevaluatedItems` and `contentSchema`, so they are not allowed there.
  - A `default`, `const`, or item of `enum` or `examples` of a property marked `x-type: credential` must be `{ credential: <path> }`. A subschema marks a property if it carries `x-type: credential` or leads to one through `$ref`, `$dynamicRef`, `allOf`, `anyOf`, `oneOf`, `then`, `else` or `dependentSchemas`, as for credentials in a config (see Policy entries), also if `false` applies to the property as well; a reference is followed as for masking (see Messages and secrets). The same holds for a value in another subschema than the mark if both always apply to the property, as merging finds them (spec 002): through `properties`, `additionalProperties`, `items`, `$ref` and `allOf`, and `patternProperties` for a name that `properties` states, e.g. for `token: { x-type: credential, allOf: [{ default: hunter2 }] }`. It also holds for the part of such a value of another property that lies at a marked property, e.g. `token` in `auth: { default: { token: hunter2 }, properties: { token: { x-type: credential } } }`; the finding is at that part. A part of a reference `{ credential: <path> }` is not reported if any subschema that can apply to this reference, in any branch, marks it as a whole. For this check, a pattern that is not valid RE2 matches no name and `additionalProperties` next to it describes none, and a keyword whose value has the wrong form is not read; each has its own finding. A `configSchema` with such a mark that combines its subschemas in too many ways to compare them all is one `DEF_SCHEMA_INVALID` at the key `configSchema`; 400 alternatives that refer back to all of them in three properties each and have an example each are not too many, whether they are written in place, as `$ref`, or as `if` and `then`, and also if these properties may be `null` (decided, Andreas, 2026-12-26).

  `true` and `false` are valid. A `configSchema` that a `SCHEMA` finding leaves unknown is not checked; one with `DEF_SCHEMA_INVALID` is not used, so `DEF_WHEN` and the checks of configs against it are skipped.
- `provides` and `requires` are optional lists of facts, free names with the name pattern chosen by the platform team, e.g. `client-identity`; their effect on the order of policies is defined in spec 002.
- `implementation.type`:
  - `envoy`: requires `filter`.
  - `wasm`: requires `image` (an OCI reference `[host[:port]/]path[:tag]`, without digest) and `digest` (`sha256:` + 64 lower-case hex). This replaces a separate `Artifact` resource.
  - `extProc` or `extAuthz`: require `service`, `timeout` and `onFailure` (`deny` or `allow`). `service` matches the name pattern, and `timeout` has the form `<integer>(ms|s|m)`, is greater than 0 and shorter than 5m; anything else is `SCHEMA`. With `0` Envoy gives up at once, and after 5 minutes without a byte the idle timeout of the group ends the request with `504`, whatever `onFailure` says (tested with shorter times) (decided, Andreas, 2026-12-27). `onFailure` exists only for these two types.
  - `wasm`, `extProc` and `extAuthz` may list `needs`, a list of strings such as `requestHeaders` and `requestBody`. The values and `DEF_NEEDS` are in spec 003.
  - `extProc` or `extAuthz` may have a `local` block: the service then runs in the gateway pod and is reached via the Unix socket `/var/run/gwr/proc/<service>.sock`. Without `local`, `service` is an external service. `local` requires `image` and `digest` in the same forms as for `wasm`; `resources` (`cpu`, `memory` as Kubernetes quantities greater than 0; decided, Andreas, 2026-12-26) is optional. `DEF_SERVICE_IMAGE_CONFLICT` compares every definition whose `service` is known, whatever its name, version and type, except one whose `local`, or its `image` or `digest`, a `SCHEMA` finding leaves unknown: first whether it has `local`, then `local.image`, then `local.digest`.
  - An implementation has no fields other than those its type requires or may have; any other is `SCHEMA` at its key.

```yaml
implementation:
  type: extProc
  service: gwr-oas-validation-1-0-0
  local:                         # optional: runs in the gateway pod
    image: registry.internal/gateway/validators/gwr-oas-validation:1.0.0
    digest: sha256:9c2f...
    resources: { cpu: 500m, memory: 256Mi }
  needs: [requestHeaders, requestBody]
  timeout: 5s
  onFailure: deny
```

### Policy, PolicyBinding, Exemption, LabelDefinition

On platform level these are resources of their own, read from a platform input. On group level they are entries in `group.yaml`. The `spec` is the same in both places. `LabelDefinition` exists only on platform level. Their fields and meaning are defined in [spec 002](../002-policy-resolution/spec.md); this spec checks their schema, references and policy entries, and the exemption rules below. In `Exemption`, `reason` and `scope` are required and `expires` is not, because `EXEMPTION_EXPIRES_MISSING` reports it; `ref` requires `mode`; `scope` needs exactly one of `api` and `client`, and `scope.client` needs `rule`; otherwise `SCHEMA` at the key `scope`. `rule` and `scope.client` (spec 008) are accepted.

### Ruleset

Rules for the definition of APIs, as resources of their own on platform level or as entries under `rulesets` in `group.yaml`. Fields, meaning and findings are defined in [spec 008](../008-api-governance/spec.md). This spec checks the schema, the names, the environments a ruleset names and the files that rules name; it evaluates no rule. Spec 008 gives the rules of form no code of their own, so they are `SCHEMA`: a rule with none or more than one of `check`, `openapi` and `builtin`, `target` without `check`, and `check` or `builtin` without `message`.

### Policy entries

A policy entry appears in `apis.<name>.policies`, in `routes[].policies`, in a `Policy`, in `PolicyBinding.require` and as `Exemption.replacement`. It is exactly one of:

```yaml
- ref: gwr-rate-limit@1      # definition reference
  config: { ... }            # validated against the definition's configSchema, without required
  directions: [request]      # optional subset of the definition's directions
  id: add-team-headers       # optional: own instance instead of tightening (spec 002)
- policy: audit-log          # named policy: own group, then up the tree, then platform
  directions: [response]
```

In `PolicyBinding.require`, entries may additionally carry `phase` (only in platform bindings), and a third form `{ category, oneOf: [<definition refs>] }`.

A named policy is looked up in the `policies` of the group where the entry is written, then in each group above it up to the top, then among the platform's `Policy` resources; an entry in a platform resource looks only on the platform (spec 002). A group above that is not among the inputs is passed over.

The schema of an entry accepts `ref`, `policy`, `config`, `directions`, `id` and `phase` in every position except `Policy.spec`, so that `POLICY_ENTRY_FORM` and `POLICY_PHASE_OUTSIDE_BINDING` report their misuse; `category` and `oneOf` exist only in `PolicyBinding.require`. `Policy.spec` has only `ref` (required), `config` and `directions`; any other field there is `SCHEMA`. The `id` of an entry has the name pattern, because it is part of the output of `gwr explain`, of log lines and of `drop` (spec 002); any other value is `SCHEMA` (decided, Andreas, 2026-12-26).

Each entry's `config` is checked against `configSchema` without `required`, because an entry may only tighten a policy that a higher level set (spec 002). Whether the merged configuration is complete is checked on the resolved policy (`RESOLVE_CONFIG`, spec 002). Without `required` means: errors of `required` and `dependentRequired` are dropped, and an `anyOf` or `oneOf` counts as matched when one of its branches fails only because of them. A `configSchema` that uses `unevaluatedProperties` or `unevaluatedItems` next to such a branch can still report a valid partial `config`. If a `$ref`, an `allOf` or another subschema next to them finds an error, they report the properties or items described there as not allowed, because in draft 2020-12 a subschema that fails describes nothing (decided, Andreas, 2026-12-26).

Config properties marked `x-type: credential` take `{ credential: <path> }`, a location in the environment's secret store; below such a property only `POLICY_CREDENTIAL_LITERAL` is reported, and `SCHEMA` for reserved text (see Common envelope), never `POLICY_CONFIG` (decided, Andreas, 2026-12-27); a null there in a `GroupOverride` is `SCHEMA`, as everywhere in an override. Properties marked `x-type: file` take the path of a file, see Files.

**Form.** `POLICY_ENTRY_FORM` checks an entry in two steps. With none of `ref`, `policy` and `category` it is one finding, at the start of the entry: the key of an entry in a map such as `replacement`, the first key of a list item, or the item itself if it is empty. With two or three of them it is one finding per one after the first in the file, at it, and nothing else of the entry is judged. With exactly one, each field that form does not take is one finding, at the later of the two fields: `oneOf` with `ref`; `config`, `id` and `oneOf` with `policy`; `config`, `id`, `directions` and `phase` with `category`. `category` without `oneOf` is one finding at `category`, and an empty `oneOf` next to it one at the `oneOf`. An entry with `POLICY_ENTRY_FORM` is checked for nothing else than its references and `POLICY_PHASE_OUTSIDE_BINDING`, and with `category` only for its references, because a `phase` next to `category` is only `POLICY_ENTRY_FORM`: `POLICY_CONFIG`, `POLICY_CREDENTIAL_LITERAL` and `POLICY_DIRECTION` skip it, and `POLICY_DUPLICATE_IN_CHAIN` does not count it, because what its fields mean depends on its form.

**Phase.** `POLICY_PHASE_OUTSIDE_BINDING` points to the key `phase` of an entry, and to the key `place` of a group's binding, once per binding. A key counts whatever its value, also `place: []`. An exemption's `replacement` is outside a platform `PolicyBinding`, also on the platform.

**Directions.** `POLICY_DIRECTION` is one finding per item of `directions` that is not a direction of the target, at the item. The target of a `ref` entry is the definition the reference resolves to; that of a `policy` entry is the named policy's `directions` if it sets them, else the directions of the definition its `ref` resolves to; an empty list counts as not set (decided, Andreas, 2026-12-26). The check is skipped if a lookup fails or ends in an unknown target. It applies to every entry with `ref` or `policy`: in an API, a route, a binding's `require`, a group's `policies`, a platform `Policy`, and the `replacement` of an exemption with `ref`. `directions: []` is no finding.

**Duplicates.** `POLICY_DUPLICATE_IN_CHAIN` compares the entries of one list only, not an API's with its routes'. Two `ref` entries have the same definition name when their references name the same definition, whatever their versions or a `<group-path>:` prefix, also when a reference has a finding of its own. An entry with `id` is compared only by its `id`. The finding points to the later entry's `ref` or `id` and names the first entry.

**Config.** An entry's `config` is checked against the `configSchema` of the definition its `ref` resolves to. In an environment, the values of a `POLICY_CONFIG` finding that take part (see Overrides) are the entry's `ref`, the value at fault with the maps and lists around it, and the values below it; a value elsewhere in the config that a condition such as `if` depends on is not one of them. The check is skipped if the reference has a finding or ends in an unknown target, if the `configSchema` is unknown, and if it has `DEF_SCHEMA_INVALID`. An entry without `config` is not checked; `configSchema: false` rejects every `config`, with one finding at the key `config`. `format` is not asserted, as draft 2020-12 treats it as an annotation. A value that matches none of the schemas of an `anyOf` or `oneOf`, or more than one of a `oneOf`, or fails `contains`, `minContains` or `maxContains`, is one finding at the value, and its branches are not reported; leaving out `required` does not relax `contains`.

**Credentials.** `{ credential: <path> }` is a map with the single key `credential` whose value is a credential path (see Environment); any other text there counts as a literal (decided, Andreas, 2026-12-28). `POLICY_CREDENTIAL_LITERAL` is one finding per property, at its value. Errors at or below such a property are dropped like those of `required`, so an `anyOf` branch that fails only there counts as matched, and two equal items of a list of credentials are not reported. The name of the property is not part of its value: a `propertyNames` error for that name is reported, at the key, and makes an `anyOf` branch fail; only the keys of a map at or below the property are dropped and masked (decided, Andreas, 2026-12-24). Credential properties are found by applying the `configSchema` to the `config`, whether or not it is valid, through `properties`, `patternProperties`, `additionalProperties`, `prefixItems`, `items`, `$ref`, `$dynamicRef`, every branch of `allOf`, `anyOf` and `oneOf`, both `then` and `else`, and every schema of `dependentSchemas`, whether or not its property is present; nothing below a marked property is searched.

### Definition references

| Form | Meaning |
| --- | --- |
| `name@1` | highest version with major 1 |
| `name@1.2.3` | exactly this version |
| `name` | the definition name, any version (only in `Exemption.ref`, `forbid.definitions`, `place[].ref`, and `policyContainers` and the keys of `logging.policies` of a gateway) |

Versions have no leading zeros; any other form is `SCHEMA`, except a `<group-path>:` prefix, which is `REF_CROSS_GROUP`. Allowed forms per field: `name@1` or `name@1.2.3` in entries, `Policy.spec.ref`, `replacement` and `oneOf`; `name` in `Exemption.ref` and, in a `Gateway` and a `GatewayOverride`, in `policyContainers` and as a key of `logging.policies` (spec 011); `name` or `name@1` in `forbid.definitions` and `place[].ref`. A form the field does not allow is `REF_FORM`.

A reference finds the `PolicyDefinition` resources of its name, also those the load stage leaves out whose identity can be read; a reference whose highest matching version is one of those gets no finding, and the checks that depend on the definition are skipped. One whose `metadata.version` is a string but not a version, whether the schema reports it (`SCHEMA`) or the load stage leaves it out, counts for its name, and a reference with a version that no other definition of that name matches gets no finding.

## Validation rules

Every finding has a stable code, a severity, the file, line and column, and a message. All rules run; validation does not stop at the first error.

**The registry of codes.** `internal/finding` holds every code with its severity and one sentence that says what it means. The documentation site shows them on its page Findings (spec 012). A finding takes its severity from its code, the one that the code tables state. One code has a lower severity under a condition that the registry names: `PUSH_SIGNATURE_INVALID` is a warning if `trust.verify.bundle.mode` is `warn` (spec 007). A test compares the registry with the code tables of the specs (decided, Andreas, 2026-12-28).

### Findings

**Position.**

- A finding points to the value of the field it is about; for `plan: platinum` that is the position of `platinum`. It points to the key when the key itself is the problem: an unknown or misnamed key, and a key that an override adds.
- For a missing field it points to the key of the entry that lacks it, such as `spec`, an API, a client or the first key of a list item; a missing top-level field points to the start of the document. Where another field makes it required, it points to that field, to its key if its value is a map: `suspended` for `reason`, `mode` for `replacement`, `ref` for `mode`, `type` for the fields of a `secretStore` or an `implementation`, `check` or `builtin` for the `message` of a rule, `wsdlVersion` for `wsdl`, the class key under `verify` for its signers. A property missing in a `rateLimit` or in a value of `overrides` is placed as Plans and contracts state (Required properties).
- Where a rule is about two fields that are both present, the finding points to one of them, to its value or, if the value is a map, to its key: `upstreamTls` for `API_UPSTREAM_TLS` and `tls` for `ENV_SERVICE_TLS`, but for the content of `ca` the value of `ca`; `replacement` for `EXEMPTION_REPLACEMENT`; the later one of `ref`, `policy`, `category`, `oneOf`, `config`, `id`, `directions` and `phase` for `POLICY_ENTRY_FORM`; the later one of `publicKey` and `keyless`, or of `subject` and `subjectRegexp`, for `TRUST_SIGNER_INVALID`; for `DEF_SERVICE_IMAGE_CONFLICT`, `local.image` if it differs, else `local.digest`, or `service` if only one definition has `local`.
- `LOAD_YAML` points to the second occurrence of a duplicate key, to a non-scalar key, to the node that carries an anchor, alias, merge key or explicit tag, and for a syntax error to the position the parser reports.
- A finding about a file as a whole points to line 1, column 1; `FILE_UNUSED` names the data file.
- `GROUP_MISSING`, `SOURCE_GROUP` and `LOAD_DUPLICATE` point to the value that states the identity: `metadata.name` of a `Group` or a platform resource, `metadata.group` of a `GroupOverride`, `metadata.gateway` of a `GatewayOverride`, `api` of a `Contract`. `SOURCE_KIND` points to the value of `kind`.
- `GROUP_SEGMENT` and `GROUP_DEPTH` point to the value of `metadata.name` of the group, also for a `-f` input. `GROUP_SEGMENT` is reported for each group whose last segment breaks the rule, `GROUP_DEPTH` for each group with more than four segments whose parent does not have more than four; a group whose path lies below a segment that contains `--` or below a fifth segment gets neither, whether or not the group above is among the inputs. `PLAN_NO_DEFINITION` points to the key `plans`.
- `file` is the path of the file as the options state it, with `/`: the path of the input, followed by the path below it for a file found in a directory. A leading `./`, `.` segments and doubled `/` are removed. A `-f` input is written as given, cleaned in the same way, so `-f ./drafts//billing.yaml` is written `drafts/billing.yaml`; standard input is written `<stdin>`. `-f` values that are written the same name one input, read once, at the place of the first (decided, Andreas, 2026-12-25).
- Lines and columns start at 1; columns count characters. In a file or input with several documents, lines count from its start.

**Follow-up findings.**

- `LOAD_YAML` leaves the file out. `SCHEMA` on `apiVersion` or `kind`, `SOURCE_KIND` and `SOURCE_GROUP` leave the document out, and `LOAD_DUPLICATE` leaves out every occurrence but the first in sort order (file, line, column). `LOAD_DUPLICATE` compares only the documents that nothing else leaves out, so that a stray copy with a wrong `apiVersion` or in the wrong source cannot push out the real resource. A document left out keeps its identity as a reference target if its `kind` and identity fields can be read: references to it, and checks that depend on it such as `GROUP_MISSING` of its subgroups, produce no findings.
- A file left out by `LOAD_YAML` states no identity. Findings that report its resources as missing, such as `REF_NOT_FOUND` and `GROUP_MISSING`, are reported as well and disappear with the `LOAD_YAML`.
- A resource whose identity fields cannot be read, because a `SCHEMA` finding reports one of them as missing or not a string (its `metadata.name`, the `metadata.version` of a `PolicyDefinition`, the `metadata.group` or `metadata.environment` of a `GroupOverride`, the `client` or `api` of a `Contract`, for a `GatewayOverride` as spec 011 states), states no identity either: it is not checked by the rules or merged, and findings that report it as missing are reported as well and disappear with the `SCHEMA` finding. The checks of the load stage still apply: `LOAD_NAME`, and `GROUP_MISSING` for a `GroupOverride` whose `metadata.group` can be read; their findings belong to its file (see Scope). `SOURCE_GROUP` is decided on the group path alone: the `metadata.name` of a `Group`, the `metadata.group` of a `GroupOverride`, and the group of a `Contract`'s `api` in the form `<group-path>:<name>`; a document it leaves out, like one that `SOURCE_KIND` or `LOAD_DUPLICATE` leaves out, is not checked against the schema of its kind. `LOAD_NAME` still applies to every document whose `kind` is known, also one that `SCHEMA` on `apiVersion`, `SOURCE_KIND`, `SOURCE_GROUP` or `LOAD_DUPLICATE` leaves out, so a copy that `LOAD_DUPLICATE` leaves out repeats the `LOAD_NAME` findings of the first (decided, Andreas, 2026-12-24).
- `LOAD_NAME` leaves the resource in.
- A part of a resource with a `SCHEMA` finding is not checked by the rules: the client, API, plan, route, policy entry, signer or named entry that contains it, or else the field or list item the finding is about, which for a missing field is that field and not the one the finding points to. Its name still counts as a reference target. A route is an item of an API's `routes`; an item of an exemption's `scope.routes` is a field of the exemption, so a `SCHEMA` finding in it leaves out the whole exemption (decided, Andreas, 2026-12-24). A named entry is an entry of `policies`, `policyBindings`, `exemptions`, `rulesets`, a ruleset's `rules`, a gateway's `bundles` or an environment's `services`, or the `spec` of a platform `Policy`, `PolicyBinding`, `Exemption` or `Ruleset`. In a `GroupOverride` such a part is not merged, so `group.yaml` keeps its own, and not checked for `OVERRIDE_STRUCTURE`; inside a list item of the override, which replaces the item of `group.yaml` as a whole, it is only left out of the checks. A list item that is such a part itself, in the override or in `group.yaml`, is missing from the merged list; the item of `group.yaml` does not take the place of the one in the override, because the two may differ and the ids of policy entries depend on the whole list (decided, Andreas, 2026-12-26). The same part of the merged result is not checked in that environment; a part not checked in `group.yaml` is not checked in any environment.
- Where a code names the problem more precisely, `REF_NOT_FOUND` is not reported: `CONTRACT_PLAN`, `CONTRACT_ENVIRONMENT`, `API_ENVIRONMENT`, `OVERRIDE_ENVIRONMENT`, and `EXEMPTION_WILDCARD` for a `scope.api` with `*`, which gets no `REF_FORM` either. A check that depends on a reference that failed is skipped, for example `CONTRACT_PLAN` when the contract's API does not exist.
- A reference gets at most one finding of `REF_CROSS_GROUP`, `REF_FORM`, `REF_NOT_FOUND` and `REF_VERSION`, the first that applies in this order; a reference with `REF_CROSS_GROUP` or `REF_FORM` is not looked up.
- A part that a code other than `SCHEMA` reports, such as an entry with `POLICY_ENTRY_FORM`, still has its references checked. An entry with `POLICY_ENTRY_FORM` is not checked by the other rules on entries, except `POLICY_PHASE_OUTSIDE_BINDING` if it has no `category` (see Policy entries).

**Findings that involve two resources.** `API_HOST_DUPLICATE`, `CLIENT_ID_DUPLICATE`, `DEF_SERVICE_IMAGE_CONFLICT` and `LOAD_DUPLICATE` compare every occurrence with the first one in sort order (file, line, column) and report one finding per occurrence that conflicts with it. An occurrence is at the value such a finding points to (`clientId`, or the client's key if `clientId` is defaulted, and `host`), in an environment at the merged value. Such a finding belongs to both resources and points to the one in scope; if both are, to the later one, except that a finding that occurs only after merging points to the first one if only that one comes from an override file. It names the other one: `LOAD_DUPLICATE` by its position, the others by reference, so that a merged position does not change the message. `GATEWAY_REPOSITORY_DUPLICATE` (spec 011) follows the same rules, but compares each gateway with every earlier one and not only with the first (decided, Andreas, 2026-12-26). In an environment the first occurrence can be another resource, for example when the first API does not exist there; the finding that names it is another finding and is reported as well, with the suffix.

### Loading and schema

| Code | Severity | Rule |
| --- | --- | --- |
| `LOAD_YAML` | error | a resource file is not valid YAML, has a duplicate or a non-scalar map key, uses anchors, aliases, merge keys or explicit tags, or, if an input or `-f` names it, holds no document other than empty ones; also a file ending in `.yaml` or `.yml` below a directory that is not valid YAML, unless it is used as a data file |
| `LOAD_NAME` | error | `metadata.name` (each path segment for a `Group`), `metadata.group` (each path segment), `metadata.environment`, `metadata.gateway`, `metadata.bundle`, or a key of `clients`, `apis`, `plans`, `policies`, `policyBindings`, `exemptions`, `rulesets`, of a ruleset's `rules` or of a gateway's `bundles` does not match the name pattern or is longer than 63 characters; the `metadata.name` of an `Environment` that ends like an immutable tag; keys are checked where they are defined, in a `Group`, a `Ruleset` and a `Gateway`. A `GroupOverride` gets no `LOAD_NAME` for them: a key the `Group` lacks is `OVERRIDE_STRUCTURE`, one it has is reported in the `Group`, and `policyBindings`, `exemptions` and `rulesets` are `SCHEMA` in an override |
| `LOAD_DUPLICATE` | error | two resources among the inputs have the same identity; one finding per occurrence after the first |
| `SOURCE_KIND` | error | a platform resource read from a source |
| `SOURCE_GROUP` | error | a `Group`, `GroupOverride` or `Contract` read from a bound source that belongs neither to the group of the source nor to a group below it |
| `SCHEMA` | error | resource violates the JSON Schema of its kind, or holds a value that cannot be represented in JSON or reserved text; one finding per innermost error, per missing required field and per unknown field, except that a field not allowed where it stands, and a value that fails several constraints of its own type and form, are one finding each (see Common envelope) |

### Overrides

| Code | Severity | Rule |
| --- | --- | --- |
| `OVERRIDE_ENVIRONMENT` | error | `group.<env>.yaml` or a `GatewayOverride` names an environment that does not exist |
| `OVERRIDE_STRUCTURE` | error | override adds a key that does not exist in `group.yaml` outside a list item (except `credential`, `credential.path` and `credential.version` of a client and `upstreamTls.clientCertificate.version` of an API), changes the length of a list or the kind of a value outside a list item, or changes a route's `drop`, an API's `environments` or a field of its `lifecycle` |

All later rules run once on `group.yaml` and once per environment on the merged result. Exceptions: the rules on definitions, on trust and on the services of an environment, the rules of spec 008 on `lifecycle`, `GROUP_MISSING`, `GROUP_SEGMENT`, `GROUP_DEPTH` and `FILE_UNUSED` run once, and the checks that depend on an environment's secret store (in `CLIENT_CREDENTIAL_VERSION` and `API_UPSTREAM_TLS`) and the checks of the effective rate limit (in `CONTRACT_OVERRIDE`) and of the limits against the adapter (in `PLAN_RATE_LIMIT` and `CONTRACT_OVERRIDE`) run only per environment.

In an environment that is not in its `environments`, an API is left out together with its contracts: no rule checks it there, and `API_HOST_DUPLICATE` compares it only on `group.yaml`; whether a reference to it exists is still decided on `group.yaml`. If a `SCHEMA` finding leaves the API out of `group.yaml`, its `environments` are unknown, so its contracts stay in every environment and the checks that depend on the API are skipped. Whether a reference target exists is decided on `group.yaml` for every reference, since an override can neither add nor remove clients, APIs, plans or named policies, and platform resources are the same in every environment.

A finding of an environment occurs only after merging if the rules on `group.yaml` do not report the same finding, compared before it is moved. Such a finding points to the value that causes it: in the override file if the value came from there; otherwise to the override value of the same resource that takes part, such as an `upstream` changed to `http`, the first of them in sort order if several do (a merged map keeps the position of the map in `group.yaml`, so for `API_UPSTREAM_TLS` the value that takes part is `upstream`); if no override value takes part, as for a `credential.version` with a `file` store, to the value in `group.yaml`. Messages name no environment; the suffix does.

A finding that occurs on `group.yaml` is reported once. A finding that occurs in one or more environments but not on `group.yaml` is reported once, with ` (in <env>, <env>)` appended to its message: the environments in which it occurs among those checked, sorted by name, also when these are all of them; a name is written as it is, also one that `LOAD_NAME` reports. The suffixes of spec 002 (Reporting), for the route chains and `from <date>`, come before it in this order. Two findings are the same when code, file, line, column and message are equal without the suffixes for the route chains and the environments; the date counts (decided, Andreas, 2026-12-26). `OVERRIDE_ENVIRONMENT` and `OVERRIDE_STRUCTURE` belong to one override and get no suffix.

### References

| Code | Severity | Rule |
| --- | --- | --- |
| `REF_NOT_FOUND` | error | referenced client, API, environment, policy, binding, definition, group, gateway or bundle does not exist, where no more precise code applies (see Follow-up findings) |
| `REF_CROSS_GROUP` | error | a definition reference, the `policy` of an entry or the `binding` of an exemption has the form `<group-path>:<name>`, which is allowed only in `Contract.spec.client`, `Contract.spec.api`, `Exemption.spec.scope.api` and `Exemption.spec.scope.client` |
| `REF_VERSION` | error | a definition of that name exists, but no version matches `name@major` or `name@x.y.z`; without any version of that name the finding is `REF_NOT_FOUND` |
| `REF_FORM` | error | a definition reference in a form the field does not allow (see Definition references); `Contract.spec.client`, `Contract.spec.api`, or `scope.api` of a platform `Exemption` not in the form `<group-path>:<name>`; or `scope.api` of a group `Exemption` that holds `:` but is not in that form; such a field gets no `SOURCE_GROUP`, `REF_NOT_FOUND` or `REF_VERSION` |
| `SCOPE_UNCHECKED` | info | with `--context platform`, a reference into a group that is not loaded, and each client and API `host` in scope, which are not compared with the groups outside the context (see Scope and context) |

The references this spec looks up:

- `client` and `api` of a `Contract`. A group that is not among the inputs is `REF_NOT_FOUND` (with `--context platform`, `SCOPE_UNCHECKED`), and so is a client or API that a group among the inputs does not have; that one stays `REF_NOT_FOUND` with `--context platform` as well, because no override can add one (decided, Andreas, 2026-12-25).
- In every policy entry, `ref`, the items of `oneOf` and `policy`; in a binding, the items of `forbid.definitions` and `place[].ref`. A named policy is looked up as Policy entries state.
- In an exemption with `ref`: `ref`; `binding`, which names a binding of the exemption's level, a platform `PolicyBinding` for a platform exemption and an entry of `policyBindings` of its own group for a group exemption; `scope.api`; and `replacement`. In a group exemption, `scope.api` is `<name>` for an API of the group itself or `<group-path>:<name>`; a group path outside the group's subtree is left to `EXEMPTION_SCOPE` (spec 002) and not looked up here, and neither is a `scope.api` with `*` (`EXEMPTION_WILDCARD`). An exemption without `ref` gets no reference check here (spec 008).
- `environments` of a binding, of an exemption with `ref` and of a ruleset. An environment exists if an `Environment` of that name is among the inputs, also one that the load stage leaves out whose name can be read. Each item that names an environment that does not exist is one finding, also a name listed twice.
- In a `Gateway`, the items of `apis.groups` and of `groups` and `except` of a bundle, which name groups; in a `Gateway` and a `GatewayOverride`, the items of `policyContainers` and the keys of `logging.policies`; in a `GatewayOverride`, `metadata.gateway`, `metadata.environment` and `metadata.bundle`. Spec 011 states the details (decided, Andreas, 2026-12-26).

An API's `environments` get `API_ENVIRONMENT`, a contract's `environments` `CONTRACT_ENVIRONMENT` and its `plan` `CONTRACT_PLAN`, also for a value that holds `:`, because environments and plans belong to no other group. Not looked up here: `rule` and `scope.client` (spec 008), `lifecycle.successor` (spec 008), `drop` (spec 002) and the signers of `verify` (`TRUST_SIGNER_UNKNOWN`). A `policy` or `binding` that holds `:` but is not in the form `<group-path>:<name>` is looked up as written.

### Groups, clients and APIs

| Code | Severity | Rule |
| --- | --- | --- |
| `GROUP_OWNER` | error | `owner` is not a single e-mail address without display name (see Groups and references), or missing on a top-level group, at the key `spec` |
| `GROUP_MISSING` | error | a `Group` with more than one segment whose group directly above has no `Group` among the inputs, or a `GroupOverride` whose group has none |
| `GROUP_SEGMENT` | error | a path segment contains `--` |
| `GROUP_DEPTH` | error | a group path has more than four segments |
| `CLIENT_ID_DUPLICATE` | error | the same effective `clientId` in two clients, across all groups |
| `CLIENT_CREDENTIAL_VERSION` | error | `credential.version` is an integer below 1 (another type is `SCHEMA`), or is 1 or more and set for an environment whose `secretStore.type` is not `vault` |
| `API_HOST_DUPLICATE` | error | the same `host` in two APIs, across all groups: on `group.yaml` whatever their `environments`, in an environment among the APIs that exist in it |
| `API_ROUTE_DUPLICATE` | error | two routes of one API with the same `path`, compared as written, and an overlapping method; a route without `methods` overlaps with every route of the same path; one finding per route that overlaps an earlier one, at its `path`, naming the first of them |
| `API_ENVIRONMENT` | error | `environments` of an API names an environment that does not exist; one finding per such item |
| `API_UPSTREAM_TLS` | error | `upstreamTls` with an `http` upstream, or `clientCertificate.version` below 1, or 1 or more with a secret store other than `vault`, or a file `ca` that is no file of CA certificates |

The content of `upstreamTls.ca` follows the rule of `GATEWAY_CA` (spec 011) with the same texts: one or more PEM blocks, each of type `CERTIFICATE`, without header lines and with one certificate that can be parsed; other text between the blocks is allowed. Whether a certificate has expired or belongs to a CA is not checked. A value with `FILE_LOCATION` or `POLICY_FILE_NOT_FOUND` gets no finding for the content (decided, Andreas, 2026-12-27).

A version check that depends on the secret store is skipped in an environment whose `secretStore.type` is unknown because of a `SCHEMA` finding.

### Policies and definitions

| Code | Severity | Rule |
| --- | --- | --- |
| `DEF_SCHEMA_INVALID` | error | `configSchema` is not a valid JSON Schema of draft 2020-12, refers outside itself, or uses an extension wrongly (see PolicyDefinition) |
| `DEF_WHEN` | error | `when` names a property that is missing or not boolean |
| `DEF_PHASE` | error | `defaultPhase` names a phase that does not exist for that direction, or a direction the definition does not list |
| `DEF_SERVICE_IMAGE_CONFLICT` | error | two definitions (any versions) use the same `service`, but one has `local` and the other not, or their `local.image` or `local.digest` differ; one finding per definition that differs from the first in sort order |
| `POLICY_ENTRY_FORM` | error | entry has none or more than one of `ref`, `policy`, `category`, or `config` or `id` without `ref`, or `category` without `oneOf` or with an empty `oneOf`, or `oneOf` without `category`, or `directions` or `phase` with `category`; an empty `oneOf` is reported like a missing one, at the `oneOf` |
| `POLICY_CONFIG` | error | `config` violates the definition's `configSchema`, ignoring `required` |
| `POLICY_DIRECTION` | error | `directions` not a subset of the definition's directions, or, for a `policy` entry, of the named policy's directions (spec 002) |
| `POLICY_PHASE_OUTSIDE_BINDING` | error | `phase` or `place` set outside a platform `PolicyBinding`; a `phase` next to `category` is only `POLICY_ENTRY_FORM`, also outside a platform `PolicyBinding` |
| `POLICY_CREDENTIAL_LITERAL` | error | a property marked `x-type: credential` holds anything other than `{ credential: <path> }` |
| `POLICY_FILE_NOT_FOUND` | error | a property marked `x-type: file`, `openapi`, `wsdl` or `upstreamTls.ca` of an API, `openapi` of a rule, `agent.ca` of a gateway, or `tls.ca` of a service names no existing regular file, see Files |
| `FILE_LOCATION` | error | a field names a file with a value that starts with `/`, contains `://` or holds a backslash, through a name with a control character or a backslash, or one that is not UTF-8, outside the input of its resource or in a nested input that owns the file, or through a symbolic link or a segment starting with `.`, see Files |
| `FILE_UNUSED` | warning | a data file ending in `.yaml` or `.yml` below a directory that an input names and that no resource refers to, directly or through a document that refers to it |
| `POLICY_DUPLICATE_IN_CHAIN` | warning | the same definition name appears in two `ref` entries without `id` in one list of an API, a route or `PolicyBinding.require`, or two entries in one list share an `id`; one finding per later occurrence |

### Plans and contracts

| Code | Severity | Rule |
| --- | --- | --- |
| `PLAN_RATE_LIMIT` | error | `plans.<name>.rateLimit` violates the `configSchema` of the `gwr-rate-limit` definition with the highest version, including `required`, or what its adapter accepts (see Limits and the adapter) |
| `PLAN_NO_DEFINITION` | error | an API has plans but no `gwr-rate-limit` definition exists; once per API, at `plans` |
| `CONTRACT_PLAN` | error | plan does not exist in that API |
| `CONTRACT_ENVIRONMENT` | error | an environment that does not exist |
| `CONTRACT_API_ENVIRONMENT` | error | the contract lists an environment in which the API does not exist; without a list, it applies wherever the API exists |
| `CONTRACT_SUSPENDED_REASON` | error | `suspended: true` without `reason` |
| `CONTRACT_OVERRIDE` | error | an `overrides` key is not declared under `properties` of the `configSchema` of the `gwr-rate-limit` definition with the highest version, its value violates the schema of that property, or the effective rate limit violates the whole `configSchema` (see Effective rate limit) or what the adapter of the definition accepts (see Limits and the adapter) |
| `CONTRACT_EXPIRED` | warning | `expires` lies before the validation date; the contract grants no access |
| `CONTRACT_EXPIRING` | warning | `expires` is the validation date or one of the 30 days after it |

`POLICY_CONFIG`, `PLAN_RATE_LIMIT` and `CONTRACT_OVERRIDE` are counted like `SCHEMA`, with the same exceptions: one finding per innermost error, per missing required property and per unknown property, at that node of the `config`, `rateLimit` or `overrides`; a value that fails an `anyOf`, `oneOf` or `contains` is one finding at the value for all three, as for `POLICY_CONFIG` (see Policy entries, Config). `DEF_SCHEMA_INVALID` is counted like `SCHEMA` too, at the node inside `configSchema`, which is checked as a document against the metaschema of draft 2020-12 together with the extensions: one finding per node, however many parts of the metaschema it fails; a `type` that is neither a type name nor a list of distinct type names is one finding at each item at fault if it is a list, also an item that repeats an earlier one, otherwise at the value.

**The `gwr-rate-limit` definition.** `PLAN_RATE_LIMIT` and `CONTRACT_OVERRIDE` use the definition of that name with the highest version, found as a reference that matches every version would find it (see Definition references): if the load stage leaves out the highest valid version, both checks are skipped. A definition whose `metadata.version` is a string but not a version (see Definition references) counts only when no definition of the name has a valid version; both checks are then skipped, and there is no `PLAN_NO_DEFINITION` either, because a definition exists (decided, Andreas, 2026-12-24). One whose `metadata.version` is missing or not a string states no identity (see Follow-up findings), so with only such definitions `PLAN_NO_DEFINITION` is reported as well.

**Plans.** A `rateLimit` is checked including `required` and `dependentRequired`, so a branch of an `anyOf` or `oneOf` that fails only because of them fails: with `anyOf: [{ required: [requests] }, { required: [bytes] }]` in the `configSchema`, `rateLimit: { per: 1s }` is one `PLAN_RATE_LIMIT`, at the value of `rateLimit`, while the same value as the `config` of a policy entry is no finding (decided, Andreas, 2026-12-24). In an environment, the values of a `PLAN_RATE_LIMIT` finding that take part (see Overrides) are those of a `POLICY_CONFIG` finding without the `ref`, which a plan does not have: the value at fault with the maps and lists around it up to `rateLimit`, and the values below it; a value elsewhere in the `rateLimit` that a condition such as `if` depends on is not one of them. `CONTRACT_OVERRIDE` never moves, because a contract has no override file (decided, Andreas, 2026-12-24).

**Effective rate limit.** The plan's `rateLimit`, each key of the `overrides` in place of the plan's value of this key, and the defaults of the `configSchema` give the effective rate limit of a contract (spec 002, Contracts per API). It is checked against the whole `configSchema` as a `rateLimit` is, once per environment in which the contract applies, also if the contract is suspended or has expired. What neither the plan nor a key shows on its own, such as `overrides: { per: 1h }` where the `configSchema` requires `burst` for hours, is `CONTRACT_OVERRIDE` at the key `overrides`, one finding per violation; in a contract without `overrides`, where only a default can cause it, it is at the value of `plan`. The message names the plan and the field by a path that starts with `rateLimit`, names nothing at or below a credential, and always ends with the environments. The check is skipped if the `rateLimit` of the plan has a `PLAN_RATE_LIMIT` in the environment or the contract has another `CONTRACT_OVERRIDE`, if the `GroupOverride` of the API's group is left out because of an error, and with a `DEF_MERGE` in the `configSchema` of `gwr-rate-limit`, because the plan or the defaults are not known then (decided, Andreas, 2026-12-26).

**Limits and the adapter.** The limits must also satisfy the schema of the adapter of the `gwr-rate-limit` definition with the highest version, as a merged configuration must (`RESOLVE_CONFIG`, spec 002). This is checked per environment. Every plan is checked with the defaults of the `configSchema`, whether or not a contract uses it, unless its `rateLimit` has another `PLAN_RATE_LIMIT`. A violation is `PLAN_RATE_LIMIT` at the value in `group.yaml` or in the override that sets it, or at the key `rateLimit` if a default brings the value in. The effective rate limit of every contract that passes the check above is checked as well, unless the plan has a finding; a violation is `CONTRACT_OVERRIDE` at the value in `overrides`. Both checks are skipped if the adapter has no schema, with `DEF_ADAPTER_UNKNOWN`, `DEF_ADAPTER_SCHEMA` or `DEF_MERGE` at the definition, and in an environment for which the `GroupOverride` of the API's group is left out because of an error. The message ends with the adapter and the environments. `explain` lists these findings like every other one with these codes (decided, Andreas, 2026-12-27).

**Required properties.** A property missing in a `rateLimit` or in a value of `overrides` is reported at the key of the map that lacks it. If the `required` stands directly in a `then` and the `if` beside it tests one field of that map and no other, and that field only by `const`, `enum` or presence (`required`), the finding points to that field, to its key if its value is a map; a property that `dependentRequired` requires is reported at the field that requires it. If the tested field is absent, if an `else` requires the property, if the `if` tests another field as well or the field by another keyword, and if the `required` stands in a nested map, an `allOf` or a `$ref` inside the `then`, the finding points to the key of the map (decided, Andreas, 2026-12-24). Annotations such as `title` or `default` test nothing, a `true` schema of the field tests nothing more than its presence, and `type` in the `if` changes nothing, because a missing property is only reported for a map; any other keyword of the `if` that tests the map, such as `minProperties`, counts as testing another field (decided, Andreas, 2026-12-24). A missing property is one finding: if the map requires it anyway, the finding at the key of the map stays, and one that a `then` or `dependentRequired` adds for the same property is not reported (decided, Andreas, 2026-12-24); if two conditions require it at different fields, it is reported at the key of the map. In an environment, a finding at the tested field, or at the field that `dependentRequired` names, has that field as the value that takes part, with the values below it: with `if: { properties: { per: { const: 1h } }, required: [per] }, then: { required: [burst] }`, the finding for the missing `burst` points to `per: 1h` in `group.prod.yaml` if that file sets it; a finding at the key of the map moves as Plans state (decided, Andreas, 2026-12-24).

**Credentials.** A property of the `configSchema` marked `x-type: credential` is treated in a `rateLimit` and in `overrides` as in the `config` of a policy entry: a value other than `{ credential: <path> }` is `POLICY_CREDENTIAL_LITERAL`, at the value; it uses the definition that `PLAN_RATE_LIMIT` and `CONTRACT_OVERRIDE` use and is skipped wherever they are skipped because of that definition (see The `gwr-rate-limit` definition); errors at or below the property are dropped from `PLAN_RATE_LIMIT` and `CONTRACT_OVERRIDE` as in a config, so a branch of an `anyOf` or `oneOf` that fails only there counts as matched, while one that fails because of `required` or `dependentRequired` still fails (see Plans), and two equal items of a list of credentials are not reported; and the value is masked (see Messages and secrets). In `overrides`, the marks are found by applying the whole `configSchema` to the `overrides` map, as for a `config`, but only a declared key gets `POLICY_CREDENTIAL_LITERAL`: an undeclared key is only `CONTRACT_OVERRIDE`, also if `additionalProperties` marks it (decided, Andreas, 2026-12-24). If the `configSchema` itself is marked, every key is below the credential: no error of a declared key is reported, and no key gets `POLICY_CREDENTIAL_LITERAL`. The standard `gwr-rate-limit` has no such property, and a platform must not write its own definition of that name, because the prefix `gwr-` is reserved (spec 002, "Reserved names"). This treatment therefore only covers a changed copy of `gwr-rate-limit`, which gwr cannot detect, because it compares names only. The treatment is about validation and masking only: it gives a credential in a plan or a contract no meaning for rendering (decided, Andreas, 2026-12-24).

### Exemptions

| Code | Severity | Rule |
| --- | --- | --- |
| `EXEMPTION_EXPIRES_MISSING` | error | `expires` missing |
| `EXEMPTION_TOO_LONG` | error | `expires` more than 180 days after the validation date |
| `EXEMPTION_WILDCARD` | error | `*` in `scope.api`, `scope.client` or a route path |
| `EXEMPTION_REPLACEMENT` | error | `mode: replace` without `replacement`, or `replacement` with another mode |
| `EXEMPTION_EXPIRED` | warning | `expires` lies before the validation date; the exemption no longer applies |
| `EXEMPTION_EXPIRING` | warning | `expires` is the validation date or one of the 30 days after it |

An exemption without `ref`, which has `rule` (spec 008), gets only `EXEMPTION_EXPIRES_MISSING`, `EXEMPTION_TOO_LONG`, `EXEMPTION_EXPIRED`, `EXEMPTION_EXPIRING` and `EXEMPTION_WILDCARD` here, and no reference check; spec 008 checks its `scope`. Whether exactly one of `ref` and `rule` is set is checked by spec 008 (`EXEMPTION_FORM`).

Of the rules on policy entries, only `POLICY_CREDENTIAL_LITERAL` checks the `replacement` of an exemption without `ref`, also one with neither `ref` nor `rule`, so that a literal secret there is reported before spec 008 forbids the field. The `ref` of that replacement is resolved as in an exemption with `ref`, but gets no finding of its own; nothing is checked if it would get a `REF_*` finding or ends in an unknown target (decided, Andreas, 2026-12-24).

`EXEMPTION_WILDCARD` is one finding per value of `scope.api`, `scope.client` or `scope.routes[].path` that holds `*`, at the value, also when the API declares a route with that path; the `methods` of a scope route are not checked for it. `EXEMPTION_REPLACEMENT` counts a `replacement` by its key, whatever its value, also one that `SCHEMA` reports: `mode: skip` next to `replacement: 5` gives both findings, at the `5` (decided, Andreas, 2026-12-24).

### Expiry and validation date

Expiry is always a warning. Without `--strict`, time passing must never turn a passing repository into a failing one; an expired contract is left out of resolution and rendering, an expired exemption exempts nothing, and the gateway switches both off at their expiry instant by itself (spec 002), but `gwr validate` still checks them with every rule (decided, Andreas, 2026-12-24). Resolution still reads an expired exemption for the entries that an expired `allow` permitted, for `drop` and for the ids of replacements (spec 002; decided, Andreas, 2026-12-26). `EXEMPTION_TOO_LONG` can only become true when an exemption is written or changed, never by time passing.

The validation date is today in UTC, or the value of `--now` (`YYYY-MM-DD`) for reproducible runs. `gwr render` takes the same option as its reference date (spec 002).

### Trust

Rules for `Environment.spec.trust`, defined in spec 007:

| Code | Severity | Rule |
| --- | --- | --- |
| `TRUST_SIGNER_INVALID` | error | `publicKey` is not one PEM block of type `PUBLIC KEY` holding an ECDSA P-256 or P-384 key or an RSA key of at least 2048 bits; both or neither of `publicKey` and `keyless`; both or neither of `subject` and `subjectRegexp`; a regexp that does not compile or does not start with `^` and end with an unescaped `$`; or a signer name used twice in one environment, at the later `name` |
| `TRUST_SIGNER_UNKNOWN` | error | `verify.<class>.signers` names a signer not in `signers`; checked in every class, also with `mode: off` |
| `TRUST_SIGNERS_MISSING` | error | `mode` is `enforce` or `warn`, also by default, but `signers` is missing or empty |
| `TRUST_ROOT_MISSING` | error | `keyless.trustedRoot` names no existing regular file (see Files), or the file is not a Sigstore trusted root (a JSON object whose `mediaType` starts with `application/vnd.dev.sigstore.trustedroot` and that has a non-empty `certificateAuthorities` list); a value with `FILE_LOCATION` gets only that finding |
| `TRUST_SIGNER_UNUSED` | warning | a signer no class refers to, whatever the class's `mode` |
| `TRUST_CLASS_UNVERIFIED` | warning | a class with `mode` `enforce` or `warn`, also by default, that nothing in this release verifies; at the key of the class |

An environment without `trust` produces no finding. The trusted-root check of `TRUST_ROOT_MISSING` looks at the structure of the file only; gwr has no Sigstore library (decided, Andreas, 2026-12-22). The file is read as strict JSON: duplicate keys anywhere, a byte-order mark, a value after the object, YAML instead of JSON, a `mediaType` that is not a string or lacks the prefix in that letter case, and a `certificateAuthorities` that is not a non-empty list are `TRUST_ROOT_MISSING`; the items of the list are not checked (decided, Andreas, 2026-12-24).

**Signers.** `publicKey` is one PEM block whose type is `PUBLIC KEY`, byte for byte, with nothing but spaces, tabs and line breaks before and after it and no header lines. An RSA key has an odd modulus of at least 2048 bits, counted as the bit length of the modulus, and an odd exponent from 3 to 2³¹−1, the keys Go's `crypto/rsa` verifies with. An Ed25519 key is invalid, although Sigstore allows the type: cosign 3.1.7 cannot verify the signatures it writes with one (tested, spec 007; decided, Andreas, 2026-12-27). `subjectRegexp` is a Go regular expression (RE2, spec 007). Besides starting with `^` and ending with an unescaped `$`, the parsed expression must be anchored: every alternative at its top level starts at the beginning of the text and ends at its end, so `^a|b$`, `^\Qa$` and `^(?m)a$` are invalid and `^a$|^b$` is valid. An empty `subject` is invalid, at its value. Each clause that fails is one finding, at its own position, also next to the finding for both key forms. Each later use of a signer name is one finding at its `name`, naming the first use, whatever other findings the signers have. A signer that a `SCHEMA` finding leaves out takes part in none of these; a signer whose `name` cannot be read is no target for `TRUST_SIGNER_UNKNOWN` (decided, Andreas, 2026-12-24).

**Classes.** `TRUST_SIGNER_UNKNOWN` is one finding per item, at the item, also a name listed twice. `TRUST_SIGNER_UNUSED` points to the value of the signer's `name`. A check that would read a value that a `SCHEMA` finding leaves out is skipped, so that one mistake gives one finding: `TRUST_SIGNERS_MISSING` when the class's `mode` or `signers` is unknown, `TRUST_SIGNER_UNKNOWN` when `trust.signers` is unknown, and `TRUST_SIGNER_UNUSED` when `trust.verify`, a class, its `signers` or one of their items is not of its type. The names in a class that a `SCHEMA` finding leaves out, such as one under a misspelt class key, still count as uses, but get no `TRUST_SIGNER_UNKNOWN`. So does every string that is an item of a list below an unknown key of `trust` or of a class, such as `verfy` or `signer`. Otherwise a misspelt key counts as missing, as everywhere: `signer` in a class whose mode is `enforce` also gives `TRUST_SIGNERS_MISSING` (decided, Andreas, 2026-12-24).

**Classes without a reader.** A class takes effect once a component of Gatewright reads it (spec 007, Who reads a class). Until then `gwr validate` warns: a class whose `mode` is `enforce` or `warn`, also by default, gets `TRUST_CLASS_UNVERIFIED` if this release of `gwr` knows no reader for it. The finding is a warning and points to the key of the class. In the MVP every class except `bundle` gets it. A class with `mode: off` gets none, and the check is skipped when the class or its `mode` is unknown. The finding stands next to the other findings of the class. There is no class `release`, because nothing that verifies a release artifact reads an `Environment`; `verify.release` is `SCHEMA` like any unknown key (decided, Andreas, 2026-12-27; the name of the code is a proposal). From V1 on, a keyless signer under `verify.status` gets a finding as well (spec 007).

### Services of an environment

Rules for `Environment.spec.services`, defined in spec 019:

| Code | Severity | Rule |
| --- | --- | --- |
| `ENV_SERVICE_TLS` | error | `tls` with an `http` URL, or `clientCertificate.version` below 1, or 1 or more with a secret store other than `vault`, or a file `ca` that is no file of CA certificates |
| `ENV_SERVICE_UNUSED` | warning | an entry whose key is the `service` of no definition without `local`, at the key |

The checks of `tls` are those of `API_UPSTREAM_TLS`, with the secret store of the same environment. A definition counts whether or not an API uses it. `ENV_SERVICE_UNUSED` is not reported while the load stage leaves out a definition whose identity can be read, or a `SCHEMA` finding leaves the `service` or `local` of one unknown.

## Messages and secrets

- Messages name fields by path (`apis.invoices.plans.gold.rateLimit.requests`), never by value, except names, references, versions, dates and the `reason` of a binding or an exemption that the message names (spec 002, Reporting, Reasons).
- A value under a property marked `x-type: credential` never appears in a finding or in another message. The resolved model that `gwr explain` prints shows a reference `{ credential: <path> }` there as it is and any other value as `<credential>`, in text and in JSON (spec 002, Resolved model) (decided, Andreas, 2026-12-26). The keys of a map below such a property count as part of its value: a message names them `<key>`, in every path it names and where it quotes a key, also when the property is marked only by another version of the definition than the one the check uses. `LOAD_YAML` names the first of two equal keys by its position, not by the key, because the load stage cannot know which properties are marked. Which properties are marked is read from the files as written, so that masking holds also where a finding leaves a part out of the checks: from the `configSchema` of every definition of a name that a `ref` of the entry names, whatever its version, valid or not, and also if the load stage leaves it out; for a plan's `rateLimit` and a contract's `overrides`, from every `gwr-rate-limit` definition in the same way. The refs of an entry of a group are those at its place in `group.yaml` and in each override. The name of a ref is the part before `@`, without a `<group-path>:` prefix, also if the ref is malformed. In a file that `LOAD_YAML` leaves out, an alias of a scalar reads as that scalar, here and for the files a document names: in a ref, in `metadata.group` and `metadata.name`, in a config and in a value that names a file; an alias of a map or a list reads as empty, so that aliases cannot expand without bound (decided, Andreas, 2026-12-25). A reference into the value of a key that is not allowed is followed, a reference to an anchor declared twice leads to each declaration, a pattern that is not valid RE2 matches every key, a map or a list where a `configSchema` allows none, such as a list under `items` or for a name in `properties`, or a map under `type`, is read like the value of a key that is not allowed, and an `enum` or `examples` that is no list as one value, so that a property counts as marked rather too often than too rarely. A list that stands for a subschema says what each of its elements says, and a map that stands for a list of them, such as one under `allOf` or `prefixItems`, is one that always counts, also for the values of a config. An anchor inside a `default`, `const`, `enum` or `examples` is part of a value and counts only if nothing else declares its name; in the value of a key that is not allowed, where every map may be a subschema, each anchor counts (decided, Andreas, 2026-12-26). The `default`, `const` and items of `enum` and `examples` of a marked property in a `configSchema` count as credential values too, and so does what lies at or below a marked property inside such a value of another property. The mark may stand in another subschema than the value: every subschema that can apply to the same value counts, in any branch and also under `if` and `not`, where two keys of `patternProperties` always count as matching a common name, because gwr does not compare patterns with each other; and so does one that describes a value further down below a marked property, the names of its keys (`propertyNames`) or its content (`contentSchema`). There only the marks of the same `configSchema` count, not those of another version of the definition. A message quotes a `const` or an `enum` of a `configSchema` only if none of its values counts as a credential value, also at a property that is not marked, e.g. if a `$ref` leads to the same `enum` from both (decided, Andreas, 2026-12-26).
- Findings are sorted by file (byte by byte), line, column, code and message.
- gwr writes the message of every finding itself. The texts of the libraries it uses never appear in a finding, because they contain values. The findings of a document load are the one exception: their message is the loader's own and may hold the texts of its libraries, which quote the document but never a value of a resource (spec 010, The same check in the pipeline). Beyond these rules, message texts are fixed by the golden files of the tests, not by this spec.

## Command

```text
gwr validate --platform <path>... [--source [<group-path>=]<path>]... [-f <file> | -f -]...
             [--group <path>[,<path>]...]... [--env <env>[,<env>]...]... [--changed-files <file> | --changed-files -]
             [--context repository|platform]
             [--base <dir>] [--format text|json|junit] [--strict] [--now YYYY-MM-DD]
gwr schema export -o <dir>
gwr --version
```

- `--platform` and `--source` name the inputs, see Inputs. There is no positional argument and no default input.
- `--format` defaults to `text`.
- `-f` has the long form `--file` (decided, Andreas, 2026-12-25).
- `--strict` treats warnings as errors for the exit code; labels and counts stay the same.
- `--now` must be a date in the form `YYYY-MM-DD` that exists in the calendar.
- `--base <dir>` names a directory with the state before the change, for rules that compare (spec 008). It must be a readable directory; until spec 008 it has no other effect.
- `gwr schema export` writes one JSON Schema file per kind into the directory that `-o` names (long form `--output`), the option of `gwr render` and `gwr bundle` (decided, Andreas, 2027-01-01). These are the same schemas `validate` uses. The files are named by the kind in lower case (`group.json`, `groupoverride.json`, `contract.json`, `environment.json`, `policydefinition.json`, `policy.json`, `policybinding.json`, `exemption.json`, `labeldefinition.json`, `ruleset.json`, `gateway.json`, `gatewayoverride.json`) and refer to each other with relative `$ref`. Every field has a `description` for the people who write the resources: editors show it, and the reference pages of the documentation site are built from it (spec 012). Notes for developers stand in `$comment`. A date is checked with `format: date`; a validator gives the result of `validate` only with format assertion enabled, and without it checks the form `YYYY-MM-DD` but not the calendar. `<dir>` is created if it does not exist; files of these names are overwritten, other files stay. It also writes the schema of the configuration of every adapter with an `implementation.filter` to `<dir>/adapters/<filter>.json`, e.g. `adapters/envoy.filters.http.jwt_authn.json` (spec 003) (decided, Andreas, 2026-12-27). An argument, a missing or empty `-o` or a directory that cannot be written is exit code 2. Up to `v0.1.0-rc.1` the directory was an argument, so the message for an argument names `-o`.
- `gwr --version` prints one line and exits with code 0. A release prints its version, e.g. `gwr v0.1.0` or `gwr v0.1.0-rc.1`. Any other build prints `gwr (no release)` and the commit that it was built from, followed by `with changes` if the working tree had some. Without a known commit it prints only `gwr (no release)`. The option has no short form and belongs to `gwr` alone, not to its commands (spec 015).

### Scope and context

Not every run has to check every group and environment. Two sets are distinguished:

- **Scope:** the resources whose findings are reported. Default: all resources read.
- **Context:** the resources loaded to resolve references and to run rules across groups, i.e. everything the inputs name. By default it counts as the whole configuration; `--context platform` states that it holds only part of the groups.

| Option | Effect |
| --- | --- |
| `--group <path>[,<path>]` | adds all resources of each group and its subgroups to the scope, including the contracts for their APIs; comma-separated or repeated, a leading `/` is optional; a group is unknown if no `Group` of that name is loaded or piped with `-f`. A `Group` that the load stage leaves out but whose name can be read counts; a name that only a file left out by `LOAD_YAML` or a `Group` whose name cannot be read could state is unknown (decided, Andreas, 2026-12-25) |
| `--changed-files <file>`, `--changed-files -` | reads changed paths, one per line and relative to the working directory, from a file or standard input and adds the affected resources, see below |
| `-f <file>`, `-f -` | adds resources from a file or from standard input, see below |
| `--env <env>[,<env>]` | merges and checks only these environments, comma-separated or repeated; checks on `group.yaml` itself always run. Default: all environments. An environment is unknown if no `Environment` of that name exists, among the inputs or piped with `-f` (decided, Andreas, 2026-12-25). An `Environment` that the load stage leaves out but whose name can be read exists: naming it is no usage error, but nothing is merged or checked for it. A name that only a file left out by `LOAD_YAML` or an `Environment` whose name cannot be read could state is unknown |
| `--platform <path>`, `--source [<group-path>=]<path>` | name the inputs, see Inputs; the platform may lie in another repository |
| `--context platform` | the inputs hold the platform and only part of the groups, see below; default is `repository` |

- **Combining:** `--group`, `--changed-files` and `-f` each add to the scope; without any of them, the scope is everything read. `--env` narrows the environments independently. `-f -` cannot be given twice or combined with `--changed-files -`, because both read standard input.
- **Lists.** gwr splits the values of `--group` and `--env` at `,` itself and takes each item as written: it removes no spaces and reads no quotes, so `--env "test, prod"` names the environment ` prod`. An empty value or item, such as `--env ""` or `--group sales,`, and `--group /`, is exit code 2, so that an unset variable in a pipeline does not silently change what is checked (decided, Andreas, 2026-12-25).
- **Environments:** limiting the environments, with `--env` or through `--changed-files`, takes the `GroupOverride` and `Environment` resources of the other environments out of scope (decided, Andreas, 2026-12-22). Their findings are not reported, and a file that holds nothing else is not counted in `summary.files`. A `GroupOverride` for an environment that does not exist (`OVERRIDE_ENVIRONMENT`) belongs to no environment: `--env` never takes it out of scope, so its findings are reported whenever its group is in scope. One for an `Environment` that the load stage leaves out but whose name can be read follows `--env` (decided, Andreas, 2026-12-25). A `GatewayOverride` with an `environment` is treated in the same way, with or without a `bundle`; one without belongs to no environment and stays in scope (decided, Andreas, 2026-12-26).
- **Environments per unit:** a unit that `--changed-files` selects for some environments only keeps its checks on `group.yaml`, as with `--env`, and their findings are reported without a suffix. An explicit `--env` removes environments, never units: a unit left with no environment stays in scope with its checks on `group.yaml`. When units are selected for different environments, a finding that occurs only in environments counts in each of them in which one of its units is selected, the unit of either side for a finding that involves two resources; it is reported if it counts in at least one, and its suffix lists only those. Such a finding that involves two resources is reported once: at the side it points to when both are in scope, if that side is selected for one of the environments in which the finding counts, and otherwise at the other side (decided, Andreas, 2026-12-25).
- **Reporting:** a finding is reported when the resource it points to is in scope. A finding that involves two resources, such as `API_HOST_DUPLICATE`, is reported when one of them is in scope. A finding that points to a file instead of a resource (`LOAD_YAML`, `FILE_UNUSED`) belongs to the group of the bound source that holds the file, and otherwise to the file itself, which is in scope when the scope is everything read, when `--changed-files` lists it, or when it is an `-f` input (decided, Andreas, 2026-12-25). So does a finding on a document whose `kind` or identity cannot be read, such as `SCHEMA` for a missing `kind`. `GROUP_MISSING`, `GROUP_SEGMENT` and `GROUP_DEPTH` belong to the group they point to, unless the identity of the document cannot be read. A contract whose `api` has no group path, such as `api: invoices` (`REF_FORM`), belongs to the group of the bound source that holds it, and otherwise to no group (decided, Andreas, 2026-12-25).
- **No Git.** `gwr` reads only the inputs, the `-f` inputs, the files that their resources name, directly or through documents, and the `--base` directory. It neither needs Git nor reads branches or history; the pipeline checks out the state to validate and passes everything else as options.
- **The platform is required.** Without `--platform`, or with an input that does not exist or cannot be read, `validate` stops with exit code 2, so that no run silently misses the platform's rules. Platform resources can be in scope (e.g. via `-f`), but never be left out of the context.

**`--changed-files`** maps changed paths to the scope. The pipeline decides what counts as changed, e.g. `git diff --name-only --no-renames origin/main...HEAD | gwr validate --platform platform/ --source groups/ --changed-files -`, run in the root of the repository, because Git writes paths from there and, without `--no-renames`, lists a renamed file only under its new name (decided, Andreas, 2026-12-25). Each path is looked up among the files that were read:

| Changed path | Scope | Environments |
| --- | --- | --- |
| a resource file with a `Group` | the group, its subgroups, and every contract that references one of their clients or APIs | all |
| a resource file with a `GroupOverride` | the same | only its environment |
| a resource file with a `Contract` | the contract | all of the contract |
| a resource file with an `Environment` | the environment, every `Gateway` and all groups | only that environment |
| a resource file with a `PolicyDefinition` | the definition and every group and contract that references its name; a group that references it in its `policyBindings` with its subgroups; every platform `Policy`, `PolicyBinding` and `Exemption` that references it, and with one of them all groups; every `Gateway`, and every `Environment` with `services`, for itself, without adding all groups | all |
| a resource file with a `GatewayOverride` | its `Gateway` and all groups | only its environment; all if it names none |
| a resource file with any other platform resource | the resource and all groups | all |
| a data file that is used | the groups whose `group.yaml` or `group.<env>.yaml` names it and the contracts whose `overrides` name it, directly or through a document; the resource and all groups if a platform resource names it | all |
| a data file that was read and is not used | the file itself | all |
| a path that does not exist, a file left out by `LOAD_YAML`, or a resource file without a document whose `kind` and identity can be read, below a bound source | the group of the source, its subgroups, and every contract that references one of their clients or APIs | all |
| the same below an unbound source or a platform input | all groups and the findings that belong to the files of that input; below a platform input also every platform resource (decided, Andreas, 2026-12-25) | all |
| a file below an input that was not read, such as a `README.md` that nothing names | nothing | |
| a path outside all inputs | nothing | |

Below an input that names a file means below the directory of that file, as for named files (see Files). A listed file is itself in scope as well, so that the findings that belong to the file are reported. A file with several resources selects for each of them. A change to a group puts its subgroups in scope because they inherit its bindings and named policies, and so does a change to a definition that one of its bindings references. In this table a group includes its `group.<env>.yaml` and the contracts for its APIs, as with `--group`, and a `Gateway` its `GatewayOverride`s. A `PolicyDefinition` selects every `Gateway`, whether or not one names it, because the services of the definitions decide about the ports, the memory and the names in every gateway (spec 011; decided, Andreas, 2026-12-26). It selects every `Environment` with `services` for the same reason: the definitions decide which entry is used. A group references a definition through an entry in its `group.yaml` or a `group.<env>.yaml`, including through a named policy it uses, and, for `gwr-rate-limit`, through its plans.

What the rows select (decided, Andreas, 2026-12-25):

- **All groups** means every `Group`, `GroupOverride` and `Contract`, whatever its group path, also of a group that has no `Group` and a contract that belongs to no group, together with the findings that belong to a group, such as those of the files in a bound source. Platform resources, and the findings that belong to a file outside a bound source, are not part of it.
- **Referencing contracts.** A contract references the clients or APIs of a group if the group path of its `client` or `api`, in the form `<group-path>:<name>`, names that group, whether or not the name exists there. This includes a contract that the load stage leaves out whose `client` or `api` can be read, also one in a file that `LOAD_YAML` reports for anything but a syntax error, read as for masking, and such a contract with `overrides` references `gwr-rate-limit`; as such a file states no identity, the row selects the unit of its file, which is the group of its bound source without its subgroups, or the file itself, as under Data files (decided, Andreas, 2026-12-25). A contract whose field is not in that form is selected only through the group it belongs to.
- **A listed file** brings its own findings into scope wherever it lies: a finding that belongs to the group of a bound source because it points to a file belongs to that file as well.
- **Referencing a definition.** Which groups reference a definition is read from the documents as written, whatever `--env` selects and without rule results: every `ref` in `group.yaml` and in each of its overrides, also in a document or part that the load stage or a `SCHEMA` finding leaves out, in an entry's `ref` and `oneOf`, a binding's `forbid.definitions` and `place[].ref`, and an exemption's `ref` and `replacement`, with the name of a `ref` taken as for masking. A group that uses a named policy references the definitions of every named policy of that name in the group, the groups above it and the platform. A group with `plans` references `gwr-rate-limit`, and so does a contract with `overrides`, read as written as well; the row selects such a contract for all of the contract (decided, Andreas, 2026-12-25). A platform `Policy` references the definition of its `ref`; a platform `PolicyBinding` and `Exemption` are read like those of a group, and the named policies they use are those of the platform. A definition that one of them references thus selects all groups (decided, Andreas, 2026-12-26). A document whose identity cannot be read, also one in a file that `LOAD_YAML` leaves out, which states no identity, references for the unit of its file: the row selects the group of its bound source without its subgroups, or the file itself, as under Data files; a named policy it uses is looked up from the group its metadata states, or among the platform's named policies only if that cannot be read (decided, Andreas, 2026-12-25).
- **Overrides.** A listed `GroupOverride` for an environment that does not exist selects itself and the same groups and contracts as its `group.yaml`, for no environment; such an override stays in scope whenever its group is, whatever environments `--env` or `--changed-files` select. One for an `Environment` that the load stage leaves out selects that environment, for which nothing is merged or checked.
- **All of the contract** means the environments in which the contract applies: those its `environments` names that exist or, without a list, those in which its API exists, and every environment if the list or the API's `environments` are unknown or its API does not exist. A contract that a group row selects gets the environments of that row, and one that several lines select gets them all.
- **Data files.** A data file that a document left out by the load stage or a `SCHEMA` finding names selects that document's unit: its group, contract or platform resource if its identity can be read, and otherwise the unit of its file, which is the group of its bound source or the file itself. A document of a platform kind whose identity can be read selects as a platform resource does, also in a source; one whose identity cannot be read, also one in a file that `LOAD_YAML` leaves out, which states no identity, selects only the unit of its file (decided, Andreas, 2026-12-25). A data file that is used selects as one also when gwr does not read it because the value that names it has a location problem.
- **Subgroups** are selected only where a row names them: the groups that name a used data file, and the groups that reference a definition only outside their `policyBindings`, are selected without their subgroups, unless those name or reference it themselves.

A listed path that does not exist counts as deleted. `gwr` cannot know what the file held, so it selects everything that the input of the path may define; the contracts that reference a deleted group are found by their `client` and `api`. An explicit `--env` narrows the environments further. A listed file that exists selects by the resources it holds now: `gwr` cannot know what it held before, so a change of identity in place selects only what its row selects for the new identity: a `Group` renamed in place does not select the contracts that reference its old path, and a `PolicyDefinition` renamed in place not the groups that reference its old name. What platform resources say about groups and labels is not followed either: a deleted group does not select the `Gateway`, `PolicyBinding` or `Exemption` that names it, nor a `LabelDefinition` those whose selector uses its label. A run without `--changed-files`, which a pipeline runs on pull requests as well (see docs/concept.md), reports them (decided, Andreas, 2026-12-25).

Several lines add up: the scopes unite, and so do the environments of each group; a row with "all" gives all. Blank lines, a trailing carriage return and a leading `./` are ignored, as are absolute paths. Input that selects nothing gives an empty scope: nothing is reported and the exit code is 0.

Reading the list (decided, Andreas, 2026-12-25):

- **Lines.** Each line is read as bytes and taken as written: spaces belong to the path, and a line is blank only if it is empty once a trailing carriage return is removed. One UTF-8 byte-order mark at the start of the input is ignored. A line that starts and ends with `"` is decoded as Git quotes paths (`\a`, `\b`, `\t`, `\n`, `\v`, `\f`, `\r`, `\"`, `\\` and three octal digits) before the other rules apply, so that the output of `git diff --name-only` can be passed as it is. A NUL byte, or a quoted line that does not decode, is exit code 2.
- **Matching.** A line names a path relative to the working directory, with `.` and `..` segments and doubled `/` resolved in the text, as for named files. The input it lies in is found as for the inputs themselves, by the path as written and with its links resolved, up to the directory of the input; below that directory, each segment must equal an entry of its directory exactly, also on file systems that ignore case. Up to that directory, a line lies in an input whose directory is the same directory on disk, also when the line reaches it through links or, on a file system that ignores case, in another letter case; of several such inputs, the one whose directory lies deepest on the line counts, as for Nested inputs. A symbolic link below the directory of an input does not lead a line into another input: a line through such a link is a path through a link (see Directories and links), unless the path of an input as written runs through the link (decided, Andreas, 2026-12-25). Such a link, and a link that a line runs through before it reaches the directory of an input, is resolved, also when it points below the directory of an input rather than to it: with `s` linking to `groups/sales`, the line `s/group.yaml` names `groups/sales/group.yaml` of `--source groups/`, and the line `s` selects as the directory `groups/sales`; with `current` linking to `sales` and `--source sales/orders=groups/current/orders/` given, the line `groups/current` selects as the directory `groups/sales` (decided, Andreas, 2026-12-25). A segment in another letter case below the directory of an input does not lead a line into another input either: under `--source groups/ --source sales=groups/sales/`, the line `groups/Sales/gone.yaml` is a path that does not exist below `groups/`, as on a file system that compares letter case (decided, Andreas, 2026-12-25). A path that matches no file, such as one in another letter case, one with a trailing `/` after a file name, or one below a directory that cannot be listed, counts as a path that does not exist. Such a directory counts only below the directory of the input the line lies in, the one whose directory lies deepest on it: on the way from the directory of one input to that of a deeper one, a segment below a directory that cannot be listed is compared with the name the file system stores, as in Nested inputs (decided, Andreas, 2026-12-26).
- **Inputs of a deleted path.** A path that does not exist belongs to the inputs that a file at that path would belong to under Nested inputs, judged with the links resolved in the part of the path that exists up to the directory of the input; below the shared directory of several file inputs it selects for each of them.
- **Directories and links.** A line that names a directory, also an input, `.` or a Git submodule, selects as a path that does not exist would below every input that it lies in or that lies in it. A directory lies in the inputs that a file directly in it would belong to under Nested inputs, and an input lies in it if the path of the input lies below the directory: the file itself for a file input (decided, Andreas, 2026-12-25). Whether it does is judged as written and with the links resolved up to the directory of the input, as in Matching: `--source sales=s/`, where `s` links to `groups/sales`, lies in `groups`, and a file input that is a symbolic link lies in the directories above the path the option names, not in those above the link's target (decided, Andreas, 2026-12-25). A line that names a symbolic link below an input, also one whose target does not exist, a path through one, also one that names nothing, or another file that is not a regular file selects the resources whose values name that path in their text, as for a used data file, and otherwise nothing (decided, Andreas, 2026-12-25). A line that names the path of a file input selects as that resource file, also if the input is a symbolic link; the link's target is a path outside all inputs unless it lies in one (decided, Andreas, 2026-12-25).
- **Dot names.** A line with a segment below the directory of its input whose name starts with `.` names nothing that the input reads, because the walk skips such names: it selects the resources whose values name that path in their text, and otherwise nothing, whether or not the path exists and also if it is a directory. A directory there in which an input lies selects for those inputs, as under Directories and links (decided, Andreas, 2026-12-25). This does not apply to the path of a file input, which the input names and the walk does not skip: a line that names it selects as that resource file, under Directories and links; another name that starts with `.` in the same directory still names nothing that an input reads (decided, Andreas, 2026-12-25). Whether a segment starts with `.` is judged below the directory of the directory input that the line belongs to under Nested inputs, also where the directory of a file input lies deeper on the line: with `--source groups/ --source drafts=groups/.drafts/drafts.yaml`, the line `groups/.drafts/gone.yaml` names nothing that an input reads, and `groups/.drafts` selects only for drafts (decided, Andreas, 2026-12-25).
- **`-f`.** Lines are looked up among the files of the inputs only. An `-f` input is a path outside all inputs unless an input reaches the same file, and then the line names that file of the input. A resource that `-f` pipes does not count as naming a file, so a file below an input that only piped resources name selects only itself.
- **Several rows.** A path that fits several rows selects for each of them, as a file with several resources does. A file ending in `.yaml` or `.yml` that is not valid YAML counts as a file left out by `LOAD_YAML` unless it is used as a data file.
- **Once.** `--changed-files` may be given once; a second one is an invalid value, so that no list of paths is dropped silently. The other options that take one value, such as `--format`, `--now`, `--context` and `--base`, keep the last value given.

**`-f`** reads resources that are not, or not yet, among the inputs, e.g. an editor buffer or a generated file:

- A file or standard input may contain several YAML documents; each is one resource, of any kind. `SOURCE_KIND` and `SOURCE_GROUP` do not apply, because the result is a preview: a bundle rendered with `-f` is partial and cannot be pushed (spec 005).
- A resource replaces the resource with the same identity in the context (kind and `metadata.name`, plus `metadata.version` for definitions; `metadata.group` and `metadata.environment` for overrides; `metadata.gateway`, `metadata.environment` and `metadata.bundle` for those of a gateway; `client` and `api` for contracts). Otherwise it is added. Every piped document of a known kind whose identity can be read replaces, also one that the load stage leaves out, such as one with a wrong `apiVersion`. It replaces the copy that nothing leaves out or, if the load stage leaves out every copy, the first in sort order; other copies stay, with their findings, such as `LOAD_DUPLICATE` (decided, Andreas, 2026-12-25).
- Its group follows from its content: `metadata.name` for a `Group`, `metadata.group` for a `GroupOverride`, the group of `api` for a `Contract`.
- A resource that replaces a loaded one takes its place: every file it names (`openapi`, `wsdl`, `upstreamTls.ca`, `x-type: file`, `openapi` of a rule, `keyless.trustedRoot`, `agent.ca`, `tls.ca` of a service) is resolved from the directory of the replaced resource's file and must lie inside that file's input. Otherwise paths are resolved from the directory of the `-f` file, or from the working directory for standard input; such a path may lead anywhere, and only a value that starts with `/`, contains `://` or holds a backslash, or has a segment whose name starts with `.` once `.` and `..` are resolved, is `FILE_LOCATION` (decided, Andreas, 2026-12-24), and so is one with a segment that holds a control character or a backslash or is not UTF-8 (decided, Andreas, 2026-12-27). An `-f` file that is a symbolic link resolves them from the directory of the path as given, not from the link's target, as a file input does (decided, Andreas, 2026-12-25). gwr reads the files such a resource names and follows their references, and the references in the files they reach, as for any named file. Such a reference names nothing on the same terms: with a scheme, a leading `//` or a backslash, or with a segment of its text whose name starts with `.` once `.` and `..` are resolved; one with a leading `/` is not followed (decided, Andreas, 2026-12-25). One with a segment that holds a control character or a backslash or is not UTF-8 names nothing either (decided, Andreas, 2026-12-27).
- A replaced document leaves the context: none of its findings are reported, and its file counts in `summary.files` only if another document in that file is in scope. It still names its files for use and marks credentials for masking, as the files are written (see Files and Messages and secrets) (decided, Andreas, 2026-12-25).
- Findings in a piped resource point to `<stdin>` or to the given file. An `-f` input is a file of its own, also when an input reaches the same file, however the two are written: `-f` brings into scope only its own findings, never those of the file as the input reaches it, such as its `FILE_UNUSED` or the `LOAD_YAML` of the copy the input reads, so `-f` alone gives the same result for every way of writing the path. The findings of that copy are in scope only as for any other file or resource of that input, e.g. through `--group`, or because a copy the piped document does not replace stays with its findings. Then both are reported, each at its own path, and two of them are one finding only if `-f` writes the path as the input does (decided, Andreas, 2026-12-25).
- Without `--group` and `--changed-files`, the scope is the piped resources. `gwr render` is an exception (spec 003, Command). A piped `Group` still gets the loaded `group.<env>.yaml` resources merged, and those are in scope with it. A piped `GroupOverride` or `Environment` brings only itself into scope: the findings that point to it, not those of its group or of other resources (decided, Andreas, 2026-12-25). A piped `Group` does not bring the findings that belong to its group without being one of its resources either, such as `LOAD_YAML` or `FILE_UNUSED` of a file in its bound source; `--group` does (decided, Andreas, 2026-12-25). A piped `Gateway` and a piped `GatewayOverride` are treated like a `Group` and a `GroupOverride`: the loaded overrides of a piped `Gateway` are merged and in scope with it, and a piped override brings only itself: also a finding to which it contributes a value, but which points into another override of the gateway, is reported only with that one, by `--changed-files` or by a run without a scope (decided, Andreas, 2026-12-26).
- A later document, in the same or a later input, replaces an earlier one with the same identity. If the earlier one replaced a loaded resource, the later one takes that resource's place in its turn and resolves its paths from that resource's file, so its result does not depend on the earlier one: under `-f drafts/a.yaml -f drafts2/b.yaml`, both `Group billing`, `b.yaml` resolves its paths from the loaded `group.yaml` of `billing`, as with `-f drafts2/b.yaml` alone (decided, Andreas, 2026-12-25).
- An input that is not valid YAML is `LOAD_YAML` at that input; an input that cannot be read is exit code 2.

**`--context platform`** checks resources without the rest of the configuration, e.g. in a repository that holds only one group: the inputs name the platform and that group. The `group.yaml` of every group above a loaded group must be among the inputs as well, for `owner` and named policies (`GROUP_MISSING`). Checks that need resources outside the context are not run. Instead, `validate` reports one `SCOPE_UNCHECKED` finding with severity `info` per reference into a group that is not loaded (a contract's `client` or `api`, a `scope.api` of an exemption with `ref` that References looks up, or an item of `apis.groups`, or of `groups` or `except` of a bundle, in a `Gateway`), and per client and per API `host` in scope for `CLIENT_ID_DUPLICATE` and `API_HOST_DUPLICATE`, at `clientId` (the client's key if `clientId` is defaulted) and at `host`. Checks that depend on such a reference are skipped, except those on the groups of a `Gateway`, which only compare paths (spec 011). A group is loaded if a `Group` of that name is among the inputs or piped with `-f`, as for `--group`: one that the load stage leaves out counts, and a name that only a file left out by `LOAD_YAML` or a `Group` whose name cannot be read could state does not. This holds wherever the group lies in the tree: a reference into a group below a loaded group, or within a bound source, is `SCOPE_UNCHECKED` if that group is not loaded (decided, Andreas, 2026-12-25). `CLIENT_ID_DUPLICATE` and `API_HOST_DUPLICATE` still compare the clients and hosts of the context; the `SCOPE_UNCHECKED` for each client and host in scope stands for the comparison with the groups outside it and is reported also where a duplicate is. These `SCOPE_UNCHECKED` findings are at the occurrences that `CLIENT_ID_DUPLICATE` and `API_HOST_DUPLICATE` compare, on `group.yaml` and in each environment at the merged value, and are collected like other findings, so a `clientId` or `host` that an override sets gives a finding of its own at the override, with the suffix. A client or API that a `SCHEMA` finding leaves out gets none, and the message names the client or API by reference, never its `clientId` or `host` (decided, Andreas, 2026-12-25). With `--changed-files`, every row selects as without `--context`: all groups, and the groups and contracts that reference a name, are those among the inputs and `-f` (decided, Andreas, 2026-12-25). Findings with severity `info` never change the exit code, also not with `--strict`.

### Output

Text, one line per finding. A control character or a line separator in a line, for example a line break in the key of a map, is written as an escape such as `\n` (decided, Andreas, 2026-12-26).

```text
groups/billing/contracts/sales/orders/orders-app.invoices.yaml:6:9: error CONTRACT_PLAN plan "platinum" does not exist in api invoices
1 error, 0 warnings in 5 files (scope: groups billing, sales/orders; environments: prod)
```

The summary line is `<n> errors, <n> warnings in <n> files`, each noun in the singular for 1. `files` counts the resource files and `-f` inputs in scope, including those left out by a `LOAD_*` finding; data files are not counted. A `.yaml` or `.yml` file below a directory that is not valid YAML counts unless it is used as a data file. Findings with severity `info` are listed but not counted.

The parenthesis appears only when `--group`, `-f`, `--changed-files` or `--env` is given, and reads `(scope: <scope>; environments: <environments>)`. `<scope>` is `all` without `--group`, `-f` and `--changed-files`; otherwise it joins with `, ` the parts `groups <g>, <g>` (the `--group` values without a leading `/`, sorted by name, without duplicates), `files <name>, <name>` (the `-f` inputs as written in findings, in the order given) and `changed files`, in this order. `<environments>` is `none` if no environment is checked for a unit in scope, also when there is no `Environment`; otherwise it lists the environments checked for at least one unit in scope, sorted by name, or reads `all` if that is every `Environment` whose name can be read and that the load stage does not leave out, whatever `--env` selects. A `Group` and a `Contract` are checked for each environment that is merged, and a `GroupOverride` for its own. Findings of resolution (spec 002) can point to a platform resource as well: a `PolicyDefinition` and a `Policy` are checked for each environment that is merged, and a `PolicyBinding` and an `Exemption` from a policy for each of these that its `environments` name, or for all of them without a list (decided, Andreas, 2026-12-26). A `Gateway` is checked for each environment that is merged, and a `GatewayOverride` for its own, or for each that is merged if it names none (decided, Andreas, 2026-12-26). Every other resource is checked once, for no environment, so piping only a `LabelDefinition` reads `environments: none`. An `-f` input given twice is listed once, at its first place (decided, Andreas, 2026-12-25).

JSON:

```json
{
  "findings": [
    {
      "code": "CONTRACT_PLAN",
      "severity": "error",
      "file": "groups/billing/contracts/sales/orders/orders-app.invoices.yaml",
      "line": 6,
      "column": 9,
      "message": "plan \"platinum\" does not exist in api invoices"
    }
  ],
  "summary": {
    "errors": 1,
    "warnings": 0,
    "files": 5
  }
}
```

Findings of rulesets additionally have `rule` and, if set, `docs`, after `message` (spec 008). JSON is indented by two spaces, keys appear in the order shown, `findings` is `[]` when there are none, and `<`, `>` and `&` are not escaped.

JUnit (`gwr render`: spec 003): one `testsuite` named `gwr validate`; one `testcase` per file counted in `summary.files` and per other file a finding points to, in path order, named by the file; one `failure` per error finding, with the code as `type`, `<line>:<column>: <message>` as `message` and no text content. Warnings and `info` findings of a file appear in the `system-out` of its `testcase`, one line each in the form `<line>:<column>: <severity> <code> <message>`. `testsuite` has the attributes `name`, `tests` and `failures`; `testcase` has `name` and `classname="gwr validate"`; there is no `time` or `timestamp`. The document starts with `<?xml version="1.0" encoding="UTF-8"?>`, is indented by two spaces and ends with a line feed; `tests` counts the `testcase` elements and `failures` those with at least one `failure`, as JUnit counts failed tests. An element without content is an empty-element tag, such as `<testcase name="groups/billing/group.yaml" classname="gwr validate"/>`. Values are escaped as XML requires; a tab, line feed or carriage return in a value is a character reference, so that each finding in `system-out` is one line, and a character that XML 1.0 cannot hold, or a byte that is not UTF-8, is written as U+FFFD (decided, Andreas, 2026-12-25).

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | no errors (warnings allowed unless `--strict`) |
| 1 | at least one error |
| 2 | usage error (unknown command, option or value, a positional argument, no `--platform`, a malformed `--source`, the same path in two inputs, an invalid `--now`, an empty `--group` or `--env` value or item); an input, a file below it, a file that gwr reads because a resource names it or a used document refers to it (see Files), or an `-f`, `--changed-files` or `--base` input cannot be read; an unknown `--group` or `--env`; `-f -` given twice or combined with `--changed-files -`; a registry that cannot be reached or that refuses a request (spec 005); an internal error |

With exit code 2, gwr prints one line `gwr: <message>` on standard error and nothing on standard output, in every format. The line may quote the offending option, argument or path and the reason the operating system gives; it never contains a value from a resource, except the names that an option can take (specs 003 and 011) and names in the path of a file that is written (decided, Andreas, 2026-12-27). Control characters and line separators in it are written as in the text output, so it stays one line (decided, Andreas, 2026-12-27). For a file that gwr reads because a resource names it, directly or through documents, the line therefore names the position of the value in the resource instead of the path, e.g. `gwr: cannot read the file named at groups/billing/group.yaml:17:16: permission denied`.

If several cases apply, gwr reports the first in this order (decided, Andreas, 2026-12-25):

1. the command line: an unknown command or option, or an invalid value of `--strict`, as the arguments are read; then a positional argument; then an invalid value of an option (`--format`, `--now`, `--source`, an empty `--group` or `--env` value or item, also `--group /`, an empty value of `--platform`, `--source`, `-f` or `--base`) (decided, Andreas, 2026-12-25), the options in the order `--format`, `--now`, `--platform`, `--source`, `--group`, `--env`, `-f`, `--base` and the values of each in the order given, where `-f -` given twice counts at the second `-` (decided, Andreas, 2026-12-25). `--changed-files` and `--context` come after `-f` and before `--base`, in this order. An empty `--changed-files` value, a second `--changed-files`, and a `--context` value other than `repository` or `platform` written exactly so, including `""`, are invalid values. `-f -` together with `--changed-files -` counts at `--changed-files`, whatever their order on the command line (decided, Andreas, 2026-12-25);
2. the inputs: no `--platform`; then each input in the order given, the `--platform` inputs before the `--source` inputs, if it does not exist or cannot be read, or names the same path as an earlier input (decided, Andreas, 2026-12-25);
3. `--base`;
4. a file below an input that cannot be read;
5. the `-f` inputs, in the order given, and then the `--changed-files` input: it cannot be read if the operating system refuses it or it is a directory, and a FIFO, such as one from process substitution, is read like a file. The line names the input, or standard input, and the reason the operating system gives, or the line number for content that is not a list of paths (decided, Andreas, 2026-12-25);
6. an unknown `--group` value, then an unknown `--env` value, each the first in the order given;
7. a file that gwr reads because a resource names it or a used document refers to it.

## Acceptance criteria

1. The examples from this spec in the example arrangement, completed where they elide values with `...` (groups `billing`, `sales` and `sales/orders` with `group.yaml`, one `GroupOverride`, two contracts, environments `test` and `prod`, definitions `gwr-rate-limit`, `gwr-jwt`, `gwr-oas-validation`, `gwr-client-contract` and `gwr-contract-rate-limit`, and the platform binding `client-contract` with `selector: {}`, which requires the last two because contracts and plans have no effect without them, see `RESOLVE_CONTRACTS_UNENFORCED` and `RESOLVE_PLANS_UNENFORCED` in spec 002), validate with `gwr validate --platform platform/ --source groups/ --now 2027-06-01` with exit code 0 and no findings. The same resources in another arrangement (other names of directories and files, `.yml`, several resources in one file, paths of named files adapted) give the same result, and so does one source per group.
2. Every rule in this spec has at least one test case per clause that triggers exactly that finding, and the expected output is stored as a golden JSON file. A clause that needs a state of the file system that a repository cannot hold, such as a symbolic link, a FIFO or a file that cannot be read, is a table test in Go instead (decided, Andreas, 2026-12-25). A clause whose finding always comes with another, such as `POLICY_DUPLICATE_IN_CHAIN` for a reference with a `<group-path>:` prefix, which is also `REF_CROSS_GROUP`, has a case that holds that finding and only those the clause brings; each code still has a case that holds only that code (decided, Andreas, 2026-12-26).
3. A contract referencing plan `platinum`, which does not exist, produces exactly one `CONTRACT_PLAN` error with the correct file, line and column, and exit code 1.
4. With `--source sales/orders=groups/sales/orders/`, a contract below that directory with `api: billing:invoices` produces `SOURCE_GROUP` at `api`, and so does a `Group` with `metadata.name: billing` at `metadata.name`; with `--source groups/` neither does. A `PolicyBinding` below a source produces `SOURCE_KIND`.
5. A `group.prod.yaml` that adds a new client produces `OVERRIDE_STRUCTURE` pointing to the line in the override.
6. A `group.prod.yaml` that sets `rateLimit.requests` to `0` produces `PLAN_RATE_LIMIT` pointing to the line in the override.
7. A policy config value under an `x-type: credential` property written as a literal string produces `POLICY_CREDENTIAL_LITERAL`, and the literal does not appear in text, JSON or JUnit output.
8. With `--now 2027-06-01`, a contract expiring on 2027-05-31 produces only the warning `CONTRACT_EXPIRED` and exit code 0; with `--strict`, exit code 1.
9. `gwr validate` performs no network access (verified by running the test suite with networking disabled).
10. Two definitions `gwr-oas-validation@1.0.0` and `gwr-oas-validation@1.1.0` with the same `service` and different `local.digest` values produce exactly one `DEF_SERVICE_IMAGE_CONFLICT`; a `local` block without `digest` produces `SCHEMA`.
11. `gwr schema export` produces schemas that, with format assertion, accept every valid test resource and reject every `SCHEMA` test case, except those for an unknown or missing `kind`, for a document that is not a map, for a value that cannot be represented in JSON and for reserved text (decided, Andreas, 2026-12-27).
12. Validating inputs with 50 groups, 200 clients, 100 APIs and 500 contracts completes in under 2 seconds on a CI runner.
13. With an error in group `sales/orders`, `gwr validate --group billing` exits with code 0 and reports nothing from `sales/orders`; the contract of `billing` for `sales/orders:orders-app` still resolves that client.
14. `gwr validate --context platform --platform platform/ --source groups/billing/`, with no `Group` of `sales` among the inputs, reports `SCOPE_UNCHECKED` (info) for `client: sales/orders:orders-app` and exits with code 0, also with `--strict`.
15. A contract piped with `gwr validate -f -` that references plan `platinum` produces exactly one `CONTRACT_PLAN` pointing to `<stdin>`, replaces the contract with the same `client` and `api` among the inputs, and no finding from other resources is reported.
16. A `Group` piped via `-f -` with an API that has the same `host` as an API in another group produces `API_HOST_DUPLICATE` pointing to `<stdin>`.
17. With `--changed-files -` and a single line that names the file with the `GroupOverride` of `sales` for `prod`, whatever the file is called, the scope is the groups `sales` and `sales/orders` and the contracts referencing their clients or APIs, checked only for `prod`. A line that names a path that does not exist below `--source sales=groups/sales/` gives the same scope for all environments.
18. `gwr validate` without `--platform`, or with an input that does not exist, exits with code 2.
19. `gwr validate` works without Git installed and in a directory that is not a Git repository.
20. `gwr validate --group sales --env test,prod` checks `sales` and `sales/orders` in `test` and `prod` and nothing else; `--group /sales` and `--env test --env prod` give the same result.
21. The `Group` `sales/orders` without `owner` is valid because the `Group` `sales` sets one; `sales` without `owner` produces `GROUP_OWNER`.
22. A group `a/b/c/d/e` produces `GROUP_DEPTH`, a segment `team--x` produces `GROUP_SEGMENT`, a group named `files` produces no finding, and the `Group` `sales/orders` without a `Group` `sales` among the inputs produces `GROUP_MISSING`.
23. `client: sales/orders/orders-app` in a contract produces `REF_FORM`.
24. An environment whose `trust.verify.bundle.signers` names an unknown signer produces `TRUST_SIGNER_UNKNOWN`; an environment without `trust` produces no finding. An Ed25519 `publicKey` produces `TRUST_SIGNER_INVALID`, `verify.release` produces `SCHEMA`, and `verify.wasm` with signers produces `TRUST_CLASS_UNVERIFIED` unless its `mode` is `off`.
25. Two files that each hold a `Group` with `metadata.name: billing` produce exactly one `LOAD_DUPLICATE`, at the later one in sort order, and the first one is used.
26. `openapi: specs/invoices.yaml` in a `Group` is resolved from the directory of the file that holds the `Group`, and the same value in its `GroupOverride` from the directory of that file. A path that leads outside the input produces `FILE_LOCATION`, and an absolute path does so as well.
27. Below a directory that an input names, a YAML file without `apiVersion` that nothing names produces the warning `FILE_UNUSED`, an OpenAPI document that an API names produces no finding, and a file that is not YAML produces no finding.
28. `gwr validate` behaves the same whatever the names of files and directories are: no rule of this spec reads them, except to resolve the paths that options and resources state.
29. A `GroupOverride` with `metadata.name` instead of `metadata.group` produces `SCHEMA` for both, and one with a `group` that no `Group` has produces `GROUP_MISSING` at `metadata.group`.

## Open questions

- Should `clientId` default to `<client>` or to `<group-path>.<client>`? The second avoids collisions but makes IDs longer.
- Should a group be able to split `group.yaml` into several files once it grows large, e.g. `apis/<name>.yaml`? With nesting, moving APIs into a subgroup is an alternative.
- Should a file be able to hold the inputs, so that commands and pipeline jobs need not repeat `--platform` and `--source`? Proposal: later, if the lists grow; until then the pipeline templates (G-11) carry them.
- Does `FILE_UNUSED` for YAML files only fit, or should it be dropped or cover more file types?
