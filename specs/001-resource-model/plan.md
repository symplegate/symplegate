# 001 Plan

How `gwr validate` is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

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

- **Input:** one `--platform` or `--source` option: a path, whether it is a platform input, and for a bound source its group. A value of `--source` with `=` is always bound; its left part must have the form of a group path (segments with the name pattern, an optional leading `/`).
- **Inventory:** every file the inputs reach, keyed by its directory entry: the device and inode of its directory (its absolute path where the file system has none) and the name the directory lists. A file reached through a symbolic link or another letter case is thus read once, and two hard links are two files. It holds the path as written in findings, the names as the file system lists them, and the input the file belongs to: of several inputs that reach it, the one with the longest absolute path after resolving links. The written path is the path of the input followed by the path below it, without a leading `./`, `.` segments and doubled `/`; `..` stays, so it is not `path.Clean`.
- **Variant:** the base `group.yaml`, or its merge with the override of one environment.
- **Kind registry:** one table with, per kind, whether it is a platform kind, the maps whose keys are names, and the schema file. Which fields state the identity is `model.Identity`; the loader reads them.
- **Scope unit:** a group, a contract, a platform resource (keyed by kind and identity), or a file that is no resource and lies in no bound source: a file left out by `LOAD_YAML`, one without a document whose kind and identity can be read, an unused data file, or an `-f` input that does not parse. Inside a bound source such a file belongs to the group of the source. The scope maps units to environments; the base variant is in scope for every unit in scope.
- **Context mode:** the value of `--context`.

## Module layout

