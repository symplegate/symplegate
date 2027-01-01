# 019 Plan

How the SDK, the service of its own, the examples and their pages are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Layout

```text
sdk/                             # a Go module of its own: <repository>/sdk
  go.mod, go.sum                 # no replace, no requirement on the root module
  policylog/, policylog/logtest/ # from internal/policylog
  wasmpolicy/, wasmpolicy/policytest/   # from wasm/policy
  extproc/, extproc/proctest/    # from internal/extproc; SPG_PROC_ADDRESS and SPG_PROC_TLS_*
  internal/                      # logline/, the line writer; answer/, the names of the 503 answer; probe/, a copy of internal/probe, which the agent keeps
  NOTICE                         # a copy of the root's
go.mod                           # require <repository>/sdk v0.0.0, replace => ./sdk
wasm/go.mod                      # requires only the SDK, replace => ../sdk
wasm/policies/, wasm/probe/      # import sdk/wasmpolicy and sdk/policylog
cmd/spg-oas-validation/, cmd/spg-wsdl-validation/   # import sdk/extproc
examples/policies/               # the five examples and configuration/ (spec, The examples)
schemas/v1alpha1/environment.json    # services
internal/validate/               # ENV_SERVICE_TLS, ENV_SERVICE_UNUSED
internal/schema/, internal/index/    # DEF_ADAPTER_SCHEMA for a file without local
internal/render/clusters.go      # TLS and the client certificate, for backends and services
internal/render/extproc.go       # service---<name>---<hash> from an address; authority in the filter
scripts/author.sh                # the workplace of an author outside the clone: copies, module proxy, settings of go
scripts/consumer.sh              # the consumer check: build, test, compare
scripts/e2e-validators.sh        # builds and packs the examples for the trial as well; copies trial/ in, and out with SPG_UPDATE_GOLDEN
scripts/demo.sh                  # the demo with Docker Compose and a registry
test/e2e/render/policies_external_test.go   # the trial; make e2e-validators runs it
test/site/                       # no typed block, nothing left over
site/examples/external-policies/ # commands.yaml; trial/ holds the recorded answers and lines, documents/ the documents
site/examples/policy-model/      # the example of the page Policies, formerly site/examples/policies/
cmd/spg/examples_test.go         # the keys source and recorded of commands.yaml
site/layouts/_shortcodes/example.html   # reads examples/policies/ as well
site/content/                    # the pages of the spec
scripts/guard-imports.sh         # the root module names no proxy-wasm module; the SDK nothing of Symplegate
scripts/code-changed.sh          # examples/ and site/examples/external-policies/ count as code
scripts/release-*.sh, .github/workflows/release.yml   # the tag family sdk/v…
.github/dependabot.yml           # the directory /sdk
```

No new Go dependency. The examples add none to the tool repository: each has its own `go.mod`.

## Order

Four parts. The first two do not depend on each other.

| Part | Holds | Needs |
| --- | --- | --- |
| A | the move into `sdk/`, the consumer check with two throwaway modules, the tag family `sdk/v…` with its job in the workflow | – |
| B | a service of its own: schema, findings, cluster, `authority`, the tests with Envoy, the library on TCP | A for the library; nothing for the rest |
| C | the five examples, the trial, the new candidates of the module, the validators, the chart and `spg`, the demo | A and B, the final name, `sdk/v0.1.0-rc.1` |
| D | the pages and the checks that hold them to the examples | C |

The consumer check starts with two modules of its own under `test/consumer/`. Part C replaces them with the examples.

## The move

