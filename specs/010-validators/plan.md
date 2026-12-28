# 010 Plan

How the validators and the library for local `ext_proc` services are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Libraries

| Purpose | Library | Notes |
| --- | --- | --- |
| `ext_proc` protocol | `github.com/envoyproxy/go-control-plane/envoy` v1.40.0, `google.golang.org/grpc` v1.84.0 | the API types are already used by the renderer (spec 003). The statements marked tested used grpc v1.86.0, which requires a pre-release of go-control-plane after v1.40.0; the end-to-end tests repeat them with v1.84.0 |
| OpenAPI | `github.com/getkin/kin-openapi` v0.154.0 | MIT; `oasdiff` (spec 008) uses it too, so `gwr` contains it anyway |
| JSON syntax | `encoding/json/jsontext` | standard library of Go 1.27; refuses duplicate names, invalid UTF-8, unpaired surrogates, a byte order mark (tested) |
| XSD | `github.com/jacoelho/xsd` v0.7.8 | decided, open decision 10; version pinned; needs Go 1.27 |
| XML tokens | `github.com/jacoelho/xsd/pkg/xmlstream` | the same reader the XSD check uses, so both passes read a message in the same way; tokens have byte offsets |
| Multipart | `mime/multipart` with `NextRawPart` | standard library |
| Metrics | `github.com/prometheus/client_golang` v1.25.0 | the agent will use it as well (spec 004) |

`go.mod` moves to `go 1.27.0` with the first task. The validators do not link `gwr`, the agent or the renderer.

## Module layout

```text
cmd/gwr-oas-validation/main.go       # wires internal/oas into internal/extproc
cmd/gwr-wsdl-validation/main.go
build/gwr-oas-validation/Dockerfile  # static binary on a distroless base, non-root
build/gwr-wsdl-validation/Dockerfile
internal/extproc/
  policy.go        # what a policy implements; violations, detail, verdict
  server.go        # Main, Run: gRPC on the Unix socket, start and stop, HTTP endpoints, budget metrics
  stream.go        # one request: collect, hold, verdict, return, pass on in report mode
  answer.go        # the rejection with detail and Retry-After
  config.go        # x-gwr-config, cache by hash
  budget.go        # the two shares; a waiter that fits is not held back by a larger one
  documents.go     # cache by path, polling, one load per document
  log.go           # the buffer of 1 MiB and the lines of a service and its instances
  metrics.go       # the metrics per request
internal/extproc/proctest/   # the sender of the log test (spec 003) for services on this library
internal/oas/
  load.go          # parse, restrict to 3.0 and 3.1, base path, compile all schemas; findings
  check.go         # operation, parameters, media type, body
  strictjson.go    # syntax, depth, number of values
internal/wsdl/
  load.go          # WSDL, imports, inline schemas, operations per SOAP version, rpc wrappers; findings
  message.go       # pass 1: envelope, operation, action, header attributes, xop:Include
  mtom.go          # parts, replacement stream
  xsd.go           # the narrow interface around the XSD library
  envelope11.xsd envelope12.xsd   # embedded
catalog/policy-definitions/gwr-oas-validation/1.0.0.yaml
catalog/policy-definitions/gwr-wsdl-validation/1.0.0.yaml
testdata/oas/ testdata/wsdl/
test/e2e/validators/
```

`internal/oas` and `internal/wsdl` know nothing about `ext_proc`. `gwr validate` calls only their `load.go`.

## Interfaces

```go
// internal/extproc
type Configure func(*policylog.Document) (Instance, error) // once per document

type Instance interface {
    Report() bool // mode report
    // Cost returns the bytes the check will hold, or a violation found while scanning.
    Cost(*Request) (int64, *Violation)
    // Check runs after Cost was reserved; ctx ends with the time limit.
    Check(context.Context, *Request) (Outcome, error)
}

// An Instance that checks against a document names its path, as its configuration
// states it. Request.Document is then the loaded document; it is nil for none.
type WithDocument interface{ DocumentPath() string }

// Loader reads the documents of one type from their @<digest> directory, opened
// with os.OpenRoot. internal/oas and internal/wsdl use only standard types, and
// cmd/<validator>/main.go adapts them.
type Loader interface {
    Is(dir fs.FS, name string) bool                 // a document of this type, for the preload
    Load(dir fs.FS, name string) (Document, error) // an error may name its place: Position() (file string, line int)
}

type Document interface {
    Version() string // info.version, or empty: the library then names the digest
    Bytes() int64    // an estimate of the memory the document holds
}

// Main reads the pod contract; the loader is nil for a policy without documents.
// Options.Files is /etc/gwr/files/, moved only by tests.
func Main(version string, configure Configure, loader Loader) int

// Step writes a step at debug, during Cost or Check; never a value of the request.
func (r *Request) Step(message string, data any)

// Service is the ext_proc service without its socket and endpoints. Run serves one;
// proctest calls it directly, because the offline job of CI has no loopback.
func NewService(o Options, configure Configure) (*Service, error)
func (s *Service) Process(procv3.ExternalProcessor_ProcessServer) error
func (s *Service) Stop() // after the running checks: stopped, then the buffer

type Outcome struct {
    Violations []Violation // the first one decides
    Total      int
    Document, Operation string
}

type Violation struct {
    Code   string // request_invalid, ...
    Status int
    In     string // body, query, header, cookie, path, message
    At     string // JSON pointer or element path, never a value or an undeclared name
    Rule   string // enum, maxLength, validation.facet, ...
}

// internal/wsdl: everything that touches the XSD library
type Schemas interface{ Validate(r io.Reader, max int64) []SchemaError }
func CompileSchemas(sources []Source) (Schemas, error)
```