```text
cmd/gwr/                 # main, cobra commands, one file per command
internal/finding/        # Finding, Severity, sort, deduplication
internal/source/         # node tree in which every node knows its file; the only package of this pipeline that imports the YAML library
internal/load/           # walk the inputs, inventory, resource and data files, parsing, -f inputs
internal/schema/         # the only package that imports the JSON Schema library: kind schemas and configSchema
internal/merge/          # overrides with provenance
internal/model/          # names and group paths, kind registry, reference grammar, typed structs per kind
internal/index/          # inputs; Build: load, schema, merge, decode, index; lookups; one walker over all policy entries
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

1. **Load:** check the inputs; exit code 2 for no `--platform`, an input that cannot be read, and two inputs that name the same file or directory (`os.SameFile`, so also through a link or another letter case). Walk every directory input once, skipping names that start with `.` and symbolic links, and record every file in the inventory. Only directories and `.yaml` or `.yml` files are opened during the walk, and one that cannot be read is exit code 2; any other file is opened only when a resource names it. A file an input names is a resource file; if it holds no document other than empty ones, that is `LOAD_YAML`. Below a directory, a `.yaml` or `.yml` file is a resource file if the root of its first non-empty document is a mapping with the key `apiVersion`, and a data file otherwise; one that is not valid YAML is `LOAD_YAML`, kept for the Files stage. Each file is read with `yaml.NewLoader` and `Load(&node)` until `io.EOF`, and every non-empty document of a resource file is one resource. The walk over the node tree that reports duplicate keys, anchors, aliases, merge keys, explicit tags and non-scalar keys runs on resource files only. Then, per document and in this order: a wrong `apiVersion` or an unknown or missing `kind` leaves it out (the Schema stage reports it); `SOURCE_KIND` and `SOURCE_GROUP` check it against its input and leave it out; `LOAD_DUPLICATE` compares the remaining documents by identity and keeps the first in sort order. A document left out keeps its identity as a reference target if its kind and identity fields can be read. `LOAD_NAME` checks the name-keyed maps of a `Group` and a `Ruleset` only: in an override, a key the `Group` lacks is `OVERRIDE_STRUCTURE`, one it has is reported in the `Group`, and `policyBindings`, `exemptions` and `rulesets` are `SCHEMA`. `GROUP_SEGMENT` and `GROUP_DEPTH` are checked on `metadata.name` of every `Group`; `GROUP_MISSING` needs all groups and runs after loading. The `-f` inputs are read last; each of their resources replaces the loaded resource with the same identity or is added. Nothing is derived from the name or place of a file.
2. **Schema:** check the envelope first: a non-map document, a wrong `apiVersion` and an unknown or missing `kind` are reported and end the check. Otherwise convert the tree into a generic value with an own converter (`source.Node.Plain`), validate it against the kind's schema, and map each innermost error to a node by walking its `InstanceLocation` token by token. The converter replaces a value that JSON cannot represent by a map with one key that starts with the byte 0xFF, which no YAML document can hold, so it equals no other value; it is reported once, and the errors about the placeholder are dropped. Then one finding per problem (spec, Common envelope), in this order of precedence:
   - A field ruled out where it stands is one finding: at its key for a `false` schema and for a field an `AdditionalProperties` error names, at the key of the object that holds it for the field of a `Not` in a `then`. Every other error at or below the field is dropped, a type error at the same location too, and so is a value JSON cannot represent.
   - Where a type error is, the first one stays and every other error at or below that location is dropped.
   - Of the errors about one value (`const`, `enum`, `format`, `pattern`, lengths, bounds) the first stays. A length error next to a `pattern` is described by the same form, which states the length, so both read the same. Missing and unknown fields of a map count one each.
   - A `UniqueItems` error makes gwr compare the items itself, because the library stops at the first pair: each item that equals an earlier one, both without an error of their own, is one finding at the later item, "the same as" the first.
   Locations are compared token by token, never joined into a string.
   The field a condition names is read from the raw schema: each `if` tests one field, by value (`const` or `enum`), by a field it requires inside it, or by presence. Mapping by error kind:
   - `Required` in a `then`: at the field its `if` tests, at its key if its value is a map (`type` for a `vault` store without `address`, the key `scope` for `scope.client` without `rule`); "`<m>` is required with this `<field>`" if the `if` tests a value, "with `<field>`" if it tests presence, "with `<field>.<nested>`" if it tests a field inside it.
   - `Required` in a chain of `else`: at the key of the entry, "needs `<f1>`, `<f2>` or `<m>`" (a rule without `check`, `openapi` and `builtin`, a `scope` without `api` and `client`).
   - Any other `Required`: at the key of the entry, "`<m>` is missing".
   - `DependentRequired`: at the field that requires the other, at its key if its value is a map (`ref` for an exemption without `mode`).
   - `Not` in a `then` of the form `{not: {required: [x]}}`: at the key of the object, "`x` is not allowed with `<field>`".
   - `FalseSchema`: at the key, with the condition of its `then`, the field of its `dependentSchemas`, or "not allowed in a GroupOverride".
   - `AdditionalProperties`: one finding per field, at its key. `PropertyNames`: at the key, with the form of the pattern it fails.
   - Every other kind: at the value, with what the schema expects; a `pattern` is described by the table `forms`, keyed by the location of its schema, which a test keeps complete.
   Messages are built by gwr from the error kind and the schema, never from the value.
3. **Merge:** for every environment, merge the override tree into the base tree (`internal/merge`). The merged tree is built from the nodes of both files, so every value keeps the file, line and column it came from; a merged map keeps the position of the base map. Maps merge key by key, a single value or a list replaces the base value, a list must have the base's length, and a value must have the base's kind (map, list, single value), which matters only inside `config` and `rateLimit`. A key the base lacks is a finding at the key, except `credential`, `credential.path` and `credential.version` of a client and `upstreamTls.clientCertificate.version` of an API. An API's `environments` and the fields of its `lifecycle` must equal the base exactly (`source.Equal`, so order counts); a route of the override keeps the `drop` of the route at its position in the base, and a different or missing `drop` is a finding, one the base route lacks a finding at its key. What breaks a rule is left out and the base value kept. A part that a `SCHEMA` finding leaves out of either document (step 4) is neither merged nor checked: the base keeps its own, also for an item of a list, which otherwise comes from the override. A part inside an item of the override's list, such as a policy entry of a route, is only not checked, because the item replaces the base item as a whole; it is unknown in the result anyway. The environments are the `Environment` resources the load stage did not leave out; an override for a name that no `Environment` has, left out or not, is `OVERRIDE_ENVIRONMENT`, one for a name whose every `Environment` was left out is skipped. Merge findings belong to the override and get no environment suffix. Only the selected environments are merged (all without `--env`); `--changed-files` narrows them per unit in the report. `FILE_UNUSED` reads the names of every `group.<env>.yaml`, merged or not.
4. **Decode:** typed structs per kind in `internal/model` (`model.Decode`), best effort. Every field is a `model.Value[T]`: the value, its value and key nodes, its path for messages and whether it is unknown; a client, API, plan, route, policy entry, signer or named entry embeds `model.Part`. Values are read as `Plain` converts them, so `1.0` is the integer 1; a value not of the expected type is unknown. `model.LeftOut` maps the location of a `SCHEMA` finding to the smallest such part that contains it, or else the field or list item itself, which for a missing field is that field and not the one the finding points to; everything at or below a location left out is unknown. A named entry is an entry of `policies`, `policyBindings`, `exemptions`, `rulesets` or a ruleset's `rules`, and the `spec` of a platform `Policy`, `PolicyBinding`, `Exemption` or `Ruleset`. In a merged group, what is left out of the base or of the override's `spec` is unknown. Rules skip what is unknown; its name still counts as a reference target, and a lookup that ends in it produces no finding. The kind constants are `model.KindGroup` and so on, because the typed structs carry the names of the kinds.
5. **Index:** one per variant: the base, then the environments by name. Platform resources and contracts are decoded once and shared; a group with an override for the environment is merged and decoded again. A resource whose identity cannot be read is not indexed and no reference target. `Index.Base` marks the base, because an `Environment` may be named `""` (`LOAD_NAME` leaves it in). Every index holds all APIs; whether an API exists in an environment is one predicate (`API.In`), and the contracts of an API that does not exist there are left out of that variant, decided on the base, since an override cannot change `environments`; an API that a `SCHEMA` finding leaves out of the base keeps its contracts in every variant. Whether a reference target exists is decided on the base. Lookups answer `Found`, `NotFound` or `Unknown`: unknown for a target in a document the load stage left out, in a part a `SCHEMA` finding leaves out, or behind a malformed reference.
6. **Rules:** each rule is `func(*index.Index, *index.RuleContext) []finding.Finding`, registered with the variants it runs on (every variant, once, or per environment only); `RuleContext` carries the validation date, the environment and the context mode. The rules on definitions and trust and `FILE_UNUSED` run once (`GROUP_MISSING`, `GROUP_SEGMENT` and `GROUP_DEPTH` need only the loaded groups and are checked by the loader); the checks that depend on an environment's secret store (in `CLIENT_CREDENTIAL_VERSION` and `API_UPSTREAM_TLS`) run only per environment; all others run on the base and per environment. A finding carries its scope units, every node that takes part, and for findings that involve two resources both positions; after merging it points to the first node that takes part and comes from the override when its own node comes from `group.yaml`.
7. **Report:** keep the findings whose unit and variant are in scope, deduplicate across variants (same code, file, line, column and message; one seen only in environments gets ` (in <env>, ...)`), sort, write the requested format and compute the exit code.

## Schemas

- One file per kind, named by the kind in lower case: `group.json`, `groupoverride.json`, `contract.json`, `environment.json`, `policydefinition.json`, `policy.json`, `policybinding.json`, `exemption.json`, `labeldefinition.json`, `ruleset.json`.
- No `$id`; the files refer to each other with relative `$ref` (`group.json` to `policy.json#/properties/spec`). The embedded files are added under one fixed absolute URL (`https://gwr.invalid/v1alpha1/<kind>.json`) before the first `Compile`, and the exported files resolve the same references from disk.
- `group.json` defines the structure of `Group.spec` once without `required` and adds, in a second layer, the required fields and the two rules between fields (`openapi` excludes `wsdl`, `wsdlVersion` needs `wsdl`); `groupoverride.json` refers to the structure only, forbids `policyBindings`, `exemptions` and `rulesets` with `false` schemas, so the finding points to the key, and adds a recursive layer that rejects null everywhere, also inside `config` and `rateLimit`. Items of lists keep their required fields in both. `Policy.spec` has the same split: `policy.json#/$defs/spec` is the structure, `required: [ref]` is added in `policy.json` and in the layer of `group.json`.
- Shared definitions live in the kind files, because the export writes exactly ten files: the name and label-key forms and the URL forms in `group.json`, the policy entry, definition reference, phase and date in `policy.json`, the selector in `policybinding.json`, categories and capabilities in `policydefinition.json`.
- No `oneOf` or `anyOf` in the kind schemas, because a failed one cannot be mapped to one finding; `if`/`then` on a discriminator instead.
- Constraints with a code of their own, in this spec or a later one, stay out of the schemas. The schemas accept any string as `metadata.name`, `metadata.environment`, a key of a name-keyed map, `owner`, a phase, a selector expression, `Contract.spec.client` and `api`, and `scope.api` and `scope.client`; every definition-reference form in every reference field; any combination of `ref`, `policy`, `config`, `directions`, `id` and `phase` in an entry outside `Policy.spec`, plus `category` and `oneOf` in `PolicyBinding.require`, and `place` in every `PolicyBinding`; an exemption without `expires`; `reason` and `replacement` whatever `suspended` and `mode` say; a signer with both or neither key form or subject form; a `verify` class without `signers`; `upstreamTls` with an `http` upstream; any integer as a `version`. Types stay in the schemas: `credential.version: "x"` is `SCHEMA`, `version: 0` is `CLIENT_CREDENTIAL_VERSION`.
- The kind schemas are checked with format assertion (`format: date`).
- Every pattern is one keyword that holds the whole form, e.g. the 63-character limit of names as a bounded repetition. Where a form cannot hold its length, as the 253 characters of a host, `maxLength` stands next to it, and its form in `forms` states the length; a test checks this.
- A date has a `pattern` for its form next to `format: date`, so that a validator without format assertion still checks the form.