- `git mv`, so that the history of each file stays. The package `policy` takes the name of its new directory, `wasmpolicy`; `policytest` keeps its name.
- The line writer of `policylog` (`Log`, `Line`, `Crash` and the two functions for the IDs) moves to `sdk/internal/logline`. The names of the 503 answer move to `sdk/internal/answer`: the verdicts and the writer both need them, and the writer imports the verdicts. `sdk/policylog` keeps the types of the document, the verdicts and the request of the log test, and gains `Report`.
- `internal/render/document_test.go` decodes every rendered document into `sdk/policylog.Document` and refuses unknown fields. So the renderer and the SDK stay in step, and a new field of the contract changes both in one pull request.
- `sdk/go.mod` has the line `go 1.26.0`. A test holds it.
- `sdk/NOTICE` is a copy of the root's, and `scripts/check-licenses.sh` compares the two.
- `sdk/go.mod` names each library in the version of the root module, and the proxy-wasm SDK in that of `wasm/go.mod`. `scripts/consumer` compares the three files, indirect lines included: the own builds use the versions of the other two, and an author gets those of `sdk/go.mod`. After an update in the root module, the check names the `go get` that `sdk/` needs.
- The root module gets the requirement with version `v0.0.0` and the `replace`. Release builds work as before: `scripts/build.sh` builds inside the repository.
- `scripts/guard-imports.sh` gains two rules: `go.mod`, `go.sum` and the binaries of the root module name no proxy-wasm module, and no file below `sdk/` imports a package of the root module. It reads the two files and `go version -m` of the binaries, not `go mod graph`, which lists every requirement of every module. Its two rules about raw system calls and about programs that a file starts read `sdk/` as well, or the move would take the service library out of them.
- A test in `cmd/spg-agent` runs `--probe` of the agent and of a service on the library against the same listeners and compares the exit codes. It also compares the two files byte by byte.
- `make sdk`, a part of `make check`, enters `sdk/` as `make wasm` enters `wasm/`: vet, staticcheck, tests. The CI job without a network runs the tests of the root module alone. Those of `sdk/` leave it, but the tests of both validators stay and call the library there.
- The bytes of `spg-client-contract` and of both validators change. Each gets a new candidate (spec 015), and the catalog gets the new digests, both after the trial (Release, The order of the candidates).

## A service of its own

- **Schema.** `services` in `environment.json`: a map with `propertyNames` for the name pattern; `url` with the pattern of an API's `upstream`, without a path; `tls` with the two fields of `upstreamTls`. Both get definitions of their own: those of an API allow a path, leave `credential` optional for an override, and describe a backend.
- **Validate.** `ENV_SERVICE_TLS` shares the checks of `API_UPSTREAM_TLS`. It and `ENV_SERVICE_UNUSED` run once and go through all environments, like the rules on trust. A run per environment would add `(in prod)` to a message in the file of `prod` itself. The file `tls.ca` joins the named files of spec 001.
- **Render.** The cluster of a service is built by the code that builds the cluster of a backend, with HTTP/2, without the options of a route and without a limit. Its name ends with a hash, as that of a JWKS host does. The client certificate takes the path of `upstreamTls.clientCertificate`: a credential in the manifest, a secret in SDS. It is made with the cluster, once per service. The manifest records a service only if it has `local`. `RENDER_SERVICE_ADDRESS` stays for an environment without the entry.
- **Keepalive.** `connection_keepalive` with a `connection_idle_interval` of 10 s and a `timeout` of 5 s, and without an `interval`, on these clusters only. The test cuts the connection with a proxy that stops forwarding, and measures when Envoy opens a new one. A second test holds a call of 45 s against a server with the default settings of gRPC.
- **The library.** `OptionsFromEnv` reads the four variables. `run` opens the TCP listener in place of the socket and gives the gRPC server its TLS credentials. The server promises a question every 5 s, also without a call, and sets `MinTime` of `KeepaliveEnforcementPolicy` to half of that. A connection has 3 s to begin, on the socket too, because a stop waits for it. On an address, `MaxConnectionAge` is 5 minutes. `certificates.go` reads the files, looks at them again every minute and counts the handshakes that fail. The socket code and the probe stay as they are.

## Examples, trial and demo

