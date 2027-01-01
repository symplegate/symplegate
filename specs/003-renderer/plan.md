# 003 Plan

How `spg render` is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Libraries

| Purpose | Library |
| --- | --- |
| Envoy API types and their `Validate` | `github.com/envoyproxy/go-control-plane/envoy` v1.40.0, updated together with the pinned Envoy version |
| Protobuf and JSON mapping | `google.golang.org/protobuf` |
| YAML output | a writer of our own, `internal/canonical`: `go.yaml.in/yaml/v4` sorts keys in its own way and folds long lines. The tests read the output back with it |

`spg` and the validators of spec 010 link the Envoy types; the agent does not (concept, "Layout of the Tool Repository"). The packages the renderer needs, i.e. `envoy/config/...` and `envoy/extensions/...`, depend neither on `net/http` nor on `crypto/tls` or `os/exec` (checked with v1.40.0), so `make guard-imports` stays valid for `spg render`, with one exception: the generated Envoy types import `unsafe`, so the guard allows `unsafe`, but not `syscall`, in the modules `google.golang.org/protobuf`, `google.golang.org/genproto/googleapis/api`, `github.com/envoyproxy/go-control-plane/envoy`, `github.com/cncf/xds/go` and `cel.dev/expr`. No package of `spg` imports `envoy/service/...`, which brings gRPC, `net/http` and `crypto/tls`; `spg` writes the envelope `resources` itself. The validators import `envoy/service/ext_proc/v3`, so `make guard-imports` checks only the packages of `spg`.

## Module layout

```text
internal/canonical/    # writes generic trees as canonical YAML (spec 005); knows neither Envoy nor
                       # the model, so workload render uses it as well
internal/gateway/      # which APIs a gateway or bundle serves, and its Envoy version; also used by validate
schemas/adapters/      # JSON Schema of the configuration of each adapter, <filter>.json
internal/schema/       # adapter.go: these schemas, and the comparison with a configSchema
internal/render/
  render.go            # entry point: Slice(model) (*State, error), the files of one slice as a function
                       # of its arguments, without access to files, time or environment
  names.go             # resource names and shortening
  upstream.go          # host, port, Host header and rewrite of an upstream URL
  listeners.go         # public listener and group listeners, HCM settings
  ingress.go           # public route configuration
  lifecycle.go         # lifecycle headers and the answer 410
  routes.go            # virtual hosts of a group, matches, rewrites, preflight routes
  slots.go             # filter sequence, splitting, slot assignment; knows nothing about Envoy
  policies.go          # filters of a chain, per-route differences
  selfcheck.go         # computes from the messages what runs on every route and compares with the model
  clusters.go          # hairpin, upstreams, TLS, services, remote hosts
  errors.go            # local reply mappers
  adapter.go           # which function builds the filter of which adapter
  clash.go             # Clashes for RENDER_ORDER and RENDER_CONFLICT
  filter_<name>.go     # one built-in filter each
  route_options.go     # spg.route
  access_log.go        # spg.access_log
  soap.go              # spg.soap_fault
  wasm.go, extproc.go  # custom policies
  document.go          # the JSON document of a custom policy
  filter_contracts.go  # spg.contract_rate_limit
  policy_failed.go     # the line of Envoy for a policy that failed
  placeholder.go       # ids of the credentials, records them for the manifest, checks that a resource holds no other placeholder
  bundle.go            # Assemble: every slice one after the other, schedule and manifest with internal/bundle
  validation.go        # self-contained bootstrap per slice, test values, no-op module
  encode.go            # packs and checks messages, writes them as canonical YAML
internal/bundle/       # manifest, schedule, effective state and checks of a bundle (spec 005)
internal/outdir/       # writes new files into a directory and can undo it
internal/validate/render.go, renderconcerns.go
                       # which gateway and bundle, which findings count, what a preview holds
cmd/spg/render.go      # cobra command, with the last part of the renderer
sdk/                   # Go module of its own, for every author of a custom policy (spec 019)
  policylog/           # fields of the document and the verdicts, defined once, with the rules for
                       # levels and codes; only the standard library, neither Envoy nor the proxy-wasm SDK
    logtest/           # the common log test of all custom policies
  wasmpolicy/          # helper for Wasm policies; policytest/ is its sender for the common test
  internal/logline/    # writes the log lines, for wasmpolicy and extproc
wasm/                  # Go module of its own, so that spg does not depend on the proxy-wasm SDK
  policies/<name>/     # modules of the standard catalog
  probe/               # module for tests
testdata/render/       # one directory per test case, see Testing
test/e2e/render/       # tests with a running Envoy
```