## Policy config validation

- Each `configSchema` is compiled once per definition, in its own compiler with `DefaultDraft(Draft2020)` and a loader that refuses every URL. A `$schema` other than draft 2020-12, and a `$ref` or `$dynamicRef` that leaves the schema, are reported before compiling; the refusing loader alone does not catch the latter, because URLs below `json-schema.org` never reach it.
- One vocabulary, enabled with `AssertVocabs()`, carries `x-merge`, `x-type` and `x-from` into the compiled schema and checks their values. Its schema refers to the meta-data, format-annotation and content vocabularies, because an active vocabulary otherwise narrows the metaschema check.
- "Without `required`" prunes the error tree: drop `Required` and `DependentRequired` errors; drop a group, reference or `allOf` when all its causes are dropped; drop a failed `anyOf` or `oneOf` as a whole when one of its branches is dropped completely.
- Credential and file properties are found by walking the compiled schema and the instance together, independent of the validation result. One masking function serves all outputs.

## Files

- One collector owns location, existence and use for every field that names a file: `openapi` and `wsdl` of an API, `x-type: file`, `openapi` of a rule, `upstreamTls.ca`, `keyless.trustedRoot`.
- A path is resolved from the directory of the file that names it: the file of the override for a value from `group.<env>.yaml`. It must stay inside the input of its resource: below the directory the input names, or below the directory of the file if the input names a file, and, where inputs are nested, a file that belongs to the input under the longest-path rule. Otherwise it is `FILE_LOCATION`, and so is an absolute path or a path with a segment that is a symbolic link (checked with `Lstat` per segment). A named file outside the inventory, e.g. next to a file input, is read when it is named; a named file that cannot be read is exit code 2.
- An `-f` resource that replaces a loaded one resolves its paths from the directory of the replaced resource's file, inside that file's input. An added `-f` resource resolves them from the directory of the `-f` file, or from the working directory for `<stdin>`, and only an absolute path is `FILE_LOCATION`.
- Existence is checked segment by segment against the directory listings, so letter case counts on every file system.
- A file is used if any loaded document names it, also one left out, a part that a `SCHEMA` finding marks unknown, and the resources of every environment whatever `--env` selects, or if a used document refers to it.
- `FILE_UNUSED` looks only at the `.yaml` and `.yml` data files below directory inputs. For data files only a syntax error counts as not valid YAML; anchors or duplicate keys in an OpenAPI document are fine. An unparsable `.yaml` that is used as a data file loses its `LOAD_YAML`, one that is not used keeps it and gets no `FILE_UNUSED`; until the Files stage exists, every unparsable one keeps its `LOAD_YAML`.
- `internal/document` lists the files a document refers to: `$ref` with a file part in YAML and JSON, `location` and `schemaLocation` of `import` and `include` in WSDL and XSD, relative `extends` in rule files. The format is detected by content. URLs are ignored, cycles are handled, and an unreadable document refers to nothing.

