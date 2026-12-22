# 003 Plan

How `gwr render` is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Libraries

| Purpose | Library |
| --- | --- |
| Envoy API types and their `Validate` | `github.com/envoyproxy/go-control-plane/envoy` v1.40.0, updated together with the pinned Envoy version |
| Protobuf and JSON mapping | `google.golang.org/protobuf` |
| YAML output | `go.yaml.in/yaml/v4`, as in spec 001 |

Only `gwr` links the Envoy types; the agent does not (concept, "Layout of the Tool Repository"). The packages the renderer needs, i.e. `envoy/config/...` and `envoy/extensions/...`, depend neither on `net/http` nor on `crypto/tls` or `os/exec` (checked with v1.40.0), so `make guard-imports` stays valid for `gwr render`.

## Module layout

```text
internal/render/
  render.go            # entry point: Render(models, gateway, environment, opts) (*Output, []Finding);
                       # the models come from index.Build (spec 001) and resolve (spec 002)
  gateway.go           # API selection, groups, trusted proxies; also used by validate
  names.go             # resource names, shortening, uniqueness check
  ingress.go           # public listener and route configuration, lifecycle headers, 410
  group.go             # group listener, HCM settings
  routes.go            # virtual hosts, matches, rewrites, preflight routes
  slots.go             # slot assignment, splitting, per-route differences
  selfcheck.go         # reads the generated routes back and compares with the model
  clusters.go          # hairpin, upstreams, TLS, services, remote hosts
  errors.go            # local reply mappers
  placeholder.go       # ids, formats, collection of places for the manifest
  slices.go            # one state per slice, differences
  manifest.go          # manifest fields; agent.minVersion from the feature table in internal/bundle (spec 004)
  validation.go        # self-contained bootstrap per slice, test values, no-op module
  encode.go            # proto message to canonical YAML
  adapter/adapter.go   # interface and registry
  filters/<name>/      # one package per built-in adapter with its JSON Schema
  custom/              # wasm.go, extproc.go, extauthz.go, document.go
cmd/gwr/render.go      # cobra command
testdata/render/       # one directory per test case, laid out like testdata/validate/
test/e2e/render/       # tests with a running Envoy
```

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

1. Build proto messages per slice: `State{ Files map[string]proto.Message, Data, Artifacts, Services, Credentials }`.
2. Run the self-check on the messages.
3. Encode: `protojson` → generic tree → sorted YAML. `protojson` output is not stable by itself (spec 005), the generic tree removes the differences.
4. Compare slices by encoded bytes and fill `schedule`.
5. Write to a temporary directory next to the target and rename it, so an aborted run leaves nothing behind.

Slices are rendered in parallel. An API whose resolved model is the same object as in the previous slice reuses the generated virtual host.

## Validation variant

- Built from the same messages: `rds` is replaced by `route_config`, SDS references by `tls_certificates`, dynamic by static resources. The bootstrap has the internal listener extension and no admin interface.
- The no-op module is generated from a small WebAssembly text file in the repository and embedded; it exports `proxy_abi_version_0_2_1`, `proxy_on_vm_start`, `proxy_on_configure` and `proxy_on_memory_allocate`.
- Test values: 64 zeros for hashes, `test` for strings, an embedded self-signed certificate.

## Testing

- **Golden tests:** `testdata/render/<case>/repo/` with `expected/` (rendered directory) or `expected.json` (findings), run with `--now 2027-01-15`.
- **Adapter tests:** table tests per adapter against golden filter configurations.
- **Property tests:** generated chains with `drop`, exemptions and split instances; the self-check must hold, and no slot is used twice on a route. Names: generated group paths and API names never collide.
- **Escaping:** fuzz test with values that contain `%`, regular expression characters, quotes and line breaks.
- **`envoy --mode validate`** on the validation variant of every golden case, with the pinned Envoy binary, in CI.
- **End-to-end:** running Envoy with file xDS and small fake services (backend, JWKS, `ext_proc`, a Wasm test module). Covers all statements marked "tested" in the spec and acceptance criteria 6 to 15. The bootstrap for these tests is a fixture until the workload spec exists.
- **Benchmark:** acceptance criterion 19.
