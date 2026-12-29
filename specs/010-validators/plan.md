# 010 Plan

How the validators and the library for local `ext_proc` services are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Libraries

| Purpose | Library | Notes |
| --- | --- | --- |
| `ext_proc` protocol | `github.com/envoyproxy/go-control-plane/envoy` v1.40.0, `google.golang.org/grpc` v1.84.0 | the API types are already used by the renderer (spec 003). The statements marked tested used grpc v1.86.0, which requires a pre-release of go-control-plane after v1.40.0; the end-to-end tests repeat them with v1.84.0 |
| OpenAPI | `github.com/getkin/kin-openapi` v0.154.0 | MIT; `oasdiff` (spec 008) uses it too, so `gwr` contains it anyway |
| JSON syntax | `encoding/json/jsontext` | standard library of Go 1.27; refuses duplicate names, invalid UTF-8, unpaired surrogates, a byte order mark (tested) |
| XSD | `github.com/jacoelho/xsd` v0.7.8 | decided, open decision 10; version pinned; needs Go 1.27; compile limits raised, see WSDL notes |
| XML tokens | `github.com/jacoelho/xsd/pkg/xmlstream` | the same reader the XSD check uses, so both passes read a message in the same way; tokens have byte offsets |
| Multipart of MTOM | own strict splitter | compared with `NextRawPart` of `mime/multipart` by a fuzz test |
| `Content-Type` of SOAP | own strict parser | compared with `mime.ParseMediaType` by a fuzz test |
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
internal/extproc/proctest/   # the sender of the log test (spec 003) for services on this library; Do for one request with its whole answer
internal/oas/
  load.go          # parse, restrict to 3.0 and 3.1, base path, compile all schemas; findings
  check.go         # operation, parameters, media type, body
  strictjson.go    # syntax, depth, number of values
internal/wsdl/
  wsdl.go          # codes, Violation, Request, Options
  load.go          # Is, Load, Document; reading files, locations, the closure; findings; Bytes
  definitions.go   # WSDL 1.1: components with lines, inline schemas with the declarations in scope
  schemadocs.go    # one schema document: imports, includes, index, references, identity, declared names
  operations.go    # bindings to operations, body parts, actions, tables per SOAP version, rpc wrappers
  wellknown.go     # the embedded schemas, their namespaces and official locations
  xsd.go           # the narrow interface around the XSD library
  mediatype.go     # Content-Type, SOAPAction, Content-Encoding, requests for the WSDL
  mtom.go          # strict splitter, part headers, package rules, cid
  message.go       # pass 1: bound, envelope, operation, action, header attributes, xop:Include, edits
  stream.go        # the edit stream for pass 2
  check.go         # Checker: Cost and Check
  envelope11.xsd envelope12.xsd xmlmime.xsd xmldsig-core-schema.xsd exc-c14n.xsd xenc-schema.xsd xsdstub.xsd   # embedded
  testdata/        # tables and fixtures; w3c/library names the library the W3C suite last passed for
catalog/policy-definitions/gwr-oas-validation/1.0.0.yaml
catalog/policy-definitions/gwr-wsdl-validation/1.0.0.yaml
testdata/oas/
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
type Source struct {
    Name string            // path in the directory; "<path>#<n>" for an inline schema; "gwr:<name>" for embedded and generated ones
    Data []byte
    Refs map[string]string // a schemaLocation as the library passes it, to the Name of a Source or to ByNamespace
}
const ByNamespace = "\x00namespace" // the resolver answers "not found": the namespace comes from another source

// CompileSchemas compiles all sources in one set; its error is CompileErrors, with source and line.
func CompileSchemas(sources []Source) (Schemas, error)

type Schemas interface {
    // nil, nil: valid. *SchemaError: the first violation. error: the check could not end.
    Validate(ctx context.Context, r io.Reader, lim Limits) (*SchemaError, error)
}

type Limits struct {
    StreamBytes, LongestToken int64 // what r yields; its longest text, start tag or part
    IdentityEntries           int   // what Cost reserved for; 16 if the schemas use neither ID nor identity constraints
}

