# 001 Plan

How `gwr validate` is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

> **To revise (2026-12-22):** `spec.md` no longer prescribes a layout; `--platform` and `--source` name the inputs (section Inputs, open decision 27 of the concept). Still written for the fixed layout here: the kind registry's directory patterns, the scope unit, step 1 of the data flow, Files, Scope and the `repo/` trees of the golden tests. Revise them before the sections Load, Files, Scope and Changed files of `tasks.md` are implemented.

## Language and libraries

Go for the whole tool chain: the CLI, the renderer and later the agent and a possible xDS server (`go-control-plane`). It produces a single static binary for pipelines and containers.

| Purpose | Library |
| --- | --- |
| CLI | `github.com/spf13/cobra` v1.10 |
| YAML with line and column | `go.yaml.in/yaml/v4` (`yaml.Node`), the actively developed major version from the maintainers of the archived `gopkg.in/yaml.v3`; it reports the column of syntax errors |
| JSON Schema draft 2020-12 | `github.com/santhosh-tekuri/jsonschema/v6` |
| Semver | `golang.org/x/mod/semver` |

Minimum Go version: 1.26, the oldest release supported upstream in December 2026. The exact tool chain is pinned in `.tool-versions`, which asdf and CI both read.

## Terms

- **Variant:** the base `group.yaml`, or its merge with the override of one environment.
- **Kind registry:** one table with, per kind, the directory pattern, the identity fields, the maps whose keys are names, and the schema file.
- **Scope unit:** a group, a contract, a platform resource or any other file below the platform directory, or a file no other unit holds (an `-f` input that does not parse, a file directly below `groups/`). The scope maps units to environments; the base variant is in scope for every unit in scope.
- **Context mode:** the value of `--context`.

## Module layout

```text
cmd/gwr/                 # main, cobra commands, one file per command
internal/finding/        # Finding, Severity, sort, deduplication
internal/source/         # node tree in which every node knows its file; the only package of this pipeline that imports the YAML library
internal/load/           # walk, file inventory, path classification, parsing, -f inputs
internal/schema/         # the only package that imports the JSON Schema library: kind schemas and configSchema
internal/merge/          # overrides with provenance
internal/model/          # kind registry, reference grammar, typed structs per kind
internal/index/          # Build: load, schema, merge, decode, index; lookups; one walker over all policy entries
internal/validate/       # ordered stages over the built variants, rules (one file per rule group), scope
internal/document/       # files a document refers to; extended by spec 009
internal/trust/          # trust types and pure checks; extended by spec 007
internal/report/         # text, JSON, JUnit
schemas/v1alpha1/*.json  # one file per kind (source of truth)
schemas/schemas.go       # embeds the files for internal/schema
testdata/validate/       # one directory per test case
```

- `finding` sits below `validate` because load, schema and merge emit findings, and specs 002 and 008 emit them too.
- `index.Build` sits outside `validate`, so that `explain`, `render` and the second load for `--base` (specs 002, 003, 008) can call it without an import cycle.
- `source` exists because a `yaml.Node` does not know its file, and merged variants mix nodes of two files. Keeping the YAML library behind one package also limits the effect of a library change.

## Data flow