- Each example is a module `example.com/policies/<name>`. Its `go.mod` names the newest published version of the SDK. The consumer check does not rely on that: it builds a copy against the working tree.
- `scripts/consumer.sh` packs `sdk/` with `golang.org/x/mod/zip`, which the root module requires already. It gives the copy an empty module cache and names the download cache of the machine as a second proxy, so that a run needs no network (tested: an empty module cache filled itself from `file://` and the directory `cache/download` of the machine's cache, with `GOSUMDB=off` and the hashes in `go.sum`). `GOFLAGS=-mod=mod` lets `go` complete `go.mod` and `go.sum`, and the check compares the hashes with `sdk/go.sum`. It does not call `go mod tidy` or `go list -m all`, which fetch more than a build does (tested).
- `StartWasm` starts a VM of its own for the host. `CheckWasm` keeps one VM for all cases, as each worker of Envoy keeps one for all instances of a module, and starts a new one only after a case that stopped it. To compile the module takes about 0.9 s (measured with the 5 MB of `spg-client-contract`) and nearly all the time of a start. It cannot be cached: the proxy-wasm SDK starts its runtime without options. The clock of that runtime is fixed, which the log test does not mind: it checks the form of a line.
- `sdk/go.mod` asks for wazero 1.12.0. The proxy-wasm SDK asks for 1.7.2, whose compiled code calls the `memmove` of Go and expects the register RDX to survive. `memmove` overwrites it when it copies 2 KB or more on an Intel processor with the features ERMS and FSRM. The module then stops with an error of its garbage collector, such as `found pointer to free object` (tested in CI, and with QEMU as such a processor). wazero releases the register since 1.9.0. Envoy runs modules in V8 and has no part in this.
- The emulator keeps pointers into the memory of the module, which the module uses again. The helper copies the answer, the headers and the properties after each call. A line can be lost before that, if the policy logs a step and then needs a few MB (tested). So the helper reads the lines where the emulator prints them. Two limits stay, and the doc comment names them. A header or a property can be lost in the same way as a line. Bodies, callouts, queues and the names of metrics are not copied.
- The scripts of an example are a few lines each, so that a page can show them whole. `build.sh` and `test.sh` take no arguments. Those of `pack.sh` say where to: `sh pack.sh registry.example.com/policies/x:1.0.0`, or `--oci-layout <directory>:<policy>` in the trial, which packs both modules into one layout. The others name what they work on and pass the rest on to their tool.
- `mirror.sh` calls `oras cp --include-referrers`. oras 1.5.0 calls the older name `-r` deprecated (tested).
- `compose.yaml` of `word-filter` has the health check of the image with `start_interval`, as the file of `spg` has it for its services. Without it Docker asks for the first time after 30 s, and `up --wait` took 32 s instead of 9 s (measured).
- `author.sh` makes the copy a Git repository with one commit, because `pack.sh` takes the date of the commit. With a fixed date and author, each run gives the same commit.
- The libraries of an example can be older than those of `sdk/`, because its `go.mod` names a published version of the SDK. The consumer check therefore accepts a hash that stands in the committed `go.sum` of the example or in `sdk/go.sum`.
- The images of the three services are built as an author builds them, with a Dockerfile, in the job that has Docker. The trial needs no image: it starts the binaries.
- The trial lies in `test/e2e/render`, as the tests of the validators do, because it uses the same helpers: the gateway, the agent, the backend, a service as the pod starts it. They are test files, which another package cannot import.
- `scripts/demo.sh` follows `scripts/compose.sh`: a project name of its own, a registry on the machine, removal after a signal. It writes the digests into a copy of the definitions, never into the clone.
- The script is the author and the platform up to the copies in the registry. `TestDemo` in `test/e2e/compose` then runs `spg`, starts the gateway and sends the requests, with the helpers of the Compose tests. The second front of the registry belongs to the project of the gateway, so that it lies in the same network.
- `scripts/author.sh` has a third source for the SDK: with `published` each example keeps the version in its `go.mod`, and `go` fetches it from GitHub with the login of `gh`.
- `scripts/cosign-binary.sh` finds or downloads cosign, for the demo and for `make cosign`.

## The pages and their checks

- **The shortcode `example`** resolves a path that starts with `policies/` below `examples/policies/`. Hugo mounts that directory; no file is copied. The example of the page Policies held the prefix, so it moves from `site/examples/policies/` to `site/examples/policy-model/`.
- **No typed block.** `test/site` reads the Markdown of the pages named in the spec and fails for a fenced block whose language is not `mermaid`.
- **Recorded answers.** The trial writes one file per row of its table and one per policy for the lines. It replaces the time, the request ID and the trace ID by fixed values, as the examples of `spg push` replace the time of a run (spec 012). With `SPG_UPDATE_GOLDEN` set, it writes in place of comparing. `scripts/e2e-validators.sh` copies `site/examples/external-policies/trial/` into the container, passes `SPG_UPDATE_GOLDEN` on, and with it set copies `trial/` back into the clone before it removes the container.
- **Recorded documents.** `TestExamplePolicies` in `cmd/spg` renders `configuration/` and writes the document of each policy, formatted, from the route file into `documents/<policy>.json`. `make golden-update` runs it with `SPG_UPDATE_GOLDEN=1`.
- **`commands.yaml` of the pages.** `TestSiteExamples` learns two keys at its top. `source: examples/policies` copies that directory of the repository into each fresh copy of the example. `recorded: [trial/, documents/]` names directories whose files another test writes: this test neither refuses nor deletes them, and they count as read.
- **Nothing left over.** `test/site` lists the directories of `examples/policies/` and the shortcodes of the published pages, and compares.
- **Outlines first.** The new pages are added as outlines with the part that makes them true, and published in part D.

## Release

A Go module needs no artifact: the tag is the release. So the checks run before the tag is pushed. A workflow that fails after the push takes nothing back, and once the repository is public Go's module mirror can keep the version (spec, Versions).

1. A maintainer creates the tag `sdk/v…` in a clone and does not push it.
2. `scripts/release-check.sh` runs for that tag: the commit is on `main`, and `ci` is green.
3. The consumer check runs against that tag, fetched by `go` from the clone.
4. If both pass, the maintainer pushes the tag, on its own (spec 015, The SDK).

One script, `scripts/release-sdk.sh`, runs steps 2 and 3, so that nobody forgets one.

**The workflow repeats both checks and publishes nothing.** The SDK has a job of its own in `release.yml`, with `contents: read` and `actions: read`. The job `artifact`, which runs for every other tag with a slash, leaves these tags out.

**The order of the candidates,** once parts A and B are on `main` and the name is final (spec, Versions):

1. `sdk/v0.1.0-rc.1`, with the variables of part B.
2. The examples and the trial of part C. The examples name that version.
3. New candidates of `spg-client-contract` and of both validators, which now build against the SDK. Their tags hold the new names, so they start again at `1.0.0-rc.1`. The tags of the chart and of `spg` do not, so these go on with `rc.2`.
4. A pull request with their digests in the catalog.
5. The chart, if it knows new keys of the values, as it does after the rename: `chart/v0.1.0-rc.2` comes before the `spg` that writes them (spec 015, Order of a release).
6. A further candidate of `spg`, `v0.1.0-rc.2` as things stand: it carries that catalog, the schema of `Environment.spec.services` and the clusters of a service of its own. The owner approves this tag like the others.
7. The demo, with that candidate, then part D.
8. The first release, which waits for this spec (decided, Andreas, 2026-12-31). `sdk/v0.1.0` comes first in it (decided, Andreas, 2027-01-01), and the examples then name that version.

## Testing

| Criterion | Test |
| --- | --- |
| 1 to 6 | `scripts/consumer.sh` in `make check`; criterion 6 in `make release-test` against a clone with the tag |
| 7 to 9 | table tests of `internal/validate` and golden files of `spg render` |
| 10 | `test/e2e/render`, one case per row |
| 11 | tests of `sdk/extproc`, with a client that speaks as Envoy does; two tests in `test/e2e/render`, with Envoy |
| 12 | `make e2e-validators`, `TestExternalPolicies` |
| 13 | `make demo`, a step of the job `pod` |
| 14 | `cmd/spg`, `TestExamplePolicies`; with part D also `site/examples/external-policies/commands.yaml` |
| 15 | `scripts/consumer.sh`: no module of Symplegate in the graph of the two, so they can import none |
| 16 | `make check`, `scripts/catalog-digests.sh` |
| 17, 18 | `test/site`; `TestExternalPolicies` against `site/examples/external-policies/trial/`; `TestExamplePolicies` against `documents/`; `TestSiteExamples` for `commands.yaml` |
| 19 | a test of `sdk/wasmpolicy/policytest` with three built files, and `scripts/consumer.sh` |
| 20 | `make licenses` |

## Size

An estimate, measured against what the CLI sessions have built so far. Spec 016 (chart, Compose, health checks, release of the chart) took four pull requests between 2026-12-29 14:50 and 2026-12-31 12:28 UTC. Spec 014 took three in one night, spec 011 four in one evening and night.

| Part | Pull requests | Working time of a session |
| --- | --- | --- |
| A | 3 | about a day; the move is mechanical, the test of the built file and the release take the time |
| B | 2 to 3 | half a day to a day; the cluster and the certificate reuse the code for backends |
| C | 3 to 4 | a day to a day and a half; five small programs, one test, one script, the new candidates and the catalog |
| D | 2 to 3 | about a day; eleven new or rewritten pages and three checks |

One session after another needs three to four working days. With A and B in two sessions at the same time it is two to three days, plus the time until each pull request is reviewed and merged. The largest risks are the new candidates, which touch the catalog of every release, and the keepalive test.

## Minutes of GitHub Actions

About ten pull requests with code. Each costs a run of about 30 minutes on the pull request and one on `main`, so about 600 minutes in all. The trial adds two to three minutes to the job with Envoy, the demo about three to the job `pod` (assessed, from the Compose tests of spec 016).
