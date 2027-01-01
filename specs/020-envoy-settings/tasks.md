# 020 Tasks

Work through in order. Tick off each task when its tests pass. Nothing starts before the phase is decided (spec, open question 1).

## Specs first

- [ ] Spec 001: `envoy.raw` in the schemas of `Gateway` and `GatewayOverride`
- [ ] Spec 011: `envoy.raw` accepted; the bootstrap and the arguments take `arguments`, `runtime` and `bootstrap`; which keys cause a rollout; the four findings with their rows in When a rule runs
- [ ] Spec 003: the renderer merges the fragments; the check file holds the bootstrap of the workload; the four findings for `validate` and `render`
- [ ] The test of the finding codes in `cmd/gwr` knows the four new codes

## Checks

- [ ] `internal/raw`: the generated imports of the Envoy API; the size of the binary before and after is noted in the pull request
- [ ] The walk along the descriptors: unknown field, unknown type, wrong form (criterion 5)
- [ ] The table of protected fields, the accepted arguments and the name of a static cluster (criterion 6)
- [ ] `REF_NOT_FOUND` for a group or an API in `groups` (criterion 8)
- [ ] `GATEWAY_RAW`, also with `--strict` (criterion 9)

## Merge

- [ ] The merge with its table tests
- [ ] Listeners: `publicListener`, `allGroups`, `groups` (criterion 1)
- [ ] Clusters: `allGroups`, `groups`, `apis` (criterion 1)
- [ ] `GATEWAY_RAW_INVALID` in `validate` and `render` (criterion 7)
- [ ] A `Gateway` without `raw` gives the bytes of today; an override changes one environment (criteria 3 and 4)

## Workload

- [ ] The layer `raw`, the fragment `bootstrap`, the arguments (criterion 2)
- [ ] The check file holds the bootstrap (criterion 10)

## With Envoy

- [ ] A changed fragment of one group ends only its streams (criterion 11)
- [ ] PROXY protocol, WebSocket, and the limits of a cluster (criterion 12)
- [ ] The runtime value of `gwr` wins (criterion 13)

## Documentation

- [ ] Spec 012: the guide "Set an Envoy option that has no field" and `envoy.raw` in the reference of the `Gateway`
- [ ] Every finding has a test case and a line in the reference of the findings (criterion 14)
