# 019 Tasks

Work through in order. Parts A and B can run in two sessions at the same time; C needs both, D needs C (plan, Order). Tick off each task when its tests pass. Tasks marked "owner" are steps of the owner of the repository, not code.

## Specs first

- [x] Spec 001: `Environment.spec.services` in the text, the table of named files and the findings `ENV_SERVICE_TLS` and `ENV_SERVICE_UNUSED`; the test that counts the codes
- [x] Spec 003: External services with the address, the cluster, `authority` and the rule for files; the phase of E-02
- [x] Spec 003: How the rule is enforced names the packages of the SDK; the full rule for `detail`; "the proxy-wasm SDK" wherever it means that one
- [x] Spec 010: the library is `sdk/extproc`, also in the plan and the tasks
- [x] Spec 010: the variables `SPG_PROC_ADDRESS` and `SPG_PROC_TLS_*`
- [x] Spec 012: the rows of the pages; Checks, 4; the shortcode `example`
- [x] Spec 013: Dependabot reads `/sdk`; `sdk/NOTICE` and its check
- [x] Spec 015: the tag family `sdk/v…`, checked before the push; the SDK in What a release publishes, Order of a release, Candidates and The first release; the pattern `sdk/*` in the ruleset for tags of its tasks

## A: the SDK

- [x] Move `internal/policylog`, `internal/extproc` and `wasm/policy` into `sdk/`, with their tests; `sdk/go.mod` without a `replace`
- [x] The line writer moves to a package below `sdk/internal/`; `policylog.Report`; `policytest.Host.Started`
- [x] `sdk/internal/probe`; the agent keeps `internal/probe`; a test compares the exit codes of the two
- [x] `sdk/go.mod` has `go 1.26.0`, and a test holds the line
- [x] `sdk/NOTICE`, compared with the root's by `make licenses` (criterion 20)
- [x] `policytest.StartWasm` and `CheckWasm`, with a test on three built files (criterion 19)
- [x] Root module: the requirement and the `replace`; `wasm/go.mod` requires only the SDK
- [x] `spg-client-contract`, the probe module and both validators import the SDK (criterion 4)
- [x] `scripts/guard-imports.sh`: no proxy-wasm module in `go.mod`, `go.sum` and the binaries of the root module, nothing of the root module below `sdk/` (criteria 3 and 5)
- [x] Test: the versions of the shared libraries in `go.mod` and `sdk/go.mod` are equal
- [x] `make check` enters `sdk/`; Dependabot reads `/sdk`
- [x] `scripts/consumer.sh` with two modules under `test/consumer/`, in `make check` (criteria 1 to 3)
- [x] Release: `scripts/release-check.sh` knows the tag family `sdk/v…`; one script checks a tag in the clone before it is pushed; `make release-test` fetches the SDK by a tag (criterion 6)
- [x] `release.yml`: `sdk/**` starts it; a job for the SDK with `contents: read` and `actions: read`; the job `artifact` leaves these tags out

## B: a service of its own

- [x] `services` in `environment.json`, with examples in `testdata`
- [x] `ENV_SERVICE_TLS` and `ENV_SERVICE_UNUSED`; `tls.ca` as a named file (criterion 7)
- [x] `DEF_ADAPTER_SCHEMA` for a file in a definition without `local` (criterion 9)
- [x] Render: the cluster from the address, with TLS and the client certificate; `authority`; nothing in the workload and nothing under `services` of the manifest (criterion 8)
- [x] `connection_keepalive` on these clusters: a question before a call after 10 s of silence
- [x] Tests with Envoy: every row of the table, a connection that dies silently, and a new address (criterion 10)
- [x] `sdk/extproc`: `SPG_PROC_ADDRESS`, `SPG_PROC_TLS_CERT`, `SPG_PROC_TLS_KEY`, `SPG_PROC_TLS_CLIENT_CA`; no data files in this mode; half a configuration is refused, and the files are read again every minute; `handshake_failed`; the end of a connection after 5 minutes (criterion 11); the server accepts the questions of `connection_keepalive`
- [x] Generated pages: the findings and the schema of `Environment`

## C: examples, trial, demo

- [x] Owner: the first tag `sdk/v0.1.0-rc.1`, once parts A and B are on `main` and the name is final; checked in the clone before the push
- [x] `examples/policies/country-allow-list` and `response-stamp`, with tests, scripts and definitions
- [x] `examples/policies/json-depth-limit`, `request-tag` and `word-filter`, with tests, scripts, definitions and `deploy/`
- [x] `examples/policies/configuration/`: one API that uses all five
- [x] The consumer check builds the examples and runs `CheckWasm` against the file of `country-allow-list`; `test/consumer/` goes
- [x] Test: `response-stamp` and `request-tag` import no package of Symplegate (criterion 15)
- [x] The trial in `test/e2e/render`, run by `make e2e-validators` (criterion 12)
- [x] `scripts/code-changed.sh`: `site/examples/external-policies/` counts as code, as `examples/` does; spec 001, plan, CI
- [x] The cluster tests apply `word-filter/deploy/kubernetes.yaml` with a server-side dry run
- [x] Owner: the tags of the new candidates of `spg-client-contract` and both validators, each pushed on its own
- [x] The digests of the new candidates in the catalog (criterion 16)
- [x] Owner: `chart/v0.1.0-rc.2`, if the chart knows new keys of the values, before the `spg` that writes them
- [x] Owner: a further candidate of `spg`, `v0.1.0-rc.2` as things stand, once these digests are on `main`; `v0.1.0` follows part D
- [x] `sign.sh` of each example, `verify.sh` and `mirror.sh` of the platform, `apply.sh` and `up.sh` of `word-filter`; the demo and the cluster tests run them
- [x] `scripts/demo.sh` and `make demo`, as a step of the job `pod` (criterion 13)
- [x] Write the results of the demo into the spec, marked as tested

## D: the pages

- [x] The shortcode `example` reads `examples/policies/`, and `site.yml` starts on `examples/**`; the example of Policies moves to `site/examples/policy-model/`
- [x] The trial records its answers and lines below `site/examples/external-policies/trial/`, and `SPG_UPDATE_GOLDEN=1 make e2e-validators` rewrites them; `TestExamplePolicies` writes the documents below `documents/`, and `make golden-update` rewrites them
- [x] `site/examples/external-policies/commands.yaml` with the keys `source` and `recorded` of `TestSiteExamples` (criterion 14)
- [x] `test/site`: no typed block on the pages of the spec; nothing left over (criterion 17)
- [x] For authors: Choose how to build a policy, Build a Wasm policy, Publish a Wasm module, Build a policy as a service, Publish a service image, Build a policy without the SDK, Log from a policy. Build a Wasm policy and Log from a policy start from the drafts of the documentation session (`feature/wasm-guides-draft`)
- [ ] For platform teams: Adopt a policy from another repository, Run Wasm policies, Add a service to the pod of the gateway, Run a policy service of its own (criterion 18)
- [ ] Reference: Custom policy contract, published, whose typed document gives way to the recorded documents of the examples; SDK; Environment
- [ ] Deploy to Kubernetes names definitions in `policyContainers`; it and Import and adapt the policy catalog link the new pages
- [ ] Publish the pages; the spec gets the status implemented