1. **Load:** walk `groups/` and the platform directory once and record every file in an inventory, with names as the file system lists them. Path checks, file existence and `FILE_UNUSED` use only this inventory, byte for byte, so a repository behaves the same on macOS and Linux. Each resource file is read with `yaml.NewLoader` and `Load(&node)` until `io.EOF`. One walk over the node tree reports what the library does not check for node targets (duplicate keys, anchors, aliases, merge keys, explicit tags, non-scalar keys). `GROUP_MISSING` comes from the directory walk; `GROUP_SEGMENT` and `GROUP_DEPTH` are checked on the identity of every `Group` (its directory path, or `metadata.name` for a `-f` input) and point to `metadata.name`. The `-f` inputs are read first, because their identities select the scope before loading; after the repository is parsed, each of their resources replaces the loaded resource with the same identity or is added.
2. **Schema:** convert the tree into a generic value with an own converter, validate it against the kind's schema, and map each innermost error to a node by walking its `InstanceLocation` token by token. A `Required` error whose `SchemaURL` ends in a `then` points to the field its `if` tests (`type` for a `vault` store without `address`), and a `DependentRequired` error to the field that requires the other (`ref` for an exemption without `mode`). Messages are built by gwr from the error kind.
3. **Merge:** for every environment, merge the override tree into the base tree; every node keeps the file it came from. Only the selected environments are merged (all without `--env`); `--changed-files` narrows them per unit in the report. `FILE_UNUSED` reads the names of every `group.<env>.yaml`, merged or not.
4. **Decode:** typed structs from the converted values, best effort. A `SCHEMA` finding marks as unknown the smallest client, API, plan, route, policy entry, signer or named entry that contains it, or else the field it points to. Rules skip what is unknown; its name still counts as a reference target, and a lookup that ends in it produces no finding.
5. **Index:** one per variant. Every index holds all APIs; an API outside its `environments` is marked absent for that variant through one predicate, and so are its contracts. Whether a reference target exists is decided on the base. Lookups answer found, not found, or not loaded.
6. **Rules:** each rule is `func(*index.Index, *index.RuleContext) []finding.Finding`; `RuleContext` carries the validation date, the environment and the context mode. The rules on definitions and trust, `GROUP_MISSING`, `GROUP_SEGMENT`, `GROUP_DEPTH` and `FILE_UNUSED` run once; the checks that depend on an environment's secret store (in `CLIENT_CREDENTIAL_VERSION` and `API_UPSTREAM_TLS`) run only per environment; all others run on the base and per environment. A finding carries its scope units, every node that takes part, and for findings that involve two resources both positions; after merging it points to the first node that takes part and comes from the override when its own node comes from `group.yaml`.
7. **Report:** keep the findings whose unit and variant are in scope, deduplicate across variants (same code, file, line, column and message; one seen only in environments gets ` (in <env>, ...)`), sort, write the requested format and compute the exit code.

## Schemas

- One file per kind, named by the kind in lower case: `group.json`, `groupoverride.json`, `contract.json`, `environment.json`, `policydefinition.json`, `policy.json`, `policybinding.json`, `exemption.json`, `labeldefinition.json`, `ruleset.json`.
- No `$id`; the files refer to each other with relative `$ref` (`group.json` to `policy.json#/properties/spec`). The embedded files are added under one fixed absolute URL (`https://gwr.invalid/v1alpha1/<kind>.json`) before the first `Compile`, and the exported files resolve the same references from disk.
- `group.json` defines the structure of `Group.spec` once without `required` and adds the required fields in a second layer; `groupoverride.json` refers to the structure only and forbids `policyBindings`, `exemptions` and `rulesets` with `false` schemas, so the finding points to the key. Items of lists keep their required fields in both.
- No `oneOf` or `anyOf` in the kind schemas, because a failed one cannot be mapped to one finding; `if`/`then` on a discriminator instead.
- Constraints with a code of their own, in this spec or a later one, stay out of the schemas. The schemas accept any string as `metadata.name`, `metadata.environment`, a key of a name-keyed map, `owner`, a phase, a selector expression, `Contract.spec.client` and `api`, and `scope.api` and `scope.client`; every definition-reference form in every reference field; any combination of `ref`, `policy`, `config`, `directions`, `id` and `phase` in an entry outside `Policy.spec`, plus `category` and `oneOf` in `PolicyBinding.require`, and `place` in every `PolicyBinding`; an exemption without `expires`; `reason` and `replacement` whatever `suspended` and `mode` say; a signer with both or neither key form or subject form; a `verify` class without `signers`; `upstreamTls` with an `http` upstream; any integer as a `version`. Types stay in the schemas: `credential.version: "x"` is `SCHEMA`, `version: 0` is `CLIENT_CREDENTIAL_VERSION`.
- The kind schemas are checked with format assertion (`format: date`).