`internal/validate` imports `internal/render`, never the other way round, and builds no messages. The adapters are files of the package `internal/render` and not packages of their own, because they need its functions for packing, names and clusters. The schemas lie outside, because the resolver needs them and must not import the Envoy types. `Slice` returns an internal error for an API of which a policy, a plan or a contract is left out or has an error, or whose policies exclude each other, so a policy is never left out silently. Every other error stops the run before it (spec, Command).

## Adapter interface

```go
// internal/schema: what spg validate and the resolver need to know
type Adapter struct {
    Name       string        // implementation.filter, or wasm, extProc
    Directions []string
    Single     bool          // can act in one of two directions alone
    Config     *ConfigSchema // nil for the types without a filter
}

// internal/render: by the name of the adapter
var builds map[string]func(input) message

type input struct {
    id         string
    directions []string // those in which the filter acts
    api        *resolve.API
    instance   *resolve.Instance
    chain      *resolve.Chain
    config     *resolve.Value // merged and checked
    pack       func(message) *anypb.Any
    remote     func(upstream)     // adds the cluster of a host that the filter calls itself
    service    func(*model.PolicyDefinition)        // adds the cluster of its service in the pod
    module     func(*model.PolicyDefinition) string // the path of its module
    document   func(input) string // the JSON document of a custom policy
}
```

- Adapters are pure functions without access to files, time or environment variables. Whatever the schema of an adapter accepts can be built, so they return no error.
- Every adapter that has a filter has an entry in `builds`; a test compares the two.
- `Clashes(api)` returns what is `RENDER_ORDER` or `RENDER_CONFLICT` in the chains of an API. It needs only `Directions`, `Single` and the names of the configured options, so `spg validate` needs neither a gateway nor a valid configuration for it.
- `spg.route` and `spg.access_log` have no filter and no entry in `builds`. The code for the routes asks the chain for their options (`options`, `logged`) and for the metadata of `spg.soap_fault` (`soapFaults`). Only `cors` has a message on the route itself, `corsPolicy`.

## Slots

- `sequence(chain) []part` orders and splits the filters of one route, with `align(a, b) []int`, the longest common subsequence with the tie rules of the spec. `assign(routes [][]part)` gives the slots: it keeps a graph of which filter runs before which, adds one route after another and sorts the graph at the end. They know nothing about Envoy, so they are tested with generated chains and against a search through all splits.
- The number of ids per route is small (under 20), so the quadratic longest common subsequence is sufficient.
- Whether an instance is split is decided for every route on its own. A whole filter and its halves are different filters for `assign`.
- Equality of two filters is decided on the deterministic binary encoding of the proto message.

## Output

1. Build proto messages per slice: `State{ Files map[string][]Resource }`, which also keeps the text of every resource and what the manifest says about them: data files, modules, services and credentials. Every message, also one inside an `Any`, passes its `ValidateAll`, and an `Any` is packed deterministically.
2. Run the self-check on the messages.
3. Encode: `protojson` → generic tree → canonical YAML. `protojson` output is not stable by itself (spec 005), the generic tree removes the differences.
4. Compare slices by encoded bytes and fill `schedule`.
5. Write into the directory, `bundle.json` last; remove everything again after an error.

Slices are rendered one after the other. A slice is put together from the parts of its groups and the public listener. The part of a group (listener, routes, clusters, secrets and what the manifest lists for them) depends only on its APIs, the `Gateway` and the `Environment`. If the APIs of a group are the same objects as in the slice before, its part is used again with its text. Only the files of the previous slice stay in memory, for the comparison; `internal/bundle` compares and finds the effective state. The test of acceptance criterion 19 measures the whole command with `-o` and `--validation-dir`; like that of spec 001, it is skipped with `-short` and under the race detector (decided, Andreas, 2026-12-27).

## Validation variant