type SchemaError struct {
    Kind ErrorKind // Invalid, Malformed, TooComplex
    Rule string    // root, element, facet, limit, ...
    Path []string  // local names from the root; "" where the library names a namespace
}
```

The interface `Schemas` is the narrow internal interface of open decision 10.

## Notes on the implementation

**Stream (`internal/extproc`)**

- Per request a small state machine: `collecting`, `checking`, `returning`, `passing` (report mode above the limit), `done`. In `passing`, the answer to the headers and the collected pieces are sent first, then every piece as it arrives.
- Reading from the gRPC stream pauses while no body budget is free. This holds the client back (spec 003).
- With `Content-Length` the pieces go into one slice of that size, and a single piece with the whole body stays as it is; without it, small pieces are merged into pieces of up to 64 KiB that grow with their bytes, and the pieces are joined once. The parts of an MTOM message are slices of it, no copies.
- A timeout ends the wait for the verdict, not the goroutine. The XSD check ends early because its reader returns an error once the context is done, between values; within one value it runs on, and the limits of pattern work and value work in the WSDL notes bound that work. Pass 1 of the WSDL check reads the context after every 65,536 comparisons of a piece of the target with an operation. `kin-openapi` takes no context; the check runs to its end and keeps its reservation.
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

- Schemas inside a WSDL use prefixes that are declared on `wsdl:definitions`. The library reports them as unbound (tested), so the declarations in scope are copied to every extracted `xs:schema`, the default namespace included, with the URIs escaped.
- The library accepts a reference into a namespace for which no schema exists, a missing type in any namespace and a missing substitutionGroup head (tested). `load.go` therefore checks every `type`, `substitutionGroup`, `itemType` and `memberTypes` and every part against its own index of declarations, with chameleon includes.
- `rpc/literal`: one generated schema per namespace with an element per operation and unqualified elements for the parts (tested): parts in the order of `soap:body/@parts`, else of the message; header parts left out.
- The envelope schemas declare `Body` with one optional `xs:any namespace="##any" processContents="strict"` (tested); SOAP 1.1 has no wildcard after `Body`; `Header` stays as in the W3C files. Pass 1 requires an element in `Body` unless the operation has no parts.
- **Embedded schemas:** the two envelopes, changed as above, `xmlmime`, XML Signature, exclusive canonicalization and XML Encryption without their `DOCTYPE`, and the stub for the element `schema` of XML Schema. A W3C file keeps its notice and lists its changes in a comment; each file has an entry in `third_party/README.md`, and a test pins the hash of its W3C parts. Exclusive canonicalization joins whenever XML Signature joins, and XML Signature joins with XML Encryption. A namespace that the validator embeds maps to its file if the location is absent or an official address; any other location of an `xs:import` of it is not read.
- **MTOM:** the splitter checks every header line by its own grammar and keeps the headers as views of the body, so Check needs no `textproto` and Cost no term for header blocks. The media type of an attachment is parsed where it stands: a copy of every header would make 1.6 MB of garbage for 100 parts (tested, 2026-12-28). The data of a part start after the empty line that ends its headers, and its last CRLF belongs to the next delimiter. A part without data is therefore `headers CRLF CRLF CRLF --boundary`; `mime/multipart` also reads `headers CRLF CRLF --boundary`, which the splitter refuses (tested, 2026-12-28).
- Pass 1 produces a list of edits by byte offset: replace an `xop:Include` by a base64 stream, remove an attribute. Pass 2 reads the original bytes with these edits through `io.MultiReader`. Edits are sorted and disjoint, and the stream checks it. Its reader checks the context on every read and ends with a plain `io.EOF`.
- `MaxInstanceBytes` is the length of the edit stream. The text and token limits are the longest token that pass 1 found, at least 64 KiB, never the length of the message; the defaults of 4 MiB would refuse larger attachments (tested). Pattern work is 2^25 per value and the larger of 2^25 and 8 per byte of the message. Value work outside patterns is the larger of 2^25 and 8 per byte of the longest token, per value, in place of the library's default of about 4 × 10^12. `MaxIdentityEntries` is what Cost reserved, and 16 if the schemas use neither ID nor identity constraints. Compile limits: `MaxSchemaSources` 4,096, `MaxSchemaDependencySteps` 2^26, `MaxSchemaInstantiatedNodes` 2^24, `MaxContentModelAnalysisSteps` 2^28; the defaults refuse even types in chains of 3 (tested, 2026-12-28).
- **`Bytes()`** is estimated from the structure of the schemas: 1.5 bytes per byte of the schemas, 70 per particle and 24 per attribute use of the complex types along their extension chains, 70 per unit that the library expands from nested counts, 750 per operation, and 64 KiB. A test calibrates it against the heap that loaded documents keep. The bytes alone would be off by up to 40 times with deep inheritance, and by over 1,000 times with nested counts (tested, 2026-12-28).
- **The peak of a load** is estimated from the same scan, before the compile: 13 bytes per byte of the schemas outside `xs:documentation` and `xs:appinfo` and 3 per byte inside, 120 per particle and 84 per attribute use along the extension chains, 800 per complex type, 1,000 per operation, and 2 per byte of the WSDL files outside their inline schemas. Two terms follow what the library expands: 15 bytes per member of a substitution group for each reference to its head, members of members included; and 85 bytes per unit of the product of the counts of the repeats above a leaf under two or more repeats with counts. The library folds a particle that a group holds alone into one repeat at the root of a content model and among the particles of a root it compiles directly, but nowhere below; the scan follows that rule. For 13 shapes of the two kinds the estimate lies between 0.88 and 1.29 times the live heap (tested, 2026-12-28). Over the 25 shapes of the table in `load.go` it lies between 0.92 and 1.28 times, and at 1.42 for a WSDL file of mostly documentation (tested, 2026-12-28). Above 256 MiB the document is `DOCUMENT_UNSUPPORTED` at line 1 of the WSDL file. The walk stops as soon as the bytes it has scanned give that much on their own, so a small file cannot make the loader build and scan gigabytes of inline schemas. An inline schema counts against the limits with the declarations it inherits before its extract is built, also one that is not extracted: a copy of an embedded schema or one in an old namespace. The inherited declarations are written once per file.
- **Findings:** after 999 the loader counts the rest, and the 1,000th says how many it left out. An error still takes the place of a warning, so a load with errors never passes.
- The resolver given to the library looks up only the locations that the loader resolved. Any other gives a plain error, so a missing include fails the compile and leaves no gap. The library takes an empty `schemaLocation` for the document itself (RFC 3986, 5.2) and would refuse the import (tested, 2026-12-28). The loader therefore overwrites an empty or blank one of an `xs:import` with spaces in the bytes it compiles; line ends stay, so no line moves. `xsd.File` and `xsd.Open` are never called, and no file of `internal/wsdl` outside the tests imports `os`, `os/exec`, `net`, `net/http` or `syscall` directly; a test checks both.
- **The reservation** is measured by `TestCostCovers`: each row of the memory table in a process of its own at GOGC=1, with collections that stop the world. A concurrent collector at GOGC=1 lags on a busy machine and left up to 9 MB of garbage in a peak (tested, 2026-12-28). Each identity constraint reserves 1.25 times the message, because Go rounds the memory of a value up to its size class, by up to 18.5 % below the 4 KiB a value may hold. With MTOM the message is the root part: a key that an attachment fills could hold up to 99 × 4 KiB more per constraint than Cost reserved. The term stays, because that is a small risk.
- **The charset** of a body beyond ASCII is checked in the HTTP stage, with a scan of eight bytes at a time that allocates nothing; with MTOM it is checked for the root part once the package is split. The name `charset` must be lower case at every level that the parser reads. The rule on every `charset=` searches the raw text of the `Content-Type` of the request and of the root part, values included. A `charset=` names UTF-8 if `utf-8` follows it, in any case, after at most a `"` or a `\"`, and the text ends there or goes on with a `;`, a `"`, a `\`, a space or a tab. CXF cannot read such a value as another charset.
- Cost finds the longest text or start tag with a raw scan that builds nothing. Check repeats the scan, because nothing passes from Cost to Check, and runs pass 1 inside the reservation. Pass 2 stops at the first error, so `Outcome.Total` is 1. Pass 1 compares the actions when it reaches the first element in `Body`. A `wsa:Action` in a `Header` after `Body` is not compared; the envelope schemas refuse that `Header`. The target follows the actions of the HTTP headers and the MIME parts and comes before `wsa:Action`. Its pieces, cut at every `/` and `?`, and the text after each `.` in a piece are compared as they stand, without decoding and in their own case, with the names, the actions and the names of the input and output messages of the operations in every portType of the document, also those that no binding binds. Each operation keeps the names of its two messages for this. The document marks each of its texts that is the name of an operation, and such a piece is compared only with the names of the operations. A second mark says that the text is also an action or a message name of an operation of another name; such a piece names none. The document keeps only the actions without `/` and `?`, because no piece holds either, and the length of its longest name: a longer text is not looked up, so a piece with many `.` costs linear time. The `soapAction` of a SOAP binding over another transport names its operation as well; the operation of the element in `Body` is still compared by the actions of the action rule, which come from the bindings over HTTP. Check compares every piece that names an operation as it cuts the pieces from the target, and keeps none of them: a name and an action are two pieces that name one operation, so a third piece can still refuse the request. A list of the pieces would grow with the target, to 3.8 MB for 60 KiB and a document of 30,000 short names (tested, 2026-12-29). Cost reads the target only for a request for the WSDL, and allocates nothing.
- **Axis2's REST types:** the HTTP stage searches the raw `Content-Type` of the request for `application/xml`, `application/x-www-form-urlencoded` and `multipart/form-data`, in any case, before it parses the header; the scan allocates nothing. The `Content-Type` of an MTOM part is not searched. The rule is `unsupported`, the rule of a media type that the validator does not take.
- Error messages of the library contain values. Only `Code()` and `Path()` are used, and `Cause()` for limits and read errors. The library reports a value of type ID twice, and an IDREF without its ID, as `validation.type`, so their rule is `type`; a key, unique or keyref constraint gives `identity` (tested, 2026-12-28).

## Testing

- **Tables** for verdicts: `testdata/oas/<case>/` with a document and a list of requests with the expected code and place; `internal/wsdl/testdata/` in the same form, with raw messages.
- **Two implementations agree:** the verdicts for JSON bodies are compared with `jsonschema/v6` for generated schemas and values.
- **W3C suite** for XSD 1.0, `github.com/w3c/xsdtests` at commit 3d686a51, with the library and its defaults. The test downloads it and checks its hash; it is not stored in the repository. A test applies if its version is empty or names 1.0, and the expected result is the one for 1.0, else the one without a version; only `valid` and `invalid` count. A refusal as unsupported and an instance without a compiled schema are mismatches. The totals must be 14,393 and 25,068, the matches at least 14,190 and 24,788. A run that passes records the version of the library in `internal/wsdl/testdata/w3c/library`, and an offline test in every `go test` compares it with the version in use. `make xsd-suite` runs the suite; a workflow of its own runs it when `go.sum`, the test, the workflow or the `Makefile` changes, not as a required check.
- **Fuzzing:** strict JSON, multipart, pass 1 and the edits. Property for the edits: without edits the stream equals the input. The `Content-Type` parser and the MIME splitter of the WSDL validator are compared with the standard library.
- **Marker test** of acceptance criterion 12.
- **Memory:** a test process with a limit of 512 MiB and the bodies of the memory table.
- **End to end:** pinned Envoy, both services, a backend that records bytes and headers. Repeats every statement marked as tested, and the tests of spec 003 on collected bodies with the real library.
- **Samples:** WSDL documents and messages written by hand from published shapes, one per family of generators: WCF, ASMX, JAX-WS with and without MTOM, Axis2, SAP, Spring-WS and a document shaped like BiPRO. BiPRO documents are licensed and cannot be supplied, so the samples stay hand-written (decided, Andreas, 2026-12-28). A local test reads real files from `GWR_WSDL_SAMPLES` and is skipped without it.
