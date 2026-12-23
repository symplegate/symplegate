# 002 Plan

How policy resolution and `gwr explain` are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Module layout

Follows the repository layout in [docs/concept.md](../../docs/concept.md), section "Components and Repository Structure", and builds on the packages of [spec 001](../001-resource-model/plan.md).

```text
internal/selector/       # parse and match label selectors; also used by Gateway selection
internal/resolve/
  resolve.go             # entry point: Resolve(index, env, now, opts) ([]Model, []Finding), one model per slice
  labels.go              # effective labels, label rules
  bindings.go            # binding selection per API and environment
  instances.go           # collect entries per route chain, group, versions, directions, phases
  xmerge.go              # x-merge engine on configuration values
  order.go               # chain order per direction
  checks.go              # forbid, oneOf, dependencies, completeness
  exemptions.go          # matching and applying exemptions
  contracts.go           # contracts per API
  model.go               # resolved model types and JSON encoding
internal/catalog/        # names of the standard policies, for POLICY_NAME_RESERVED
internal/explain/        # text and JSON output of gwr explain
cmd/gwr/explain.go       # cobra command
testdata/resolve/        # one directory per test case
```

## Input and output

Resolution runs after the rules of spec 001, on the index per environment (spec 001 plan, step 5). The index already holds merged groups, decoded resources, definitions by name and version, and named policies by group path and name. The JSON Schemas of all kinds used here, `LabelDefinition` included, exist since spec 001. Resolution adds a lookup from each group to its ancestors.

```go
type Model struct {
    Environment string
    From        time.Time         // start of the slice: reference date or boundary, midnight UTC
    Until       *time.Time        // next boundary; nil for the last slice
    APIs        []API
}

type API struct {
    Ref       Ref               // group path and name
    API       *model.API        // merged entry: host, upstream, hostHeader, upstreamTls, lifecycle; not in the JSON output
    Gone      bool              // after the sunset with afterSunset: gone; Routes then holds only the default route
    Labels    map[string]string
    Bindings  []Ref
    Routes    []RouteChain      // most specific first, default route last
    Contracts []Contract
}

type RouteChain struct {
    Route     *model.Route      // nil for the default route
    Instances []Instance        // sorted by ID
    Request   []string          // instance IDs in execution order
    Response  []string
    Dropped   []string          // ids the route leaves out with drop
}

type Instance struct {
    ID            string
    Definition    *model.PolicyDefinition
    Directions    []Direction
    Phase         map[Direction]Phase
    Config        map[string]any
    Capabilities  []string
    Provides      []string
    Sources       []Source
    ConfigSources map[string]int // JSON pointer -> index in Sources
    Exemption     *AppliedExemption
}

type Source struct {
    Level    Level              // platform, environment, group (with depth and environment flag), api, route
    Resource Ref
    Order    int                // position for sorting within a level
    Node     *yaml.Node         // file, line and column
}
```

`gwr render` (spec 003) consumes `Model` directly and reaches the merged API and the definitions through its pointers. `gwr explain --format json` encodes the same structure; the encoder writes keys in a fixed order so the output is stable.

## Algorithm

For each environment and each API in the context:

1. **Labels:** merge the API's labels with the built-in labels; check labels that have a `LabelDefinition`.
2. **Bindings:** match every platform binding and every binding of each group on the API's group path whose `environments` include the environment. Selectors are parsed once per binding. `Under` compares path segments, not string prefixes.
3. **Route chains:** one per declared route plus the default route.
4. **Collect and group:** skip the API's entries for ids in the route's `drop`; turn every entry into a `Source`, group by `ref:<definition>`, `id:<id>` or `policy:<name>`, check definitions and versions, compute directions and phases (`require[].phase`, `place`, `defaultPhase`).
5. **Merge:** sort the sources of an instance by level rank and order, then fold them with `xmerge.Merge(schema, inherited, value, sameLevel)`. Same-level values are combined first, then applied to the inherited value.
6. **Exemptions:** apply active `skip` and `replace` exemptions; remember which instances were removed by which exemption for `RESOLVE_CONTRACTS_UNENFORCED` and for the `oneOf` rule. Record active `allow` exemptions for step 7, and leave out instances covered by expired ones.
7. **Checks:** `RESOLVE_DROP_REQUIRED` and `RESOLVE_DROP_UNKNOWN` for dropped ids, completeness against the full `configSchema` with defaults, effective capabilities, `forbid`, `oneOf`, dependencies.
8. **Order:** compute the sort key `(phase, level, order)` per direction; reverse the key within each response phase.
9. **Contracts:** filter by environment and slice start, apply plan and overrides.
10. **Slices:** collect the expiry instants after the reference date of all contracts and exemptions of the environment (`expires` plus one day, midnight UTC), add the sunset of every API with `afterSunset: gone`, deduplicate and sort them. For every boundary, copy the previous model and re-resolve only the APIs that an expiring contract or exemption names in `api` or `scope.api` and those whose sunset has passed; all other APIs cannot change.