## Scope

- Scope maps a unit to a set of environments. A finding is reported when one of its units is in scope for the variant it was seen in. A finding in a `GroupOverride` or an `Environment` belongs to the variant of its environment. Rules never see the scope, only the context mode.
- The context is always the inputs, so the scope is computed after indexing: `--group` from the loaded groups, `-f` from the piped identities, and `--changed-files` by resolving each line to an absolute path and looking it up among the inventory and the named files that were read. A resource file selects by the kinds of the resources it holds, a used data file by the resources that name it, and a path that does not exist, a file left out by `LOAD_YAML` or one without a readable document by the input it lies in, under the longest-path rule. Contracts that reference a deleted group are found by their `client` and `api`.
- A file unit is in scope when the scope is everything read, when `--changed-files` lists the file, or when it is an `-f` input.
- With `--context platform` the inputs hold the platform and part of the groups. `--changed-files` then selects only the groups the paths name, with their subgroups and contracts: the groups of the resources in a changed resource file, the group of the bound source for a deleted path or a file without readable resources, and the groups that name a used data file; rows that need other groups select nothing more. `SCOPE_UNCHECKED` is reported once per reference into a group that is not loaded and once per client and API `host` in scope, and `CLIENT_ID_DUPLICATE`, `API_HOST_DUPLICATE` and the checks that depend on such a reference are skipped.

