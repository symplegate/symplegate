# 004 Agent

Status: implemented

`spg-agent` runs as a native sidecar next to the official Envoy image. It writes the Envoy bootstrap, follows the environment tag of its gateway in the OCI registry, verifies and loads bundles and Wasm modules, inserts credential values from the secret store and writes the files that Envoy reads via file-based xDS. It checks that Envoy accepted every file and restores the previous files if Envoy rejects one. It switches to the next time slice of a bundle when its instant has passed, so contracts and exemptions expire on time without a pipeline run. It is the only component that reads the secret store.

This spec defines the agent's configuration, its lifecycle, how it applies bundles and credentials, its endpoints, metrics and status codes, and how it reports status to the pipeline.

Background: [docs/concept.md](../../docs/concept.md), sections "Delivery" and "Components and Repository Structure". Time slices are defined in [spec 002](../002-policy-resolution/spec.md), section "Time slices". The bundle format is defined in [spec 005](../005-bundle-format/spec.md), signatures in [spec 007](../007-artifact-signing/spec.md). This spec builds on it and lists the changes it needs there under "Changes needed in other specs".

## Requirements covered

The phase column is a proposal.

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| E-04 | Load artifacts | Wasm modules by digest, validator data from the bundle | MVP (validator data since open decision 3) |
| E-05 | Sources | OCI registry and local OCI image layout only (E-05 narrowed, decided) | MVP |
| E-06 | Checksums are mandatory | every file, layer and module checked by digest | MVP |
| E-07, I-05, I-06 | Verify signatures, approved sources only | bundle and Wasm signatures as configured in `Environment.trust` (spec 007, opt-in), `allowedSources` | MVP for bundles, V1 for Wasm modules |
| E-08 | Swap at runtime without dropping connections | new modules and data under new paths, then the route files that use them; LDS only when listeners change | V1 |
| E-09 | Local cache | state directory survives agent restarts; new pods start from a registry mirror in the cluster (decided) | V1 |
| E-12 | Validator data at runtime | data written before the configuration that references it | MVP (open decision 3) |
| S-01, S-06 | References instead of values, no secrets in outputs | values only in the files for Envoy, never in logs, metrics or status | MVP |
| S-02 | Sources: file and environment variable | `file` secret store; `env` for local runs | MVP |
| S-03 | Sources: Vault and others | `vault` secret store | MVP for Vault (decided) |
| S-04 | Rotation without restart | periodic refresh, previous hash stays valid | MVP (built with this spec) |
| S-07 | Client certificates towards backends | formats `pem-certificate` and `pem-private-key`, checks, rotation, expiry metric | V1 |
| R-05 | Last valid configuration stays active | checks before writing, rollback when Envoy rejects | MVP |
| R-06 | Changes without restart, graceful draining | per-file updates in stages; `/envoy/drain` for Envoy's `preStop` hook | MVP |
| R-09 | Ready only after configuration is loaded | `/ready` and `/envoy/ready` | MVP |
| R-10 | Admin interface only via Unix socket | the agent is the only other user of the socket; it only reads, except for the drain on shutdown | MVP |
| O-05 (part) | Envoy's own metrics | `/envoy/metrics` | MVP (decided, Andreas, 2026-12-23); metrics per client and policy V1 |
| R-14 | Hardened pod | only the agent holds the ServiceAccount token and the Vault token | MVP |
| C-04 | `push --wait` | optional status records (decided) | V1 |
| I-14 | Signed status records (spec 007) | `status.signingKey`, see Status records | V1, with status records |
| G-07 | Detect drift | in-sync state per agent, file integrity check | V1 |
| G-12 | Promotion rules | applied state in the receipt (proposal) | V1 |
| – | Expiry of contracts and exemptions on time, without a pipeline run (decided, spec 002) | time slices | with contract expiry |
| – | Upgrades of agent, Envoy and bundle format without misread configuration (concept, Versions and Releases) | Upgrades and versions (decided) | MVP |

## Scope

In scope:

- The configuration the agent receives from the workload.
- Startup, running, on-demand sync, restarts and shutdown.
- Applying a bundle: stages, write order, confirmation, rollback, removing old files.
- Switching between the time slices of a bundle.
- Credentials: secret stores, expected value format, refresh, missing values, client certificates towards backends.
- Upgrades of the agent, of Envoy and of the bundle format (decided).
- Wasm modules, validator data and the agent's state.
- Endpoints, metrics, logs and status codes.
- Optional status records for `push --wait`, drift and promotion (decided).

Out of scope:

- Bundle format, manifest, placeholders and how time slices are stored (spec 005).
- Signature format, trust configuration and verification modes (spec 007).
- Which slices exist and what they contain (spec 002, rendered by spec 003).
- How Envoy resources are rendered (spec 003).
- Pod spec, volumes, UIDs, probes as Kubernetes YAML and the bootstrap ([spec 011](../011-workload/spec.md)).
- Local validators and the ext_proc library ([spec 010](../010-validators/spec.md)).
- Creating secrets, hashes and certificates: done outside Symplegate (decided).
- xDS over gRPC instead of files (later stage, R-13).

## Overview

```text
Pod
├── validators   native sidecars, optional, start first
├── spg-agent    native sidecar
│   ├── pulls    bundle (environment tag) and Wasm modules (digest) from the OCI registry
│   ├── reads    credential values from the secret store
│   ├── writes   /etc/envoy/generated/   bootstrap, xDS files, Wasm modules
│   │            /etc/spg/files/         validator data
│   └── uses     /var/run/envoy/admin.sock   readiness, statistics, drain on shutdown
└── envoy        official image, reads the files, admin interface only via Unix socket
```

The agent is not a controller: it reads no Symplegate resources, does not talk to the Kubernetes API and is not an xDS server (decided, concept). It contacts exactly three things: the OCI registry, with the hosts that it names in its answers (spec 005, Registry access) (decided, Andreas, 2026-12-27), the secret store and Envoy's admin socket.

## Configuration

The workload (`spg workload render`) passes two environment variables to the agent container and no command-line flag. `--root <directory>` is for local runs and tests: it stands in front of every fixed path (decided, Andreas, 2026-12-28). `--version` prints the version and ends the program, as `spg --version` does (spec 001): `spg-agent v0.1.0`, or `spg-agent (no release)` and the commit. `--probe` starts no agent. It asks the one that runs with the same configuration for `/ready` and ends with 0 after an answer 200, otherwise with 1. The health check of the image calls it ([spec 016](../016-helm-and-compose/spec.md)).

| Variable | Content |
| --- | --- |
| `SPG_ENVOY_BOOTSTRAP` | Envoy bootstrap as YAML (decided, concept) |
| `SPG_AGENT_CONFIG` | agent configuration as JSON |

```yaml
# SPG_AGENT_CONFIG, shown as YAML
gateway: main
environment: prod
envoy:
  version: 1.40.2                # from Gateway.spec.envoy.image
bundle:
  repository: registry.internal/symplegate/bundles/main
  pollInterval: 10s              # from Gateway.spec.agent, per environment
registry:
  authFile: /var/run/secrets/spg/registry/config.json
  allowedSources:
    - registry.internal/symplegate/bundles/main
    - registry.internal/gateway/policies/
caBundle: "-----BEGIN CERTIFICATE-----\n..."   # from Gateway.spec.agent.ca, optional
trust:                           # from Environment.spec.trust (spec 007), optional
  signers:
    - name: config-pipeline-prod
      publicKey: "-----BEGIN PUBLIC KEY-----\n..."
  verify:
    bundle: { signers: [config-pipeline-prod] }
secretStore:                     # copy of Environment.spec.secretStore
  type: vault
  address: https://vault.internal:8200
  auth: { method: kubernetes, role: gateway-agent }
  pathPrefix: kv/gateway
credentials:
  refreshInterval: 15m           # from Gateway.spec.agent, per environment
confirmTimeout: 2m
status:                          # V1, optional
  repository: registry.internal/symplegate/status/main
```

| Field | Required | Rule |
| --- | --- | --- |
| `gateway`, `environment` | yes | the agent refuses bundles whose manifest names another gateway or environment |
| `envoy.version` | yes | version of the pod's Envoy image, e.g. `1.40.2`, rendered by the workload from `Gateway.spec.envoy`; see Upgrades and versions |
| `bundle.name` | no | name of the bundle, if the gateway has several (decided, Andreas, 2026-12-23, spec 011); the agent refuses a bundle whose manifest has another name, or a name if this field is missing |
| `bundle.repository` | one of the two | one repository per gateway, or per named bundle, in the form of `--to` (spec 005): with a host that has a dot or a port or is `localhost`, and without a tag |
| `bundle.layout` | one of the two | directory with an OCI image layout instead of a registry, for `spg run` (C-05), tests and operation without a registry (R-12) |
| `bundle.tag` | no | default: the value of `environment`; with `bundle.layout` it is the `org.opencontainers.image.ref.name` in `index.json` (spec 005, Layout) (decided, Andreas, 2026-12-27) |
| `bundle.pollInterval` | no | default `30s`, from `5s` to `24h`; see Load on registry and secret store |
| `registry.authFile` | no | registry credentials in Docker config format, mounted from a Kubernetes Secret (decided); without it the agent pulls anonymously. The agent looks at the file before every poll and every try and logs in again if it changed; a missing or invalid file is `AGENT_REGISTRY`, because the Secret can come later (decided, Andreas, 2026-12-28). Workload identity of cloud registries comes later |
| `registry.allowedSources` | yes | repositories, each with everything below it (spec 011, Agent configuration, Sources); the bundle repository and every artifact in the manifest must match one |
| `caBundle` | no | PEM with CA certificates for the registry and the secret store, in addition to the public ones, which the agent's image holds; `spg workload render` embeds the file `Gateway.spec.agent.ca` (decided, Andreas, 2026-12-23; spec 011) |
| `trust` | no | copy of `Environment.spec.trust` (spec 007), reduced to the classes the agent verifies (`bundle`, `wasm`) and their signers, with the trusted roots of keyless signers embedded by `spg workload render` (spec 011); without it, or for a class not listed under `verify`, nothing is verified (decided) |
| `secretStore` | yes | copy of `Environment.spec.secretStore` (spec 001), passed through by the workload |
| `credentials.refreshInterval` | no | default `15m`, from `1m` to `24h`; see Load on registry and secret store |
| `confirmTimeout` | no | default `2m`, from `1s` to `24h`, for each wait. Envoy compiles new Wasm modules on the thread that answers the admin socket: five Go modules take 41 to 46 s with one CPU (tested) (decided, Andreas, 2026-12-28) |
| `status.repository` | no | V1, optional; without it the agent writes no status records, see Status records |
| `status.presenceInterval` | no | V1, with status records: default `10m`; how often the agent renews its presence record, see Status records |
| `status.signingKey` | no | V1, with status records: full path of the private signing key in the secret store; without it records are unsigned (spec 007, I-14) |
| `limits` | no | `bundleBytes` (default 64 MiB) is the sum of the contents of all files in the layer after unpacking, without the headers of the archive, `files` (10000) their number, `wasmBytes` (32 MiB) the size of one module. `spg render` reports a bundle above the defaults of the first two (`BUNDLE_SIZE`, spec 005) (decided, Andreas, 2026-12-27) |
| `listen` | no | address of the HTTP endpoints, default `:8081` |
| `drainListen` | no | address of `/envoy/drain` only, default `:8082`; separate so that a NetworkPolicy can close it to other pods (see Security) |
| `drainTime` | no | default `30s`, whole seconds up to `24h`, better not below `15s` (see Stages); must equal Envoy's `--drain-time-s`, which the workload renders from the same value |

- **A mistake is an error.** An unknown field, a `null`, a value outside its range, `listen` equal to `drainListen`, a signer that `trust` does not define: the agent exits with `AGENT_CONFIG`. It names the first field that it cannot read, or else every value that breaks a rule, in one line. An unknown field is no sign of a newer `spg`, because agents are upgraded first (see Upgrades and versions). `status` is unknown until status records exist (V1) (decided, Andreas, 2026-12-28).
- **A time** is a whole number followed by `ms`, `s`, `m` or `h`, such as `30s`.
- **What the agent does not verify yet, it says.** `trust.verify.wasm` and keyless signers come later (spec 007). The agent accepts both and reports each as `AGENT_CONFIG` with the level warning at its start: it does not check modules, and a keyless signer makes no signature valid (decided, Andreas, 2026-12-28).

Paths are fixed by convention and are the same in every pod:

| Path | Written by | Read by |
| --- | --- | --- |
| `/etc/envoy/generated/` | agent | Envoy |
| `/etc/spg/files/` | agent | validators |
| `/var/run/envoy/admin.sock` | Envoy | agent |
| `/var/run/spg/proc/<service>.sock` | validators | Envoy; the agent only checks that it exists |
| `/var/lib/spg/` | agent | agent only |
| `/var/run/secrets/spg/vault/token` | kubelet (projected ServiceAccount token) | agent only |

The bootstrap must not contain placeholders. The agent checks that it is a YAML mapping without `${spg:` and exits with `AGENT_BOOTSTRAP` otherwise.

## Lifecycle

### Startup

1. Read and check the configuration. On error log `AGENT_CONFIG` and exit with code 1; Kubernetes restarts the container.
2. Write `/etc/envoy/generated/bootstrap.yaml` by atomic rename.
3. If `/var/lib/spg/state.json` exists, the agent container restarted while the pod kept running. The agent checks the stored bundle as if it came from a registry, with its signature (spec 007). If the state is damaged, or if the signature does not hold under `enforce`, it reports `AGENT_STATE_SIGNATURE`, discards the state and continues with step 4. Under `warn` it reports `AGENT_SIGNATURE` and keeps the state. Then it compares the files on disk and in Envoy with the state (see Drift), switches to the effective time slice if a boundary passed meanwhile, and continues with Running (decided, Andreas, 2026-12-28).
4. Otherwise resolve the environment tag and apply the bundle as described in If Envoy does not run. The agent logs in to the secret store before its first read, so a bundle without credentials needs no store (decided, Andreas, 2026-12-28).
5. `/ready` returns 200 once the files are written, or match the state. It stays 503 as long as one of them is missing. Kubernetes then starts Envoy. The validators already run: they stand before the agent in the pod, because step 4 requires their sockets (tested, spec 011).

If step 4 fails, `/ready` stays 503, and the agent tries again as described in When a refused bundle is tried again. The new pod does not start; existing pods keep serving.

