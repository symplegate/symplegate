# 002 Plan

How policy resolution and `gwr explain` are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Module layout

Builds on the packages of [spec 001](../001-resource-model/plan.md).

```text
internal/selector/       # parse and match label selectors; also used by Gateway selection
internal/catalog/        # names of the standard policies, for POLICY_NAME_RESERVED
internal/version/        # how messages name this build of gwr
internal/schema/         # spec 001; adds the merge view of a configSchema: which keywords apply to which property
internal/resolve/
  resolve.go             # entry point, one model per environment and slice
  labels.go              # effective labels
  selectors.go           # selectors against the label definitions, with their problems
  bindings.go            # bindings with their selector, reach and environments
  unresolved.go          # groups whose APIs cannot be resolved
  entries.go             # collect entries per route chain in the order of the cascade
  instances.go           # group, versions, ids, directions, phases, drop
  xmerge.go              # x-merge engine on configuration values, provenance
  complete.go            # filling in, full configSchema
  exemptions.go          # match and apply exemptions
  checks.go              # forbid, oneOf, dependencies
  order.go               # chain order per direction
  contracts.go           # contracts per API, effective rate limit
  slices.go              # boundaries
  model.go               # types of the resolved model
internal/explain/        # text and JSON output of gwr explain
internal/validate/       # spec 001; adds the rules that run without resolution and the reporting of RESOLVE_*
cmd/gwr/explain.go       # cobra command
testdata/validate/       # golden cases of both specs, one directory per case
testdata/explain/        # golden output of gwr explain
```

`internal/resolve` imports `index`, `model`, `schema`, `selector`, `source` and `finding`, never `validate`, so that `explain` and `render` can call it without the rules.

## Input and output

Resolution runs after the rules of spec 001, on one index per environment (`index.Built.Variants()`), which already holds merged groups, decoded resources, definitions by name and version and named policies. `EntryList` and `NamedPolicy` give the entries and the lookup up the group tree. The result is the model of spec.md as Go types, plus findings with an ordered list of places:

```go
type Problem struct {
    Code   *finding.Code
    Places []Place          // in the order of the spec; the first one in scope is printed
    Text   string           // message without suffixes; part of the identity
    API    model.Ref        // the chain it occurs in
    Route  RouteKey
    From   time.Time        // start of the slice
}
```

`internal/validate` turns problems into findings: it groups them by code, place and text, counts the route chains, keeps the earliest slice per environment, moves a finding to the override, picks the first place in scope and adds the suffixes. No rule in `internal/resolve` knows the scope.

`gwr render` (spec 003) uses the model directly and reaches the merged API and the definitions through its pointers. `gwr explain --format json` encodes the same structure with a fixed order of keys and masks credentials while encoding.

## Algorithm

For each environment and each API in the context, in the order of the spec's overview:

1. **Labels:** the API's labels plus the built-in labels.
2. **Bindings:** match every platform binding and every binding of each group on the group path whose `environments` include the environment. Selectors are parsed once per binding. `Under` compares path segments, not string prefixes. A binding that is left out marks the APIs in its reach as incomplete.
3. **Entries:** one route chain per declared route plus the default route. Every entry gets its place in the cascade as a sort key (level, resource name, list position), and its id is given here, before `drop` and exemptions.
4. **Exemptions:** match `skip` and `replace` against all entries of the chain at once, then remove what they cover. Removed entries stay known, for the position of a replacement, for `oneOf`, for `RESOLVE_CONTRACTS_UNENFORCED` and for `drop`.
5. **Instances:** group, versions, directions, phases; fold the configuration level by level: compare each value of a level with the inherited one, then combine the values of the level; fill in `x-from` and defaults; check the full schema; insert replacements.
6. **Prohibitions:** effective capabilities, `forbid`, `allow`. If an expired `allow` leaves out entries, build the instance again from the rest.
7. **Order and checks:** sort key `(phase, level, name, position)` per direction, reversed within each response phase; then `oneOf`, dependencies, `drop`.
8. **Contracts:** filter by environment and slice start, compute the effective rate limit.
9. **Slices:** collect the boundaries of the environment. For every boundary, resolve again only the APIs that an expiring exemption or a sunset names, and filter the contracts again for those that an expiring contract names; all other APIs share the previous result.

`validate` passes over boundaries of contracts only, because no `RESOLVE_*` depends on a contract.

**Moving a finding to the override** needs the result of the same environment without overrides. It is computed only for an API that has a problem, whose place lies in a `group.yaml` and one of whose groups has an override in this environment.

## x-merge engine

- The merge view (`internal/schema/merge.go`) is a set of subschemas per value: `apply` starts at the root and adds what `$ref` and `allOf` lead to, `property`, `others` and `items` step to a named property, a free key and the elements of a list, and `stated` reads a keyword of the set, false if its statements contradict each other. `DEF_MERGE` walks all sets once, because a schema may refer to itself, and walks all keywords once more for what a path reaches in another way.
- `x-type: duration` and `x-type: cidr` become assertions in the vocabulary of the extensions, so that `POLICY_CONFIG`, `PLAN_RATE_LIMIT` and `CONTRACT_OVERRIDE` report their violations without code of their own; `default`, `const`, `enum` and `examples` are checked in the pre-check of the `configSchema`. Which of these values are credential values follows from the pairs of subschemas that can apply to one value (`internal/schema/secrets.go`), because the mark may stand in another subschema than the value. `net/netip.ParsePrefix` accepts bits behind the length (documented), so the result is compared with its `Masked()`.
- Numbers are compared as `big.Rat` from the text in YAML, durations as `time.Duration`, enums by index, booleans false before true, files by the named file.
- Subsets: equality of content for plain items; for `x-type: cidr`, containment of `net/netip.Prefix` (`outer.Bits() <= inner.Bits() && outer.Contains(inner.Addr())`).
- Values stay nodes until the end, so every finding has a position and every value its source.

## Reserved names

`internal/catalog` holds the names from the table "Standard policies" of the concept as a Go list; a test compares it with the table. Once `catalog/policy-definitions/` exists, a test compares both: every directory there has the prefix `gwr-` and is on the list. The list may contain more names, because a name is never removed. The definitions themselves are not embedded.

## Testing

- **Golden tests:** the harness of spec 001 with cases in `testdata/validate/`; its meta test then requires a case for every code of this spec as well. `gwr explain` has its own cases in `testdata/explain/<case>/` with `repo/`, `args` and `expected.txt` or `expected.json`. Update with `GWR_UPDATE_GOLDEN=1`.
- **x-merge table tests:** every type and mode, lower and same level, valid and violating values.
- **Property test:** the names of files and the order in which they are read never change the result. Renaming the bindings of a level without changing their order by name changes only the names in the output. Their order by name does count, because the spec sorts the entries of a level by it.
- **Fuzzing:** `FuzzParse` for the selector grammar.
- **Determinism:** resolve the valid examples twice and compare the JSON byte for byte.
- **Slices:** table tests for expiry instants and boundaries (same day, past dates, no `expires`, year 9999). A consistency test resolves every boundary from scratch with `--now` set to its date and compares it with the incrementally computed slice.
- **Performance:** the test of spec 001, extended as criterion 25 states; `validate` stays under 2 seconds.
