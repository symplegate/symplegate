# 014 Catalog Import

Status: implemented

`gwr catalog import` copies the standard policy definitions into the configuration repository of a platform, where they are committed. This spec defines the catalog in the tool repository, the command, and how a platform takes the definitions of a new release.

Background: [docs/concept.md](../../docs/concept.md), sections "Names of Policies" and "Layout of the Tool Repository", and open decision 12. The `PolicyDefinition` kind is in [spec 001](../001-resource-model/spec.md), the reserved prefix `gwr-` in [spec 002](../002-policy-resolution/spec.md), the signatures of a release in [spec 007](../007-artifact-signing/spec.md).

Three things are decided. A command copies the definitions, the result is committed, every version is a document of its own, and a version that exists never changes (Andreas, 2026-12-23, open decision 12). The definitions come from `gwr` itself, which carries the catalog of its release (Andreas, 2026-12-29). The command and the catalog belong to the MVP (Andreas, 2026-12-29). Everything else in this spec is a proposal.

Statements are marked. **Tested** means tried on 2026-12-29 with a `gwr` built from `main`. **Documented** refers to the documentation of a project. **Assessed** is neither.

## Requirements covered

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| C-17 | `catalog import` | the command | MVP (decided, Andreas, 2026-12-29) |
| E-03 | Policy catalog with version, schema, description and examples | the directory `catalog/`, its rules and the definitions of the first release; the pages are in spec 012 | the definitions with the MVP, because the command copies them (decided with C-17); the rest of E-03 stays V1 |
| I-10 | Catalog import verifies the catalog signature | no check of its own: the signature of `gwr` covers the catalog, see Origin (decided) | V1, with I-07 |
| C-08 | Output as JSON, stable exit codes | `--format`, exit codes | MVP |
| C-16 | Explicit inputs | `--platform` and `--to` | MVP |

## Scope

In scope: the directory `catalog/` and the rules for its definitions, how `gwr` carries them, the command with its options, output, findings and exit codes, and the steps of an update.

Out of scope:

- The content of a single policy: its options, defaults and error codes. A definition is written with its feature, the adapters in [spec 003](../003-renderer/spec.md) and the validators in [spec 010](../010-validators/spec.md).
- The page of a policy on the documentation site ([spec 012](../012-documentation-site/spec.md)).
- Standard rulesets (P-10, [spec 008](../008-api-governance/spec.md)) and the help for coding agents (L-03, [spec 018](../018-guide-command/spec.md)). Both are V1, see Open questions.
- Building and publishing the images and Wasm modules that the definitions name.
- Git. The pipeline commits the result and opens the pull request (decided, concept).
- Copying images into a mirror. The platform does that with its own tools.

## Overview

```text
tool repository            catalog/policy-definitions/
      │ build
      ▼
gwr                        carries the definitions of its release
      │ gwr catalog import --to platform/policy-definitions
      ▼
configuration repository   platform/policy-definitions/ ──► commit ──► pull request
```

- **`gwr` carries the catalog only for this command.** `validate`, `render` and every other command read definitions from the inputs alone. A new `gwr` therefore changes no policy until someone runs the import and the pull request is merged.
- **The import only adds files.** It never changes, moves or removes one.
- **It needs no network and no Git,** like every command except `push`.

## The catalog

```text
catalog/
├── catalog.go                                   # embeds the files below for gwr
└── policy-definitions/<name>/<version>.yaml     # one PolicyDefinition per file
```

A test in the tool repository checks each rule.

