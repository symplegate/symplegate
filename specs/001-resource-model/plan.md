# 001 Plan

How `gwr validate` is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Language and libraries

Go is proposed for the whole tool chain: the CLI, the renderer and later the agent and a possible xDS server (`go-control-plane`). It produces a single static binary for pipelines and containers.

| Purpose | Library |
| --- | --- |
| CLI | `github.com/spf13/cobra` v1.10 |
| YAML with line and column | `go.yaml.in/yaml/v4` (`yaml.Node`), the actively developed major version from the maintainers of the archived `gopkg.in/yaml.v3`; it reports the column of syntax errors |
| JSON Schema draft 2020-12 | `github.com/santhosh-tekuri/jsonschema/v6` |
| Semver | `golang.org/x/mod/semver` |

Minimum Go version: 1.26, the oldest release supported upstream in December 2026. The exact tool chain is pinned in `.tool-versions`, which asdf and CI both read.

## Module layout

Follows the repository layout in [docs/concept.md](../../docs/concept.md), section "Components and Repository Structure".

```text
cmd/gwr/                 # main, cobra commands
internal/model/          # Go types per kind, envelope, references
internal/load/           # walk repository, parse YAML, check paths against content
internal/merge/          # apply group.<env>.yaml overrides, keep source positions
internal/schema/         # compile and export the embedded JSON Schemas
schemas/v1alpha1/        # *.json, one file per kind (source of truth)
schemas/schemas.go       # embeds the files for internal/schema
internal/validate/       # rule engine and rules, one file per rule group
internal/report/         # text, JSON, JUnit writers
testdata/validate/       # one directory per test case
```

## Data flow

1. **Load:** walk `platform/` and the tree below `groups/`, parse each file into a `yaml.Node`, check directory and file name against `kind` and the names in the content, record file and positions. Loading errors become findings; the file is skipped for later stages. Then read the `-f` inputs; each of their resources replaces the loaded resource with the same identity or is added.
2. **Schema:** convert each node to a generic value and validate it against the kind's JSON Schema. Map schema errors back to node positions via the instance location (JSON pointer).
3. **Merge:** for each environment, merge `group.<env>.yaml` into `group.yaml`. Every merged value keeps the `yaml.Node` it came from, so later findings point to the override line when the value came from there.
4. **Decode:** decode the base and every merged variant into typed structs in `internal/model`.
5. **Index:** build one index for the base and one per selected environment: groups by path with parent and children, clients by group path and name and by effective `clientId`, APIs by group path and name and by host, contracts by providing group, definitions by name and version, named policies by group path and name.
6. **Rules:** run every rule against each index. A rule is a function `func(*Index, *Context) []Finding`. `Context` carries the validation date and the environment. Findings are deduplicated across environments.
7. **Report:** keep only findings whose resource is in scope (for findings with two resources, one is enough), sort them and write the requested format. Compute the exit code.

The context decides what is loaded in step 1; the scope is a flag on every loaded resource and is used only in step 7, so rules never need to know about it. With `--context platform`, the reference and duplicate rules emit `SCOPE_UNCHECKED` when the other side is not loaded.

Every finding carries the `yaml.Node` of the offending field, so line and column always point to the field, not to the file start.

## Policy config validation

- Each `PolicyDefinition.interface.configSchema` is compiled once and cached by `(name, version)`.
- The schema compiler registers the vocabulary extensions `x-merge` and `x-type` as annotations so that unknown keywords do not fail compilation.
- `x-type: credential` properties are found by walking the compiled schema; their instance values are checked for the `{ credential: <path> }` form and masked before any message is built.
- `x-type: file` properties are resolved relative to the group directory and checked with `os.Stat`.

## Testing

- **Golden tests:** each directory in `testdata/validate/<case>/` contains a `repo/` tree and an `expected.json`. The test runs `validate` with `--now 2027-06-01` and compares JSON output. `go test ./... -update` rewrites golden files.
- **One case per rule** plus `valid-examples` for acceptance criterion 1.
- **No network:** tests run with `GOFLAGS=-mod=vendor` or a populated module cache and are checked in CI with networking disabled.
- **Schema export:** a test exports the schemas to a temp dir and validates all test resources against them with the same library.
- **Performance:** a benchmark generates 50 groups in up to three levels, 200 clients, 100 APIs and 500 contracts and asserts the run takes under 2 seconds.

## CI

- `go vet`, `staticcheck`, `go test ./...` on every pull request.
- A job builds `gwr` and runs `gwr validate testdata/validate/valid-examples/repo` as a smoke test.
