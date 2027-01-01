# 002 Plan

How policy resolution and `spg explain` are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Module layout

Builds on the packages of [spec 001](../001-resource-model/plan.md).

```text
internal/selector/       # parse and match label selectors; also used by Gateway selection
internal/catalog/        # names of the standard policies, for POLICY_NAME_RESERVED
internal/version/        # how messages name this build of spg
internal/schema/         # spec 001; adds the merge view of a configSchema: which keywords apply to which property
internal/resolve/
  labels.go              # effective labels
  selectors.go           # selectors against the label definitions, with their problems
  bindings.go            # bindings with their selector, reach and environments
  targets.go             # what an entry refers to
  form.go                # POLICY_ENTRY_FORM, for the rules and for what is left out
  phases.go              # phase of require and place, per direction
  incomplete.go          # groups whose APIs cannot be resolved, places of unreadable resources
  entries.go             # entries of a list with their place in the cascade
  chains.go              # entry point per API: route chains, drop, order per direction
  instances.go           # group, versions, ids, directions, phases
  value.go               # configuration values with their source, comparison
  merge.go               # x-merge engine, filling in
  verify.go              # full configSchema
  problem.go             # a finding with its places, before scope and suffixes
  name.go                # how a text names a binding or an exemption, with its reason (Name, Said, Say)
  exemptions.go          # exemptions with what they cover and whether an error leaves them without effect
  uses.go                # what the exemptions of an API remove, allow and insert, and the findings about them
  prohibitions.go        # effective capabilities, forbid, allow
  requirements.go        # requirements by category, dependencies, client-identity for plans
  contracts.go           # contracts per API, effective rate limit
  slices.go              # boundaries, sunset, the resolved model of each slice
  route.go               # the route that a method and a path use
internal/explain/        # text and JSON output of spg explain
  explain.go             # what is shown, as types
  text.go, changes.go    # sections and columns, and what changes between two slices
  json.go, config.go     # resolved model, configs and their sources without the values of credentials
internal/validate/       # spec 001; adds the rules that run without resolution and the reporting of RESOLVE_*
  explain.go             # entry points of spg explain: resolves and hands over what is shown
  places.go              # the place of a finding: a location in a document, or a file that is left out
  concerns.go            # which of these places count for an API or a binding
cmd/spg/explain.go       # cobra command
testdata/validate/       # golden cases of both specs, one directory per case
testdata/explain/        # golden output of spg explain
```

`internal/resolve` imports `index`, `model`, `schema`, `selector`, `source` and `finding`, never `validate`, so that `explain` and `render` can call it without the rules.

## Input and output

Resolution runs after the rules of spec 001, on one index per environment (`index.Built.Environments`), which already holds merged groups, decoded resources, definitions by name and version and named policies. It reads the lists of policy entries of the merged resources directly and looks a named policy up the group tree with `NamedPolicy`. The result is the model of spec.md as Go types, plus findings with an ordered list of places:

```go
type Problem struct {
    Code     finding.Code
    Places   []Place                       // in the order of the spec, each with its message; the first one in scope is printed
    About    func(g *model.Group) Said     // the message at the key of the API, the last place, and at the expires of an exemption, with the reasons of its names
    Parts    []*source.Node                // values that take part, for the move to the override
    Bindings []*Binding                    // the bindings that take part, whose selectors may read a label of the override
}
```

`internal/validate/resolution.go` turns the problems of every chain into findings: it masks the message of each place, moves the place to the override, groups the problems by code, places and texts, picks the first place in scope, counts the route chains, keeps the earliest slice per environment and adds the suffixes, then the reasons. A place and the text at the key of an API carry the reasons of the bindings and exemptions that their text names; `internal/resolve` collects them where it writes a name into a text, so a text and its reasons cannot differ. A chain names the exemptions that apply to it (`Chain.Applied`); those that end at the boundary at which a finding first occurs are the last places it may point to. No code in `internal/resolve` knows the scope. What the rules of spec 001 know of a config, e.g. which file a path names and whether it has a finding, comes in through the interface `resolve.Knowledge`.

`spg explain` runs the same analysis as `spg validate`, without a scope, and shows a part of its result, so both can never disagree about a chain. Its findings are chosen in two ways. Those of resolution carry the chain in which they occur, so the shown chains decide. All others only have a position: `places.go` finds the location in the document there, and `concerns.go` decides whether something that is shown was resolved from it, or would be without the error. A `SCHEMA` finding about a missing field states its location itself.

With the chains of an API, resolution returns what each of its exemptions meets (`resolve.Use`). `internal/validate/exemptions.go` judges `EXEMPTION_LEVEL` and `EXEMPTION_UNUSED` from these over all environments of an exemption.

`spg render` (spec 003) uses the model directly and reaches the merged API and the definitions through its pointers. `spg explain --format json` encodes the same structure with a fixed order of keys and masks credentials while encoding.

## Algorithm

For each environment and each API in the context, in the order of the spec's overview:

1. **Labels:** the API's labels plus the built-in labels.
2. **Bindings:** match every platform binding and every binding of each group on the group path whose `environments` include the environment. Selectors are parsed once per binding. `Under` compares path segments, not string prefixes. A binding that is left out marks the APIs in its reach as incomplete.
3. **Entries:** one route chain per declared route plus the default route. Every entry gets its place in the cascade as a sort key (level, resource name, list position), and its id is given here, before `drop` and exemptions.
4. **Exemptions:** match `skip` and `replace` once per API, against the entries of its bindings without any exemption, then remove per route what they cover. The instances without any exemption are built as well for a chain in which one removes something: for the position of a replacement, for `oneOf`, for `RESOLVE_CONTRACTS_UNENFORCED` and `RESOLVE_PLANS_UNENFORCED`, and for the second place of `RESOLVE_DEPENDENCY`. The ids of replacements are given here too, over all routes and with expired exemptions, so that they stay the same on every route and in every slice. Then a route's `drop` leaves out what it names; its findings are judged as if every exemption were active.
5. **Instances:** group, versions, directions, phases; fold the configuration level by level: compare each value of a level with the inherited one, then combine the values of the level; fill in `x-from` and defaults; check the full schema; insert replacements.
6. **Prohibitions:** effective capabilities, `forbid`, `allow`. If an expired `allow` leaves out entries, build the instance again from the rest and check it again.
7. **Order and checks:** sort key `(phase, level, name, position)` per direction, reversed within each response phase; then `oneOf` and dependencies.
8. **Contracts:** filter by environment and slice start, compute the effective rate limit.
9. **Slices:** collect the boundaries of the environment. For every boundary, resolve again only the APIs that an expiring exemption or a sunset names, and filter the contracts again for those that an expiring contract names; all other APIs share the previous result (`Resolver.Slices`).

`validate` goes from slice to slice API by API (`Resolver.Next`), so it passes over boundaries of contracts, because no `RESOLVE_*` depends on a contract. It checks the effective rate limits once per environment, whatever the date.

**Moving a finding to the override** needs the result of the same environment without overrides. It is computed only if a problem occurs in an API whose group, or a group above it, has an override in this environment, then once for all APIs, because a finding that another API has without the overrides does not move, and a place moves to one value for all APIs.

## x-merge engine

- The merge view (`internal/schema/merge.go`) is a set of subschemas per value: `apply` starts at the root and adds what `$ref` and `allOf` lead to, `property`, `others` and `items` step to a named property, a free key and the elements of a list, and `stated` reads a keyword of the set, false if its statements contradict each other. `DEF_MERGE` walks all sets once, because a schema may refer to itself, and walks all keywords once more for what a path reaches in another way.
- `x-type: duration` and `x-type: cidr` become assertions in the vocabulary of the extensions, so that `POLICY_CONFIG`, `PLAN_RATE_LIMIT` and `CONTRACT_OVERRIDE` report their violations without code of their own; `default`, `const`, `enum` and `examples` are checked in the pre-check of the `configSchema`. Which of these values are credential values follows from the pairs of subschemas that can apply to one value (`internal/schema/secrets.go`), because the mark may stand in another subschema than the value. `net/netip.ParsePrefix` accepts bits behind the length (documented), so the result is compared with its `Masked()`.
- Filling in follows a `default` into the maps it brings. `DEF_MERGE` counts these steps for every property and bounds them, so merging needs no bound of its own.
- Numbers are compared as `big.Rat` from the text in YAML, durations as `time.Duration`, enums by index, booleans false before true, files by the named file.
- Subsets: equality of content for plain items; for `x-type: cidr`, containment of `net/netip.Prefix` (`outer.Bits() <= inner.Bits() && outer.Contains(inner.Addr())`).
- Values stay nodes until the end, so every finding has a position and every value its source.

## Reserved names

`internal/catalog` holds the names from the table "Standard policies" of the concept as a Go list; a test compares it with the table. Once `catalog/policy-definitions/` exists, the test of spec 014 compares both: every directory there has the prefix `spg-` and is on the list. The list may contain more names, because a name is never removed. `internal/catalog` embeds no definition; the package `catalog/` does, for `spg catalog import` (spec 014).

## Testing

- **Golden tests:** the harness of spec 001 with cases in `testdata/validate/`; its meta test then requires a case for every code of this spec as well. `spg explain` has its own cases in `testdata/explain/<case>/` with `repo/` and any number of runs, each with `<run>.args`, `<run>.txt` and `<run>.json`. Update with `SPG_UPDATE_GOLDEN=1`.
- **Both commands on every case:** a test runs `spg explain` for each API and each binding of every case in `testdata/validate/`: nothing it lists is missing in `spg validate`, each `RESOLVE_*` finding there is listed for an API, and no output holds the marker of a credential.
- **x-merge table tests:** every type and mode, lower and same level, valid and violating values.
- **Property test:** the names of files and the order in which they are read never change the result. Renaming the bindings of a level without changing their order by name changes only the names in the output. Their order by name does count, because the spec sorts the entries of a level by it.
- **Fuzzing:** `FuzzParse` for the selector grammar.
- **Determinism:** resolve the valid examples twice and compare the JSON byte for byte.
- **Slices:** table tests for expiry instants and boundaries (same day, past dates, no `expires`, year 9999). A consistency test resolves random repositories from scratch at the date of every boundary and compares the result with the incrementally computed slice.
- **Performance:** the test of spec 001, extended as criterion 25 states; `validate` stays under 2 seconds.
