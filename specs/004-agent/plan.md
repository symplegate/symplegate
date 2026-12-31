# 004 Plan

How `gwr-agent` is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Packages

Follows the repository layout in [docs/concept.md](../../docs/concept.md), section "Components and Repository Structure".

```text
cmd/gwr-agent/              # main: configuration, signals, HTTP server, wiring
internal/agent/             # sync loop, endpoints, drift check
internal/agent/apply        # stages, confirmation, rollback, removals
internal/agent/config       # GWR_AGENT_CONFIG and GWR_ENVOY_BOOTSTRAP, defaults, checks
internal/agent/credentials  # what stands in the place of the placeholders of a bundle
internal/agent/envoy        # admin socket client: /ready, /stats, /stats/prometheus, /server_info, /drain_listeners
internal/agent/files        # atomic writer, final content, version_info
internal/agent/source       # bundles: tag, signature, checks, modules, from a registry or a layout
internal/agent/state        # /var/lib/gwr: the parts of the bundles by digest, state.json
internal/agent/status       # status codes, log, /status, metrics, status records (V1)
internal/bundle/            # manifest, path rules, digests (spec 005, shared with gwr)
internal/bundle/ocilayout   # read OCI image layouts (spec 005, shared with gwr)
internal/bundle/sign        # signature verification (spec 005, shared with gwr)
internal/canonical/         # canonical YAML (spec 005, shared with gwr)
internal/imageref/          # names of images, and which allowedSources cover them (spec 011, shared with gwr)
internal/probe/             # the request of --probe (spec 016); the SDK holds a copy for the local services (spec 019)
internal/registry/          # registry client (spec 005, shared with gwr)
internal/secrets/           # store interface; file, env, vault
internal/trust/             # certificates, keys and signers (shared with gwr)
internal/version/           # the release that the build got (shared with gwr)
```

`make guard-imports` holds the agent to this list: of this repository it may import only its own packages and the shared ones above, starts no program, and holds no code of `go-control-plane` or gRPC.

The agent does not import `internal/render` or the Envoy API types from `go-control-plane`. In an xDS file it replaces placeholders and sets `version_info`, nothing else. This keeps the image small (concept, "Separate binaries for CLI and agent").

## Libraries

Assessed, to be confirmed before implementation:

| Purpose | Candidate |
| --- | --- |
| Registry access | none of its own: `internal/registry` (spec 005, plan) (decided, Andreas, 2026-12-27) |
| OCI layout | none: `internal/bundle/ocilayout` reads it (spec 005, plan) (decided, Andreas, 2026-12-27) |
| Signature verification | none: `internal/bundle/sign` (plan of spec 007); signing the status records (V1) needs only the standard library, too (assessed) |
| Vault | plain HTTP client with the two calls needed (login, KV read) instead of `github.com/hashicorp/vault/api`, to keep dependencies small |
| Metrics | `github.com/prometheus/client_golang` |
| Public root certificates | `golang.org/x/crypto/x509roots/fallback`, because the image holds no certificate files (spec 015, Images) |
| YAML | `go.yaml.in/yaml/v4` (`yaml.Node`), the library of spec 001 |
| Registry for tests | none: `internal/registry/registrytest` (spec 005, plan) (decided, Andreas, 2026-12-27) |

## Loading a bundle

`source.Loader` runs steps 1 to 4 of spec 005. The sync loop calls it from one goroutine:

```go
func (l *Loader) Resolve(ctx context.Context) (digest string, r *Refusal)
func (l *Loader) Load(ctx context.Context, digest string, applied []string) (*Bundle, *Refusal)
```

- **One way for both sources.** A registry and a layout give the same four things: the digest of a tag, a manifest, the stream of a blob and the signatures. `internal/registry` and `internal/bundle/ocilayout` each have them, so the checks do not know where a bundle comes from. After a restart the state is a third such source, and the agent checks it with the same code.
- **`Refusal`** holds the status code and the text, whether another try can help (spec, When a refused bundle is tried again), and until when a host asked the agent to wait.
- **`internal/registry`** gets options that `gwr` does not use: more CA certificates, only the right to pull, no repeats. `Resolve` and `Download` are new. `Download` never repeats, because it cannot take back what it has written. An answer that asks to wait is a `BusyError`.
- **One `Repository` per repository** lives until `registry.authFile` changes, so a poll normally costs one HEAD.
- **The signature to keep** is the last manifest and blob that `sign.Class.Check` read: it stops at the first valid one. A `sign.Source` around the real one takes them down.
- **`Unpack`** reads the layer from the disk. The contents are in memory only during the checks: at most `limits.bundleBytes`.

