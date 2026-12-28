# 010 Plan

How the validators and the library for local `ext_proc` services are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Libraries

| Purpose | Library | Notes |
| --- | --- | --- |
| `ext_proc` protocol | `github.com/envoyproxy/go-control-plane/envoy` v1.40.0, `google.golang.org/grpc` v1.84.0 | the API types are already used by the renderer (spec 003). The statements marked tested used grpc v1.86.0, which requires a pre-release of go-control-plane after v1.40.0; the end-to-end tests repeat them with v1.84.0 |
| OpenAPI | `github.com/getkin/kin-openapi` v0.154.0 | MIT; `oasdiff` (spec 008) uses it too, so `gwr` contains it anyway |
| JSON Schema for OpenAPI bodies | `github.com/santhosh-tekuri/jsonschema/v6` v6.0.3, the copy in `third_party/jsonschema` | already used by spec 001. The copy gets five more changes, six in all: a check that stops at the first violation, also before the keywords of a vocabulary, fast paths for numbers read as `float64`, a smaller map for `uniqueItems`, no copy of each string it checks, and a bound on the work of a check, with a context that ends it. `internal/oas` adds a vocabulary for `nameCase`, which the converter gives the names that any schema on the same value declares, a chosen `discriminator` branch included |
| JSON syntax | `encoding/json/jsontext` | standard library of Go 1.27; refuses invalid UTF-8, unpaired surrogates, a byte order mark (tested). Its own check for duplicate names is off: `ScanJSON` compares the names of each object once folded by case, through a 64-bit hash of each folded name and its offset, 12 bytes a name in chunks that are never copied. It folds a name rune by rune from the body and compares the names of the open objects each time their number doubles, so a name that repeats ends the scan early |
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
catalog/policy-definitions/gwr-oas-validation/1.0.0.yaml    # follows spec 014, The catalog
catalog/policy-definitions/gwr-wsdl-validation/1.0.0.yaml   # follows spec 014, The catalog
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

// SetOperation names the operation for the line of a request whose Outcome
// names none, e.g. after a violation that Cost found.
func (r *Request) SetOperation(name string)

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

- `kin-openapi` loads the document, finds the operation with `routers/gorillamux` and checks the parameters with `ValidateParameter`. The bodies of both versions are checked with `jsonschema/v6` (tested, 2026-12-28):
  - The 3.1 check of the library compiles each schema with a copy of every schema it reaches: 500 schemas in a circle took 5 minutes.
  - On a body with many violations it calls `Error()` on every node and needed up to 1,360 bytes per value.
  - Its two versions differ in `discriminator`, `nullable` and a required `readOnly` property, and its 3.1 check lets every number above the range of `int64` pass.
