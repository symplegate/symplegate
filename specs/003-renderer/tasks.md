# 003 Tasks

Work through in order, after the tasks of specs 001 and 002. Tick off each task when its tests pass. Tasks marked V1 can wait until the MVP is done.

## Basics

- [x] `go-control-plane` as dependency, pinned Envoy version in one place, checked against `RENDER_ENVOY_VERSION`
- [x] Kind `Gateway`: schema, platform kind in spec 001 and `GatewayOverride` (group "Gateway" of the tasks of spec 011)
- [ ] Defaults of the `Gateway` that the renderer reads
- [x] Findings `GATEWAY_GROUP_NOT_LISTED`, `GATEWAY_API_UNSERVED`
- [ ] Exit code 2 for an unknown `--gateway` or `--env`
- [x] Names: joining, shortening, uniqueness; property test
- [x] Canonical YAML from proto messages; determinism test
- [x] `API_ROUTE_PATH` in `gwr validate`
- [x] Until the adapters, `upstreamTls` and the lifecycle are implemented, the renderer returns an error for an API that needs one of them. `gwr render` is added with the last of them
- [x] Field `hostHeader` in spec 001: schema, model, override

## Listeners, routes, clusters

- [x] Public listener and `rds/gwr---ingress.yaml` with `404 unknown_host`
- [x] Group listeners as internal listeners, hairpin clusters with raised limits, HCM settings
- [x] Virtual hosts and routes: matches, order, rewrite, `Host` with `hostHeader`, route names and metadata
- [x] Upstream clusters: DNS or static, TLS with SNI and host name check
- [x] Error format: mapping table in both HCMs
- [ ] End-to-end fixture with file xDS; tests for client IP, path normalization, error codes, large uploads

## Policies

- [x] Splitting by direction, `RENDER_ORDER`
- [x] Slot assignment and per-route differences, slot count
- [x] Self-check and property test
- [x] Adapter interface, registry, `DEF_ADAPTER_UNKNOWN`, `DEF_ADAPTER_SCHEMA`, adapter schemas in `gwr schema export`
- [x] Adapters `rbac`, `local_ratelimit`, `buffer`
- [ ] Adapters `jwt_authn`, `cors` with preflight route, `header_mutation`
- [ ] `ext_proc` request bodies in full-duplex mode, `context.maxRequestBytes` from the size limit policy, `context.timeoutMs` from the definition's `timeout`; `allow_content_length_header` without `modifies-body`; response bodies in the same mode
- [ ] Adapters `gwr.route` with `RENDER_CONFLICT`, `gwr.access_log`, and `gwr.soap_fault` with the error table in three formats and the `custom_response` filter
- [ ] Escaping of `%` and regular expressions; fuzz test
- [ ] JSON document for custom policies, `needs`, `DEF_NEEDS`
- [ ] Logging of custom policies: `logging` in `Gateway`, `context.logLevel`, attributes for the IDs, the `policy_failed` line in every group's HCM
- [ ] Log helper for Wasm modules with the catch for crashes, and the log test for all custom policies
- [ ] Wasm adapter: VM per digest, failure policy, artifacts in the manifest
- [ ] `gwr.contract_rate_limit` with descriptors per plan and per override
- [ ] `ext_proc` adapter for local services, `RENDER_CONFIG_SIZE`, validator data in `files/`
- [ ] `ext_authz` adapter; external services with `RENDER_SERVICE_ADDRESS` (V1)

## Credentials and TLS

- [ ] Placeholders in the JSON document and in SDS files, manifest entries, `RENDER_CREDENTIAL_TARGET`
- [ ] `upstreamTls` with SDS secret and CA (V1)

## Lifecycle, slices, manifest

- [ ] Lifecycle headers and `410 api_sunset`, as a SOAP fault if the default route has `gwr-soap-fault` (V1)
- [ ] All slices, differences, `schedule`; consistency test against runs with `--now`
- [ ] Manifest: artifacts, services, credentials, `agent.minVersion` with `BUNDLE_AGENT_VERSION` and `BUNDLE_AGENT_BEHIND`, fields from `Environment`
- [ ] `RENDER_SUBSCRIPTIONS`, `RENDER_SERVICE_BUDGET`

## Command and validation

- [ ] `gwr render` with inputs and scope options of spec 001, and `partial`
- [ ] `--validation-dir` and `--wasm-dir`, no-op module, test values
- [x] `make envoy-validate` and a CI job: `envoy --mode validate` on every golden case, and on one with a wrong cluster name, which has to fail

## Acceptance

- [ ] One golden test case per finding
- [ ] End-to-end tests for acceptance criteria 6 to 15, every adapter inside a slot
- [ ] Benchmark of acceptance criterion 19
- [ ] Set status in `spec.md` to "implemented"
