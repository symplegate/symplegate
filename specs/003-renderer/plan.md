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
internal/render/
  render.go            # entry point: Slice(model) (*State, error), the files of one slice as a function
                       # of its arguments, without access to files, time or environment
  names.go             # resource names and shortening
  upstream.go          # host, port, Host header and rewrite of an upstream URL
  listeners.go         # public listener and group listeners, HCM settings
  ingress.go           # public route configuration, lifecycle headers, 410
  routes.go            # virtual hosts of a group, matches, rewrites, preflight routes
  slots.go             # slot assignment, splitting, per-route differences
  selfcheck.go         # reads the generated routes back and compares with the model
  clusters.go          # hairpin, upstreams, TLS, services, remote hosts
  errors.go            # local reply mappers
  placeholder.go       # ids, formats, collection of places for the manifest
  slices.go            # one state per slice, differences
  manifest.go          # manifest fields; agent.minVersion from the feature table in internal/bundle (spec 004)
  validation.go        # self-contained bootstrap per slice, test values, no-op module
  encode.go            # packs and checks messages, writes them as canonical YAML
  adapter/adapter.go   # interface and registry
  filters/<name>/      # one package per built-in adapter with its JSON Schema
  custom/              # wasm.go, extproc.go, extauthz.go, document.go
cmd/gwr/render.go      # cobra command, with the last part of the renderer
testdata/render/       # one directory per test case, see Testing
test/e2e/render/       # tests with a running Envoy
```

`internal/render` never imports `internal/validate`. Until the adapters, `upstreamTls` and the lifecycle are implemented, `Slice` returns an error for an API that needs one of them, so a policy is never left out silently.

## Adapter interface

```go
type Adapter interface {
    Name() string                 // value of implementation.filter
    Schema() []byte               // JSON Schema of the accepted configuration
    Splittable() bool             // may become two filters, one per direction
    Build(in Input) (Result, error)
}

type Input struct {
    Instance   *resolve.Instance
    Directions []model.Direction  // reduced when the instance is split
    API        *resolve.API       // contracts, host, group
    Env        *model.Environment
}

type Result struct {
    Filter      proto.Message              // nil for route features
    PerRoute    map[string]proto.Message   // e.g. the CORS policy
    Route       []RouteOption              // timeout, rewrite, ...; each names the field it sets
    ExtraRoutes []RouteVariant             // e.g. preflight
    Clusters    []*clusterv3.Cluster       // merged by name, must be equal
    Log         *LogFormat
}
```

- Adapters are pure functions without access to files, time or environment variables.
- `RENDER_CONFLICT` follows from two `RouteOption`s with the same field.
- `gwr validate` calls `Build` for every resolved instance and drops the result, so findings marked "both" need no second implementation.

## Slots

- `slots.Assign(routes [][]string) (slots []string, position [][]int)` works on ids only and knows nothing about Envoy, so it can be tested with generated sequences.
- The number of ids per route is small (under 20), so the quadratic longest common subsequence is sufficient. Ties are resolved towards the earlier position to keep the result deterministic.
- `slots.Split(request, response []string) []Part` runs before `Assign` for each route. If an instance is split on one route, it is split on all routes of the API, so ids and slots stay comparable.
- Equality of two configurations is decided on the deterministic binary encoding of the proto message.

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