## Library facts

Pinned by tests in `internal/source` and `internal/schema`, except the facts under Others and format assertion, which are pinned in the section that first uses them.

**`go.yaml.in/yaml/v4` v4.0.0**

- Read with `yaml.NewLoader(reader)` and `Load(&node)` until `io.EOF`. Not `yaml.Load`, which rejects zero or several documents, and not `yaml.Unmarshal`, which ignores later documents. Empty and comment-only input give no document; a lone or trailing `---` gives a document whose root is null.
- A syntax error is a `*yaml.LoadError`; line and column come from its `Mark`.
- For node targets the library checks neither duplicate keys nor aliases. The walk reports a second key with the same text, `Anchor != ""`, `Kind == AliasNode`, a key tagged `!!merge`, `Style&TaggedStyle != 0` or `Tag == "!"`, and a key that is not a scalar.
- Positions are 1-based; the value node has the position of the spec's example finding (`orders-app.invoices.yaml:6:9`).
- The converter works by tag: `!!str` and `!!timestamp` keep their text, so dates stay strings; `!!bool`, `!!null`; numbers by decoding that one scalar. `off` and `yes` are strings. An integer between the int64 and uint64 limits resolves as `!!int` with a `uint64` value, a larger one as `!!float`. The converter reports an integer outside the int64 range as `SCHEMA`, whether it resolved as `!!int` or as a `!!float`. A `!!float` is decided by its exact text (underscores removed, parsed as a rational): an integer outside the range is `SCHEMA`, `1e20` too. An integer of the range that float64 rounds up to 2^63, such as `9223372036854775807.0`, is kept as int64. A number with a fractional part that float64 would round to an integer, such as `100000000000000000000.5`, is passed on as `json.Number`, which the library compares exactly, so it is no integer; the decode stage reads `json.Number` too. `! 5` carries tag `!` without the tagged style.
- The JSON Schema library accepts `1.0` for `type: integer`, as JSON Schema defines; typed decoding therefore starts from the converted value, not from the YAML node.
- A panic of the library is recovered per file and reported as `LOAD_YAML`.

**`github.com/santhosh-tekuri/jsonschema/v6` v6.0.3**

- Every compiler sets `DefaultDraft(jsonschema.Draft2020)` and a refusing loader; the default loader reads local files.
- `InstanceLocation` is a token slice. `Required` and `AdditionalProperties` are reported at the parent object. The causes of a `PropertyNames` error are located relative to the key, so gwr places the finding at the key itself.
- The `InstanceLocation` of a `PropertyNames` error is the validator's own slice, not a copy: validating later fields overwrites its tokens, while its length stays right. gwr rebuilds it from the parent error and the `properties` between the two schemas.
- A failed `type`, `const`, `enum` or `format` ends the checks of that value, so it gives one error; `pattern`, `minLength` and `maxLength` are checked together.
- `Error()`, `LocalizedString()` and the output formats contain instance values and are never printed.
- Unknown keywords never fail compilation; a `$schema` of another draft is accepted silently; `format` is an annotation unless asserted.
- URLs below `json-schema.org` are served from the embedded metaschemas without calling the loader.
- A required field added by a `then` is reported at the object, with the `then` in `SchemaURL`.