`Resolve` returns `[]Model`, one per slice. `validate` resolves all slices and keeps findings of later slices that are not in an earlier one, with the suffix "from <date>" of the first slice in which they occur; findings about expiry itself are taken only from slice 0. `render` passes all slices to the renderer.

Entries with findings from spec 001 are dropped in step 4. An API whose `group.yaml`, or that of a group above it, cannot be decoded is skipped.

## x-merge engine

- At compile time of a `configSchema` (spec 001 plan), follow `properties`, `additionalProperties`, `$ref`, `allOf` and `items` from the root and record per set of subschemas that apply to the same property: `x-merge`, `x-type`, `x-from`, `type`, `enum`, `default`. A set that was visited before is not followed again, because a schema may refer to itself. `DEF_MERGE` is checked here.
- `x-type: duration` and `x-type: cidr` become assertions in the vocabulary of the extensions, so that `POLICY_CONFIG`, `PLAN_RATE_LIMIT` and `CONTRACT_OVERRIDE` report their violations without code of their own; `default`, `const`, `enum` and `examples` are checked in the pre-check of the `configSchema`. `net/netip.ParsePrefix` accepts bits behind the length (documented), so compare the result with its `Masked()`.
- `Merge` walks the inherited and the new value together. Objects without `x-merge` recurse; everything else is compared by the comparator of its type.
- Comparators: numbers as `float64` from YAML; durations parsed to `time.Duration`; enums by index; booleans false before true.
- Subsets: equality by canonical JSON for plain items; for `x-type: cidr`, `net/netip.Prefix` containment (`outer.Bits() <= inner.Bits() && outer.Contains(inner.Addr())`).
- The engine returns the merged value and, per JSON pointer, the source index that set it.
- Same-level combination is commutative by construction (min, max, intersection, equality), so the order of bindings within a level never changes the result.

## Findings

- Findings carry the `yaml.Node` of the entry or field and are created with the same type as in spec 001.
- Deduplication by code and node position; the report counts affected route chains and keeps the first in sort order for the message.
- Messages name fields by JSON pointer converted to a dotted path, never by value.

## Reserved names

`internal/catalog` holds the names from the table "Standard policies" of the concept as a Go list. Once `catalog/policy-definitions/` exists, a test compares both: every directory there has the prefix `gwr-` and is on the list. The list may contain more names, because a name is never removed. The definitions themselves are not embedded.

## Testing

- **Golden tests:** `testdata/resolve/<case>/repo/` plus `expected.json` (findings) and, where useful, `explain/<api>.<env>.txt` and `.json`. Run with `--now 2027-01-15`. `go test ./... -update` rewrites golden files.
- **One case per rule** plus `valid-examples`, which extends the repository of spec 001 with the examples of this spec.
- **x-merge table tests:** every type and mode, lower and same level, valid and violating values.
- **Property test:** same-level merging gives the same result for every permutation of bindings.
- **Fuzzing:** `FuzzSelectorParse` for the selector grammar.
- **Determinism:** resolve the valid examples twice and compare the JSON byte for byte.
- **Slices:** table tests for expiry instants and boundaries (same day, past dates, no `expires`). A consistency test resolves every boundary from scratch with `--now` set to its date and compares it with the incrementally computed slice.
- **Benchmark:** the spec 001 benchmark repository extended with 3 environments, groups three levels deep, 10 platform bindings, 20 group bindings, 5 exemptions and 50 contracts with different expiry dates; `validate` stays under 2 seconds.