- **Read function:** `openapi3.Loader.ReadFromURIFunc` is the only reader; with it, `IsExternalRefsAllowed` is not consulted. It reads from the `fs.FS` of the `@<digest>` directory and refuses every URL with a scheme, a host or a path outside it. The JSON Schema compiler of the library reads `file:` URLs for `$id`, `$dynamicRef` and `$schema`, and nothing can replace its loader, so `load.go` refuses these keywords (`DOCUMENT_UNSUPPORTED`).
- **Versions:** `OpenAPIMajorMinor()` knows only some patch releases, and Swagger 2.0 loads without an error. `load.go` reads `openapi` itself: `3.0.x` and `3.1.x` pass, `swagger` and every other version are `DOCUMENT_UNSUPPORTED`.
- **`doc.Validate`** takes quadratic time in a graph of connected schemas: 3.6 to 5.2 s of CPU for 500. It runs with every `$ref` target replaced by an empty schema, which takes 1 to 15 ms and still finds an invalid schema at the component that holds it. Patterns are checked by an own walk over the schemas that a request reaches, because `Validate` skips some of them and stops at the first.
- **Line numbers** for `gwr validate`: `Loader.IncludeOrigin`, `*yaml.LoadError` for syntax, and the last file that the read function returned.
- **Servers** are replaced by their paths, with server variables resolved, before the router is built. Each base path is a route for every path, so `Bytes()` counts 2.3 KB per extra route and 1.7 KB more per variable of its path (tested, 2026-12-28). `security` is removed, so the library reads the body only once.
- **Bodies:** `load.go` writes every schema that a request body reaches into one JSON resource, `{"$defs": ...}` with the references rewritten, converts 3.0 to JSON Schema 2020-12 (`nullable` next to a `type` and without `allOf`, `anyOf`, `oneOf` or `not` as `"null"` in the type list, every other as `if: {type: "null"}, then: <enum or true>, else: <the rest>`; `exclusiveMinimum`, `discriminator`, a required `readOnly` property; a `$ref` whose schema requires a name that is `readOnly` next to it gets a copy of its own, and the copies may add as many schemas as the document has, at least 10,000), drops every `format` that the spec does not check, and compiles each body once with a loader that refuses everything. `kin-openapi` reads `const: null` as no `const`; only the lines of the elements keep it. A 3.1 document whose files hold `const: null` is therefore loaded with its lines, which took 1.37 to 1.40 times the memory, and `Bytes()` counts them (tested, 2026-12-28). 500 bodies took 0.12 to 0.42 s of CPU (tested, 2026-12-28). A body schema whose check meets more than 10,000 schemas for one value is refused, as for parameters (below). The check of a body counts its work and stops above 5 million units plus 12 for each value that the scan counts and for each 16 bytes of the body, and when its context ends (`ValidateFirstWithin`, `bodyWork` in `schemas.go`). A unit is a schema met on a value, a name or an item that a keyword walks or looks up, 16 names that `required` or `dependentRequired` looks up, 16 bytes of a string that a length, format or content keyword reads, or 256 bytes of a name or a string that a keyword hashes or compares; a value that `uniqueItems` hashes counts three, and for each pattern of `patternProperties` a name counts one more unit. A pattern on a string or a name counts the bytes times the instructions of its compiled program, divided by 16 bytes and by k = 16, rounded down once (`patternUnits`). The compile counts the instructions with `regexp/syntax` (`programSize`), and the check counts a match before it begins. k comes from two bounds: 8 MB of records with the patterns of real documents pass from k = 12, and `a{0,1000}$` on 1 MiB is refused up to k = 22. With k = 16 the records passed after 67 ms, and `a{0,1000}$` on 1 or 8 MiB was refused within 11 ms; a match that the bound lets begin still took up to 1 min 51 s, because the bound counts the body as a whole (tested, 2026-12-29). The names of an object are visited in a fixed order, also where only valid or invalid counts, so the same body takes the same units. A schema whose names meet only `properties` looks up the names it declares, and there, where only valid or invalid counts, the names with a `const` or an `enum` first; the members of `anyOf` and `oneOf` count as such. For 8 MB, bodies whose values each meet a schema once needed 1 to 6 units per value, a `discriminator` with 20 branches 5.8 and a 3.1 `oneOf` of 20 tagged objects with `unevaluatedProperties` 9.8, of the 15 to 22 that the bound gave; a `discriminator` reaches the bound at about 75 branches, such a `oneOf` at about 38. The costly bodies of `TestCheckSchemasTime` end after 1 ms to 3.2 s (tested, 2026-12-29). An `enum` or a `const` looks a string or a `float64` up in a map. The body is decoded with `float64` numbers and checked with the changes in `third_party/jsonschema`: the check stops at the first violation, so a body full of violations holds no tree of errors, and it compares a `float64` without building a `big.Rat` where that gives the same result. For 8 MB of `[0,0,…]` that cut the check from 0.9 to 0.7 s for `type: integer` and from 1.2 to 0.7 s for `maximum: 1e308`; `multipleOf: 0.01` keeps the exact path, 1.1 s (tested, 2026-12-28). The `if` of a `nullable` fails for every value that is not `null`; with a type list, `items: {type: integer, nullable: true}` took 0.63 s instead of 1.26 s, while `nullable: true, allOf: [{$ref: …}]` keeps the `if` and took 1.9 s (tested, 2026-12-28).
- **Parameters** go through the library's own check in both versions: `ValidateParameter` gets no route, so it does not switch to JSON Schema 2020. Own code before it: the strict query and cookies; a `POST` with a method override (`methodOverride`); a parameter sent more than once; a name in another spelling, folded by case and, for the query, `.`, space and `[` as `_`, without spaces in front, a NUL and what follows, a `!` in front and `[]` or an index such as `[0]` at the end, for headers `_` as `-`, for cookies `.` as `_` (`aliasNames`); the keys of a `deepObject`, with plain indexes that run from 0 without a gap, followed through every `allOf`, `anyOf` and `oneOf` member; names and keys with a control character in every object parameter; decoded path values, and a value with a `;` that the client did not encode checked again, cut at the `;`; a path with a segment `.` or `..`, decoded or cut, is `404`; header names as the library expects them. Own code instead of it: an object parameter whose schema has a `oneOf`, an `anyOf` or an `allOf` is checked against each member as a parameter of its own, or against the member that its discriminator chooses, because the library decodes it with the first member that reads it, or with each member of an `allOf` keeping only the last. The keywords next to the members are checked as a schema of their own, and a member of an `allOf` that the value has passed is not checked again. Own code after it: of the properties that the library cannot decode, the first by name, because it walks them in the order of a Go map; a missing discriminator property, which the library reports as `discriminator`; names in another case in the JSON value of a content parameter (`nameCase`); an undeclared query name that names a property at the top of a JSON body (`alias`). The walks through the members of a schema meet each schema once. The load fills the `mapping` of each discriminator with the component name of each branch, because the library chooses a branch only through `mapping`, and gives a value of a `mapping` that names a component outside the branches its schema. It reports a parameter schema that contains itself on the same value, and in a `deepObject` an `allOf`, `anyOf` or `oneOf` below the top, and a `not` there in a schema without a `type` or an `enum` (`DOCUMENT_UNSUPPORTED`). For parameters and bodies alike, it reports a schema whose check meets more than 10,000 schemas for one value and the values below it: each path through `allOf`, `anyOf`, `oneOf`, `not`, `if`, `then`, `else` and `dependentSchemas` counts, and so does each schema that the `mapping` of a discriminator names outside its branches; below the value the property, the other names, the items or the names themselves that meet the most count, added up over the schemas on the value, with every `patternProperties` and `unevaluatedProperties` for each name and `contains` and `unevaluatedItems` for each item. A schema that refers back to itself through a property or an item counts there with the schemas on its value only: the count finds the strongly connected components with Tarjan's algorithm, so it does not depend on the order of the document or of Go's maps (`expander` in `unsupported.go`). Before the library checks the parameters of a request, own code counts the schemas that their keys, items and JSON values can meet, and stops above 100,000 (`schemaBudget` in `schemas.go`). After the bodies are compiled, the load prepares the schemas of parameters: in 3.1, `type: [X, "null"]` becomes `type: X, nullable: true`, because the decoder knows an array or an object only by a type of its own; a `nullable` schema whose `enum` lacks `null` loses `nullable`, because the library lets `null` pass before it looks at the `enum`.
- **Router per base path:** `Document.Checker` builds the router of a base path once. A request reads a router that exists without a lock; the build of a new one holds up only the requests for the same base path.
- **Router in another case:** each checker has a second router whose paths and server paths are folded by case, the variables left alone; paths that fold to the same become one route. A request whose folded path finds a route that folds differently from its own is `404` (`pathCase`). `Bytes()` counts this router as one route per path and server. `Checker.With` gives a checker with the options of a configuration; it shares the routers.
- **Violations:** the error values of both libraries are walked by their types; `Error()`, `Reason` and every field with a value are never read. A pointer is cut at the first name that the document does not declare.
- Media types that are not checked lose their schema when the document is loaded; without one, the library checks only that the media type is declared (its source, `ValidateRequestBody`). `text/json` counts as JSON, and a JSON body whose `charset` is not UTF-8 is `415` before the library sees it.
- The decoders of the library are global. For parts of a multipart body, the service removes those for YAML and CSV at start and registers one that accepts any other media type unread.
- Nothing may write temporary files (spec 011). `kin-openapi` reads multipart bodies part by part with `multipart.Reader`, in memory (its source); `ReadForm` and `ParseMultipartForm` of the standard library must not be used, because they write large parts to disk.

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
- **Two implementations agree:** for generated 3.0 schemas without the cases where the spec departs from it, the verdicts for JSON bodies are compared with the own check of `kin-openapi`.
- **W3C suite** for XSD 1.0 in CI, when the library version changes. It is downloaded by the test, not stored in the repository.
- **Fuzzing:** strict JSON, multipart, pass 1 and the edits. Property for the edits: without edits the stream equals the input.
- **Marker test** of acceptance criterion 12.
- **Memory:** a test process with a limit of 512 MiB and the bodies of the memory table.
- **End to end:** pinned Envoy, both services, a backend that records bytes and headers. Repeats every statement marked as tested, and the tests of spec 003 on collected bodies with the real library.
- **Samples:** a public WSDL with several files, and messages created with a Java and a .NET client. BiPRO documents are licensed and are not stored in the repository; a test reads them from a directory given by an environment variable and is skipped without it.