- **An Envoy that runs already.** `/ready` only holds back the start of Envoy. If one answers on the admin socket when the agent starts, or later, `/ready` returns 200 at once. Until then Kubernetes counts the agent as not ready, and with it the whole pod (documented in source v1.34.0, `prober_manager.go` and `generate.go`). An agent that restarts while the registry is down would otherwise take a gateway out of service that works. `spg_agent_in_sync` stays 0 until the agent has done its work (decided, Andreas, 2026-12-28).
- **A discarded state** says nothing against an Envoy that runs at that moment: its files came from that state. `/envoy/ready` therefore goes on answering for it (decided, Andreas, 2026-12-28).
- **Values after a restart.** The state holds no values, so the agent reads them again. As long as the files match, it needs none of them, and `/ready` does not wait for the store. If a file has to be written, the agent reads all values first. A time slice that began meanwhile waits for them as well, because without them the agent could not go back. It reports `AGENT_SECRET_STORE`, and `spg_agent_in_sync` is 0 (decided, Andreas, 2026-12-28).
- **A time slice that began while the agent was away** comes first, and `/ready` waits for it. It stops waiting once the slice cannot come: the store fails, a value for the slice is missing, or Envoy refused it before the restart. Kubernetes then starts Envoy with the slice of before (decided, Andreas, 2026-12-28).
- **Files that are gone while the state is there,** for example after a restart of the node, which empties memory volumes: the agent writes them again (decided, Andreas, 2026-12-28). The value in such a file can be lost for good: Envoy refused the newer one, and the store no longer has the older one. The agent then writes the file with the newer one, as in a new pod, so that Envoy starts and serves the other hosts (decided, Andreas, 2026-12-28).

### Running

| Every | The agent |
| --- | --- |
| `bundle.pollInterval` (30 s) | resolves the environment tag to a digest with a HEAD request on the manifest and applies the bundle if the digest differs from the applied one and is not marked as rejected |
| `credentials.refreshInterval` (15 min) | reads all credential values without a pinned version, and the pinned ones that were not there, and rewrites the files whose values changed; values are also read when a bundle is loaded and on `POST /sync`. The time counts from the last time that they were read, also for a bundle that had to wait |
| 60 s | checks the files on disk and the versions Envoy reports against its state (see Drift) |
| at the next boundary of the applied bundle | switches to the next time slice (see Time slices) |

The intervals of the registry and the store get a random jitter of ±10 %, so replicas do not poll in lockstep. Only one apply runs at a time; triggers that arrive during an apply are merged into one follow-up check. The agent asks the registry and the store beside that, with one request to each at a time. So a slow answer never holds up a time slice, a rollback or the repair of a file (decided, Andreas, 2026-12-28).

A failed poll never changes the running configuration (R-05). It is reported as `AGENT_REGISTRY`, and the pause before the next one doubles, from the poll interval up to 5 minutes, or up to the poll interval if that is longer. In a pod that has never applied a bundle it goes from 1 second up to 30 seconds (decided, Andreas, 2026-12-28). The first success brings the normal interval back.

**When a host asks the agent to wait** (decided, Andreas, 2026-12-28):

- `Retry-After` counts on `429` and `503`, as a number or as a date. The agent sends this host no request before that time, not even for `POST /sync`.
- The agent waits at most 1 hour, because a wrong value would silence it for good. It never waits less than its own pause.
- Each registry has a waiting time of its own, and its token service, its storage and a proxy before it count as the registry. A `429` for a module in another registry does not stop the polls of the bundle.
- The secret store has one waiting time as well, for a refresh and for a new bundle.
- Every `429` counts in `spg_agent_registry_throttled_total`.

The same applies to the secret store, except for the counter. There, a short wait only pauses a run (see One run of reads).

### Load on registry and secret store

Decided (Andreas, 2026-12-21). Both intervals come from the `Gateway` (`spec.agent.pollInterval`, `spec.agent.credentialRefreshInterval`) and can differ per environment like `replicas` (`GatewayOverride`, [spec 011](../011-workload/spec.md)). `spg workload render` writes them into `SPG_AGENT_CONFIG`. Without a value the defaults above apply.

The load grows with the number of agents, i.e. gateways × environments × replicas. Example: 200 gateways in 4 environments with 2 replicas each are 1,600 agents.

| Request | Per minute | Example with 1,600 agents |
| --- | --- | --- |
| Tag check (HEAD on the manifest, no body) | agents × 60 / `pollInterval` | 10 s everywhere: 9,600; prod 10 s and 60 s elsewhere: 3,600; 30 s everywhere: 3,200 |
| Bundle and module downloads | only when the digest changes | a push to one environment of one gateway: one download per replica |
| Secret store reads | agents × credentials without a pinned version / `refreshInterval`, plus all credentials once per bundle load | 200 credentials per gateway: 320,000 at 60 s, 21,000 at 15 min, none between bundles if all versions are pinned and there |