## Policy config validation

- Each `configSchema` is compiled once per definition, in its own compiler with `DefaultDraft(Draft2020)` and a loader that refuses every URL. A `$schema` other than draft 2020-12, and a `$ref` or `$dynamicRef` that leaves the schema, are reported before compiling; the refusing loader alone does not catch the latter, because URLs below `json-schema.org` never reach it.
- One vocabulary, enabled with `AssertVocabs()`, carries `x-merge`, `x-type` and `x-from` into the compiled schema and checks their values. Its schema refers to the meta-data, format-annotation and content vocabularies, because an active vocabulary otherwise narrows the metaschema check.
- "Without `required`" prunes the error tree: drop `Required` and `DependentRequired` errors; drop a group, reference or `allOf` when all its causes are dropped; drop a failed `anyOf` or `oneOf` as a whole when one of its branches is dropped completely.
- Credential and file properties are found by walking the compiled schema and the instance together, independent of the validation result. One masking function serves all outputs.

## Files

- One collector owns location, existence and use for every field that names a file: `openapi` and `wsdl` of an API, `x-type: file`, `openapi` of a rule, `upstreamTls.ca`, `keyless.trustedRoot`.
- `internal/document` lists the files a document refers to: `$ref` with a file part in YAML and JSON, `location` and `schemaLocation` of `import` and `include` in WSDL and XSD, relative `extends` in rule files. The format is detected by content. URLs are ignored, cycles are handled, and an unreadable document refers to nothing.

## Scope

- Scope maps a unit to a set of environments. A finding is reported when one of its units is in scope for the variant it was seen in. A finding in `group.<env>.yaml` or `platform/environments/<env>.yaml` belongs to the variant `<env>`. Rules never see the scope, only the context mode.
- Scope is computed in two steps. Before loading, from the options and the inventory: `--group` subtrees, `-f` identities, and the rows of `--changed-files` that paths decide; contracts are found by their place in the layout, so deleted files work. After indexing: the groups that reference a changed definition.
- With `--context platform` only the first step runs, and `--changed-files` selects only the groups its paths name, their subgroups and their contracts; rows that need other groups select nothing more. The loader reads the platform, the selected units and the `group.yaml` files above them.

## Library facts

Pinned by tests in `internal/source` and `internal/schema`, except the facts under Others and format assertion, which are pinned in the section that first uses them.

**`go.yaml.in/yaml/v4` v4.0.0**

- Read with `yaml.NewLoader(reader)` and `Load(&node)` until `io.EOF`. Not `yaml.Load`, which rejects zero or several documents, and not `yaml.Unmarshal`, which ignores later documents. Empty and comment-only input give no document; a lone or trailing `---` gives a document whose root is null.
- A syntax error is a `*yaml.LoadError`; line and column come from its `Mark`.
- For node targets the library checks neither duplicate keys nor aliases. The walk reports a second key with the same text, `Anchor != ""`, `Kind == AliasNode`, a key tagged `!!merge`, `Style&TaggedStyle != 0` or `Tag == "!"`, and a key that is not a scalar.
- Positions are 1-based; the value node has the position of the spec's example finding (`orders-app.invoices.yaml:6:9`).
- The converter works by tag: `!!str` and `!!timestamp` keep their text, so dates stay strings; `!!bool`, `!!null`; numbers by decoding that one scalar. `off` and `yes` are strings. An integer between the int64 and uint64 limits resolves as `!!int` with a `uint64` value, a larger one as `!!float`. The converter reports an integer outside the int64 range as `SCHEMA`, whether it resolved as `!!int` or as a `!!float` written in digits. `! 5` carries tag `!` without the tagged style.
- The JSON Schema library accepts `1.0` for `type: integer`, as JSON Schema defines; typed decoding therefore starts from the converted value, not from the YAML node.
- A panic of the library is recovered per file and reported as `LOAD_YAML`.