The interface `Schemas` is the narrow internal interface of open decision 10.

## Notes on the implementation

**Stream (`internal/extproc`)**

- Per request a small state machine: `collecting`, `checking`, `returning`, `passing` (report mode above the limit), `done`. In `passing`, the answer to the headers and the collected pieces are sent first, then every piece as it arrives.
- Reading from the gRPC stream pauses while no body budget is free. This holds the client back (spec 003).
- With `Content-Length` the pieces go into one slice of that size, and a single piece with the whole body stays as it is; without it, small pieces are merged into pieces of up to 64 KiB that grow with their bytes, and the pieces are joined once. The parts of an MTOM message are slices of it, no copies.
- A timeout ends the wait for the verdict, not the goroutine. The XSD check ends early because its reader returns an error once the context is done. `kin-openapi` takes no context; the check runs to its end and keeps its reservation.
- The rejection carries `dynamic_metadata: { gatewright: { detail } }`; the filter must list the namespace in `metadata_options.receiving_namespaces.untyped` (tested).

**OpenAPI**

- Options that proved necessary (tested): `ExcludeReadOnlyValidations`, `RejectWhenRequestBodyNotSpecified`, `SkipSettingDefaults`, `NoopAuthenticationFunc`, and `WithJSONSchema2020Cache` with one cache per document. Without the cache, every request to an OpenAPI 3.1 document compiles its schema again (17 to 530 ms).
- `openapi3.Loader` gets a read function that accepts only files inside the document's `@<digest>` directory.
- `doc.Validate` with `EnableSchemaPatternValidation` finds invalid types, missing references and unsupported regular expressions at load time (tested).
- `servers` are replaced by their paths before the router is built.
- Media types that are not checked lose their schema when the document is loaded; without one, the library checks only that the media type is declared (its source, `ValidateRequestBody`).
- The decoders of the library are global. For parts of a multipart body, the service removes those for YAML and CSV at start and registers one that accepts any other media type unread.
- Nothing may write temporary files (spec 011). `kin-openapi` reads multipart bodies part by part with `multipart.Reader`, in memory (its source); `ReadForm` and `ParseMultipartForm` of the standard library must not be used, because they write large parts to disk.
- Own code for what the library accepts: a parameter sent several times, the strict JSON syntax, the limits.
- After loading, the schema of every request body and parameter is compiled once, so the first request is as fast as the following ones.
- **If acceptance criterion 16 fails for OpenAPI 3.1:** JSON bodies are checked with `github.com/santhosh-tekuri/jsonschema/v6` directly (already used by spec 001), with the whole document as one resource. 300 schemas in a circle then load in 1.1 s, where the library needs 10.6 s for 100 (tested). Parameters stay with `kin-openapi`.

**WSDL**

- Schemas inside a WSDL use prefixes that are declared on `wsdl:definitions`. The library reports them as unbound (tested), so the declarations in scope are copied to every extracted `xs:schema`.
- The library accepts a reference into a namespace for which no schema exists (tested). `load.go` therefore checks that every imported namespace has a document.
- `rpc/literal`: one generated schema per namespace with an element per operation and unqualified elements for the parts (tested).
- The envelope schema declares `Header` with `xs:any processContents="lax"` and `Body` with exactly one `xs:any processContents="strict"` (tested). An operation without parts gets its own rule in pass 1.
- Pass 1 produces a list of edits by byte offset: replace an `xop:Include` by a base64 stream, remove an attribute. Pass 2 reads the original bytes with these edits through `io.MultiReader`.
- `MaxInstanceTextBytes`, `MaxInstanceTokenBytes` and `MaxInstanceBytes` are set from the size of the message, because the defaults of 4 MiB refuse larger attachments (tested).
- Error messages of the library contain values. Only `Code()` and `Path()` are used.

## Testing

- **Tables** for verdicts: `testdata/oas/<case>/` with a document and a list of requests with the expected code and place; `testdata/wsdl/` in the same form, with raw messages.
- **Two implementations agree:** the verdicts for JSON bodies are compared with `jsonschema/v6` for generated schemas and values.
- **W3C suite** for XSD 1.0 in CI, when the library version changes. It is downloaded by the test, not stored in the repository.
- **Fuzzing:** strict JSON, multipart, pass 1 and the edits. Property for the edits: without edits the stream equals the input.
- **Marker test** of acceptance criterion 12.
- **Memory:** a test process with a limit of 512 MiB and the bodies of the memory table.
- **End to end:** pinned Envoy, both services, a backend that records bytes and headers. Repeats every statement marked as tested, and the tests of spec 003 on collected bodies with the real library.
- **Samples:** a public WSDL with several files, and messages created with a Java and a .NET client. BiPRO documents are licensed and are not stored in the repository; a test reads them from a directory given by an environment variable and is skipped without it.