## Sync loop

One goroutine owns the state and does all the writing. Once a second, and whenever an answer arrives, it looks at everything that can be due, always in this order:

```text
watch       has another Envoy started?
want        does the tag name another bundle than the one on the disk?
settle      has Envoy confirmed what was written without it?
apply       a bundle that is loaded and has its values
renew       the time slice that holds, and new values
check       drift
tidy        stage 5
ask         the registry (tag or parts) and the store (values), each in a goroutine of its own
```

- **No events.** Each step only compares what is with what should be. So it does not matter in which order things happen, and nothing gets lost that arrives during a change.
- **`pause`** says when something is due: after the interval, after a growing pause, and not before a host allows it. Every remote and every candidate has one. The store has one time before which nobody asks it.
- **`settle` can end the round.** While Envoy is busy, no other change begins: it would take the place of a version that Envoy may already run.
- **`renew`** makes up to three tries: the slice that holds with the new values, the same slice with the values in use, and the slice that runs with the new values. After a restart it first compares the slice that runs: if the files stay the same with the values that were read, the agent can go back to them.
- **`told`** holds the last problem per subject, such as the bundle or a slice, so that each is reported once.
- **The goroutines for the registry and the store** bring back a function, which the loop calls. They never touch its fields. Only the parts of a bundle go to the disk there, into a volume of their own (see State).
- **A new change** takes the place of a stage 5 that still waits: that compares the disk with the target of the change.
- **The clock** is that of the standard library. Tests run in a bubble of `testing/synctest`, in which a day passes in no time.

## Time slices

- On load, all files of all slices go through the checks once. `bundle.Manifest.Effective(at)` gives the paths of the files that hold at an instant, and `apply.NewTarget` their content with the values.
- `sliceAt(now)` returns the index of the last slice whose instant is not after `now`. The loop compares it once a second with the slice that it has judged last. A restart, a load and a boundary thus take the same way.
- What Envoy rejected is stored in `state.json` as a hash over the files, with the digest of the bundle, the status code and the file that failed. Another value gives another hash. Another digest behind the tag clears the marks of every bundle except the one in use. After a restart the marks of the bundle that the tag names stay as well.

## Backoff

- One waiting time per registry, from `Retry-After`, and one pause for each of the two cases, a failed poll and a refused bundle (spec, Running and When a refused bundle is tried again).

## Final content and versions

1. `canonical.Replace` walks the text of the rendered file. For every string that is a placeholder it writes the content of the credential, a string or a list, in the canonical form (spec 005). It does not parse and encode the whole file, so everything else stays as it is, byte for byte.
2. Hash the result and append `"version_info": "v-<16 hex>"`. A bundle has no `version_info` of its own (spec 005).
3. Compare with the bytes on disk.

## Stages and rollback

```go
type Target struct{ ... } // the files of one slice with their hashes and versions

func NewTarget(b *source.Bundle, set *credentials.Set, at time.Time, known map[string]File) (*Target, error)
func (t *Target) Mark() string // a hash over the files for Envoy

func (e *Engine) Apply(ctx context.Context, next, last *Target) (settled bool, err error)  // stages 1 to 4, and back to last
func (e *Engine) Settle(ctx context.Context, next, last *Target) (settled bool, err error) // confirms what Apply wrote without Envoy
func (e *Engine) Restore(ctx context.Context, t *Target) (settled bool, err error)         // stages 1 to 4, never stops
func (e *Engine) Drift(ctx context.Context, t *Target) (differ []string, live bool, err error) // what Restore would write
func (e *Engine) Clean(ctx context.Context, t *Target) (done bool, err error)              // stage 5
```

- **Results.** `settled` says that Envoy has confirmed what lies on the disk. An error is a `*source.Refusal`, which says when to try again, or that of `ctx`. After `Apply` returns `false` and no error, the loop calls `Settle` once a second until it is `true` or refuses. A refusal with `source.Soon` only says that Envoy does not answer. `Clean` returns `false` if it had to leave something, and is called again later.
- **After a refusal** `last` holds again, unless `Waits` says for a target that its files still lie there and Envoy can confirm them: the first files of a pod after a time-out, or the change before if this one failed before its first file. The loop calls `Restore(last)` until it returns `true`, and never `Settle`, which would blame `last`. It starts the time for `Clean(last)` as well, also if the change ended in stage 1.
- **`last`** is always the target that Envoy has confirmed last, and not one that the agent has written since. Clusters that Envoy has refused must not count as needed.
- **`known`** are the files of the state. They stand in for a file with a value that the agent does not know after a restart.
- **`Mark`** names what Envoy refused. A target with the same one is not tried again.

