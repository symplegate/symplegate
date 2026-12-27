# 011 Tasks

Work through in order, after the tasks of spec 001. The group "Gateway" is needed by spec 003 as well; if spec 003 is implemented first, it takes over that group. Tick off each task when its tests pass. Tasks marked V1 can wait until the MVP is done.

## Gateway

- [x] Schemas for `Gateway` and `GatewayOverride` as platform kinds, `secretStore.auth.audience` in `Environment`; `gwr schema export`
- [x] `GatewayOverride` with the reference `metadata.gateway`, its merge, `REF_NOT_FOUND`, `OVERRIDE_ENVIRONMENT`, `apis` refused
- [x] Quantities for memory, versions from image tags
- [ ] Defaults, quantities for CPU
- [x] `agent.ca` with the file rules of spec 001, `GATEWAY_CA`
- [x] `bundles` in the `Gateway`: `groups` and `except`, names, repositories; `GatewayOverride` with `bundle`; findings `GATEWAY_BUNDLE_EXCEPT`, `GATEWAY_REPOSITORY_DUPLICATE`
- [x] Findings `GATEWAY_BUNDLE_MISSING`, `GATEWAY_BUNDLE_OVERLAP`
- [x] `--bundle` for `render`: scope
- [ ] `--bundle` for `workload render`: scope, merged overrides on standard error
- [x] The name of the bundle in the manifest (spec 005)
- [ ] The name of the bundle in the push receipt and the agent configuration (specs 004 and 005)
- [x] `gwr gateway list` with bundles and hosts
- [x] `logging` with levels, its references
- [ ] `logging` has no effect on the workload output
- [x] `policyContainers`; finding `GATEWAY_POLICY_CONTAINER`
- [x] Findings `GATEWAY_AGENT_VERSION`, `GATEWAY_PORT`, `GATEWAY_SERVICE_UNKNOWN`, `GATEWAY_ENVOY_MEMORY`; `gwr validate` checks every gateway in every environment, with each of its bundles
- [x] Findings `GATEWAY_SERVICE_MISSING`, `GATEWAY_SOURCE` from the resolved route chains, in every slice
- [x] Scope options, summary line and `gwr explain` for both kinds (specs 001 and 002)

## Pod

- [ ] Local services: collection by `service`, largest resources, ports, users, byte budgets
- [ ] Containers, probes, `preStop`, volumes, projected token, optional volumes
- [ ] Hardening settings (R-14) for every container and the pod
- [ ] Memory and CPU, default for Envoy from the budgets, `--concurrency`
- [ ] Golden test for the example of the spec

## Configuration

- [ ] Bootstrap with admin socket, internal listener extension, file sources, overload manager and connection limit; `envoy --mode validate` in CI
- [ ] Type of the agent configuration shared with spec 004; mapping of all fields, `trust` reduced to `bundle` and `wasm`
- [ ] Escaping of `$`, property test; `WORKLOAD_ENV_SIZE`
- [ ] `WORKLOAD_SECRET_STORE`

## Command and formats

- [ ] `gwr workload render` with `--platform`, `--source`, `--gateway` (optional with a single `Gateway`, as in `render`), `--env`, `--format`, `-o`, `--findings`
- [ ] Format `containers`
- [ ] Format `helm-values`, test with the template of the spec and Helm 3 and 4
- [ ] Format `kustomize-patch`, test on a minimal Deployment
- [ ] Format `kubernetes` with ServiceAccount, Deployment, Service and NetworkPolicy, server-side dry run
- [ ] Documentation: template lines for an own chart, order of workload and bundle changes, sizing, `fs.inotify.max_user_instances`

## Cluster tests

- [ ] CI job with a cluster, a namespace that enforces `restricted`, and stand-ins for agent and services
- [ ] Start order, access rights, restart of a service, draining, overload answer, connection limit, network policy, metrics
- [ ] Replace the stand-ins with agent (spec 004) and validators (spec 010) once they exist

## V1

- [ ] `agent.status` in the agent configuration (spec 004)
- [ ] `gwr workload verify` (C-10), with a spec of its own
- [ ] Format for the admission policy (I-08, spec 007)

## Acceptance

- [ ] One test case per finding
- [ ] All acceptance criteria of the spec

## Documentation

- [ ] Its pages on the documentation site (spec 012): `Gateway`, `GatewayOverride`, `gwr workload render`, Gateways and workloads, Define gateways, Deploy to Kubernetes, the two tutorials with a gateway