1. **One file holds one `PolicyDefinition`.** The directory is its `metadata.name`, the file its `metadata.version` with `.yaml`. Names of files carry meaning here, in the tool repository. In a configuration repository they carry none (spec 001, Inputs).
2. **Every name is that of a standard policy:** it has the prefix `gwr-` and stands on the list of spec 002 (Reserved names).
3. **The catalog is valid on its own.** `gwr validate --platform catalog/policy-definitions/` reports no finding, also no warning. A directory that holds only definitions passes: twelve definitions from the test data of the repository, one for each policy of the first release, gave `0 errors, 0 warnings in 12 files` (tested).
4. **A definition names no data file.** No `default` stands under `x-type: file`. One file is then the whole definition, and the import has nothing else to copy.
5. **Every image begins with the release prefix.** `implementation.image` of a Wasm policy and `local.image` of a local service begin with one prefix for the whole catalog, `ghcr.io/<organization>/<project>` (spec 013, Home of the project; both names are open). `catalog.go` states it; until spec 013 settles the names, it is that of today's repository, `ghcr.io/andreaseri/gatewright`. `digest` is the digest under which the release published the artifact.
6. **Every property of a `configSchema` has a `description`.** The page of the policy is built from it (spec 012). `gwr validate` accepts the keyword (tested).
7. **A released version never changes.** A file that the newest release tag of `gwr` holds is the same in every later commit, byte for byte, or it is gone. A change needs a new version, also a corrected description. CI compares the directory with that tag.
8. **A version can be removed,** e.g. one with a fault. The import then stops copying it. A platform keeps its copy until it deletes the file.

### Versions of a definition

`name@1` selects the highest version with major 1 (spec 001). An import therefore changes what every such reference resolves to, without a change in any group. The version of a definition says what a platform can expect:

| Change | Version |
| --- | --- |
| a new image or module that treats every valid configuration as before; a corrected description | patch |
| a new optional property; a wider range of accepted values | minor |
| anything that makes a valid configuration invalid or changes what it means: a removed or renamed property, a narrower limit, another default, another `x-merge` | major |

The pull request that adds a version states which of the three it is. No test can decide it.

### What `gwr` carries