- Built from the same messages: `rds` is replaced by `route_config`, SDS secrets by `static_resources.secrets`, dynamic by static resources. The bootstrap has the internal listener extension and no admin interface.
- The no-op module is built from a small WebAssembly text file, `internal/render/noop.wat`, and embedded; it exports `proxy_abi_version_0_2_1`, a memory, `proxy_on_memory_allocate`, `proxy_on_vm_start` and `proxy_on_configure`. Envoy refuses a module without the first three.
- Test values: 64 zeros for hashes, `test` for strings, an embedded self-signed certificate with its key.

## Testing

- **Golden tests:** `testdata/render/<case>/repo/`, and per run `<run>.args` with the options besides the inputs, `-o` and `--validation-dir`. The test in `cmd/spg` runs `spg render` twice in `repo/`, with `--now 2027-06-01` in front, and compares standard output with `<run>.txt`, the whole directory `-o` with `<run>.out/` and that of `--validation-dir` with `<run>.check/`, with every slice. A run with an error has only `<run>.txt`. A file too many or too few fails. The test also checks that every name and every path in a file leads to something in the bundle, and that every slice has the files of a run with `--now` on its date. Every code that only `render` reports has a case here, except `BUNDLE_SIZE` and `BUNDLE_AGENT_BEHIND`, which have tests in Go. Cases of exit code 2 and of the file system are table tests. `SPG_UPDATE_GOLDEN=1` writes the files (decided, Andreas, 2026-12-27).
- **Adapter tests:** table tests per adapter against golden filter configurations.
- **Property tests:** generated chains with `drop`, exemptions and split instances; the self-check must hold, and no slot is used twice on a route. Names: generated group paths and API names never collide.
- **Escaping:** fuzz test with values that contain `%`, regular expression characters, quotes and line breaks.
- **`envoy --mode validate`:** the function that builds the self-contained bootstrap is part of the core. `make envoy-validate` runs Envoy over every `testdata/render/*/*.check/slice-*.yaml`, with the binary in `$ENVOY` or the pinned image, and over two files that Envoy must refuse: one with a wrong cluster, one with a wrong name of a secret (decided, Andreas, 2026-12-27). It is no part of `make check`, which needs neither network nor Docker. The CI job `smoke` runs it (spec 001, plan, CI) (decided, Andreas, 2026-12-28).
- **`wasm/`:** `make check` covers `wasm/` as well: `go vet`, `staticcheck` and `go test` run there natively, on the emulator of the proxy-wasm SDK, and every main package is built once with `GOOS=wasip1 GOARCH=wasm -buildmode=c-shared`. `go vet` does not run for `wasip1`, because the test package of the proxy-wasm SDK does not compile for it; no file in `wasm/` may therefore have a build tag. `gofmt` already covers the directory. The import guard leaves `wasm/` out: a module runs in the sandbox of Envoy and is part of no binary. Built modules are not committed. Tests of a module in a running Envoy use the official image in CI, and locally any Envoy that has Wasm; they belong to the end-to-end tests (decided, Andreas, 2026-12-27).
- **End-to-end:** `make e2e` runs `test/e2e/render/`, a CI job of its own. Every test writes a repository, renders it with the binary of `spg`, moves paths, hosts and ports to the machine and packs the result as a layout. The code of the agent loads it, fills in the credentials and writes the files in the stages of spec 004; the test stands in for its loop. Then Envoy starts on the files (decided, Andreas, 2026-12-28). Backends, the server with the keys and the `ext_proc` services are small servers in the test; the Wasm modules are `spg-client-contract` and `wasm/probe`. The tests cover acceptance criteria 6 to 15 and 20 to 26, a change of the listener under load, and that no other policy can choose the client. CI takes the binary of Envoy from the pinned official image, so Wasm runs in V8 there; locally `$ENVOY` names any binary of the pinned version. Without it `go test ./...` skips the tests. In the same package, the tests `TestValidator*` run the two validators of spec 010 in place of those small servers. `make e2e-validators` runs them in a container of the pinned image, and without `$SPG_VALIDATORS` they skip (spec 010, plan). The bootstrap for these tests is a fixture until spec 011 is implemented (decided, Andreas, 2026-12-27).
- **Benchmark:** acceptance criterion 19, a plain test like the one of spec 001 (plan, Testing). It judges the fastest of at most three runs.