- **`Target` holds hashes and versions, no contents.** A bundle has up to 64 MiB, and two of them do not fit into the memory of the agent. The contents are read from the layer again for the time of a change.
- **`Apply`, `Settle` and `Restore` run stages 1 to 4, `Clean` stage 5.** They compare `Target` with the disk and with the versions in Envoy. Nothing else decides what is written, so a stop at any moment needs no log of what was done.
- **The kept clusters** come from the text of `cds.yaml` on the disk: a resource begins with `  - ` in canonical YAML. The agent reads their names with `canonical.Strings`, and copies the rest as it stands.
- **A `cds.yaml` that nobody can read** keeps no cluster. Only a change by hand can cause that.
- **`ctx` ends a change before the next write,** when Envoy drains or the agent stops.

## Confirmation

- `/stats?format=json` lists text readouts such as `version_text`. One request with one fixed regex covers all subscriptions, with 53 files in below 15 ms (tested). It asks for `version_text`, `update_time`, `update_rejected`, `update_failure`, `config_reload` and the two gauges of warming. Only if clusters still warm after 5 seconds does a second one ask for `cluster.<name>.warming_state`.
- The agent reads the statistics right before the writes of a stage and compares them afterwards. Envoy leaves out no counter that is 0, but a subscription that does not exist yet has none; a missing one counts as 0.
- RDS statistics carry the `stat_prefix` of the HCM. The agent takes the name from the part after `rds.` (spec, Confirmation).
- Poll every 200 ms until confirmed, refused or `confirmTimeout`.

## Secret stores

```go
type Reader struct{ ... } // one per process, for one goroutine at a time

// Read reads the credentials of a bundle in one run. It does not read a pinned version again that old has,
// nor what seen has from the run before.
func (r *Reader) Read(ctx context.Context, credentials []bundle.Credential, old, seen Values) (Values, *Error)
```

- `Values` holds, for every path and version, its fields, or that it is missing or malformed. Several entries of a manifest can have one path. `Values.Of(credential)` gives what stands in the place of the placeholder, or what is wrong. `internal/agent/credentials` knows the code for it.
- `Read` returns an error only for the store: then there are no values. It pauses and goes on after a `429`, and it checks at the end that the store knows one of the paths.
- A refresh keeps the pinned values that are there. What to do with an old value whose successor is missing is up to the caller: `internal/agent/credentials` holds what stands in the files, and applies the rules under Missing values.

- `file`: looked at first and read only if it is a regular file, so that a FIFO does not hold up the agent.
- Certificates: `internal/trust` for the chain, `crypto/tls.X509KeyPair` for the pair, and the checks of the spec for what Envoy refuses.
- `env`: `os.LookupEnv`.
- `vault`: login `POST /v1/auth/<mount>/login`, read `GET /v1/<mount>/data/<rest>`, with `?version=<n>` for a pinned credential. The path is escaped. The token never leaves the client struct, and errors are built without request or response bodies.

## State

```text
/var/lib/gwr/
├── state.json                  # applied digest and slice, file versions and hashes, what Envoy refused
├── next.json                   # the state that holds after the change that runs
├── .tmp                        # the state that is just being written
└── blobs/
    ├── sha256/<digest>         # the parts of the bundles: manifest, config blob, layer, signature, modules
    └── .tmp                    # the part that is just arriving
```

- `Store.Begin` writes `next.json`, `Store.Commit` renames it. `state.json` has a format number, and an agent reads no other one.
- A `next.json` at the start says that the agent was stopped in the middle of a change. It goes once the drift check finds nothing.
- A blob gets its name by a rename, after its digest was compared. Unpacked directories would have to be hashed file by file before they are used again, up to 10,000 of them.

## Compatibility

How the newest agent keeps applying every older bundle with the same result (spec, Upgrades and versions).

