# 004 Tasks

Work through in order. Tick off each task when its tests pass. Bundle reading and signature verification come from spec 005 and must exist first.

## Setup

- [x] Add `cmd/gwr-agent` with configuration loading, signal handling and the HTTP server (no logic yet)
- [x] `GWR_AGENT_CONFIG` and `GWR_ENVOY_BOOTSTRAP`: parse, defaults, checks; `AGENT_CONFIG`, `AGENT_BOOTSTRAP`
- [x] Write the bootstrap by atomic rename

## Envoy admin client

- [x] Client over the Unix socket: `/ready`, `/stats` with filter, `/stats/prometheus`, `/server_info`, `POST /drain_listeners?graceful`
- [x] Fake admin server for tests with scripted answers

## Bundle source

- [x] Resolve the environment tag by HEAD request; registry auth file; `allowedSources`; `AGENT_REGISTRY`, `AGENT_SOURCE`
- [x] Local OCI image layout as source (`bundle.layout`)
- [ ] Checks of spec 005 steps 1 to 6 with the agent's status codes; `limits` while unpacking
- [x] Bundle signatures per `trust.verify.bundle`: `enforce`, `warn`, `off`, no referrers request without trust; also for `bundle.layout`; `AGENT_SIGNATURE`, `gwr_agent_signature_checks_total`
- [ ] Store the valid signature in the state and verify it after a container restart; `AGENT_STATE_SIGNATURE`
- [ ] Wasm module signatures per `trust.verify.wasm`, cached per digest (V1); `AGENT_ARTIFACT_SIGNATURE`

## Credentials

- [x] `Store` interface; `file` and `env` stores
- [x] Expected value formats; `AGENT_CREDENTIAL_MISSING`, `AGENT_CREDENTIAL_MALFORMED`, `AGENT_SECRET_STORE`
- [x] Missing client credentials: empty list only for that client, never on an unreachable store (decided, open question 2)
- [x] `vault` store in the MVP: Kubernetes login before a run, KV version 2, mount from the first segment of `pathPrefix` (decided, open questions 3 and 6)
- [x] Pinned credential versions: read on bundle load and `/sync` only, and again with every refresh while they are missing
- [x] Certificates (S-07): formats `pem-certificate` and `pem-private-key`, one read per path and version, PEM and key checks, `AGENT_CERTIFICATE_EXPIRED`, expiry metric; `file` store reads a directory as one field per file (`tls.crt`, `tls.key`)

## Apply

- [x] Final content: placeholder replacement, `version_info`, comparison with disk
- [x] Atomic file writer with `fsync` and rename
- [x] Stages 1 to 5 with confirmation via statistics; `AGENT_ENVOY_UNAVAILABLE`, `AGENT_ENVOY_REJECTED`, `AGENT_ENVOY_TIMEOUT`, `AGENT_ENVOY_WARMING`, `AGENT_STORAGE`
- [x] Rollback in the same order, from the files on the disk
- [ ] A mark on the final files that Envoy refused, which are not tried again
- [x] A change without Envoy, also the first one, later confirmation
- [x] Wasm modules by digest in the CNCF layout; validator data under `<group-path>/@<digest>/`, never replaced in place
- [x] Removal of xDS files outside the effective state, and of modules and data directories that the applied bundle does not list (spec, Removals)

## Upgrades and versions

- [x] Own version and supported `formatVersion`s compiled in; `agent.minVersion` check with `AGENT_VERSION`; unknown fields ignored with `AGENT_FORMAT_UNKNOWN_FIELD`; `AGENT_FORMAT` for unknown format versions
- [ ] `envoy.version` check before writing; `server_info` version parsing; `AGENT_ENVOY_VERSION`, `AGENT_ENVOY_MISMATCH`
- [ ] Agent version, formats and Envoy version in `/status`, `gwr_agent_build_info` and status records
- [ ] Golden bundles of every release as test inputs; later agents must write byte-identical files for them
- [ ] Presence record `<environment>-presence-<pod>` every `status.presenceInterval` (V1, optional, with status records)

## Time slices

- [ ] Build the file sets of all slices on load; checks cover every slice
- [ ] Effective slice for now; apply it directly on load, first apply and restart
- [ ] Boundary timer plus wall-clock check on every poll tick; `Clock` interface for tests
- [ ] `AGENT_SLICE_REJECTED`; slice in state, `/status`, metrics and status records

## Running

- [ ] Sync loop with poll, refresh and drift ticks, jitter and backoff
- [ ] `429` with `Retry-After`, exponential backoff per remote, `gwr_agent_registry_throttled_total`
- [ ] State in `/var/lib/gwr/`; continue after an agent restart without the registry
- [ ] Credential rotation: rewrite only affected files
- [ ] Envoy restart detection via the modification time of `admin.sock`
- [ ] Drift check; `AGENT_DRIFT`; `gwr_agent_in_sync`
- [ ] `/envoy/drain` on `drainListen`: drain once, `/envoy/ready` 503, no more writes, answer after `drainTime` (acceptance criterion 24)

## Status

- [ ] `/ready`, `/healthz`, `/envoy/ready`, `/status`, `/sync` with rate limit
- [ ] Metrics as in the spec
- [x] `/envoy/metrics` from `/stats/prometheus?usedonly`: streamed, gzip, 503 without the admin socket (acceptance criterion 29; its counters in the end-to-end tests)
- [ ] JSON logs without values
- [ ] Status records in the status repository (V1, only with `status.repository`); `AGENT_STATUS_RECORD`
- [ ] Signed status records with `status.signingKey`: key from the secret store, signature referrer before the tag; `AGENT_STATUS_SIGN`, `gwr_agent_status_records_total` (spec 007, I-14)

## Acceptance

- [ ] Unit tests for every status code
- [ ] Write order and partial-write tests
- [ ] Leak test for credential values
- [ ] End-to-end tests with the pinned Envoy, a local registry and a Vault dev server, incl. the assessed points listed in the plan
- [ ] End-to-end test without a route to the Kubernetes API
- [ ] Set status in `spec.md` to "implemented"

## Documentation

- [ ] Its pages on the documentation site (spec 012): Agent, Secrets and credentials, Operate a gateway
