# 002 Tasks

Work through in order, after the tasks of spec 001. Tick off each task when its tests pass. Each section from "Definitions" on is one pull request. The changes in other specs that the table in [spec.md](spec.md) lists are made in the pull request that needs them, before the code.

## Spec

- [x] Settle the open points of the draft in `spec.md`; status "approved"
- [x] Traceability example in `docs/concept.md`

## Definitions

Spec 001 has already written the JSON Schemas of all kinds this spec uses, with their fields.

- [x] Compare the schemas of `LabelDefinition`, `Policy`, `PolicyBinding`, `Exemption` and `PolicyDefinition`, and `drop` on declared routes, with this spec; close gaps; the `id` of an entry has the name pattern (spec 001 first)
- [x] Finding `DEF_FACT_UNPROVIDED`
- [x] `internal/catalog` with the names of the standard policies; finding `POLICY_NAME_RESERVED` for definitions, named policies and `id`
- [x] Check values of `x-type: duration` and `x-type: cidr` in configs, plans, contract overrides and in the definition itself (spec 001 only accepts the keywords)
- [x] Merge view of a `configSchema`: find `x-merge`, `x-type`, `x-from`, `type`, `enum` and `default` of a property through `$ref` and `allOf`; finding `DEF_MERGE` for a keyword that merging does not find, for contradictions and for unsupported types

## Labels, selectors and bindings

- [x] `internal/selector`: parse the short form `<value>`, `In`, `NotIn`, `Exists`, `DoesNotExist`, `Under`; match against a label map; fuzz test
- [x] Effective labels per API and environment, built-in labels including `gatewright.org/version`
- [x] Findings `LABEL_VALUE`, `LABEL_RESERVED`, `LABEL_MISSING`, `SELECTOR_SYNTAX`, `SELECTOR_VALUE`, also for the selector of a `Ruleset`
- [x] Match platform bindings and the bindings of every group on the API's group path per environment
- [x] `environments: []` is none in a binding, an exemption and a contract (spec 001 first)
- [x] Findings `BINDING_EMPTY`, `BINDING_PHASE`, `BINDING_ONEOF_CATEGORY`, `BINDING_NO_MATCH`

## Instances

- [x] Route chains for declared routes and the default route; collect entries in the order of the cascade; look up named policies up the group tree
- [x] Group into instances by `ref`, `id` and `policy`; ids with suffixes; versions, directions and phases per instance, incl. `place`
- [x] Left-out entries and bindings, unknown configuration, incomplete chains, APIs that are not resolved
- [x] x-merge engine with comparators for numbers, durations, enums, booleans, files, subsets and networks; provenance per property
- [x] Fill in `x-from` and defaults; completeness against the full `configSchema`
- [x] `drop` on routes
- [x] Order per direction, response reversed within a phase
- [x] Reporting: places of a finding, grouping, suffixes for route chains and environments, move to the override, scope (spec 001 first)
- [x] Findings `RESOLVE_AMBIGUOUS`, `RESOLVE_VERSION_CONFLICT`, `RESOLVE_LOCKED`, `RESOLVE_LOOSENED`, `RESOLVE_CONFLICT`, `RESOLVE_CONFIG`, `RESOLVE_DROP_REQUIRED`, `RESOLVE_DROP_UNKNOWN`
- [x] x-merge table tests and the property test on files and their order

## Exemptions and checks

- [x] Active exemptions per environment and instant, matching by API, route, definition and level
- [x] `skip` and `replace`, position and id of the replacement, `oneOf` satisfied by a replacement
- [x] Effective capabilities with `when` and `directions`; `forbid` by capability and definition
- [x] `allow` for prohibitions; leave out entries after an expired `allow`
- [x] Category requirements and dependencies
- [x] Definition `gwr-client-contract` and binding `client-contract` in the example repository and in every test repository with plans or contracts (spec 001 first)
- [x] Findings `EXEMPTION_NOT_EXEMPTIBLE`, `EXEMPTION_LEVEL`, `EXEMPTION_SCOPE`, `EXEMPTION_ROUTE_NOT_FOUND`, `EXEMPTION_DIRECTION`, `EXEMPTION_UNUSED`, `RESOLVE_FORBIDDEN`, `RESOLVE_REQUIRE_FORBID_CONFLICT`, `RESOLVE_ALLOW_EXPIRED`, `RESOLVE_REQUIREMENT_UNMET`, `RESOLVE_DEPENDENCY`, `RESOLVE_CONTRACTS_UNENFORCED`

## Contracts and time slices

- [x] Contracts per API and environment: filter by environment and slice start, status, credential reference
- [x] Effective rate limit from plan, overrides and defaults; `CONTRACT_OVERRIDE` for the result (spec 001 first)
- [x] Expiry instants (`expires` plus one day, midnight UTC) and boundaries per environment
- [x] Slices: one model per boundary, re-resolving only the APIs that an expiring exemption or a sunset names, and filtering the contracts of those that an expiring contract names
- [x] Sunset with `afterSunset: gone` as a boundary, `gone: true` in the model
- [x] `gwr validate`: resolve every slice per environment, report findings of later slices with "from <date>"
- [x] `--changed-files` and `summary` for bindings, exemptions and definitions (spec 001 first)
- [x] Consistency test: every incrementally computed slice equals a full resolution at its date

## Command

- [x] `gwr explain <group-path>:<api> [<method> <path>]`: route selection, `--env`, `--slices`, exit codes, findings
- [x] Text output with `labels`, `bindings`, `exemptions`, chains, `contracts` and `changes`
- [x] JSON output with a fixed order of keys
- [x] `gwr explain --binding`: matched APIs per environment
- [x] Mask values of `x-type: credential` properties in all outputs

## Acceptance

- [ ] Test repository with all examples of this spec, golden `explain` output per route and environment
- [ ] One golden test case per rule; the codes of both specs are exactly the defined ones
- [ ] Determinism test
- [ ] Performance: 3 environments, groups three levels deep, 10 platform and 20 group bindings, 5 exemptions and 50 contracts with different expiry dates on the spec 001 benchmark repository, under 2 seconds
- [ ] Every acceptance criterion names its test
- [ ] Set status in `spec.md` to "implemented"
