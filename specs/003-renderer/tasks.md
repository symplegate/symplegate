# 003 Tasks

Work through in order, after the tasks of specs 001 and 002. Tick off each task when its tests pass. Tasks marked V1 can wait until the MVP is done.

## Basics

- [x] `go-control-plane` as dependency, pinned Envoy version in one place, checked against `RENDER_ENVOY_VERSION`
- [x] Kind `Gateway`: schema, platform kind in spec 001 and `GatewayOverride` (group "Gateway" of the tasks of spec 011)
- [x] Defaults of the `Gateway` that the renderer reads
- [x] Findings `GATEWAY_GROUP_NOT_LISTED`, `GATEWAY_API_UNSERVED`
- [x] Exit code 2 for an unknown `--gateway` or `--env`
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
- [x] End-to-end fixture with file xDS; tests for client IP, path normalization, error codes, large uploads

## Policies

- [x] Splitting by direction, `RENDER_ORDER`
- [x] Slot assignment and per-route differences, slot count
- [x] Self-check and property test
- [x] Adapter interface, registry, `DEF_ADAPTER_UNKNOWN`, `DEF_ADAPTER_SCHEMA`, adapter schemas in `gwr schema export`
- [x] Adapters `rbac`, `local_ratelimit`, `buffer`
- [x] Adapters `jwt_authn`, `cors` with preflight route, `header_mutation`
- [x] Adapters `gwr.route` with `RENDER_CONFLICT`, `gwr.access_log`, and `gwr.soap_fault` with the error table in three formats and the `custom_response` filter
- [x] Escaping of `%` and regular expressions; fuzz test
- [x] Reserved text for placeholders, range of `timeout`, client ID that is not empty (spec 001)
- [x] JSON document for custom policies, `needs`, `DEF_NEEDS`, `context.logLevel`
- [x] Wasm adapter: VM per digest, failure policy, no-op module in the self-contained bootstrap
- [x] `gwr.contract_rate_limit` with descriptors per plan and per override; limits of plans and contracts must fit the adapter
- [x] `ext_proc` adapter for local services: bodies in full-duplex mode, capabilities, `context.timeoutMs`, `context.onFailure` and the limits for bodies, attributes for the IDs, paths of data files, `RENDER_CONFIG_SIZE`, `RENDER_SERVICE_BUDGET`, `RENDER_SERVICE_ADDRESS`
- [x] Row 2 of the error table with the answers that Envoy refuses
- [x] The `policy_failed` line in every group's HCM
- [x] `internal/policylog` with the log test for all custom policies; log helper for Wasm modules with the catch for crashes; `wasm/` in `make check` and CI
- [ ] `ext_authz` adapter (V1); external services with an address in the `Environment` are part of spec 019

## Credentials and TLS

- [x] Placeholders in the JSON document, `RENDER_CREDENTIAL_TARGET`
- [x] Placeholders in SDS files, manifest entries
- [x] `upstreamTls` with SDS secret and CA, content of `ca`, TLS 1.3, test certificate in the self-contained bootstrap

## Lifecycle, slices, manifest

- [x] Lifecycle headers and `410 api_sunset`, as a SOAP fault if the default route has `gwr-soap-fault`; an API that is gone leaves nothing else in the slice
- [x] All slices, differences, `schedule`; consistency test against runs with `--now`
- [x] Manifest: artifacts (Wasm modules), services, credentials, `agent.minVersion`, fields from `Environment`
- [x] `BUNDLE_AGENT_VERSION` and `BUNDLE_AGENT_BEHIND`
- [x] `RENDER_SUBSCRIPTIONS`, `BUNDLE_SIZE`

## Command and validation

- [x] `gwr render` with inputs and scope options of spec 001, and `partial`: which findings count, also with one API in two gateways, gateway and bundle, previews, output, directories
- [x] `--validation-dir` and `--wasm-dir`, test values
- [x] Golden tests through the command
- [x] `make envoy-validate`, also in the CI job `smoke`: `envoy --mode validate` on every golden case, and on one with a wrong cluster name, which has to fail

## Acceptance

- [x] One golden test case per finding
- [x] Wasm module `gwr-client-contract` in `wasm/policies/`, with the log test; needed for acceptance criteria 6 to 8
- [x] End-to-end tests for acceptance criteria 6 to 15 and 20 to 26, every adapter inside a slot
- [x] Benchmark of acceptance criterion 19
- [x] Set status in `spec.md` to "implemented"

## One CORS policy per route chain

- [x] `RENDER_CONFLICT` for two instances with the filter `cors` in one chain, with the field `the CORS headers`
- [x] `RENDER_ORDER` only for a filter that runs in one direction, one finding per instance, also in a chain whose phases are not certain
- [x] Golden cases: those of `RENDER_ORDER` with two `cors` policies become cases of `RENDER_CONFLICT` or go; one case each for a second `gwr-cors` next to a required one through an `id`, a named policy, a second entry in one list and a replacement
- [x] The property test of acceptance criterion 4 without pairs of filters that cannot be split
- [x] The page of `gwr-cors` and the texts of both codes on the documentation site (spec 012)

## Documentation

- [x] Its pages on the documentation site (spec 012): the policy pages, Gateway error responses, Log formats, Custom policy contract, `gwr render`, How a request passes the gateway, the guides that use policies
