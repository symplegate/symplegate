# 002 Tasks

Work through in order, after the tasks of spec 001. Tick off each task when its tests pass.

## Schemas

- [ ] JSON Schema for the optional `LabelDefinition` in `schemas/v1alpha1/`, loaded from `platform/label-definitions/<name>.yaml`; label keys and values with the name pattern
- [ ] Fields of `Policy`, `PolicyBinding` and `PolicyExemption` as in this spec, incl. entry `id`, `place`, `binding`, `mode: allow`, `scope.api` in both forms and `phase` as string or map
- [ ] `PolicyDefinition.interface.provides` and `requires` as free fact names with the name pattern; finding `DEF_FACT_UNPROVIDED`
- [ ] `drop` on declared routes
- [ ] `x-type: duration` and `x-type: cidr` as schema annotations

## Labels and selectors

- [ ] `internal/selector`: parse the short form `<value>`, `In`, `NotIn`, `Exists`, `DoesNotExist`, `Under`; match against a label map; fuzz test
- [ ] Effective labels per API and environment, built-in labels
- [ ] Findings `LABEL_VALUE`, `LABEL_RESERVED`, `LABEL_MISSING`, `SELECTOR_SYNTAX`, `SELECTOR_VALUE`

## Bindings and instances

- [ ] Match platform bindings and the bindings of every group on the API's group path per environment
- [ ] Route chains for declared routes and the default route
- [ ] Collect entries with level and order, group into instances by `ref`, `id` and `policy`; look up named policies up the group tree
- [ ] Versions, directions and phases per instance, incl. `place`
- [ ] `drop` on routes; findings `RESOLVE_DROP_REQUIRED`, `RESOLVE_DROP_UNKNOWN`
- [ ] Findings `BINDING_EMPTY`, `BINDING_PHASE`, `BINDING_ONEOF_CATEGORY`, `BINDING_NO_MATCH`, `RESOLVE_AMBIGUOUS`, `RESOLVE_VERSION_CONFLICT`

## Configuration

- [ ] x-merge engine with comparators for numbers, durations, enums, booleans, subsets and CIDRs
- [ ] Provenance per property
- [ ] Completeness against the full `configSchema` with defaults
- [ ] Findings `DEF_MERGE`, `RESOLVE_LOCKED`, `RESOLVE_LOOSENED`, `RESOLVE_CONFLICT`, `RESOLVE_CONFIG`

## Exemptions

- [ ] Active exemptions per environment and instant, matching by API, route, definition and level
- [ ] `skip` and `replace`, position of the replacement, `oneOf` satisfied by a replacement
- [ ] `allow` for prohibitions; leave out instances of expired `allow` exemptions with `RESOLVE_ALLOW_EXPIRED`
- [ ] Findings `EXEMPTION_NOT_EXEMPTIBLE`, `EXEMPTION_LEVEL`, `EXEMPTION_SCOPE`, `EXEMPTION_ROUTE_NOT_FOUND`, `EXEMPTION_DIRECTION`, `EXEMPTION_UNUSED`

## Checks and order

- [ ] Effective capabilities with `when` and `directions`
- [ ] `forbid` by capability and definition; findings `RESOLVE_FORBIDDEN`, `RESOLVE_REQUIRE_FORBID_CONFLICT`
- [ ] Category requirements; finding `RESOLVE_REQUIREMENT_UNMET`
- [ ] Order per direction, response reversed within a phase
- [ ] Dependencies; findings `RESOLVE_DEPENDENCY`, `RESOLVE_CONTRACTS_UNENFORCED`

## Contracts

- [ ] Contracts per API and environment: filter by environment and slice start, status, plan with overrides, credential reference

## Time slices

- [ ] Expiry instants (`expires` plus one day, midnight UTC) and boundaries per environment
- [ ] Slices: one model per boundary, re-resolving only the APIs named by expiring contracts and exemptions
- [ ] Consistency test: every incrementally computed slice equals a full resolution at its date

## Commands

- [ ] `gwr validate`: resolve every slice per environment, report findings of later slices with "from <date>", deduplicate findings
- [ ] `gwr explain <group-path>:<api> [<method> <path>]`: route selection, comma-separated `--env`, text and JSON output, `changes` section, `--slices`, exit codes
- [ ] `gwr explain --binding`: matched APIs per environment
- [ ] Mask values of `x-type: credential` properties in all outputs

## Acceptance

- [ ] Test repository `valid-examples` with all examples of this spec, golden `explain` output per route and environment
- [ ] One golden test case per rule
- [ ] x-merge table tests and same-level permutation test
- [ ] Determinism test
- [ ] Benchmark: 3 environments, groups three levels deep, 10 platform and 20 group bindings, 5 exemptions and 50 contracts with different expiry dates on the spec 001 benchmark repository, under 2 seconds
- [ ] Set status in `spec.md` to "implemented"
