# 001 Plan

How `gwr validate` is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Language and libraries

Go is proposed for the whole tool chain: the CLI, the renderer and later the agent and a possible xDS server (`go-control-plane`). It produces a single static binary for pipelines and containers.

| Purpose | Library |
| --- | --- |
| CLI | `github.com/spf13/cobra` v1.10 |
| YAML with line and column | `gopkg.in/yaml.v3` (`yaml.Node`) |
| JSON Schema draft 2020-12 | `github.com/santhosh-tekuri/jsonschema/v6` |
| Semver | `golang.org/x/mod/semver` |

Minimum Go version: 1.24.

## Module layout

```text
cmd/gwr/                 # main, cobra commands
internal/model/          # Go types per kind, envelope, references
internal/load/           # walk repository, parse YAML, map directory to kind
internal/schema/         # embedded JSON Schemas per kind, export
internal/schema/kinds/   # *.json, one file per kind (source of truth)
internal/validate/       # rule engine and rules, one file per rule group
internal/report/         # text, JSON, JUnit writers
testdata/validate/       # one directory per test case
```

## Data flow

1. **Load:** walk `platform/` and `domains/*/`, parse each file into a `yaml.Node`, record file path and positions. Loading errors become findings; the file is skipped for later stages.
2. **Schema:** convert each node to a generic value and validate it against the kind's JSON Schema. Map schema errors back to node positions via the instance location (JSON pointer).
3. **Decode:** decode valid nodes into typed structs in `internal/model`.
4. **Index:** build an index by `(kind, domain, name)` and, for definitions, by `(name, version)`.
5. **Rules:** run every rule against the index. A rule is a function `func(*Index, *Context) []Finding`. `Context` carries the validation date.
6. **Report:** sort findings and write the requested format. Compute the exit code.

Every finding carries the `yaml.Node` of the offending field, so line and column always point to the field, not to the file start.

## Policy config validation

- Each `PolicyDefinition.interface.configSchema` is compiled once and cached by `(name, version)`.
- The schema compiler registers the vocabulary extensions `x-merge` and `x-type` as annotations so that unknown keywords do not fail compilation.
- `x-type: credential` properties are found by walking the compiled schema; their instance values are checked for the `{ credential: <name> }` form and masked before any message is built.

## Testing

- **Golden tests:** each directory in `testdata/validate/<case>/` contains a `repo/` tree and an `expected.json`. The test runs `validate` with `--now 2027-06-01` and compares JSON output. `go test ./... -update` rewrites golden files.
- **One case per rule** plus `valid-concept-examples` for acceptance criterion 1.
- **No network:** tests run with `GOFLAGS=-mod=vendor` or a populated module cache and are checked in CI with networking disabled.
- **Schema export:** a test exports the schemas to a temp dir and validates all test resources against them with the same library.
- **Performance:** a benchmark generates 500 resources and asserts the run takes under 2 seconds.

## CI

- `go vet`, `staticcheck`, `go test ./...` on every pull request.
- A job builds `gwr` and runs `gwr validate testdata/validate/valid-concept-examples/repo` as a smoke test.
