# 003 Plan

How `gwr render` is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Libraries

| Purpose | Library |
| --- | --- |
| Envoy API types and their `Validate` | `github.com/envoyproxy/go-control-plane/envoy` v1.40.0, updated together with the pinned Envoy version |
| Protobuf and JSON mapping | `google.golang.org/protobuf` |
| YAML output | a writer of our own, `internal/canonical`: `go.yaml.in/yaml/v4` sorts keys in its own way and folds long lines. The tests read the output back with it |

Only `gwr` links the Envoy types; the agent does not (concept, "Layout of the Tool Repository"). The packages the renderer needs, i.e. `envoy/config/...` and `envoy/extensions/...`, depend neither on `net/http` nor on `crypto/tls` or `os/exec` (checked with v1.40.0), so `make guard-imports` stays valid for `gwr render`, with one exception: the generated Envoy types import `unsafe`, so the guard allows `unsafe`, but not `syscall`, in the modules `google.golang.org/protobuf`, `google.golang.org/genproto/googleapis/api`, `github.com/envoyproxy/go-control-plane/envoy`, `github.com/cncf/xds/go` and `cel.dev/expr`. No package imports `envoy/service/...`, which brings gRPC, `net/http` and `crypto/tls`; `gwr` writes the envelope `resources` itself.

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
  ingress.go           # public route configuration, lifecycle headers, 410
  routes.go            # virtual hosts of a group, matches, rewrites, preflight routes
  slots.go             # filter sequence, splitting, slot assignment; knows nothing about Envoy
  policies.go          # filters of a chain, per-route differences
  selfcheck.go         # computes from the messages what runs on every route and compares with the model
  clusters.go          # hairpin, upstreams, TLS, services, remote hosts
  errors.go            # local reply mappers
  adapter.go           # interface and registry of the adapters; Clashes for RENDER_ORDER and RENDER_CONFLICT
  filter_<name>.go     # one built-in filter each
  route_options.go     # gwr.route
  access_log.go        # gwr.access_log
  soap.go              # gwr.soap_fault
  wasm.go, extproc.go, extauthz.go, document.go   # custom policies
  placeholder.go       # ids, formats, collection of places for the manifest
  slices.go            # one state per slice, differences
  manifest.go          # manifest fields; agent.minVersion from the feature table in internal/bundle (spec 004)
  validation.go        # self-contained bootstrap per slice, test values, no-op module
  encode.go            # packs and checks messages, writes them as canonical YAML
cmd/gwr/render.go      # cobra command, with the last part of the renderer
testdata/render/       # one directory per test case, see Testing
test/e2e/render/       # tests with a running Envoy
```

`internal/validate` imports `internal/render`, never the other way round, and builds no messages. The adapters are files of the package `internal/render` and not packages of their own, because they need its functions for packing, names and clusters. The schemas lie outside, because the resolver needs them and must not import the Envoy types. Until the adapters, `upstreamTls` and the lifecycle are implemented, `Slice` returns an error for an API that needs one of them, so a policy is never left out silently.

## Adapter interface

```go
// by implementation.filter, or wasm, extProc, extAuthz
var adapters map[string]*adapter

type adapter struct {
    directions []string
    single     bool                          // can act in one of two directions alone
    fields     func(*resolve.Value) []string // route fields that a configuration sets, nil for none
    build      func(input) output            // nil: known to gwr validate, but not rendered yet
}

type input struct {
    id         string
    directions []string        // fewer than those of the instance for a half of it
    config     *resolve.Value  // merged and checked
    api        *resolve.API
    pack       func(proto.Message) *anypb.Any
}

type output struct {
    filter    proto.Message        // goes into the slot; nil for a route feature
    suffix    string               // "/cors"
    perRoute  proto.Message        // under the name of the filter on every route
    preflight bool                 // routes with methods need a copy for OPTIONS
    vary      []string             // values for the response header vary
    clusters  []*clusterv3.Cluster // merged by name, must be equal
    route     func(*routev3.Route) // called after the defaults are set
    log       *[]string            // headers of the access log line, nil without one
    soap      bool
}
```

- Adapters are pure functions without access to files, time or environment variables. Whatever the schema of an adapter accepts can be built, so `build` returns no error.
- `Slice` refuses an API that uses an adapter without `build`.
- `Clashes(api)` returns what is `RENDER_ORDER` or `RENDER_CONFLICT` in the chains of an API. It needs only `directions`, `single` and `fields`, so `gwr validate` needs neither a gateway nor a valid configuration for it.

## Slots

- `sequence(chain) []part` orders and splits the filters of one route, `align(a, b) []int` is the longest common subsequence with the tie rules of the spec, and `assign(routes [][]part)` gives the slots. They work on ids only and know nothing about Envoy, so they are tested with generated chains and against a search through all splits.
- The number of ids per route is small (under 20), so the quadratic longest common subsequence is sufficient.
- Whether an instance is split is decided for every route on its own. A whole filter and its halves are different filters for `assign`.
- Equality of two filters is decided on the deterministic binary encoding of the proto message.

## Output

1. Build proto messages per slice: `State{ Files map[string][]Resource, Data, Artifacts, Services, Credentials }`. Every message, also one inside an `Any`, passes its `ValidateAll`, and an `Any` is packed deterministically.
2. Run the self-check on the messages.
3. Encode: `protojson` → generic tree → canonical YAML. `protojson` output is not stable by itself (spec 005), the generic tree removes the differences.
4. Compare slices by encoded bytes and fill `schedule`.
5. Write to a temporary directory next to the target and rename it, so an aborted run leaves nothing behind.

Slices are rendered in parallel. An API whose resolved model is the same object as in the previous slice reuses the generated virtual host.

## Validation variant

- Built from the same messages: `rds` is replaced by `route_config`, SDS references by `tls_certificates`, dynamic by static resources. The bootstrap has the internal listener extension and no admin interface.
- The no-op module is generated from a small WebAssembly text file in the repository and embedded; it exports `proxy_abi_version_0_2_1`, `proxy_on_vm_start`, `proxy_on_configure` and `proxy_on_memory_allocate`.
- Test values: 64 zeros for hashes, `test` for strings, an embedded self-signed certificate.

## Testing

- **Golden tests:** `testdata/render/<case>/repo/`, and per run `<run>.args` with gateway, environment, bundle and date (`--now`, 2027-06-01 without it), `<run>.out/` with the rendered directory and `<run>.check.yaml` with the self-contained bootstrap. A file too many or too few fails, and so does a repository for which `gwr validate` reports an error. `GWR_UPDATE_GOLDEN=1` writes them. Until `gwr render` exists, the test calls the packages directly.
- **Adapter tests:** table tests per adapter against golden filter configurations.
- **Property tests:** generated chains with `drop`, exemptions and split instances; the self-check must hold, and no slot is used twice on a route. Names: generated group paths and API names never collide.
- **Escaping:** fuzz test with values that contain `%`, regular expression characters, quotes and line breaks.
- **`envoy --mode validate`:** the function that builds the self-contained bootstrap is part of the core. `make envoy-validate` runs Envoy over every `*.check.yaml`, with the binary in `$ENVOY` or the pinned image, and over one with a wrong cluster name, which has to fail. It is a CI job of its own, because `make check` needs neither network nor Docker.
- **End-to-end:** running Envoy with file xDS and small fake services (backend, JWKS, `ext_proc`, a Wasm test module). Covers all statements marked "tested" in the spec and acceptance criteria 6 to 15. The bootstrap for these tests is a fixture until spec 011 is implemented.
- **Benchmark:** acceptance criterion 19.