`gwr` embeds `catalog/policy-definitions/` when it is built (documented, Go package [`embed`](https://pkg.go.dev/embed)). A release holds the catalog of its tag, any other build that of its commit. The list of names for `POLICY_NAME_RESERVED` stays apart, because it also holds names that no release ships yet (spec 002).

## What the import copies

The platform **holds** a version if a `PolicyDefinition` with that `metadata.name` and `metadata.version` is among the platform inputs. The file and its place do not matter, because identity comes from the content (spec 001). A definition that the load stage leaves out counts if its identity can be read. One whose `metadata.version` is no version does not count. Nor does one in a file that belongs to a `--source` inside a platform input (spec 001, Overlapping inputs): the import does not read it.

For each policy of the catalog, or each that `--policy` names:

- **Update.** For every major version that the platform holds: if the catalog has a higher version with that major, the import adds the highest one.
- **New major.** If the highest major of the catalog is above every major that the platform holds, or the platform holds no version of the policy, the import adds the highest version of the catalog.

| Catalog | Platform holds | Added |
| --- | --- | --- |
| 1.0.0, 1.1.0 | – | 1.1.0 |
| 1.0.0, 1.1.0 | 1.0.0 | 1.1.0 |
| 1.0.0, 1.1.0 | 1.1.0 | – |
| 1.1.0 | 1.2.0, from a newer `gwr` | – |
| 1.1.0, 2.0.0 | 1.0.0 | 1.1.0 and 2.0.0 |
| 1.1.0, 2.0.0 | 2.0.0 | – |

- **Why only the highest version of a major.** No `name@1` selects a lower one. Each version of a validator with an image of its own would also add a container to every pod, because a pod runs the local services of all versions (spec 011).
- **Why no lower major.** A platform that moved to `@2` and deleted its `1.x` files would get them back with every import.
- **Selection.** Without `--policy` the import covers every policy of the catalog. A platform that wants only some passes the same list in every run. A list can leave out a policy that another part needs: plans need `gwr-rate-limit`, and `gwr validate` reports `PLAN_NO_DEFINITION` without it (spec 001).
- **Local services.** A definition with a `local` block adds a container to every pod, used or not, unless `policyContainers` limits them (decided, spec 011). A platform without SOAP APIs leaves out `gwr-wsdl-validation`, or lists the others in `policyContainers`.

## Where the files go

`--to <dir>` names the directory. The import writes each definition to `<dir>/<name>/<version>.yaml`, the form of the example arrangement (spec 001). The platform may move the files afterwards.

- **`<dir>` belongs to a platform input.** It is a directory that a `--platform` option names, or lies below one, and no `--source` reaches it with a longer path (spec 001, Overlapping inputs). Otherwise the next `gwr validate` would not read the new files, or would refuse them with `SOURCE_KIND`.
- **No dot name and no link.** The path from the input to `<dir>` has no segment that starts with `.`, no symbolic link and no name that is not UTF-8, because `gwr` reads none of them (spec 001, Inputs). Each segment that exists is written as its directory lists it, also on a file system that ignores letter case.
- **`<dir>/<name>` follows the same rules** for every policy that the import adds. It must not be a link, for example, or a directory that a `--source` names.
- **`<dir>` is created** if it does not exist, with the directories between it and the input.
- **No file is overwritten.** If a file that the import would write exists, the run ends before it writes anything. This happens when a file of that name holds something else; a definition with that identity would not be added.
- **All or nothing.** The import first decides every file and checks every condition, then writes. If a file cannot be written, it removes what this run wrote, and nothing else. The report comes last. If it cannot be written, the files are removed again (exit code 2).
- **Content.** A file holds the bytes of the catalog file, with its comments. Only `--mirror` changes them. Files have the mode 0644 and directories 0755, less the umask of the process.

## Mirror

The images in the catalog name the release registry. A platform that pulls only from a registry of its own passes `--mirror <prefix>`. The import then writes every image with `<prefix>` in place of the release prefix:

| Run | `image` in the written file |
| --- | --- |
| without `--mirror` | `ghcr.io/<organization>/<project>/policies/gwr-client-contract:1.0.0` |
| `--mirror registry.internal/gateway` | `registry.internal/gateway/policies/gwr-client-contract:1.0.0` |

- **`<prefix>`** is a host with an optional port and an optional path, without tag and digest. As in `bundle.repository`, a first segment without a dot or a port is no host, except `localhost`. A `/` at its end does not count.
- **`digest` stays.** A copy of an image that keeps the manifest keeps the digest (assessed, as in spec 007).
- **The import copies no image.** The platform fills the mirror before a gateway needs the artifact.
- **A forgotten `--mirror` shows in the pull request.** A Wasm module from the release registry lies outside `bundle.allowedSources` (`GATEWAY_SOURCE`, spec 011). A new version of a validator definition that keeps its service names another `local.image` than the mirrored version before it (`DEF_SERVICE_IMAGE_CONFLICT`, spec 001).

## Changed copies

A platform adapts a standard policy under a name of its own (concept, Names of Policies). If it changes its copy of `gwr-size-limit@1.0.0` instead, the import later adds `1.1.0`, `@1` selects it, and the change no longer applies.

The import therefore compares. `CATALOG_MODIFIED` is a warning for every version that the platform holds and the catalog holds too, if the two differ.

- **What counts.** Both documents are compared as parsed values. Comments, formatting and the order of keys do not count. The values of `image` are not compared, because a mirror changes them.
- **Position:** the value of `metadata.name`, like `POLICY_NAME_RESERVED`.
- **`--policy` does not matter here.** The warning is about the copies in the repository, not about what this run adds.
- **A version that the catalog does not hold** is not compared: one from a newer `gwr`, or one that the catalog removed.
- The warning does not stop the import and does not change the exit code.

## Command

```text
gwr catalog import --platform <path>... --to <dir>
                   [--policy <name>[,<name>]...]... [--mirror <prefix>] [--format text|json]
```

```text
$ gwr catalog import --platform platform/ --to platform/policy-definitions --mirror registry.internal/gateway
added platform/policy-definitions/gwr-jwt/1.1.0.yaml
added platform/policy-definitions/gwr-oas-validation/1.0.1.yaml
platform/policy-definitions/gwr-size-limit/1.0.0.yaml:4:9: warning CATALOG_MODIFIED gwr-size-limit@1.0.0 differs from the definition of gwr v0.2.0; a newer version will not have the change
2 definitions added, 0 errors, 1 warning (catalog of gwr v0.2.0)
```

- **Options.** `--platform` and `--to` are required. `--platform` is the input option of spec 001. `--source` is accepted, so that a pipeline can use the same options for every command. Its files are not read, not even those inside a platform input, and `--to` must not belong to it. There are no scope options and no positional argument.
- **`--policy`** takes names of policies of the catalog, as a comma-separated list or repeated, like `--group`. A name that the catalog of this `gwr` does not hold is an invalid value, and the message lists the names.
- **`--format`** defaults to `text`. There is no JUnit output: the command tests nothing.
- **Reading.** The import reads the platform inputs as `gwr validate` does. A `LOAD_YAML` finding in one of them is reported and ends the run with exit code 1, because that file can hold a definition. Nothing is written. No other rule runs: the import is not a check of the configuration. It therefore cannot tell that a resource uses such a file as data. `gwr validate` then drops the finding (spec 001, Loading and schema, `LOAD_YAML`).
- **Text output.** One line `added <file>` per written file, sorted by path. Then the findings, as in spec 001. Then the summary: `<n> definitions added, <n> errors, <n> warnings (catalog of gwr v<version>)`, each noun in the singular for 1. A build that is no release writes `catalog of this version of gwr`. A file is written from the working directory, like the `file` of a finding.
- **JSON output:**

  ```json
  {
    "catalog": "0.2.0",
    "added": [
      { "name": "gwr-jwt", "version": "1.1.0", "file": "platform/policy-definitions/gwr-jwt/1.1.0.yaml" }
    ],
    "findings": [],
    "summary": { "added": 1, "errors": 0, "warnings": 0 }
  }
  ```

  `catalog` is the version of the release without `v`, or `""` for another build. `added` is sorted by name and version and is `[]` if nothing was added. `findings` has the form of spec 001.
- **A second run** with the same options adds nothing, and its summary starts with `0 definitions added`.

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | the import ran; it added files or found nothing to add; warnings are allowed |
| 1 | a `LOAD_YAML` finding in a platform input; nothing was written |
| 2 | a usage error, an input or a file that cannot be read, a `--to` that fits no platform input, a file that exists already, or a file that cannot be written |

With exit code 2, `gwr` prints one line `gwr: <message>` on standard error and nothing on standard output (spec 001). If several cases apply, it reports the first in the order of spec 001:

1. the command line: an unknown option, a positional argument, then an invalid value in the order `--format`, `--platform`, `--source`, `--to`, `--policy`, `--mirror`. A missing or empty `--to` counts at its place, and so does an empty item of `--policy`, a name with `@` and a name that the catalog does not hold;
2. the inputs;
3. `--to`: it fits no platform input, breaks a rule about its segments (Where the files go), or exists and is no directory;
4. a file below an input that cannot be read;
5. if no finding is an error: a file that exists already, then a `<dir>/<name>` that breaks a rule of `<dir>`, then a file or directory that cannot be written.

## Updating a configuration repository

| Step | Who | What happens |
| --- | --- | --- |
| 1 | platform team | raises the version of `gwr` in its pipeline |
| 2 | a job or a person | runs `gwr catalog import` with the options of the last run |
| 3 | pipeline | commits the new files on a branch and opens a pull request |
| 4 | pull request | `gwr validate` checks every group against the new versions; `gwr explain` shows the version that each `name@1` resolves to |
| 5 | after the merge | a new validator needs its container first: workload, then bundle (spec 011, Rollout and bundle) |
| 6 | platform team, later | deletes versions that nothing needs any more |

- **One pull request for `gwr` and the definitions.** A definition can use an option of its adapter that an older `gwr` does not know, and an older `gwr` does not know the name of a new policy (`POLICY_NAME_RESERVED`). Steps 1 to 3 therefore belong together.
- **Deleting an old version** is the platform's step, not the import's. A version can go once no gateway runs a bundle that uses it and no reference takes it, neither by its exact version nor as the highest of its major. A reference that no version matches is `REF_VERSION` (spec 001). The import brings a deleted version back only if the platform still holds a lower one with the same major.
- **A rollback** by Git revert removes the new files and restores the old state (G-08).
- The pipeline templates (G-11, V1) get a job for steps 2 and 3.

## Origin

Decided (Andreas, 2026-12-29): the import verifies no signature of its own.

- The catalog is part of `gwr`. From V1 the pipeline templates verify `gwr` before it runs (spec 007, I-07), and with it the catalog.
- No catalog archive is published, and `gwr` has no option for a signer of the catalog. `CATALOG_SIGNATURE` does not exist.
- What the import writes is reviewed in the pull request. The definitions pin every image by digest. From V1 the agent can verify a Wasm module (I-06) and the cluster an image (I-08).

## The first release

The catalog of the first release holds one definition for each policy of the MVP in the table "Standard policies" of the concept, each in its first version.

| Policy | Implementation | Written with |
| --- | --- | --- |
| `gwr-client-contract` | Wasm module | spec 003 |
| `gwr-jwt`, `gwr-ip-allow-list`, `gwr-rate-limit`, `gwr-contract-rate-limit`, `gwr-size-limit`, `gwr-cors`, `gwr-header-mutation`, `gwr-access-log`, `gwr-soap-fault` | adapter in `gwr` | spec 003 |
| `gwr-oas-validation`, `gwr-wsdl-validation` | local service | spec 010 |

- **The definitions of spec 003** start from those in its test data (`testdata/render/`), which the adapters accept.
- **Capabilities** follow the table "Capabilities" of the concept, not the test data, which leaves some out. A binding can forbid only what a definition declares. `gwr-jwt` declares `modifies-headers`, because it removes `Authorization`, and `calls-external`, because the gateway fetches the keys from the issuer. `gwr-client-contract` declares `modifies-headers`, because it removes the header with the secret, and `reads-secrets`, because it gets the hashes of the clients' secrets. `gwr-cors` and `gwr-header-mutation` declare `modifies-headers`, `gwr-soap-fault` also `modifies-body`, and `gwr-access-log` declares `logs-metadata`.
- **A lower level can tighten a value that a higher level sets, never loosen it.** A property has an `x-merge` where one lets a lower level only tighten it: `min` for `requests` and `burst`, `intersect` for `allow`. Every other property is locked: `per`, because a shorter period with the same `requests` lets more through, and `deny` and `requireHeaders`, because a longer list is stricter there and `intersect` only shortens one.
- **What a higher level leaves out is free** (spec 002, Unset values). A platform that wants to bound bursts sets `burst` too. A lower level can also add names to the maps `set` and `append` of `gwr-header-mutation`, even one that a higher level removes. A binding that names a `Policy` instead of a `ref` keeps a filter of its own, and on the response that filter runs last.
- **What a definition checks.** It states types, required properties and simple limits, such as `minimum` and `maxItems`. The adapter checks the rest, such as the form of an origin, on the merged configuration (`RESOLVE_CONFIG`, spec 002).
- **Order of a release.** A definition states the digest of its artifact, so the artifact is published first: the Wasm module and the validators under their own tags (concept, Versions and Releases), then the pull request that writes the digests into the catalog, then the tag of `gwr`.
- **Check at the release.** Before it publishes `gwr`, the release workflow asks the registry for every image of the catalog and compares the digest (spec 015). The check runs outside `gwr`, which needs no network.
- **The workflow itself** is in [spec 015](../015-release/spec.md): how a module and an image are built and published, what is checked before, and why everything is a candidate until the names of the project are final.

## Findings

| Code | Severity | Rule |
| --- | --- | --- |
| `CATALOG_MODIFIED` | warning | a `PolicyDefinition` among the platform inputs has the name and version of a definition of the catalog, and other content |

`LOAD_YAML` is the code of spec 001. The registry of codes gets `CATALOG_MODIFIED` (spec 001, Validation rules).

## Acceptance criteria

Criteria 3 to 6 run against a test catalog, because the first release holds one version of each policy.

1. In a repository whose platform directory holds no definition, `gwr catalog import --platform platform/ --to platform/policy-definitions` writes one file per policy of the catalog and exits with code 0. A second run writes nothing, and its summary starts with `0 definitions added`.
2. The sample configuration of the documentation site (`site/examples/sample/`) passes `gwr validate` with the imported definitions in place of its own.
3. With `1.0.0` and `1.1.0` in the catalog, an empty platform gets only `1.1.0`. A platform with `1.0.0` gets `1.1.0`, and its file with `1.0.0` keeps every byte. A platform with `1.2.0` gets nothing.
4. With `1.1.0` and `2.0.0` in the catalog, a platform with `1.0.0` gets both, and a platform with only `2.0.0` gets nothing.
5. A platform that holds `gwr-jwt@1.1.0` in a file `platform/auth/jwt.yaml` gets no second copy.
6. A copy with another `default` than the catalog gives exactly one `CATALOG_MODIFIED`, at `metadata.name`, and exit code 0. A copy that differs only in comments, in the order of keys or in `image` gives none.
7. `--policy gwr-jwt,gwr-cors` writes only these two. `--policy gwr-geo` ends with exit code 2 and lists the names of the catalog.
8. With `--mirror registry.internal/gateway`, every `image` in the written files begins with `registry.internal/gateway/`, and every `digest` equals that of the catalog. Without the option the files equal the catalog byte for byte.
9. A `--to` outside every platform input, below a `--source`, through a directory `.cache` or through a symbolic link ends with exit code 2. So does a file that exists already at a path the import would write. In each case no file changes.
10. A platform input with a file that is no valid YAML gives `LOAD_YAML`, exit code 1 and no written file.
11. If the third of five files cannot be written, the first two are removed again and the exit code is 2.
12. The command works with networking disabled and in a directory that is not a Git repository.
13. `--format json` prints the document above, also when nothing was added.
14. Into a platform without definitions, `gwr` writes the highest version of each policy in `catalog/policy-definitions/` of the commit it was built from, byte for byte.
15. In the tool repository, a test fails for a catalog file whose name differs from its content, whose name is no standard policy, whose image lacks the release prefix, or whose `configSchema` has a property without `description`. CI fails if a file of the newest release tag has changed.

## Alternatives considered

| Alternative | Why not |
| --- | --- |
| A catalog archive of the release that the pipeline downloads and passes as a file (rejected, Andreas, 2026-12-29) | a second download and a second signature to verify; the archive can differ from the adapters that `gwr` holds |
| The embedded catalog, plus `--from <dir>` for another one (rejected, Andreas, 2026-12-29) | more to build and to explain; nothing needs it yet |
| `gwr` downloads the catalog | only `push` uses the network (decided, concept) |
| `gwr` uses its built-in definitions directly; a reference to a catalog version with a lock file | rejected with open decision 12 |
| Copy every version of the catalog | lower versions of a major are never selected, and each validator version adds a container |
| Skip a definition if a file `<dir>/<name>/<version>.yaml` exists | names of files carry no meaning (open decision 27); a definition in another file would be added twice and give `LOAD_DUPLICATE` |
| Overwrite a changed copy, or an option that forces it | an existing version never changes (decided) |
| The catalog as a Git submodule or subtree | ties the configuration repository to the history and the host of the tool repository, and cannot write a mirror |

## Changes needed in other specs

| Spec | Change | State |
| --- | --- | --- |
| concept | C-12, C-17, I-07, I-10, open decision 12, Names of Policies, layout of the tool repository, signatures | in this pull request |
| 002 | `gwr` carries the definitions, but uses only the list of names; the plan no longer says that they are not embedded | in this pull request |
| 007 | I-10 needs no check; no catalog archive, no `CATALOG_SIGNATURE`, no signer options for the import | in this pull request |
| 008 | open question 7 points here | in this pull request |
| 012 | the two pages of the import name this spec as their source | in this pull request |
| 013 | the home of the images is the release prefix of the catalog | in this pull request |
| 001 | the registry of codes gets `CATALOG_MODIFIED` | with the implementation |
| 010 | its two definitions follow the rules of The catalog: the image in `catalog/` begins with the release prefix instead of `registry.internal/`, and every property has a `description` | in the pull requests of the two validators |

## Open questions

The first release does without all four. Each can be added later without a change to the command.

1. **Listing.** Is a command needed that prints the policies and versions of the catalog, e.g. `gwr catalog list`? An import into an empty directory shows them too, and the site has a page for each.
2. **Rulesets.** Does the import copy the standard rulesets later (spec 008, open question 7)? Proposal: with an option of its own, `--rulesets <dir>`, and only a ruleset whose name the platform does not hold.
3. **Help for coding agents.** Does the import copy an agent skill and `AGENTS.md` (L-03)? Proposal: no. `gwr guide` prints the help, and a person adds `AGENTS.md` ([spec 018](../018-guide-command/spec.md)).
4. **`gwr validate`.** Should it warn about a changed copy as well? It would then read the catalog, which only the import does so far.