- **Little to be compatible with.** The agent does not interpret Envoy configuration: it replaces placeholders, sets `version_info`, writes files in stages and follows `schedule`. New policies, filters or Envoy features in the rendered files need no agent change and no higher `agent.minVersion`. Agent changes are needed only for new manifest features, e.g. a new artifact kind, a new credential format or a new place for placeholders.
- **One internal model.** `internal/bundle` has one decoder per `formatVersion`, each converting into a single internal model; all agent logic works on that model only. A new format adds a decoder and keeps the old ones. This is the pattern of Kubernetes' internal API version, to which every served version converts (assessed).
- **Absent means old behavior.** Within a format, a new feature is a new optional field or a new enum value, e.g. `pem-certificate` in `credentials[].format`. A bundle without it behaves exactly as before. If the form of a feature changes, the agent reads the old and the new field into the same model.
- **Branch on fields, never on versions.** The agent never decides by `generator.version` or by its own version how to apply a bundle; only the fields present decide. `agent.minVersion` is compared only to accept or refuse.
- **One table of features.** A table in `internal/bundle` lists every manifest feature with the release that introduced it. `gwr` computes `agent.minVersion` from it, and the agent's decoders are tested against it, so both sides use the same source.
- **Golden bundles.** `testdata/bundles/<release>/` keeps the acceptance-test bundles of every release with the files the agent wrote for them. Every build applies all of them and compares byte by byte (acceptance criterion 25). A difference fails the build, also for a bundle from the first release. `scripts/golden-bundle.sh <release>` writes such a directory from `testdata/bundles/source/`. It is run once for a release and never again for the same one.

## Testing

- **Unit tests** with fakes: an admin server on a Unix socket that serves `/ready` and `/stats` from a scripted sequence (confirm, reject, timeout, restart), the in-memory registry, and in-memory secret stores that can return not found, malformed and unavailable.
- **Tests of the stages** against an Envoy for tests that reads the files and answers `/stats` as the real one does: the order of the writes, and a stop after every single one (acceptance criteria 3 and 7).
- **Time slice tests** in a bubble of `testing/synctest`: switch at the instant, direct load of a later slice, restart after a boundary, rejected slice (acceptance criteria 16 to 19).
- **Leak test:** every test that uses credentials checks logs, `/status`, `/metrics` and status records for the test values (acceptance criterion 14).
- **End-to-end tests** with the pinned Envoy, a local registry and a Vault dev server. They stand in `test/e2e/render/`, whose tests all apply their bundles with the code of the agent (spec 003, plan). They close the gaps marked as assessed in the spec:
  - `version_text` per subscription for file-based LDS, CDS, RDS and SDS;
  - a rejected route or SDS file keeps its previous version, a rejected `cds.yaml` or `lds.yaml` is applied in part;
  - a rejected first LDS file leaves Envoy LIVE without listeners;
  - a changed route file with other policies applies to new streams without dropping existing connections (E-08);
  - an Envoy restart reads the files and reports the same versions;
  - one bundle that changes the slot count of a group and the release of a service it uses, with requests all the time on open connections, once with `onFailure: deny` and once with `allow`: only `200` and no line `policy_failed`, also when `rds/gwr---ingress.yaml` is rejected and the agent rolls back;
  - a changed `upstream`: the new backend sees the old path and `Host` only until the route file is confirmed;
  - Envoy ends after each file of a change, or refuses `lds.yaml` or `rds/gwr---ingress.yaml` when it starts;
  - a stop of the agent after every single write of an apply, and then the way back or on, with requests all the time;
  - a readiness probe of the Envoy container on the agent's port.
- **Not on macOS:** an end-to-end test in which Envoy is busy for more than 5 seconds, for example with several new Wasm modules, would have to run on Linux only. There is none yet: the tests of the loop have an Envoy that is busy for minutes. Envoy for macOS ends if a client gives up a request before Envoy has accepted it (tested), and `gwr run` (C-05) has to avoid that as well.
- **The whole program** runs in `test/e2e/pod/`, called by `scripts/pod.sh` (`make pod`, needs Docker): `gwr render` and `gwr push`, a registry, a Vault dev server, `gwr-agent` and Envoy in one container of the Envoy image.
- **No Kubernetes API:** that container has no network at all (acceptance criterion 15). The variables of the Kubernetes API name a port on which the test waits, and a connection to it fails the test. Vault checks the token of the agent with the key of the cluster.
- **Memory:** the same script runs the agent alone in a container with 320 MiB and gives it two bundles as large as its limits allow (spec, Memory). It prints how much of its memory the kernel could not take back, and how much waited for the disk. It fails above 288 MiB for the one and above 16 MiB for the other (decided, Andreas, 2026-12-28).