**Others**

- `golang.org/x/mod/semver` needs the `v` prefix and accepts `v1`; gwr checks the version form itself.
- cobra: `StringSlice` for `--group` and `--env`, `StringArray` for `-f`, `--platform` and `--source`. JSON is written with `SetEscapeHTML(false)`, otherwise `<stdin>` is escaped.
- `go test ./... -update` fails in packages that do not define the flag, and benchmarks do not run in `go test ./...`; hence the environment variable and the plain timing test below.

## Testing

- **Golden tests:** each directory in `testdata/validate/<case>/` holds an `expected.json` and usually `repo/`, the working directory of the run. The test runs, in process and inside `repo/`, `gwr validate --platform platform/ --source groups/ --format json --now 2027-06-01`, followed by the lines of `args`, and compares `expected.json`; with `expected.txt` or `expected.xml` it runs again with `--format text` or `--format junit`. The two default inputs follow the example arrangement of the spec: a missing `platform/` is replaced by an empty temporary directory, because git keeps none, `--source groups/` is left out without `groups/`, and both are left out if `args` names `--platform` or `--source`. A case without `repo/` runs in its own directory, and its `args` name inputs elsewhere, e.g. those of another case. Paths in `args` and in findings are relative to the working directory of the run. Optional per case: `args` (one argument per line), `stdin`, `exit`, `expected.txt`, `expected.xml`; any other file fails the test. `GWR_UPDATE_GOLDEN=1 go test ./...` rewrites golden files.
- **Each case** is a minimal valid configuration plus one defect, valid under the whole spec, not only under the stages built so far. A later change may alter an earlier `expected.json` only if its pull request names the case and the reason.
- **At least one case per clause of each rule.** A meta test fails when a code that is defined has no case whose `expected.json` contains only that code; from the section Report and acceptance of `tasks.md` on, it also fails when one of the 56 codes of `spec.md` is not defined.
- **`valid-examples`** holds the examples of `spec.md` in the example arrangement, completed where the spec elides: environment `test`, definitions `rate-limit`, `jwt` and `oas-validation` in full, groups `sales` and `sales/orders`, a second contract, the OpenAPI file the example names, full digests and a real public key in the trust example. For criterion 1, another case holds the same resources in another arrangement (other names, `.yml`, several resources in one file, paths of named files adapted), and one more reads those of `valid-examples` with one source per group.
- **Exit code 2:** a table test, one row per case, asserting empty standard output and one line `gwr: …` on standard error.
- **Leak test:** a marker value under a credential property and through every schema error kind is absent from text, JSON and JUnit.
- **Schema export:** a test exports the schemas to a temporary directory, compiles them from disk with the same library and checks that they accept every resource without a `SCHEMA` finding and reject every resource with one, except those for an unknown or missing `kind` and for a value that cannot be represented in JSON (criterion 11).
- **Performance:** a plain test generates 50 groups in up to three levels, 200 clients, 100 APIs and 500 contracts and fails above 2 seconds; it is skipped with `-short` and under the race detector.

## CI

- `make check` on every pull request and on pushes to `main`: `gofmt`, `go vet`, staticcheck (pinned in the Makefile), `go test ./...`, and `make guard-imports`, which fails if the packages behind `validate` import `net/http`, `crypto/tls` or `os/exec`.
- A smoke job builds `gwr` and runs `gwr validate --platform platform/ --source groups/ --now 2027-06-01` inside `testdata/validate/valid-examples/repo`.
- A job `test-offline` runs `go mod download` and builds `gwr`, proves that its sandbox has no network, then runs `go test -count=1 ./...` and the smoke test inside `sudo unshare --net` as the runner user with `GOPROXY=off`. Fallback if that fails on the hosted runner: `docker run --network none`.
