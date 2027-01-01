# 011 Tasks

Work through in order, after the tasks of spec 001. The group "Gateway" is needed by spec 003 as well; if spec 003 is implemented first, it takes over that group. Tick off each task when its tests pass. Tasks marked V1 can wait until the MVP is done.

## Gateway

- [x] Schemas for `Gateway` and `GatewayOverride` as platform kinds, `secretStore.auth.audience` in `Environment`; `spg schema export`
- [x] `GatewayOverride` with the reference `metadata.gateway`, its merge, `REF_NOT_FOUND`, `OVERRIDE_ENVIRONMENT`, `apis` refused
- [x] Quantities for memory, versions from image tags
- [x] Defaults, quantities for CPU
- [x] `agent.ca` with the file rules of spec 001, `GATEWAY_CA`
- [x] `bundles` in the `Gateway`: `groups` and `except`, names, repositories; `GatewayOverride` with `bundle`; findings `GATEWAY_BUNDLE_EXCEPT`, `GATEWAY_REPOSITORY_DUPLICATE`
- [x] Findings `GATEWAY_BUNDLE_MISSING`, `GATEWAY_BUNDLE_OVERLAP`
- [x] `--bundle` for `render`: scope
- [x] `--bundle` for `workload render`: scope, merged overrides on standard error
- [x] The name of the bundle in the manifest (spec 005)
- [x] The name of the bundle in the push receipt (`TestPushReceipt`) and the agent configuration (`TestNamedBundle`) (specs 004 and 005)
- [x] `spg gateway list` with bundles and hosts
- [x] `logging` with levels, its references
- [x] `logging` has no effect on the workload output
- [x] `policyContainers`; finding `GATEWAY_POLICY_CONTAINER`
- [x] Findings `GATEWAY_AGENT_VERSION`, `GATEWAY_PORT`, `GATEWAY_SERVICE_UNKNOWN`, `GATEWAY_ENVOY_MEMORY`; `spg validate` checks every gateway in every environment, with each of its bundles
- [x] Findings `GATEWAY_SERVICE_MISSING`, `GATEWAY_SOURCE` from the resolved route chains, in every slice
- [x] Scope options, summary line and `spg explain` for both kinds (specs 001 and 002)

## Pod

- [x] Local services: collection by `service`, largest resources, ports, users, byte budgets
- [x] Containers, probes, `preStop`, volumes, projected token, optional volumes
- [x] Hardening settings (R-14) for every container and the pod
- [x] Memory and CPU, default for Envoy from the budgets, `--concurrency`
- [x] Golden test for the example of the spec

## Configuration

- [x] Bootstrap with admin socket, internal listener extension, file sources, overload manager and connection limit; `envoy --mode validate` in CI
- [x] Type of the agent configuration shared with spec 004; mapping of all fields, `trust` reduced to `bundle` and `wasm`
- [x] Escaping of `$`, property test
- [x] `WORKLOAD_ENV_SIZE`
- [x] `WORKLOAD_SECRET_STORE`

## Command and formats

- [x] `spg workload render` with `--platform`, `--source`, `--gateway` (optional with a single `Gateway`, as in `render`), `--env`, `--format`, `-o`, `--findings`
- [x] Format `containers`
- [x] Format `helm-values`
- [x] Test of `helm-values` with the template of the spec and Helm 3 and 4
- [x] Format `kustomize-patch`
- [x] Test of `kustomize-patch` on a minimal Deployment
- [x] Format `kubernetes` with ServiceAccount, Deployment, Service and NetworkPolicy
- [x] Server-side dry run of `kubernetes`
- [x] Documentation: template lines for an own chart, order of workload and bundle changes, sizing, `fs.inotify.max_user_instances`

## Cluster tests

- [x] `make cluster` in CI, as a step of the job `pod`: a cluster, a namespace that enforces `restricted`, the agent of spec 004 and stand-ins for the services
- [x] Start order, access rights, restart of a service, draining, overload answer, connection limit, network policy, metrics, two bundles
- [x] One API goes through the OpenAPI validator of spec 010; the stand-ins stay for what they measure (plan, Cluster tests)

## V1

- [ ] `agent.status` in the agent configuration (spec 004)
- [ ] `spg workload verify` (C-10), with a spec of its own
- [ ] Format for the admission policy (I-08, spec 007)

## Acceptance

- [x] One test case per finding
- [x] All acceptance criteria of the spec

## Documentation

- [x] Its pages on the documentation site (spec 012): `Gateway`, `GatewayOverride`, `spg workload render`, Gateways and workloads, Define gateways, Deploy to Kubernetes, the two tutorials with a gateway