**`github.com/santhosh-tekuri/jsonschema/v6` v6.0.3**

- Every compiler sets `DefaultDraft(jsonschema.Draft2020)` and a refusing loader; the default loader reads local files.
- `InstanceLocation` is a token slice. `Required` and `AdditionalProperties` are reported at the parent object. The causes of a `PropertyNames` error are located relative to the key, so gwr places the finding at the key itself.
- `Error()`, `LocalizedString()` and the output formats contain instance values and are never printed.
- Unknown keywords never fail compilation; a `$schema` of another draft is accepted silently; `format` is an annotation unless asserted.
- URLs below `json-schema.org` are served from the embedded metaschemas without calling the loader.
- A required field added by a `then` is reported at the object, with the `then` in `SchemaURL`.

**Others**

- `golang.org/x/mod/semver` needs the `v` prefix and accepts `v1`; gwr checks the version form itself.
- cobra: `StringSlice` for `--group` and `--env`, `StringArray` for `-f`. JSON is written with `SetEscapeHTML(false)`, otherwise `<stdin>` is escaped.
- `go test ./... -update` fails in packages that do not define the flag, and benchmarks do not run in `go test ./...`; hence the environment variable and the plain timing test below.

## Testing

- **Golden tests:** each directory in `testdata/validate/<case>/` contains a `repo/` tree and an `expected.json`. The test runs `gwr validate repo` in process, inside the case directory, with `--format json --now 2027-06-01`, followed by the lines of `args`, and compares `expected.json`; with `expected.txt` or `expected.xml` it runs again with `--format text` or `--format junit`. Optional per case: `args` (one argument per line), `stdin`, `exit`, `expected.txt`, `expected.xml`. `GWR_UPDATE_GOLDEN=1 go test ./...` rewrites golden files.
- **Each case** is a minimal valid repository plus one defect, valid under the whole spec, not only under the stages built so far. A later change may alter an earlier `expected.json` only if its pull request names the case and the reason.
- **At least one case per clause of each rule.** A meta test fails when a code that is defined has no case whose `expected.json` contains only that code; from the section Report and acceptance of `tasks.md` on, it also fails when one of the 56 codes of `spec.md` is not defined.
- **`valid-examples`** holds the examples of `spec.md`, completed where the spec elides: environment `test`, definitions `rate-limit`, `jwt` and `oas-validation` in full, groups `sales` and `sales/orders`, a second contract, the OpenAPI file the example names, full digests and a real public key in the trust example.
- **Exit code 2:** a table test, one row per case, asserting empty standard output and one line `gwr: …` on standard error.
- **Leak test:** a marker value under a credential property and through every schema error kind is absent from text, JSON and JUnit.
- **Schema export:** a test exports the schemas to a temporary directory, compiles them from disk with the same library and checks that they accept every resource without a `SCHEMA` finding and reject every resource with one, except those for an unknown or missing `kind` and for a value that cannot be represented in JSON (criterion 11).
- **Performance:** a plain test generates 50 groups in up to three levels, 200 clients, 100 APIs and 500 contracts and fails above 2 seconds; it is skipped with `-short` and under the race detector.

## CI

- `make check` on every pull request and on pushes to `main`: `gofmt`, `go vet`, staticcheck (pinned in the Makefile), `go test ./...`, and `make guard-imports`, which fails if the packages behind `validate` import `net/http`, `crypto/tls` or `os/exec`.
- A smoke job builds `gwr` and runs `gwr validate testdata/validate/valid-examples/repo --now 2027-06-01`.
- A job `test-offline` runs `go mod download` and builds `gwr`, proves that its sandbox has no network, then runs `go test -count=1 ./...` and the smoke test inside `sudo unshare --net` as the runner user with `GOPROXY=off`. Fallback if that fails on the hosted runner: `docker run --network none`.