- **What the agent asks a registry.** It resolves the tag with HEAD. If the answer lacks `Docker-Content-Digest`, it reads the manifest with GET and computes the digest. It asks a token service for the right to pull only, because some refuse an anonymous request for more (tested with GHCR). It repeats no request at once, and it ends a poll after 2 minutes and the loading of a bundle after 10 (decided, Andreas, 2026-12-28).
- **Registry:** cloud registries throttle reads. Azure Container Registry, for example, allows about 10,000 reads (`GET`, `HEAD`) per minute per registry and 5,000 per identity in Basic and Standard, twice that in Premium, and answers `429` with `Retry-After` above it (documented, [service tiers](https://learn.microsoft.com/azure/container-registry/container-registry-skus), best effort without SLA). 9,600 per minute would be at the registry limit and above the limit of a single identity. Recommendation: a longer interval outside prod and one pull identity per environment.
- **Secret store:** the larger load. Rotation does not need a short interval, because `sha256Previous` keeps the old secret valid during the switch; an urgent block goes through the bundle (suspending the contract) or `POST /sync`. Hence 15 minutes instead of 60 seconds. How much a Vault cluster sustains is assessed only.

### On demand

`POST /sync` starts an immediate tag check and credential refresh. It takes no request body and answers `202`. A second call within 5 seconds answers `429`. It ends every pause of the agent, but not the time for which a host asked it to wait (decided, Andreas, 2026-12-28). It is meant for operators, e.g. right after a pull request that suspends a client (concept, Suspending Contracts); the pipeline does not need it.

### Restart of Envoy

Envoy reads the bootstrap and all files again when its container restarts. It also makes its admin socket anew, so the agent notices the restart when the modification time of `admin.sock` is not the one that it saw last (tested, also for an Envoy that was killed). Once its `/ready` answers 200, the agent confirms all versions again. `server.uptime` does not help: Envoy refreshes it only every 5 seconds (tested) (decided, Andreas, 2026-12-28).

### Shutdown

Kubernetes terminates native sidecars only after the main containers have stopped, in the opposite order of their appearance in the pod spec (documented, [sidecar containers](https://kubernetes.io/docs/concepts/workloads/pods/sidecar-containers/)). The agent therefore outlives Envoy. On `SIGTERM` it finishes the file it is writing, starts nothing new and exits. It deletes no files. If it stops during the wait before stage 5, the next agent does that stage (decided, Andreas, 2026-12-28).

**Draining** (decided, Andreas, 2026-12-22): the Envoy container's `preStop` hook is an `httpGet` on the agent's `/envoy/drain` at `drainListen`. Kubernetes runs `httpGet` hooks from the kubelet, and the hook must complete before the `TERM` signal is sent to the container (documented, [container lifecycle hooks](https://kubernetes.io/docs/concepts/containers/container-lifecycle-hooks/)). Envoy Gateway uses the same pattern: its Envoy container's `preStop` is an `httpGet` on a shutdown manager in the pod (documented in source, `internal/infrastructure/kubernetes/proxy/resource.go`).

1. The agent calls `POST /drain_listeners?graceful` on the admin socket. Envoy starts its drain sequence for `--drain-time-s` with `--drain-strategy` and stops its listeners at the end (documented in source v1.36.2, `listeners_handler.cc`, and [admin interface](https://www.envoyproxy.io/docs/envoy/latest/operations/admin)).
2. From then on `/envoy/ready` answers 503, and the agent writes no more files: no bundle, no time slice, no credential change. Once its listeners are stopped, Envoy still confirms a new `lds.yaml`, but it opens no listener for it (tested).
3. The agent answers the hook with 200 after `drainTime`. The kubelet then sends `SIGTERM` to Envoy.

- The endpoint is a GET, because `httpGet` hooks send GET requests. A second call during a drain does not call Envoy again and answers when the first one does.
- `terminationGracePeriodSeconds` counts from before the hook (documented), so the workload sets it above `drainTime` plus Envoy's own shutdown, e.g. 45 seconds for a `drainTime` of 30 seconds.
- `SIGTERM` cuts the requests that still run (tested). `drainTime` must therefore cover the time until the load balancer sends no more requests, and the longest request after that (decided, Andreas, 2026-12-28).
- The drain belongs to the Envoy that got it. If Envoy starts again in the same pod, it opens its listeners, and the agent works as before (tested) (decided, Andreas, 2026-12-28).
- If Envoy does not run, the agent answers the hook at once with 503 and logs `AGENT_ENVOY_UNAVAILABLE`; Kubernetes then stops Envoy without draining.
- If Envoy takes the connection and does not answer within 5 seconds, for example because it compiles modules, the agent logs `AGENT_ENVOY_UNAVAILABLE` and counts this as a drain. Envoy serves meanwhile and begins to drain as soon as it can (tested) (decided, Andreas, 2026-12-28).

## Applying a bundle

Spec 005, section "Applying a bundle", defines the checks and their order. This section adds what is specific to the agent.

### Checks before writing

The agent runs steps 1 to 6 of spec 005 before it writes a file for Envoy or a validator: resolve the tag, verify the signature as configured, check manifest, files, artifacts, sockets and credentials. Any failure stops the apply with a status code from the table below, and the files on the gateway stay unchanged (R-05).

**A refused bundle never stops the agent** (Andreas, 2026-12-22). It keeps the applied configuration with its time slices, keeps refreshing credentials, serves its endpoints and keeps polling, and it applies the next bundle that passes. Only a new pod that has never applied a bundle stays not ready until then, because it has no configuration to fall back to. In addition:

- **Signatures (spec 007, decided):** verification is opt-in per class. Unless `trust.verify.bundle.mode` is `off` or the class is not listed, the agent lists the referrers of the bundle digest and verifies the Sigstore bundles among them against the bundle signers before it reads the config blob. Under `enforce` a missing or invalid signature refuses the bundle with `AGENT_SIGNATURE`; under `warn` the agent applies it and reports `AGENT_SIGNATURE` as a warning. With `mode: off` or no `trust` it sends no referrers request at all. The same holds for `bundle.layout`, which reads the referrers from the layout's index.

- The bundle repository and every artifact image must match `registry.allowedSources` (`AGENT_SOURCE`). The agent checks a name before it sends a request to it. The name of a module's repository may have at most 1024 bytes (`AGENT_ARTIFACT`). A `bundle.layout` has no repository, so only the names of its artifacts are compared (decided, Andreas, 2026-12-28).
- The layer, every module and the number of files must stay within `limits` (`AGENT_CONTENT`). The limits apply while unpacking, so a compressed layer cannot expand beyond them (spec 005, Layout, Unpacking). `bundle.json` may not list more files than `limits.files` either.
- If the manifest and the files have several mistakes, the first one gives the code (decided, Andreas, 2026-12-28).
- If Envoy takes the connection on its admin socket and does not answer, the change waits (`AGENT_ENVOY_UNAVAILABLE`). If nobody takes it, see If Envoy does not run.

**When a refused bundle is tried again** (decided, Andreas, 2026-12-28). The tag is polled in every case, and a digest that was refused is tried anew as soon as the tag has named another one in between. The agent reports a refusal once, not with every try. Other values or another slice make another one. Otherwise the reason decides:

| Reason | Codes | Tried again |
| --- | --- | --- |
| the bundle and the configuration do not fit each other | `AGENT_SOURCE`, `AGENT_TARGET`, `AGENT_PARTIAL`, `AGENT_FORMAT`, `AGENT_VERSION`, `AGENT_ENVOY_VERSION`, `AGENT_CONTENT`, `AGENT_ARTIFACT` for a module in another format | never |
| something outside the bundle is missing | `AGENT_SECRET_STORE`, `AGENT_CREDENTIAL_MISSING`, `AGENT_CREDENTIAL_MALFORMED`, `AGENT_REGISTRY` for a part of the bundle or its signatures, `AGENT_SIGNATURE`, `AGENT_ARTIFACT` for a module that is missing, `AGENT_CONTENT` or `AGENT_ARTIFACT` for a content that arrived with another digest than it was asked for, or for a manifest with more than 4 MiB, which can be the page of a proxy, `AGENT_STORAGE` for the volumes of the agent and the validators, `AGENT_ENVOY_TIMEOUT` | after 1 second, then after twice the time up to 5 minutes, or up to 30 seconds in a pod that has never applied a bundle; at once on `POST /sync` |
| Envoy does not take the files | `AGENT_ENVOY_REJECTED`, `AGENT_STORAGE` for the volume of Envoy | when a credential value changes one of the files |
| something in the pod is missing | `AGENT_SERVICE_MISSING`, `AGENT_ENVOY_UNAVAILABLE` | every 5 seconds, because looking costs no request |

- These pauses do not depend on `pollInterval`. With an interval of a day, a signature that comes a minute late would otherwise wait a day.
- A try asks only for the parts that the agent does not have yet, and for the signatures until one is valid. It compares the parts on its disk with their digests again and loads a damaged one anew.
- Every try after a pause reads the credentials again, except a pinned version that is there, even a malformed one, because it never changes.
- The agent keeps refusals in memory only, except what Envoy refused: that is in the state. After a restart it judges the bundle once more, but does not show Envoy the same files again. It keeps the last 16 sets of files. It says so once with the same code, and does not count it as another end of a change (decided, Andreas, 2026-12-28).
- An Envoy that does not answer holds up everything, so `AGENT_ENVOY_UNAVAILABLE` is reported once until it answers again (decided, Andreas, 2026-12-28).
- With every refresh the agent also reads the values of a bundle that Envoy refused, after those of the bundle that runs. If that fails, the running one still gets its new values, and the agent asks for the others again with the next refresh (decided, Andreas, 2026-12-28).
- Under `warn`, a signature that comes after the bundle was applied changes nothing: the agent does not look again. If a registry asks to wait when it is asked for the signatures, the try after that time does not ask for them, because `warn` never blocks (spec 007).

### Final content

Every xDS file in the bundle is a `DiscoveryResponse` with `resources` and without `version_info`. For every file the agent:

1. replaces every placeholder with its value, also inside the JSON documents of Wasm policies (spec 005, Placeholders);
2. sets `version_info` to `v-` followed by the first 16 hex characters of the SHA-256 of the final content without `version_info`;
3. writes the result if the file on disk or the version that Envoy reports differs from it. The disk alone is not enough: Envoy may have refused the file, or not read it yet (tested) (decided, Andreas, 2026-12-28).

The version thus depends only on what Envoy receives. A file that is the same in two bundles is not written again, and a changed credential value produces a new version without a new bundle.

### Stages

The agent writes in stages, so that a resource exists before anything references it. Before the next stage it waits until Envoy has confirmed the previous one and uses it.

| Stage | Writes | Then waits for |
| --- | --- | --- |
| 1 | Wasm modules and validator data under new paths, never overwriting an existing one | – |
| 2 | the SDS files, then `cds.yaml` with the clusters of the new state and every cluster of the file on disk whose name the new state lacks | all files of the stage, and the clusters |
| 3 | ECDS files, and the route files except those of stage 4 | all files whose subscription already exists |
| 4 | `lds.yaml`, then `rds/spg---ingress.yaml`, then the route files that lose a host; each of the three steps is confirmed before the next, and the last comes a second later | after `lds.yaml` also every route file and ECDS file of stage 3, whether this change wrote it or not, and the listeners |
| 5 | at least `drainTime` after stage 4: `cds.yaml` without the kept clusters; once it is confirmed, removes files, see Removals | – |

**One order for every change** (decided, Andreas, 2026-12-28). A new bundle, a time slice, a credential value, a rollback, a restart of the agent and drift all go this way. The agent compares the files that should be there with the files on the disk, and writes what differs. It can thus stop at any moment, and whatever it does next starts from the disk. In 19 scenarios it was stopped 345 times, right before, at and after every write, and then went back or on: 4.7 million requests, no wrong answer. With `cds.yaml` first, 106 of 282 stops lost requests, and in the reverse order of the stages 42 (tested).

**Applied** is a bundle or a slice once stage 4 is confirmed. The agent writes its state then. Stage 5 only tidies up: if it fails, the drift check repeats it, and nothing goes back (decided, Andreas, 2026-12-28).

**Removals:** stage 5 removes xDS files that are not in the effective state, Wasm modules that `artifacts` of the applied bundle does not list, and data directories that its `files` do not list. A module that only a later slice uses thus stays, because the agent fetches nothing at a boundary. `bootstrap.yaml` is never removed (decided, Andreas, 2026-12-27).

- **Why this order:** routes and filter configurations reference clusters (e.g. `ext_authz`, the JWKS cluster of `jwt_authn`), clusters reference SDS secrets, listeners reference RDS and ECDS files. An HTTP filter whose ECDS configuration is missing answers `500` (documented, [extension configuration](https://www.envoyproxy.io/docs/envoy/latest/configuration/overview/extension)).
- **Same order in spec 005:** spec 005, step 8 of "Applying a bundle", uses these stages; this section adds what the agent waits for.
- **ECDS** is part of the bundle format, but the renderer generates no such files at present (spec 003).
- **New subscriptions:** an RDS or ECDS file of a new HCM has no subscription until LDS references it. Its version is confirmed in stage 4.
- **SDS files come before `cds.yaml`,** because Envoy refuses a cluster whose SDS file does not exist and does not try again when the file appears (tested). A new SDS file has no subscription until `cds.yaml` names it, so both are confirmed together (decided, Andreas, 2026-12-27).
- **Removed clusters go last.** A route in use thus never points to a cluster that is already gone (tested) (decided, Andreas, 2026-12-27). This concerns hosts that stay as well: an API that moves to another group, a local service with a new release, and a service outside the pod with a new address (spec 019) get clusters with new names. A changed upstream changes a cluster instead of replacing it, because its name stays the same (spec 003). If nothing is kept, stage 5 writes no `cds.yaml`.
- **A kept cluster can be a refused one.** It can come from a bundle that Envoy never took, for example because the agent stopped at that moment or because it was the first one of the pod. Envoy then refuses the whole `cds.yaml`, also that of a good bundle (tested). So the agent writes the file once more. In a change it keeps only the clusters of the last confirmed bundle then. In one that restores it keeps none, but writes that file only after stage 4, because Envoy has taken over the good clusters of the refused file, and its routes can still need them: at once, 76 of 1,453 requests got `503` (tested). If Envoy refuses this file, too, or if it had confirmed the file on the disk before, the fault lies in the target (decided, Andreas, 2026-12-28).
- **The wait before stage 5.** A request that began with the old files needs their clusters, modules and data for its checks. Without the wait, 18 of 57 changes lost requests, and with `onFailure: allow` some passed unchecked (tested). So the agent always waits `drainTime` if stage 5 removes a cluster or a file. A new change may begin meanwhile. It takes the place of this stage 5 and keeps the clusters again (decided, Andreas, 2026-12-28).
- **Listeners need no such rule.** Envoy lets the listener of a removed group take requests until `drainTime` is over (tested), and `rds/spg---ingress.yaml` follows in the same stage. A request that still runs then is cut (decided, Andreas, 2026-12-27). `rds/spg---ingress.yaml` can come up to 10 seconds after `lds.yaml` (see In use), so with a `drainTime` below 15 seconds a host that changes its group can lose requests (tested) (decided, Andreas, 2026-12-28).
- **Order of the route files:** `rds/spg---ingress.yaml` sends each host to its group. It is written once every listener it points to is confirmed. A route file loses a host if the file on disk has a domain that the new one does not have; it is written after `rds/spg---ingress.yaml`. That holds only for a file that a listener in the `lds.yaml` on the disk names. Any other file is left over from an earlier bundle, and the listener must open with the new one: otherwise it sent requests past a new policy for a moment (tested) (decided, Andreas, 2026-12-28). So a group can serve a host before requests reach it, and does so until they go elsewhere. A host that is served before and after a change is thus served all the time, also if its API moves to another group or its group gets another name, and an API that is gone changes from its answers to `410` directly (tested) (decided, Andreas, 2026-12-27).
- **A second for requests on their way.** Envoy may have sent a request to a group just before it took over the new `rds/spg---ingress.yaml`. If the group then loses the host at once, that request gets `404`. On a busy machine this hit 11 of 11,400 requests, and none after a second (tested). So the agent waits a second before it writes the route files that lose a host (decided, Andreas, 2026-12-28).
- **A route file that is not on the disk yet** is always written in stage 3, also `rds/spg---ingress.yaml`. Envoy refuses a listener whose route file does not exist, and does not try again when the file appears (tested) (decided, Andreas, 2026-12-28).
- **Three cases with `404`.** Requests can get `404 unknown_host` for a moment (tested; decided, Andreas, 2026-12-27, the third 2026-12-28):
  - An API moves to a group that loses another host in the same change: until the next file is confirmed.
  - A host leaves a group whose slot count changes in the same change (spec 003, Slot count), also after a sunset: until the next file is confirmed.
  - An API moves to a group whose slot count changes in the same change: for up to `drainTime`, on connections that still lead to the old listener. A wait before `rds/spg---ingress.yaml` would avoid that and make the second case as long.

  A team that wants to avoid them makes the two changes one after the other.
- **A changed `upstream`.** If its host, port or path changes, requests reach the new backend with the path and the `Host` of the old one from the moment Envoy takes over `cds.yaml` until the route file is confirmed (tested). The new backend should accept them during the change (decided, Andreas, 2026-12-27).
- **Writing a file:** write to the temporary file `.tmp` at the top of the same volume, `fsync`, then rename it over the target. A crash thus leaves at most one such file, and the agent removes it at its start. Parts of a bundle arrive while the agent writes its state, so `blobs/` in `/var/lib/spg/` counts as a volume of its own (decided, Andreas, 2026-12-28). Without `watched_directory`, Envoy watches the path of each file for moves onto it (documented in the source, [filesystem_subscription_impl.cc](https://github.com/envoyproxy/envoy/blob/v1.36.2/source/extensions/config_subscription/filesystem/filesystem_subscription_impl.cc)). Files are never edited in place.

**Two kinds of change** (decided, Andreas, 2026-12-28):

- **A new bundle, slice or value** stops at the first file that Envoy refuses or does not confirm, and the agent goes back (see Rollback). Before such a change begins, the agent compares the disk with what it wrote last. If something differs, it restores that first, up to stage 4. Otherwise a route file that is missing on the disk loses its hosts for the time of the change (tested).
- **A change that restores** what the agent wrote last, after a refusal, a restart or drift, never stops. It reports a file that Envoy refuses and goes on with the next one. It reports each fault once, until everything is as it should be. It waits for `confirmTimeout` only once. After that it writes the rest as if Envoy did not run, and the next drift check looks again. If Envoy hangs in the middle of a change, the files of before are thus back after two time-outs, and not after nine (tested) (decided, Andreas, 2026-12-28).

### Confirmation

File-based xDS has no acknowledgement. The agent reads the statistics of each subscription via the admin socket (`/stats?filter=...`):

| File | Statistics root |
| --- | --- |
| `lds.yaml` | `listener_manager.lds.` |
| `cds.yaml` | `cluster_manager.cds.` |
| `rds/<name>.yaml` | the statistics that match `^http\.[a-z0-9-]+\.rds\.<name>\.` |
| `ecds/<name>.yaml` | `extension_config_discovery.http_filter.<name>.` |
| `sds/<name>.yaml` | `sds.<name>.` |

The `stat_prefix` of a route file is that of the group and can differ from `<name>`, e.g. `http.billing.rds.billing---40.` for a group with more than 32 slots. The manifest does not name it; the name of the route configuration is unique (spec 003) (decided, Andreas, 2026-12-27).

The roots are documented in Envoy's configuration reference for LDS, CDS, RDS, ECDS and SDS; the counters below are documented as [xDS subscription statistics](https://www.envoyproxy.io/docs/envoy/latest/configuration/overview/mgmt_server#xds-subscription-statistics).

- **Confirmed:** `version_text` equals the version of the file and, if the agent wrote the file, `update_time` is no longer the value of before. Envoy sets `version_text` from `version_info` (documented in the source, same file as above) and both only after it took over a file, also one with the version that it already had. So one rule holds for new files, for files that are written back, and after a restart of Envoy (tested) (decided, Andreas, 2026-12-28).
- **Refused:** `update_rejected` or `update_failure` is higher than before the write. For file subscriptions `update_failure` also counts files Envoy could not load or parse, not only network errors as the documentation says (documented in the source).
- **In use:** Envoy can confirm a file and use it later. It uses new routes only once the JWKS hosts in them have answered, or after 5 seconds, and a new cluster only once it has asked DNS. Going on at once gave 5 seconds of `404` or `503` for hosts that stay (tested). So the agent also waits until `config_reload` of every route file with a new version is higher than before, `cluster_manager.warming_clusters` is 0 after `cds.yaml`, and `listener_manager.total_listeners_warming` is 0 after `lds.yaml`. In each step it waits at most 10 seconds for that and then goes on (decided, Andreas, 2026-12-28).
- **The workers follow a moment later.** Envoy takes over a route file in its main thread and gives each worker the new routes as a task for its next turn. It counts `config_reload` in the same step ([source of 1.40.2](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/rds/rds_route_config_subscription.cc)), so no statistic says when a worker has them. A busy worker could answer by the old routes for that moment. It did not happen in 66 changes of a limit, 42 of them under load, with up to 8 workers on one CPU and 4,001 clients: no request that began after `/status` had named the new bundle under `applied` was judged by the old limit (tested). So the agent does not wait longer.
- **A host without DNS holds up nobody else.** A DNS server that never answers would otherwise block every bundle of the gateway until Envoy gives up on it: after about 10 seconds with the bootstrap of spec 011, and after 2 minutes with the defaults of Envoy (tested). If clusters still warm after 5 seconds, the agent reports `AGENT_ENVOY_WARMING` with their names. It does not wait longer with the report, because no statistic says that Envoy has given up. Only the hosts of these clusters are concerned: a new API, and one whose cluster got a new name, answers `503` until DNS answers. A changed upstream keeps the old backend until Envoy gives up on DNS, and then answers `503` (tested) (decided, Andreas, 2026-12-28).
- **Envoy ends** during stages 2 to 4: that counts as refused. Envoy ends mostly because of the new files, for example because their modules need more memory than it has, and it would end again with them. The agent sees it when nobody listens on the admin socket any more, or when that socket is a new one. If it goes back at once, the gateway is away for about 11 seconds (computed from a run with a tenth of the times), and if it waited for the time-out first, for up to `confirmTimeout` longer. If Envoy ends during the wait before stage 5, nothing goes back (decided, Andreas, 2026-12-28). If it ends before the agent has written the first file for a subscription, that says nothing about the bundle, and the change goes on without Envoy (decided, Andreas, 2026-12-28).
- **Time-out:** neither of these within `confirmTimeout`.

Resource names, and therefore file names, consist only of `a-z`, `0-9` and `-`, so they appear unchanged in statistic names. Whether Envoy rewrites other characters in statistic names is assessed only; the restriction avoids the question.

### Rollback

If Envoy refuses a file in stages 2 to 4, ends or does not confirm in time, the agent:

1. goes back to the files that it wrote last, from what is on the disk, in the order of Stages. If Envoy has ended, it does not wait for confirmations (see If Envoy does not run) (tested) (decided, Andreas, 2026-12-28);
2. marks what Envoy refused and does not apply it again until the environment tag points to another digest or a credential value changes one of the files. After a time-out it marks nothing, because the reason can pass, such as a node that is too busy: it tries again (see When a refused bundle is tried again) (decided, Andreas, 2026-12-28);
3. reports `AGENT_ENVOY_REJECTED` or `AGENT_ENVOY_TIMEOUT` with the applied and the rejected digest, the file that failed and, at a boundary, the slice.

- **A refused cluster does not stay.** If the change fails in stage 2, the agent writes back the `cds.yaml` of before, because no route uses a new cluster yet. If the agent restarts at that moment, it no longer has that file. Then the rule for kept clusters holds (see Stages). If Envoy has ended with the files, the agent keeps no other cluster, because one of them can be the reason, and Envoy would end again (decided, Andreas, 2026-12-28).
- **Values that nobody knows.** After a restart the store can lack a value that a file on the disk still has. Before a change overwrites such a file, the agent takes its content into memory until Envoy has confirmed the change, and it goes back to that. A time slice that changes such a file has to wait for the value: the change does not begin, and the agent reports `AGENT_CREDENTIAL_MISSING`. If the agent had stopped in the middle of a change, so that the file on the disk is not the one in its state, it reports the same and leaves the file and all clusters. A change that is about other files does not wait for this one, unless the file is gone and Envoy does not run: an Envoy that starts refuses a cluster without its SDS file (decided, Andreas, 2026-12-28).
- **The mark names the final files.** A refresh therefore also reads the credentials of the refused bundle. If a new value changes one of its files, the agent tries it once more (decided, Andreas, 2026-12-28). After a time-out of a slice or a value, a value that differs ends the pause before the next try. The same value read again does not. A bundle waits for its next try, which reads the values anew (decided, Andreas, 2026-12-28).
- **Why it is always needed.** Files on disk and Envoy's running configuration match again afterwards, and Envoy reads the files when it restarts. A refused route or SDS file leaves its previous version active. A refused `cds.yaml` or `lds.yaml` does not: Envoy takes over every resource it accepts, keeps a known one whose new version it refuses, and removes every one that the file lacks. Only a file that it cannot read changes nothing. Writing back the previous file restores all of them (tested) (decided, Andreas, 2026-12-27).
- **A route file with a new name has no previous version.** If Envoy refuses it, its hosts get `404` on connections that already lead to the new listener, until that has drained (tested). The check with Envoy in the pipeline finds such a file before (spec 003).
- **If the volume of Envoy is full,** the agent first deletes what neither the new nor the last bundle names, such as modules that wait for stage 5: Envoy has loaded them and does not miss the files (tested). Then it tries the file once more. If it still does not fit, the agent goes back, reports `AGENT_STORAGE` and marks the files. On the way back it deletes everything that the last bundle does not name, except SDS files, or there might be no room for the old files. In the volume of the validators it deletes nothing before stage 5, because a request that still runs can need it. The bundle is tried again instead (decided, Andreas, 2026-12-28).
- A bundle cannot be switched atomically as a whole: between stages Envoy runs a mix of both bundles (spec 005).

### If Envoy does not run

When a change begins, Envoy may not run: there is no socket file, or it refuses the connection. Or Envoy starts and its `/ready` does not answer 200 yet, for example because it waits for DNS. The agent then does everything in the same order and leaves out only the confirmations (tested; decided, Andreas, 2026-12-28):

- It writes stages 1 to 4 without waiting, and reports `AGENT_ENVOY_UNAVAILABLE` if it had seen this Envoy before. Such an Envoy serves nobody, and it may need the new files to start at all.
- It keeps the clusters of the last confirmed bundle and waits `drainTime` before stage 5 all the same. That makes the rule safe even if Envoy starts at this moment, or serves and only looks as if it had ended: without it, 12 of 24 changes lost requests then. A cluster whose SDS file is gone does not stay, because an Envoy that starts would refuse the whole file for it.
- Once `/ready` of Envoy answers 200, the agent confirms all files. `confirmTimeout` counts from then. If Envoy refuses one, the agent goes back as after any refusal. It does the same if an Envoy that started with these files ends before it has confirmed them. An Envoy that began to start before the last write says nothing about them, and neither does one that has confirmed them and ends later. An Envoy that has just made its socket does not listen on it for a moment, up to 20 ms under load (tested), and looks as if it had ended. So the agent draws this conclusion only once the socket is 5 seconds old, or once a still newer one has taken its place.

If Envoy takes the connection and does not answer, it is busy, and the change waits (`AGENT_ENVOY_UNAVAILABLE`).

**First apply** is this case with empty directories. The agent runs the checks, computes the effective time slice and writes all files; then `/ready` returns 200, and Kubernetes starts Envoy.

If Envoy refuses a file then, there is nothing to go back to. The files stay as they are, and the agent reports `AGENT_ENVOY_REJECTED` and waits for another digest or another value (decided, Andreas, 2026-12-28). If this Envoy only ended before it had confirmed the files, that can have had another reason. The agent reports it, and the next Envoy decides. After a time-out it reports `AGENT_ENVOY_TIMEOUT` and asks this Envoy again, with the pauses of a bundle. Neither needs a value from the secret store (decided, Andreas, 2026-12-28). A refused LDS file does not stop Envoy from starting: it becomes LIVE without listeners (documented in the source, `LdsApiImpl::onConfigUpdateFailed` in [lds_api.cc](https://github.com/envoyproxy/envoy/blob/v1.36.2/source/common/listener_manager/lds_api.cc)). Envoy's own `/ready` would then report ready. `/envoy/ready` of the agent therefore stays 503 until the first bundle is confirmed, so the pod never receives traffic.

## Time slices

Contracts and exemptions expire at midnight UTC after their `expires` date. So that an expiry takes effect even if no pipeline runs, a bundle holds slice 0 and, for every later boundary, the instant and the files that differ from the previous slice (decided, spec 002; stored as `schedule` in the manifest, spec 005). The agent knows nothing about contracts or policies: it replaces files at an instant.

- **Effective slice:** the last slice whose instant is not after the current time in UTC. The agent computes the files of the effective slice by applying the differences of all passed slices in order to slice 0.
- **Loading a bundle:** the agent applies the effective slice directly. It never writes slice 0 first and the later slices afterwards, so an expired contract is not active even for a moment. This also holds in a new pod and after an agent restart. If Envoy has refused that slice before, the one in the state stays (decided, Andreas, 2026-12-28).
- **Checks once per bundle:** all checks before writing (signature, digests, paths, limits, artifacts, credentials) cover every slice when the bundle is loaded, so a later slice cannot fail on them.
- **At a boundary:** the agent runs steps 7 to 10 of spec 005 again with the bundle it has already verified and fetches nothing: it writes the files that change with the same stages, confirmation and rollback as a new bundle, and removes the files the slice no longer has in stage 5.
- **Timing:** the agent compares the wall clock with the boundaries once a second, so it notices a clock that somebody sets (decided, Andreas, 2026-12-28). A slice is thus active within seconds after its instant, plus the time for confirmation.
- **Rejected slice:** if Envoy rejects the files of a slice, the previous slice stays active, the agent reports `AGENT_SLICE_REJECTED` as error and retries only when a credential value changes or a new bundle arrives. If the pipeline validates every slice with Envoy (spec 003), only real credential values can cause this. An expiry that could not be applied is visible through `spg_agent_in_sync` and the status code.
- **Slice without confirmation:** after `AGENT_ENVOY_TIMEOUT` the agent goes back and tries the slice again, with the pauses of a bundle. New values come into the slice that Envoy has meanwhile. The next slice does not wait for the pause (decided, Andreas, 2026-12-28).
- **New values and a new slice at once:** the agent tries the slice with the new values. If Envoy refuses that, it tries the slice with the values in use, and then the running slice with the new values. So a bad value never holds up an expiry, and a bad slice never holds up a rotation (decided, Andreas, 2026-12-28).
- **New bundle:** replaces the previous bundle together with its boundaries.
- **Credentials:** refresh and rotation apply to the files of the effective slice; values are resolved for all slices when the bundle is loaded.
- **Clock:** the agent uses the node's clock in UTC. That nodes are synchronized via NTP is assessed only; a clock that runs behind delays an expiry by the same amount.

## Credentials

### Secret stores

| `type` | Phase | Reads |
| --- | --- | --- |
| `file` | MVP | `<pathPrefix>/<path>`: a file with a JSON object, e.g. a key of a mounted Kubernetes Secret placed at this path with `items[].path`, or a directory with one file per key |
| `env` | MVP | variable `SPG_CREDENTIAL_<PATH>` with a JSON object, for local runs; in `<PATH>`, `a-z` become `A-Z`, and every other character except `A-Z` and `0-9` becomes `_` |
| `vault` | MVP (decided) | KV version 2 at `<pathPrefix>/<path>` |
| cloud secret managers | later | – |

There is no `kubernetes` store (decided, Andreas, 2026-12-22): it would make the agent talk to the Kubernetes API, which the design rules out, and a Secret mounted as a volume works with `file`. `vault` moves from V1 into the MVP, because production relies on it for rotation and pinned versions; `env` is meant for local runs.

`<path>` is the `path` of the manifest's `credentials` entry, relative to `pathPrefix` (spec 005). For a client it is `<group-path>/<client>`, e.g. `sales/orders/orders-app` (concept, Groups and References). Its form is that of a credential path (spec 001), so it never leaves `pathPrefix`.

### One run of reads

Loading a bundle, a refresh and `POST /sync` each start one run (decided, Andreas, 2026-12-28):

- The agent reads every path and version once, one after the other. Then it writes all changes in one apply.
- An error of the store ends the run. Nothing is written, and the agent repeats the whole run with backoff. Only an error for a refused bundle does not (see When a refused bundle is tried again).
- A `429` only pauses the run, for as long as `Retry-After` asks or for one step of the backoff. Then the agent repeats the same read. If it began again, a run with more reads than the quota allows would never end (tested). The fifth `429` in a row for the same read ends the run, and so does a `Retry-After` of more than 1 minute.
- One request may take 10 seconds.
- A file, a variable or an answer may have 1 MiB. A longer one is malformed.

### File and env

All of this is decided (Andreas, 2026-12-28).

- **A missing `pathPrefix` is an error of the store.** So is a directory or a file that the agent has no right to read.
- **Not found** means that the file system has nothing at the path. That includes a path that leads through a file, a name that is too long for the file system, and a directory without any of the keys that the agent expects, such as an optional Secret that does not exist.
- **A second look.** While the kubelet replaces a mounted Secret, a file can seem to be missing for a moment (tested). If values are missing at the end of a run, the agent waits 100 ms and looks for them once more.
- **Malformed** is anything that is no regular file, or no JSON object in UTF-8.
- **A directory** holds one file per key. The agent reads only the keys that it expects, and `tls.crt` and `tls.key` if `certificate` and `privateKey` are missing. One line break at the end of a file does not belong to the value.
- **One state of a directory.** The agent follows the links of a mounted Secret once, reads all keys there, and then looks whether the links still lead there. If not, it reads again. Without that, up to 13 % of the reads mixed two states while the Secret changed, or lost a key to the kubelet, which removes the old state (tested). A client with the new hash and without the previous one would lose its old secret too early.
- **`env`:** a variable that is not set is not found, and an empty one is malformed. If two paths of a bundle have the same variable, such as `a-b/c` and `a/b-c`, both values are malformed: one client could otherwise log in with the secret of the other.

### Vault

- **Login:** method `kubernetes` at `auth/<mount>/login`, with `auth.mount` of the environment or else `kubernetes`, the role from `auth.role` and the projected ServiceAccount token from `/var/run/secrets/spg/vault/token`, which the agent reads for every login. The Vault token stays in memory only.
- **No renewal.** Before a run the agent logs in again if two thirds of the token's TTL have passed. If that fails, also with `429` or `503`, it goes on with the old token for as long as Vault takes it. A login also works for a batch token and at the end of the maximum TTL, where a renewal does not (tested). The role must not limit how often a token can be used. It should give its tokens a short `token_ttl`, such as 1 hour: Vault keeps a token until it ends, and its default is 32 days (decided, Andreas, 2026-12-28).
- **`403` on a read:** the agent logs in once more in this run and repeats the read. A second `403` is an error of the store and never "not found". The role must therefore allow the agent to read everything below `pathPrefix` (decided, Andreas, 2026-12-28).
- **KV version 2:** the agent reads `<mount>/data/<rest>`, where `<mount>` is the first segment of `pathPrefix`. `Environment.secretStore` has no fields for the mount or the KV version (decided); a field for the mount can be added once a mount path with several segments is needed.
- **Found or not.** A value is an answer `200` with `data.data` and `data.metadata`. It is not found if Vault answers `404` with an empty list `errors`, or with `data.metadata`, as for a deleted version. Every other answer is an error of the store, also any other `404`: a mount that does not exist and a proxy in front of Vault send one, too (tested) (decided, Andreas, 2026-12-28).
- **No redirects.** An answer `3xx` is an error of the store: with a redirect, the token would go to the other host (tested). If request forwarding between the nodes of Vault is off, `address` must lead to the active node (decided, Andreas, 2026-12-28).
- **Every run opens a new connection.** The old one can lead to a node that is dead, sealed or no longer active, and Vault does not close it (tested) (decided, Andreas, 2026-12-28).
- **Namespaces** of Vault Enterprise are not supported (decided, Andreas, 2026-12-28).
- **TLS:** system CAs plus `caBundle`.
- The agent never writes to Vault.

### Expected value

Secrets and their hashes are created outside Symplegate (decided). The agent expects a JSON object at the path:

| Format (spec 005) | Keys | Result |
| --- | --- | --- |
| `sha256-hex-list` | `sha256`, optional `sha256Previous` | one or two strings; `sha256Previous` keeps the old secret valid during a rotation |
| `string` | `value` | one string |
| `pem-certificate` | `certificate` | certificate chain in PEM, leaf first (S-07) |
| `pem-private-key` | `privateKey` | unencrypted private key in PEM that matches the leaf certificate (S-07) |

Hash values must be 64 lowercase hex characters; anything else is malformed.

- **The agent looks only at the keys of this table** and ignores all others. A key with `null` or an empty text counts as missing. A value that lacks a required key, or has something other than a text there, is malformed. The agent trims nothing (decided, Andreas, 2026-12-28).
- **A `string`** is any text in UTF-8. It may have several lines, because it can be a key in PEM. If a policy puts such a text into a header, Envoy refuses the request (tested) (decided, Andreas, 2026-12-28).

### Missing values

| Situation | Behavior |
| --- | --- |
| secret store unreachable, login failed and no token left, server error, or it knows none of several paths | nothing is written, the current configuration stays, retry with backoff; `AGENT_SECRET_STORE` |
| value not found or malformed, format `sha256-hex-list` (client credentials) | decided: the placeholder becomes an empty list, so that client cannot authenticate (fail closed for this client); the rest of the bundle is applied; `AGENT_CREDENTIAL_MISSING` or `AGENT_CREDENTIAL_MALFORMED` as warning with the credential id |
| value not found or malformed, other formats | the bundle is refused; `AGENT_CREDENTIAL_MISSING` or `AGENT_CREDENTIAL_MALFORMED` as error |

- **Why per client:** if any missing value refused the whole bundle, a single new client whose hash has not been created yet would block every change on the gateway, including an urgent suspension. Decided (Andreas, 2026-12-22); spec 005 step 6 says the same.
- **Not found is not unreachable:** only an explicit "not found" from the store leads to an empty list. An outage of the store must never do so, otherwise it would lock out every client.
- **A store that knows nothing is an error.** If a bundle names two or more paths and the `file` or `vault` store knows none of them, that is `AGENT_SECRET_STORE`, and nothing is written. A mount with KV version 1 and a typo in `pathPrefix` answer every path like a missing value (tested), and new pods would deny every client. A path is known if it has a value, a malformed one or a deleted version. If only pinned values are left that the agent holds in memory, it reads one of them again before it decides. The price: a gateway whose first clients have no hash yet gets no bundle until one is there, and its new pods do not start. Whoever deletes all hashes with their metadata, or all files, blocks nobody; `vault kv delete` blocks all of them (decided, Andreas, 2026-12-28).
- **On a refresh** the same holds for a client: if its hash is gone or malformed, it gets the empty list, so running and new pods agree. For every other format the old value stays in use. The file is still written with all other changes, and the code is reported as an error until the value is right. The same holds for a value that only Envoy refuses: the agent then tries once more with the old value for the files that Envoy refused, so that one bad certificate holds up no other rotation. `/status` lists its credential as missing. After a restart the agent does not know the old value. A file that needs it then stays as it is, also with its other changes, until the value is there (decided, Andreas, 2026-12-28).
- **No bundle while the store is down**, also none that suspends a client (decided, Andreas, 2026-12-28).

### Rotation

Two ways, per credential (decided, Andreas, 2026-12-21): a client either pins its credential to a version or does not.

| | Without `version` | With `version` |
| --- | --- | --- |
| Reference | `<pathPrefix>/<path>` | `<pathPrefix>/<path>`, version *n* of Vault KV version 2 |
| Read | on bundle load, on `POST /sync` and every `refreshInterval` | on bundle load and on `POST /sync` only; a version that is not there yet also every `refreshInterval` |
| Rotation | the organization writes a new value; agents pick it up within `refreshInterval` | a commit raises `version`, and the next bundle carries it |
| Overlap | `sha256Previous` in the new value | `sha256Previous` in the value of version *n* |
| Load on the store | continuous | only when bundles are loaded, and while a version is missing |

**With `version`:** the client entry names the version (`credential: { version: 8 }`, usually in `group.<env>.yaml`, spec 001), the manifest's `credentials` entry carries it (spec 005), and the agent reads `<mount>/data/<rest>?version=8` (assessed, Vault KV version 2 API). A bundle then fixes exactly which hash is valid, a rotation shows up in Git, and between bundles the agent reads nothing once the version is there. A version that was deleted, destroyed or pruned by the mount's `max_versions` counts as not found, so only that client is denied (see Missing values). The bundle can arrive before the version is written. So the agent asks for a version that was not found with every refresh until it is there; otherwise two replicas could differ until the next bundle (tested) (decided, Andreas, 2026-12-28). The secret management outside Symplegate then has to open a pull request for every rotation. Versions exist only in `vault`; `spg validate` rejects `version` with the stores `file` and `env` (`CLIENT_CREDENTIAL_VERSION`, spec 001). An agent with another store that gets a bundle with a version reports `AGENT_SECRET_STORE` and applies nothing: the latest value might be another secret than the one that the commit names (decided, Andreas, 2026-12-28). The platform can require `version` per environment with a rule with `target: client` (decided, Andreas, 2026-12-22; spec 008, Client rules); `spg validate` checks it, the agent does not.

**Without `version`:** the agent reads the values every `credentials.refreshInterval` (load: see Load on registry and secret store). When a value changes, it rewrites only the files listed for that id in the manifest's `credentials` entry, with the same stages, confirmation and rollback as a bundle. Envoy does not restart. With `sha256Previous` the old and the new secret are both valid until the old hash is removed from the store (S-04). The organization's rotation process must keep `sha256Previous` for longer than `refreshInterval` after the new hash is written, so that every agent has read the new value before the old one disappears.

### Certificates towards backends

Decided (S-07, Andreas, 2026-12-27). A client certificate that Envoy presents to an `https` backend (mTLS) is a credential like any other: the API references it in the resource model (`upstreamTls.clientCertificate`, spec 001), the secret store holds certificate and key, and the agent inserts them into the SDS file that the cluster uses (spec 003). A policy service outside the pod can have such a certificate as well. The `Environment` references it (`services.<name>.tls.clientCertificate`, spec 019).

```json
{ "certificate": "-----BEGIN CERTIFICATE-----\n...", "privateKey": "-----BEGIN PRIVATE KEY-----\n..." }
```

- **Two entries, one value:** the manifest has one `pem-certificate` and one `pem-private-key` entry with the same `path` and `version` (spec 005). The agent reads such a path once per load or refresh and fills both from that one answer, so certificate and key always come from the same version of the secret.
- **Checks before writing:** `certificate` follows the rules of a file of CA certificates (`upstreamTls.ca`, spec 001), the chain starts with the leaf, and the key matches the leaf's public key. The key of the leaf is one that Envoy takes: RSA with at least 2048 bits, ECDSA with P-256, P-384 or P-521, or Ed25519 (tested; decided, Andreas, 2026-12-27). If the leaf has an ECDSA key and states a key usage, that includes `digitalSignature` (tested; decided, Andreas, 2026-12-28). Otherwise the value is malformed (see Missing values).
- **Form of its own:** the agent writes the certificates without the text between them, and the key as PKCS 8. Envoy refuses some pairs that Go accepts, such as a PKCS 1 key in a block `PRIVATE KEY`, and takes them in this form (tested) (decided, Andreas, 2026-12-28). The checks do not cover every pair that Envoy refuses; the rollback does.
- **Expiry:** `spg_agent_certificate_expiry_timestamp_seconds` and `/status` show `notAfter` of every applied leaf. A leaf past `notAfter` is still applied and reported as `AGENT_CERTIFICATE_EXPIRED`, because refusing it would not keep the connection to the backend working either.
- **Rotation:** without `version`, the process that issues certificates writes the new pair into the store, and the agent picks it up within `credentials.refreshInterval`. No overlap is needed, because the backend trusts the issuing CA, not the single certificate; the new pair only has to be written at least `refreshInterval` before the old one expires. With `version`, a rotation is a commit, as for client hashes. The agent rewrites only the SDS file, with the same confirmation and rollback as any other file. Envoy uses the new certificate for new connections, and existing connections keep the old one (tested). If Envoy refuses a pair, the old one stays in use (tested); for the agent this is a rejected file like any other. A backend with OpenSSL accepts a client certificate with a P-384 or P-521 key only over TLS 1.3 (tested; decided, Andreas, 2026-12-27).
- **Mounted Kubernetes TLS Secret:** with the `file` store, a path can be a directory with `tls.crt` and `tls.key` (see File and env). A certificate from cert-manager can thus be mounted directly, without the agent talking to the Kubernetes API (decided, Andreas, 2026-12-28).
- **Not covered:** issuing certificates, e.g. from the Vault PKI secrets engine, which would mean writing to Vault; encrypted private keys; certificates for the listeners, because TLS terminates at the load balancer (concept).

## Artifacts and state

- **Wasm modules:** pulled as `image@digest`; the tag in the name does not count. The image must match `allowedSources`. With `bundle.layout` the agent takes a module from the same layout by its digest and contacts no registry; `oras cp <image>@<digest> --to-oci-layout <dir>` puts it there (tested with oras 1.5.0) (decided, Andreas, 2026-12-28). The agent accepts OCI artifacts in the [Wasm OCI artifact layout](https://tag-runtime.cncf.io/wgs/wasm/deliverables/wasm-oci-artifact/) of the CNCF with exactly one layer of media type `application/wasm` (documented there); other formats are refused (decided). It checks the layer digest and `limits.wasmBytes` and writes the module to the path from the manifest (`wasm/<definition>-<digest>.wasm`, spec 003), which is never overwritten.
- **Module signatures (spec 007, V1):** the signed manifest pins the module's digest, which covers integrity. Unless `verify.wasm.mode` is `off`, the agent also verifies the module's referrers against the `wasm` signers after checking the digest and before writing the file, which proves origin. Under `enforce` a failure refuses the whole bundle with `AGENT_ARTIFACT_SIGNATURE`, under `warn` the module is written and the warning reported. The result is kept in the state per module digest and trust configuration, so a module is verified once, not on every poll.
- **Validator data:** taken from the bundle layer and written to `/etc/spg/files/<group-path>/@<digest>/<path>` in stage 1, before the configuration that points to it. `<digest>` changes with the content (spec 005), so changed data always gets a new directory and an existing file is never replaced in place; a document and the files it references switch together. Old directories are removed in stage 5, once the applied bundle does not list them. Each file is still written by atomic rename, so a validator never reads a partly written file.
- **State in `/var/lib/spg/`:** `state.json` (applied digest, digest of its valid signature, Wasm verification results, applied time slice, version and SHA-256 of every written file, and for each set of files that Envoy refused a hash over them, the digest of the bundle, the status code and the file that failed) and the parts of the bundles. Never values or tokens. The directory is the agent's own volume, not visible to Envoy.
- **When the state is written** (decided, Andreas, 2026-12-28). Before stage 1 the agent writes the new state to `next.json`. After stage 4 it renames that file to `state.json`. A full volume thus shows before the first file changes (`AGENT_STORAGE`), and the rename needs no space. If the agent stops in between, the state still names the bundle of before. The next agent goes back to that, and then applies the new one. This is no drift, so it reports none. `next.json` stays until every file is right again.
- **Parts of a bundle** (decided, Andreas, 2026-12-28): the OCI manifest, the config blob, the layer, the valid signature and the modules, each in a file `blobs/sha256/<digest>`, as the source gave them. A part goes to the disk while it arrives and gets its name only once its digest is right. The layer stays packed, and placeholders stay placeholders. A part that is there is not loaded again. Before the agent loads another bundle, and at its start, it deletes every part that does not belong to the applied bundle. If the volume does not take a part, that is `AGENT_STORAGE`.
- **Registry unreachable:** running pods are not affected (R-05). An agent restart continues from the state without the registry, and an Envoy restart reads the files from its volume. A new pod needs the registry. For that case the installation runs a registry mirror or pull-through cache in the cluster, which also covers the container images; the agent does not change and has no persistent cache volume (E-09, decided, Andreas, 2026-12-22). A persistent volume would not help a new pod on another node anyway.

### Memory

The container of the agent gets 320 MiB (spec 011). The files for Envoy lie in memory volumes and count as memory of the agent, because it writes them (tested).

- **320 MiB suffice for the limits above.** Tested with the 320 MiB as a hard limit: two bundles with 62 MiB in 9,992 files and with 40 MiB of modules, one applied in the place of the other and back. The agent then holds up to 257 MiB that the kernel cannot take back: 118 MiB of files, 119 MiB of Go and 20 MiB of the kernel, mostly for the names of the files. If a changed secret or a time slice comes while it unpacks another bundle, it holds up to 300 MiB (tested) (decided, Andreas, 2026-12-28).
- **256 MiB were too little.** A GitHub runner ended an agent that had 256 MiB (tested). On two other systems it held 232 MiB, and up to 41 MiB more waited for the disk (tested). Some kernels end a container in this state instead of waiting for the disk. That this was the cause is assessed.
- **Go gets a limit of its own.** Go does not know about the volumes. It would take the memory that the files need, and the kernel would end the agent. So the agent sets the memory limit of Go to that of its container minus 192 MiB: 128 MiB for the volume, and 64 MiB for the kernel and everything else outside of Go. It is at least 64 MiB. Without a limit for the container there is none for Go, and the environment variable `GOMEMLIMIT` wins (decided, Andreas, 2026-12-28).
- **Large files go to the disk in steps.** What still waits for the disk counts as memory of the agent too. So the agent waits for the disk after every 4 MiB of a file (decided, Andreas, 2026-12-28).
- **A secret that stays the same unpacks nothing.** The agent reads the secrets again and again, maybe while it unpacks a new bundle. Only a changed one makes it unpack the bundle in use as well (decided, Andreas, 2026-12-28).
- **Larger `limits` need more memory.** A pod that raises them needs a higher memory limit for the agent, and a larger volume for the files. `spg workload render` writes neither `limits` nor the size of the volume from a field, so this concerns only pods that somebody writes by hand.
- **`bundle.json` has a bound, the files have none.** Reading a `bundle.json` of 16 MiB took at most 98 MiB in every case tested. For a valid file with a single text of 64 MiB it was 192 MiB. A file with three million placeholders that `bundle.json` does not list needs 1 GiB (tested), and then the kernel ends the agent while Envoy goes on. `spg` writes no such file, and whoever can push one can also change what the gateway does (decided, Andreas, 2026-12-28).
- **The volume holds the modules of two bundles during a change.** If the files of both do not fit into its 128 MiB, the agent refuses the new bundle with `AGENT_STORAGE` and changes nothing (tested).

## Upgrades and versions

Decided (Andreas, 2026-12-22), except where marked. `spg`, `spg-agent` and the bundle format share one version, Envoy has its own, pinned in `Gateway.spec.envoy` (concept, Versions and Releases). Agent and Envoy change with a pod rollout of the workload, the bundle format with the `spg` the pipeline uses.

| Upgrade | Rolled out by | Order |
| --- | --- | --- |
| agent | workload (`Gateway.spec.agent.image`), per gateway and environment | first; gateways may be upgraded at different times and run different versions, never one older than the pipeline's `spg` |
| `spg` | the platform team's central pipeline | only after all agents run at least the new release (precondition) |
| Envoy | workload (`Gateway.spec.envoy.image`) | first |
| bundles rendered for the new Envoy | pipeline | after the new pods run |

- **Precondition** (Andreas, 2026-12-22): the platform pipeline moves to a new `spg` release only after every agent runs at least that release. Agents of different gateways may run different versions, as long as none is older than the pipeline's `spg`; the oldest agent decides when the pipeline can move on. `spg render` reports `BUNDLE_AGENT_BEHIND` (warning, spec 005) for every gateway whose `Gateway.spec.agent.image` is older than `spg` itself, so the platform team sees which gateways still block an upgrade.
- **The newest agent reads every older bundle** (Andreas, 2026-12-22). Because agents are upgraded first, a new agent must apply bundles written by every earlier `spg`. Agents therefore never drop an older `formatVersion` or the older form of a feature. `spg` never has to render down to older agents.
- **Same result as the older agent:** a newer agent applies an older bundle so that Envoy gets exactly the files the agent of that bundle's release would have written. Features the bundle does not use stay unused, e.g. no certificates. Improvements of the agent itself, such as metrics, retries or presence records, apply to every bundle, because they do not change what the gateway does. A change of what the gateway does, e.g. how a missing value is treated, comes only with a new manifest field and thus a higher `agent.minVersion`, never as a new default for old bundles.
- **The bundle names the agent it needs** (decided, Andreas, 2026-12-22). The manifest carries `agent.minVersion`, the lowest agent version that understands every feature the bundle uses (spec 005). `spg` takes it from a table in its source that names, for every manifest feature, the agent release that introduced it, so a bundle that does not use a new feature still works with older agents. The table stands next to the format, in the package that `spg` and the agent share. Each line has a feature, the first release of the agent that understands it, and a test on the manifest whether a bundle uses it. `agent.minVersion` is the highest of these releases among the features used. The table starts with `formatVersion 1`, which every bundle uses and which covers the types of files, `schedule`, artifacts of the type `wasm`, `services`, and one line per value format that `render` writes: `sha256-hex-list`, `string`, `pem-certificate` and `pem-private-key`; all of them with `0.1.0`. If the first release of the agent lacks one of them, its line gets the release that brings it, before that agent is released. A new policy, filter or field of Envoy never needs a line (decided, Andreas, 2026-12-27).
- **Checked when rendering:** `spg render` compares `agent.minVersion` with the version of `Gateway.spec.agent.image` in the environment, i.e. the agent that the workload deploys there. If that agent is older, rendering fails with `BUNDLE_AGENT_VERSION`, naming the feature and the version it needs (spec 005). The incompatibility thus shows up in the pull request, not on the gateway. The image tag must be the version of the agent, e.g. `gateway-agent:0.3.0`, or `gateway-agent:0.4.0-rc.1` for a candidate (spec 015).
- **Checked by the agent:** an agent older than `agent.minVersion` refuses the whole bundle with `AGENT_VERSION` and keeps running with its applied configuration. This can only happen while a workload rollout is still in progress; the status records of the old pods report `rejected` with this code, so `push --wait` fails with a clear reason.
- **A release stands for its candidates too** (decided, Andreas, 2026-12-29). An agent 0.4.0-rc.1 applies a bundle with `agent.minVersion: 0.4.0`. Semantic versioning puts a candidate before its release. In that order it would refuse every bundle of its own `spg` that uses a feature new in this release, and a candidate of 0.1.0 would refuse all of them. `spg render`, the agent and `push --check-agents` compare in the same way.
- **A feature that comes after a candidate** (proposal) names the next one in the table, e.g. `0.4.0-rc.2`. This line needs a newer agent than a line with `0.4.0`: 0.4.0-rc.1 refuses a bundle with the feature, and 0.4.0-rc.2 and 0.4.0 apply it.
- **Unknown fields are ignored:** every feature that changes what the gateway does raises `agent.minVersion`, so a field that an agent of that version does not know can only be informational. The agent ignores it and reports `AGENT_FORMAT_UNKNOWN_FIELD` (warning, with the paths of the first ten and the number of the others) (decided, Andreas, 2026-12-28). A message shows only the start of a long name or value from the manifest.
- **Backward compatibility:** an agent applies every bundle whose `agent.minVersion` is not newer than its own version.
- **Format version:** `formatVersion` starts at 1, and the media types of spec 005 carry the same number (`...bundle.v1`). New features never raise it; they raise `agent.minVersion`. It changes only if the manifest changes so much that an older agent could not even read `agent.minVersion`, e.g. if it were split into several blobs. A new format version comes with the agent release that introduces it, so the bundle's `agent.minVersion` rises with it and `spg render` catches it in the pull request like any feature; like every agent, it keeps reading all earlier formats.
- **Optional: check the agents that run** (Andreas, 2026-12-22: offered, not required). With status records, agents also keep a presence record, and `push --check-agents` refuses to move the environment tag while an agent that reported recently is older than the bundle's `agent.minVersion` (see Status records). This closes the gap of a rollout in progress, when `Gateway.spec.agent` already names the new version but old pods still run.
Alternatives considered for agent compatibility (example: backend certificates arrive with agent 0.4.0, `test` runs 0.4.0, `prod` still 0.3.0):

| Option | What happens in the example | Why not, or not alone |
| --- | --- | --- |
| `formatVersion` only, bumped for every new feature | `spg` 0.4.0 writes format 2 for every bundle; all `prod` bundles are refused on the gateway, also those without certificates | too coarse, and found only after the push |
| feature list `requires`, like the `crit` header of JSON Web Signatures (documented, RFC 7515, section 4.1.11) | only the `prod` bundle with a certificate is refused, on the gateway | `spg` cannot check it in the pull request without knowing which features the deployed agent has, which again needs a version |
| `agent.minVersion`, checked by `spg render` and the agent (decided) | rendering for `prod` fails in the pull request: `invoices` needs agent 0.4.0, `prod` runs 0.3.0 | – |
| render down to the configured agent, e.g. an older encoding of a feature | as above, plus `spg` writes an older form where one exists | not needed: `spg` is upgraded only after all agents (decided) |
| a version skew rule, e.g. `spg` at most one minor version ahead of the agent, as Kubernetes does for its components (documented, [version skew policy](https://kubernetes.io/releases/version-skew-policy/)) | `spg` 0.4.0 and agent 0.3.0 are allowed, yet the certificate still is not understood | says which versions may meet, not which bundle needs what |
| `push` also checks the agents that actually run, from their status records | during the rollout of 0.4.0 in `prod`, `push` waits until no pod reports 0.3.0 | offered as an option (`push --check-agents`), because it needs status records, which are optional |

- **Envoy version (decided, Andreas, 2026-12-28):** the manifest's `envoy.version` names the Envoy version the bundle was rendered and validated for (spec 005). The agent refuses a bundle for a newer minor version than its `envoy.version` with `AGENT_ENVOY_VERSION`, before it writes anything, because the bundle may use fields that this Envoy does not know. Bundles for the same or an older minor version are accepted: in the v3 API no field is ever removed, and Envoy never removes the implementation of a deprecated field (documented, [API versioning](https://github.com/envoyproxy/envoy/blob/v1.36.2/api/API_VERSIONING.md)). Patch versions are ignored.
- **Why the configured version:** at the first apply Envoy is not running yet, so the agent compares with `envoy.version` from its configuration. Once Envoy runs, it reads `version` from `GET /server_info` (format `<revision>/<version>/<status>/<build type>/<TLS library>`, documented in source v1.36.2, `version.cc`) and reports `AGENT_ENVOY_MISMATCH` if the minor version differs, e.g. because the image was overridden.
- **During an Envoy upgrade,** new pods start with the bundle that is still tagged, which is older and accepted. If the new bundle is pushed too early, old pods refuse it and keep running unchanged until they are replaced.
- **An agent without a release** is one that was built from a commit without a tag. It calls itself `dev` and refuses no bundle for `agent.minVersion` (decided, Andreas, 2026-12-28).
- **Agent upgrades are pod rollouts.** The state lives in the pod's volume, so a new agent never reads the state of an older one. `/status`, `spg_agent_build_info` and status records report the agent version, the formats it reads and the Envoy version, so the pipeline can see when every agent of an environment runs the new release.

## Endpoints

On `listen` (default `:8081`):

| Path | Method | Answer |
| --- | --- | --- |
| `/ready` | GET | 200 once the bootstrap and the first bundle are written, the files match the state after a restart, or Envoy runs already; 503 before. Startup probe of the agent |
| `/healthz` | GET | 200 as long as the agent runs. Liveness probe of the agent. It does not look at the main loop: a change can take minutes, and a restart would lose the values that a rollback needs (decided, Andreas, 2026-12-28) |
| `/envoy/ready` | GET | 200 if Envoy serves requests, see below; 503 otherwise. Readiness probe of the Envoy container (decided, Andreas, 2026-12-28) |
| `/status` | GET | status as JSON, see below |
| `/sync` | POST | `202`; `429` within 5 seconds of the previous call |
| `/metrics` | GET | metrics of the agent in Prometheus text format |
| `/envoy/metrics` | GET | Envoy's metrics in Prometheus text format, see Envoy's metrics; 503 if the admin socket does not answer. The answer ends after one minute at the latest |

`/envoy/ready` exists because the kubelet cannot reach Envoy's admin socket and because Envoy's `/ready` says too little: it answers 200 in the state LIVE (documented, [admin interface](https://www.envoyproxy.io/docs/envoy/latest/operations/admin)), which an Envoy without listeners reaches as well. The Envoy container's probe targets the agent's port, which works because the containers of a pod share one network namespace (assessed). The endpoint answers 200 if all of this holds (decided, Andreas, 2026-12-28):

- Envoy's `/ready` answers 200.
- `version_text` is not empty for `lds.yaml` and for `rds/spg---ingress.yaml`. If Envoy refuses the public listener or its routes at its start, it is LIVE, and every host gets no connection or `404` (tested). The version of `lds.yaml` is also empty if Envoy refuses only the listener of a group: the pod then stays out of service although it serves the other groups (tested). A refused route file of a group does not count.
- Envoy has confirmed a bundle once. The state keeps this across a restart of the agent. If the agent discards its state while Envoy runs, it still counts (see Startup).
- Envoy does not drain.

The registry and the secret store do not count, so their outage never takes a pod out of service.

**Envoy may be busy.** While it compiles new Wasm modules, it serves all requests and answers nothing on the admin socket, for 44 s in a run with one CPU (tested). Three failed probes would take the pod out of service, and all pods get a new bundle at about the same time. The agent therefore waits 500 ms for Envoy, half the limit of the probe (spec 011). If Envoy takes the connection and does not answer while a change runs, the endpoint repeats its last answer about the same start of Envoy, for at most `confirmTimeout` after Envoy's last one. At any other time no answer means 503 (decided, Andreas, 2026-12-28).

```json
{
  "gateway": "main",
  "environment": "prod",
  "desired": { "digest": "sha256:...", "revision": "3f2c1ab9e0d4" },
  "applied": { "digest": "sha256:...", "revision": "3f2c1ab9e0d4", "at": "2026-12-21T17:00:00Z",
               "slice": { "index": 1, "from": "2027-04-01T00:00:00Z" } },
  "nextSlice": { "index": 2, "from": "2027-07-01T00:00:00Z" },
  "inSync": true,
  "agent": { "version": "0.1.0", "formats": [1] },
  "envoy": { "live": true, "confirmed": true, "version": "1.40.2" },
  "credentials": { "total": 212, "missing": ["billing.new-app"] },
  "certificates": [ { "id": "upstream/billing/invoices/certificate", "notAfter": "2027-03-01T12:00:00Z" } ],
  "lastError": { "code": "AGENT_SECRET_STORE", "at": "2026-12-21T16:58:00Z" }
}
```

- A field without a value is absent: `desired` before the first answer of the registry, `applied` before the first confirmation, `nextSlice` without another boundary, `lastError` without an error. `from` is absent in slice 0, and `bundle` is there if the configuration names one (decided, Andreas, 2026-12-28).
- `applied` is what Envoy has confirmed. If the agent has written a bundle without Envoy, the answer still names the one of before, and `inSync` is `false` (decided, Andreas, 2026-12-28).
- `desired` names the `revision` once the agent has loaded the bundle, before Envoy gets it. `applied` followed 45 to 84 ms later in a gateway with one API (tested). It takes longer if a stage has to wait, and it does not come as long as the bundle is refused. Until `applied` names the bundle, Envoy can still answer by the old one. So whoever waits for a change compares `applied`: a script that looked for the revision anywhere in the answer got a `429` by the old limit (tested).
- `total` and `missing` count the credentials of the applied bundle. After a restart, `missing` and `certificates` are empty until the agent has read the values. Until then `spg_agent_credentials_missing` is 0 and `spg_agent_certificate_expiry_timestamp_seconds` is absent.

No endpoint returns a credential value, a token or file content.

On `drainListen` (default `:8082`):

| Path | Method | Answer |
| --- | --- | --- |
| `/envoy/drain` | GET | starts the drain of Envoy and answers 200 after `drainTime`, see Shutdown; 503 at once if Envoy does not run |

## Metrics

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `spg_agent_build_info` | gauge, always 1 | `version`, `formats` (e.g. `1,2`), `envoy` | agent version, bundle formats it reads, configured Envoy version |
| `spg_agent_certificate_expiry_timestamp_seconds` | gauge | `credential` | `notAfter` of the applied leaf certificate per `pem-certificate` id (S-07) |
| `spg_agent_bundle_info` | gauge, always 1 | `state` (`desired`, `applied`), `digest`, `revision` | which bundle the tag points to and which one runs |
| `spg_agent_in_sync` | gauge | – | 1 if the applied digest equals the desired one, the effective time slice is applied, and files and Envoy versions match the state; 0 also before the first answer of the registry. Stage 5 does not count |
| `spg_agent_slice` | gauge | – | index of the applied time slice |
| `spg_agent_slice_from_timestamp_seconds` | gauge | – | instant of the applied time slice |
| `spg_agent_next_slice_timestamp_seconds` | gauge | – | instant of the next boundary; absent if there is none |
| `spg_agent_apply_total` | counter | `result` (`applied`, `refused`, `rejected`) | applies by outcome, also of time slices and new values. `refused` is a bundle that the agent did not show to Envoy, `rejected` one that Envoy refused or did not confirm. A repeated try with the same outcome does not count |
| `spg_agent_apply_duration_seconds` | histogram | – | from tag check to the end of stage 4 |
| `spg_agent_last_apply_timestamp_seconds` | gauge | – | time of the last applied bundle |
| `spg_agent_credentials_missing` | gauge | – | number of credential ids without a usable value, also if only Envoy refuses it |
| `spg_agent_errors_total` | counter | `code` | status codes of level warning and error |
| `spg_agent_registry_throttled_total` | counter | – | answers with `429`, also of the token service or the storage of a registry |
| `spg_agent_signature_checks_total` | counter | `class` (`bundle`, `wasm`, `state`), `result` (`valid`, `invalid`, `missing`) | signature checks (spec 007); one that could not read the signatures does not count |
| `spg_agent_status_records_total` | counter | `signed` (`true`, `false`), `result` (`written`, `failed`) | status records written (V1) |
| `spg_agent_envoy_live` | gauge | – | 1 if Envoy's `/ready` answers 200. The agent asks at every request for `/metrics`; a busy Envoy keeps its value as in Endpoints |

### Envoy's metrics

Decided (Andreas, 2026-12-23): `/envoy/metrics` passes on Envoy's own statistics, because nothing outside the pod can reach the admin socket.

- **Request:** `GET /stats/prometheus?usedonly` on the admin socket. The agent streams the answer unchanged with its content type and compresses it if the client accepts gzip, which Envoy does not do itself (tested with 1.40.2; Prometheus 3.17 reads the result). Neither the query nor the headers of the caller reach Envoy, which would answer some `Accept` headers with protobuf (tested). If the socket does not answer within 5 seconds, the endpoint answers 503.
- **`usedonly`** leaves out everything Envoy has not written since its start. Tested with 50 groups and 100 APIs without policies, after one request per group:

  | | Size | Time series | Time in Envoy |
  | --- | --- | --- | --- |
  | everything | 3.8 MB | 40,700 | 80 ms |
  | `usedonly` | 1.1 MB, 42 KB compressed | 12,000 | 24 ms |

  The price: a counter appears with its first value instead of 0, so `rate()` in Prometheus misses the first increase after a start (assessed).
- **A path of its own** and not part of `/metrics`, so the agent's metrics stay readable while Envoy hangs or restarts. The monitoring system reads both paths of the same port.
- **What it shows:** requests, status classes and latency per group (label `envoy_http_conn_manager_prefix`) and per API for requests that reach the backend (`envoy_cluster_name`, e.g. `upstream---billing---invoices`) (tested). Requests that a policy rejects count only for the group. Metrics per client and per policy follow with O-05 (V1).
- **No secrets:** the names of the statistics come from resource names, and the values are numbers (assessed).

## Logs

JSON lines on standard output with time, level, code, message and, where relevant, digest, revision, slice, file and credential id. Never a credential value, a token or file content (S-06).

## Status codes

| Code | Level | Meaning | Effect |
| --- | --- | --- | --- |
| `AGENT_CONFIG` | error or warning | invalid configuration, or an address that cannot be opened; as a warning, a part of `trust` that the agent does not verify yet | exit 1; the warning has no effect |
| `AGENT_BOOTSTRAP` | error | bootstrap missing, not one YAML mapping, containing a placeholder, or not writable | exit 1 |
| `AGENT_REGISTRY` | warning | the registry or the layout gives no usable answer: unreachable, throttled (`429`), login refused, `registry.authFile` not readable; the tag, the manifest, the config blob or the layer is missing; a layout cannot be read or gives `bundle.tag` to no bundle or to two; under `enforce` the signatures cannot be read (decided, Andreas, 2026-12-28) | retry with backoff, configuration stays |
| `AGENT_SIGNATURE` | error or warning | bundle signature missing or invalid; error under `enforce`, warning under `warn`, also if the registry does not give the signatures (spec 007) | `enforce`: bundle refused; `warn`: applied |
| `AGENT_ARTIFACT_SIGNATURE` | error or warning | Wasm module signature missing or invalid; level as above (V1) | `enforce`: bundle refused; `warn`: module written |
| `AGENT_STATE_SIGNATURE` | error | after a container restart the state is damaged, or the stored bundle fails verification under `enforce` | state discarded, bundle loaded again; the files stay until then, `spg_agent_in_sync` 0 |
| `AGENT_TARGET` | error | manifest names another gateway, bundle or environment | bundle refused |
| `AGENT_PARTIAL` | error | `partial: true` | bundle refused |
| `AGENT_FORMAT` | error | in a registry, the tag names something that is no bundle; unknown `formatVersion` or invalid manifest | bundle refused; the agent keeps running with the applied configuration |
| `AGENT_VERSION` | error | the agent is older than the bundle's `agent.minVersion` | bundle refused; the agent keeps running with the applied configuration |
| `AGENT_FORMAT_UNKNOWN_FIELD` | warning | the manifest has a field the agent does not know | field ignored, bundle applied |
| `AGENT_ENVOY_VERSION` | error | the bundle was rendered for a newer Envoy minor version than `envoy.version` | bundle refused before anything is written |
| `AGENT_ENVOY_MISMATCH` | warning | the running Envoy's `server_info` names another minor version than `envoy.version` | reported; checks keep using `envoy.version` |
| `AGENT_CONTENT` | error | path rule, digest, unlisted file, schedule or limit violated, also `limits.wasmBytes`; the layer is no archive | bundle refused |
| `AGENT_SOURCE` | error | bundle repository or artifact outside `allowedSources` | bundle refused |
| `AGENT_ARTIFACT` | error | module not found, wrong digest or unsupported format; if its registry does not answer, it is `AGENT_REGISTRY` | bundle refused |
| `AGENT_STORAGE` | error | the volume of the agent does not take a part of the bundle, that of the validators no data, or that of Envoy no file; with the reason of the system (decided, Andreas, 2026-12-28) | bundle refused, retry; for the volume of Envoy rollback, files marked |
| `AGENT_SERVICE_MISSING` | error | socket of a service listed in the manifest missing | bundle refused |
| `AGENT_SECRET_STORE` | warning | store unreachable, login failed and no token left, or server error; it knows none of several paths; the bundle pins a version, and the store is not `vault` | nothing written, retry |
| `AGENT_CREDENTIAL_MISSING` | warning or error | value not found; level by format, see Missing values. Also a file that has to be written with a value that the agent does not know after a restart | client denied or bundle refused; on a refresh, the old value of another format stays |
| `AGENT_CREDENTIAL_MALFORMED` | warning or error | value has the wrong form, or a private key does not match its certificate | same as above |
| `AGENT_CERTIFICATE_EXPIRED` | warning | an applied leaf certificate is past its `notAfter` (S-07) | applied anyway; the backend decides |
| `AGENT_ENVOY_UNAVAILABLE` | warning | Envoy does not run, is not ready yet or does not answer | files written without confirmation; if it only does not answer, the change waits |
| `AGENT_ENVOY_WARMING` | warning | clusters still wait for DNS 5 seconds after `cds.yaml`; with their names (decided, Andreas, 2026-12-28) | the change goes on; their hosts can answer `503` |
| `AGENT_ENVOY_REJECTED` | error | Envoy refused a file, or ended during the change | rollback, files marked; without a previous bundle the files stay |
| `AGENT_ENVOY_TIMEOUT` | error | no confirmation within `confirmTimeout` | rollback, retry |
| `AGENT_SLICE_REJECTED` | error | Envoy rejected the files of a time slice | previous slice stays active, retry on credential change or new bundle |
| `AGENT_DRIFT` | warning | file on disk or version in Envoy differs from the state | file written again |
| `AGENT_STATUS_RECORD` | warning | status record could not be written (V1) | retry, no effect on the gateway |
| `AGENT_STATUS_SIGN` | warning | `status.signingKey` is set, but the key cannot be read or used (V1, spec 007) | record written unsigned; key read again with the next refresh |

## Drift

Every 60 seconds the agent compares:

- the SHA-256 of every file on disk with its state; a difference is written back in the order of Stages and reported as `AGENT_DRIFT`;
- `bootstrap.yaml` with `SPG_ENVOY_BOOTSTRAP`; a difference is written back and reported in the same way. An Envoy that runs has read the file already, but the next one reads it again (decided, Andreas, 2026-12-28);
- the `version_text` of every subscription with the version in its state; a difference is repaired in the same way.

The clusters and files that wait for stage 5 are no drift (decided, Andreas, 2026-12-28).

It also does so when an Envoy has started, and before every change. While a change waits for Envoy, it does not look. Once Envoy runs, it writes and confirms all files of that change anyway (decided, Andreas, 2026-12-28).

A directory is not repaired, also not its mode, which counts when Envoy starts again. Envoy watches the directory itself, so if somebody deletes or replaces one, it sees no change in it any more until it restarts (tested). The next change then ends with `AGENT_ENVOY_TIMEOUT` (decided, Andreas, 2026-12-28).

Together with the comparison of desired and applied digest and of effective and applied time slice this gives `spg_agent_in_sync`. Each agent thus detects drift between the environment tag and its own gateway (G-07) without a central component; an alert on `spg_agent_in_sync == 0` for some minutes covers it in monitoring. The comparison of rendered bundles stays with `spg diff` (C-03), and drift of the pod spec with `spg workload verify` (C-10).

## Status records

Decided (Andreas, 2026-12-22), V1, optional. `push --wait` (C-04), promotion (G-12) and an overview of all replicas need a place outside the pod where the agents report which bundle they run. An agent writes status records only if `status.repository` is set, and signs them only if `status.signingKey` is set as well. An installation without status records does not use `push --wait`; it would find no records and give up after `--wait-timeout`.

- **Where:** a separate repository in the same registry, e.g. `registry.internal/symplegate/status/main`, configured as `status.repository`.
- **What:** after every result for a digest, the agent pushes a small OCI artifact with `artifactType` `application/vnd.symplegate.status.v1` and an empty layer list. Its config blob is JSON with gateway, environment, pod name, agent version, digest, revision, applied time slice, result (`applied` or `rejected`), status codes and time. No values.
- **Tag:** `<environment>-<digest, 12 hex>-<result>-<pod>`, written once and never moved.
- **Presence record (optional check, Andreas, 2026-12-22):** with status records, the agent also writes a presence record at startup and every `status.presenceInterval` under the tag `<environment>-presence-<pod>`, the only tag in the status repository that moves. Its config blob holds pod name, agent version, Envoy version, applied digest and time. `push --check-agents` reads the presence records of the environment, counts those younger than two intervals as running agents, and refuses to move the environment tag with `PUSH_AGENT_VERSION` while one of them is older than the bundle's `agent.minVersion`; with `--wait` it waits for the rollout up to `--wait-timeout`. Records of pods that are gone simply age out. With 1,600 agents and 10 minutes this is about 160 writes per minute to the registry.
- **Signature (spec 007, I-14, opt-in):** only if `status.signingKey` is set. The key is a PEM value `{"value": "<PEM>"}` at that full path in the secret store, one key pair per environment, created outside Symplegate; the agent reads and refreshes it with the credentials (`credentials.refreshInterval`) and keeps it only in memory. It uploads the record by digest, signs the digest, uploads the Sigstore bundle as a referrer and sets the tag last, so `push --wait` never sees a record before its signature. If the key cannot be read, the record is written unsigned and `AGENT_STATUS_SIGN` reported; the mode on the verifying side decides whether it counts. `push --wait` verifies against the `status` signers that `spg render` copies into the manifest (spec 005) and reports `PUSH_STATUS_SIGNATURE`. Keyless signing is not offered, because it would need Fulcio at runtime (spec 007, I-09).
- **`push --wait`:** belongs to the call that moves the environment tag, i.e. `push` without `--hold` or `push --existing` (spec 007, decision 20). It reads the status repository given with `--status <repository>`, the same value as the agents' `status.repository`, and lists its tags with the prefix `<environment>-<digest, 12 hex>-`. It succeeds once `--min-agents` (default 1) different pods report `applied`, fails with exit code 1 as soon as one reports `rejected`, and gives up after `--wait-timeout` (default 5 minutes). `push` thus still contacts only the registry.
- **Promotion:** `push --wait` writes the number of agents that applied the bundle into the receipt. An `Environment` could later require it in addition to the successful push.
- **Separate repository:** registries grant push rights per repository. An agent allowed to push to the bundle repository could move the environment tag to an older, still validly signed bundle.
- **Retention:** a retention rule of the registry deletes status tags after e.g. 30 days.

Alternatives:

- **Query the agents' metrics in Prometheus:** the agent needs no write access anywhere. But `push` would need the monitoring API in addition to the registry, and every installation would need a Prometheus-compatible system.
- **Kubernetes API, e.g. a pod annotation:** contradicts the decision that the agent does not talk to the Kubernetes API, and the pipeline would need access to the cluster.
- **A status service of its own:** one more component to build and operate.

## Security

- **Tokens:** the agent is the only container that receives the ServiceAccount token, as a projected volume for Vault; the pod has `automountServiceAccountToken: false` (concept, R-14). The Vault token is kept only in memory.
- **Untrusted until verified:** where verification is configured, the agent verifies the signature before it reads any other content of the bundle. Path rules, digests and `limits` apply in every mode. Trust comes only from the workload, never from a bundle (spec 007).
- **File permissions:** files in `/etc/envoy/generated/` get mode 0640 and Envoy's group, directories 0750; validator data gets mode 0644, because it contains no secrets. The agent runs with Envoy's group as its primary group. UIDs and groups are in [spec 011](../011-workload/spec.md) (tested).
- **Admin socket:** the agent uses only `GET /ready`, `GET /stats`, `GET /stats/prometheus`, `GET /server_info` and, only when `/envoy/drain` is called, `POST /drain_listeners?graceful`. It calls no other mutating endpoint and never `/config_dump`, which shows Wasm configurations including hashes (concept). Envoy must begin each answer within 5 seconds, and within 500 ms for a readiness check. No socket file, a refused connection and one that ends before the answer mean that Envoy does not run (tested) (decided, Andreas, 2026-12-28).
- **Credentials of others:** `{ credential: <path> }` in the config of a policy can name every path below `pathPrefix`, also that of another group, and the policy can send the value to a backend of its own group. The same holds for `upstreamTls.clientCertificate.credential`: the API then presents the certificate of another group to its backend. The review of the pull request has to catch both; a rule for it is an open point of spec 008.
- **Endpoints:** no value in any answer; `/sync` takes no input and is rate-limited.
- **Status signing key:** like a credential value, it never appears in the state, a file, a log, a metric or a status record, and Envoy never sees it.
- **Drain endpoint:** whoever reaches `/envoy/drain` can take a replica out of service. The workload therefore adds a NetworkPolicy that lets other pods reach only Envoy's listener ports and, from the monitoring system, `listen`, never `drainListen`. Traffic from the pod's own node, which carries the kubelet's hooks and probes, cannot be blocked by a NetworkPolicy (documented, [network policies](https://kubernetes.io/docs/concepts/services-networking/network-policies/), "What you can't do"), so the hook keeps working. Processes on the node itself can still reach it.
- **Text from a bundle:** names in a message are quoted, and a message is cut after 2,000 bytes, so nobody who can push can fill the log (decided, Andreas, 2026-12-28).
- **Registry rights:** read for the bundle repository and the artifact repositories; push only for the status repository (V1), including the referrers of signed records. One pull identity per environment, so a test environment cannot use up the rate limit of prod.

## Outside Kubernetes

The same binary works with the same variables in Docker Compose (R-03) and on VMs (R-04). `spg workload render --format compose` writes the file for Compose, which starts Envoy with `depends_on` once the agent's `/ready` answers 200 ([spec 016](../016-helm-and-compose/spec.md)); on VMs a systemd unit of the agent runs before the Envoy unit. With `bundle.layout` the agent reads a local OCI image layout instead of a registry, e.g. for `spg run` (C-05), and verifies signatures as configured, unless `mode` is `off`. It treats the layout like a registry: with every poll it reads `index.json` and the manifests that carry the tag, and it loads the bundle only if the digest changed (decided, Andreas, 2026-12-28).

## Acceptance criteria

1. With a valid bundle, the agent writes the bootstrap and all files before `/ready` returns 200. After Envoy starts, `version_text` of every subscription equals the version in the state, and `/envoy/ready` returns 200.
2. A bundle with an invalid signature under `enforce`, another gateway, bundle name or environment, `partial: true`, an unknown `formatVersion`, a source outside `allowedSources`, a missing socket or an unreachable secret store is not applied, the matching status code is reported, and no file on the gateway changes (together with spec 005, acceptance criterion 10).
3. A recording file writer shows the order Wasm and data, SDS, CDS, ECDS and the route files that lose no host, LDS, `rds/spg---ingress.yaml`, the route files that lose a host and, at least `drainTime` later, CDS without the kept clusters and the removals; every write is a rename within the same volume, and no reader ever sees a partly written file.
4. A bundle that changes only one contract rewrites exactly one RDS file; `listener_manager.lds.update_attempt` does not change.
5. A bundle with an RDS file that Envoy rejects leads to: previous files restored, all versions equal to the previous state, `AGENT_ENVOY_REJECTED`, `spg_agent_apply_total{result="rejected"}` incremented. The agent does not apply the digest again until the tag moves or a credential value changes one of its files. The same holds if Envoy ends during stages 2 to 4. After a time-out the agent also goes back, but tries the digest again.
6. If Envoy rejects `lds.yaml` or `rds/spg---ingress.yaml` at its start, Envoy's `/ready` returns 200 but `/envoy/ready` returns 503.
7. A group removed in a new bundle: the RDS file of its HCM is deleted only after LDS is confirmed; a Wasm module or a validator data directory is deleted only once the applied bundle does not list it.
8. Changing a client's hash in the store changes the RDS file of the group within `refreshInterval` plus confirmation; no other file is written and Envoy does not restart. With `sha256Previous` set, requests with the old and the new secret succeed.
9. With the secret store unreachable, no file changes, `AGENT_SECRET_STORE` is reported, and the gateway keeps serving; when the store is back, the pending bundle is applied.
10. A client whose hash is not found is denied, all other clients work, and `/status` lists its credential id. If the bundle names two or more paths and the `file` or `vault` store knows none of them, nothing is written, and `AGENT_SECRET_STORE` is reported.
11. With the registry unreachable, the gateway keeps serving; a restarted agent container continues from its state and `/ready` returns 200 without the registry. If the files match the state, it returns 200 without the secret store as well.
12. Changing a file in `/etc/envoy/generated/` by hand is reverted within 65 seconds and reported as `AGENT_DRIFT`, unless a change waits for Envoy.
13. A second `POST /sync` within 5 seconds returns 429.
14. Logs, `/status`, `/metrics`, `/envoy/metrics` and, from V1 on, status records of a test run contain none of the test's credential values.
15. In an end-to-end test with network restrictions, the agent contacts only the registry with the hosts that it names, the secret store and the admin socket, and no Kubernetes API.
16. With a test clock and a bundle with a boundary at `2027-04-01T00:00:00Z`: before the instant slice 0 is applied; within 5 seconds after it, plus the time for confirmation, the files of slice 1 are confirmed and `/status` shows slice 1.
17. A bundle loaded after its first boundary is applied as slice 1 directly; the recording file writer shows no write of a file that exists only in slice 0.
18. An agent restarted after a boundary that passed while it was down applies the effective slice before `/ready` returns 200, if the secret store has all values, Envoy has not refused the slice before and does not run yet. If Envoy runs, `/ready` returns 200 at once, and the agent applies the slice next.
19. If Envoy rejects the files of slice 1, slice 0 stays active, `AGENT_SLICE_REJECTED` is reported and `spg_agent_in_sync` is 0.
20. A registry that answers `429` with `Retry-After: 20` gets no further request from the agent for 20 seconds; the running configuration does not change, and `spg_agent_registry_throttled_total` increases.
21. Status records (V1): after an apply, the status repository holds a tag `<environment>-<digest>-applied-<pod>`; `push --wait --min-agents 2` succeeds once two pods report `applied` and fails when one reports `rejected`.
22. Signatures: the agent meets acceptance criteria 2, 3, 4 and 10 of spec 007 (modes `enforce`, `warn` and `off`, no referrers request without `trust`, stored signature after a restart), and from V1 on also criterion 6 (Wasm module signatures).
23. Signed status records (V1): with `status.signingKey`, the record's tag appears only after its signature referrer exists, and the signature verifies offline with the environment's public key. With the key missing from the store, the record is written unsigned, `AGENT_STATUS_SIGN` is reported, and `spg_agent_status_records_total{signed="false"}` increases.
24. Draining: `GET /envoy/drain` calls `POST /drain_listeners?graceful` on the admin socket exactly once, `/envoy/ready` then answers 503, the hook is answered after `drainTime`, and the recording file writer shows no write afterwards, also when a new bundle or a time slice boundary arrives. A second call during the drain does not reach Envoy. With the admin socket gone, the endpoint answers 503 at once. If Envoy starts again, `/envoy/ready` answers 200 and the agent writes again.
25. Agent version: an agent 0.2.0 applies a bundle with `agent.minVersion: 0.1.0` or `0.2.0` and refuses one with `0.3.0` with `AGENT_VERSION`; nothing is written (V1: the status record reports `rejected`), and afterwards the agent still switches the time slices of the applied bundle, refreshes credentials and applies the next valid bundle. A bundle with an unknown manifest field is applied and reports `AGENT_FORMAT_UNKNOWN_FIELD` with the field path. An unknown `formatVersion` is refused with `AGENT_FORMAT`. Every release keeps the bundles of its acceptance tests as golden inputs; the agent of every later release applies them and writes byte-identical files for Envoy. `spg` 0.4.0 rendering for a gateway whose `Gateway.spec.agent.image` is 0.3.0 reports `BUNDLE_AGENT_BEHIND`. An agent 0.4.0-rc.1 applies a bundle with `agent.minVersion: 0.4.0` and refuses one with `0.4.0-rc.2`, which an agent 0.4.0 applies; `spg render` decides in the same way.
26. Envoy version: with `envoy.version: 1.40.2`, bundles for `1.40.0` and `1.40.1` are applied, a bundle for `1.41.0` is refused with `AGENT_ENVOY_VERSION` before any file is written, also at the first apply while Envoy is not running. A fake admin server reporting `.../1.41.1/Clean/RELEASE/BoringSSL` in `server_info` leads to `AGENT_ENVOY_MISMATCH`.
27. Certificates: with a store value whose key does not match the certificate, the bundle is refused with `AGENT_CREDENTIAL_MALFORMED`. With a matching pair, the SDS file holds both in PEM, in the form that the agent writes, `spg_agent_certificate_expiry_timestamp_seconds` equals the leaf's `notAfter`, and a new pair in the store rewrites only that SDS file within `refreshInterval`. Certificate and key always come from one read of the store, also when the value changes between two refreshes. A directory with `tls.crt` and `tls.key` under the `file` store gives the same result.
28. Presence (V1, optional): an agent with status records renews `<environment>-presence-<pod>` every `status.presenceInterval`. `push --check-agents` with the bundle's `agent.minVersion: 0.4.0` refuses with `PUSH_AGENT_VERSION` while a presence record younger than two intervals names agent 0.3.0, and moves the tag once only 0.4.0 records are that young.
29. Envoy's metrics: after a request to an API, `/envoy/metrics` contains the request counter of its group and of its backend cluster in a form that a Prometheus parser accepts. Query parameters of the caller do not reach the admin socket. With the admin socket gone, it answers 503 while `/metrics` still answers 200.
30. Stops: the agent is stopped at every single write of a change, before the rename and after it, and then goes back to the old bundle or on to the new one. With requests all the time, a host that is served before and after the change is served all the time, apart from the cases that Stages names, and no request passes a policy unchecked.
31. A host whose DNS server never answers delays a bundle by at most 10 seconds and is reported with `AGENT_ENVOY_WARMING`. The other hosts are served all the time.

## Changes needed in other specs

| Spec | Change | State |
| --- | --- | --- |
| 005 | write order: CDS before ECDS and RDS, in stages with confirmation | adopted in pull request #5 |
| 005 | rendered xDS files are `DiscoveryResponse`s without `version_info`; the agent sets it | adopted in pull request #5 |
| 005 | resource and file names only `a-z`, `0-9`, `-` | adopted in pull request #5 (`BUNDLE_NAME`) |
| 005 | a missing client credential becomes an empty list instead of refusing the bundle | decided, done in this pull request |
| 005 | open question "Where does `push --wait` read the agents' status from?" answered by status records; manifest field `status` with mode and signers | decided, done in spec 005 |
| 001 | remove `secretStore.type: kubernetes`; no fields for the KV mount and version | decided, done in this pull request |
| 001, 005 | optional `credential.version` on the client, allowed in overrides, carried as `version` in the manifest's `credentials` entry; only with `vault` (`CLIENT_CREDENTIAL_VERSION`) | decided, done in this pull request |
| 008, 002 | rules with `target: client` and `scope.client` in exemptions, so that the platform can require pinned versions, e.g. in prod (P-14) | decided, done in this pull request |
| 005 | time slices in the bundle: slice 0 plus, per boundary, the instant and the changed and removed files; credentials, artifacts and sockets cover every slice | adopted in pull request #5 (`schedule`, step 7) |
| 007 | `trust` as a copy of `Environment.spec.trust`, modes, Wasm signatures, signature in the state, new codes and metric | adopted from spec 007 (decided) |
| 007 | signed status records: `status.signingKey`, tag set after the signature, `AGENT_STATUS_SIGN` (I-14) | adopted from spec 007 (with status records, optional) |
| 005 | `envoy.version` is checked by the agent instead of being informational; new manifest field `agent.minVersion`, checked by `spg render` against `Gateway.spec.agent` (`BUNDLE_AGENT_VERSION`) and by the agent; unknown manifest fields are ignored with a warning | decided, done in this pull request |
| 005 | `push --status <repository>` for `--wait`, and the optional `push --check-agents` with `PUSH_AGENT_VERSION` | proposal, done in this pull request |
| 011 | the tag of `Gateway.spec.agent.image` is the version of the agent | adopted in spec 011 (`GATEWAY_AGENT_VERSION`) |
| 005 | formats `pem-certificate` and `pem-private-key`; such placeholders stand in the `inline_string` of an SDS `tls_certificate` | done in this pull request |
| 001 | `apis.<name>.upstreamTls` with `clientCertificate` and `ca` (S-07) | done in this pull request |
| 001, 005 | form of a credential path; `sha256-hex` removed, which nothing writes; optional `secretStore.auth.mount`; form of `pathPrefix` | in both specs |
| 008 | a rule for the paths that a group may name in the config of a policy and in `upstreamTls` | open point there |
| 003 | render `upstreamTls` as a cluster transport socket with an SDS `tls_certificate`; validate with fixed test values if `envoy --mode validate` parses SDS files | adopted in spec 003 |
| 011 | `envoy.version` in `SPG_AGENT_CONFIG` from `Gateway.spec.envoy.image` | adopted in spec 011 |
| 003 | stable cluster names per upstream; placeholders only in fields Envoy does not check (already in spec 005) | adopted in spec 003 |

## Open questions

None. The order in which the agent writes files back after a restart or after drift is that of every other change (see Stages; 2026-12-28). The Envoy version check in "Upgrades and versions" is decided as proposed (2026-12-28); the rest of the section is decided. Decided by Andreas, the first five on 2026-12-21 and 2026-12-22, the rest "as recommended" on 2026-12-22:

1. **Status records:** optional status records in a separate repository of the registry, read by `push --wait`; signed only with `status.signingKey`. Prometheus and the Kubernetes API were the alternatives.
2. **Missing client hash:** only that client is denied; spec 005 step 6 refuses the whole bundle only for other formats.
3. **Secret stores:** `kubernetes` removed; `file` and `vault` in the MVP, `env` for local runs.
4. **New pods while the registry is down (E-09):** a registry mirror in the cluster, no persistent cache volume.
5. **Pinned versions in prod:** a `Ruleset` rule with `target: client` can require `credential.version` per environment (spec 008, Client rules). Intervals and pinned versions themselves were decided before.
6. **Vault KV mount:** the first segment of `pathPrefix`, KV version 2; no extra fields in `Environment.secretStore` for now. The mount of the login has one, `auth.mount`, because each cluster needs its own (2026-12-28).
7. **Wasm formats:** only the CNCF Wasm OCI artifact layout.
8. **Registry credentials:** a Docker config file mounted from a Kubernetes Secret; workload identity of cloud registries later.
9. **Graceful shutdown:** the agent offers `/envoy/drain`, Envoy's `preStop` hook calls it (see Shutdown). It is a GET, because Kubernetes `httpGet` hooks send GET requests.
10. **E-05 narrowed:** the agent loads only from OCI registries and local OCI image layouts; Git, HTTPS and S3 are dropped.
