# 010 Plan

How the validators and the library for local `ext_proc` services are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Libraries

| Purpose | Library | Notes |
| --- | --- | --- |
| `ext_proc` protocol | `github.com/envoyproxy/go-control-plane/envoy` v1.40.0, `google.golang.org/grpc` v1.84.0 | the API types are already used by the renderer (spec 003). The statements marked tested used grpc v1.86.0, which requires a pre-release of go-control-plane after v1.40.0; the end-to-end tests repeat them with v1.84.0 |
| OpenAPI | `github.com/getkin/kin-openapi` v0.154.0 | MIT; `oasdiff` (spec 008) uses it too, so `gwr` contains it anyway |
| JSON Schema for OpenAPI bodies | `github.com/santhosh-tekuri/jsonschema/v6` v6.0.3, the copy in `third_party/jsonschema` | already used by spec 001. The copy gets five more changes, six in all: a check that stops at the first violation, also before the keywords of a vocabulary, fast paths for numbers read as `float64`, a smaller map for `uniqueItems`, no copy of each string it checks, and a bound on the work of a check that weights the costly kinds of work, with a context that ends it, also in the middle of a pattern match. `internal/oas` adds a vocabulary for `nameCase`, which the converter gives the names that any schema on the same value declares, a chosen `discriminator` branch included |
| Patterns that count their steps | the copy of the matching part of Go's `regexp`, Go 1.27.5, in `third_party/regexp` | BSD; a package of the root module. It parses and compiles with `regexp/syntax` and holds the onepass, backtrack and NFA machines with a count of their steps; it gives the results of `regexp.MatchString`. Its NFA keeps no captures, so a match does not walk the threads that earlier matches left in the pool of machines. Bodies and parameters match their patterns with it |
| JSON syntax | `encoding/json/jsontext` | standard library of Go 1.27; refuses invalid UTF-8, unpaired surrogates, a byte order mark (tested). Its own check for duplicate names is off: `ScanJSON` compares the names of each object once folded by case, through a 64-bit hash of each folded name and its offset, 12 bytes a name in chunks that are never copied. It folds a name rune by rune from the body and compares the names of the open objects each time their number doubles, so a name that repeats ends the scan early. `decodeJSON` decodes the accepted body with a `jsontext` decoder into the values that `json.Unmarshal` gives, and builds a string or a name with an escape in one allocation: `json.Unmarshal` allocated 16.8 MB for a string of 8 MB with an escape, and took two to three times as long for 8 MB of small values, 0.30 to 0.38 s instead of 0.13 to 0.17 s (tested, 2026-12-29). `FuzzDecodeJSON` compares the two |
| Forms and multipart of OpenAPI | own strict scans; the one for multipart on the strict splitter of MTOM | the body decoders of `kin-openapi` are not used (spec 010, Forms, multipart and text) |
| XSD | `github.com/jacoelho/xsd` v0.7.8 | decided, open decision 10; version pinned; needs Go 1.27; compile limits raised, see WSDL notes |
| XML tokens | `github.com/jacoelho/xsd/pkg/xmlstream` | the same reader the XSD check uses, so both passes read a message in the same way; tokens have byte offsets |
| Multipart of MTOM and of OpenAPI | own strict splitter in `internal/mimeparts`, which both validators import | compared with `NextRawPart` of `mime/multipart` by a fuzz test |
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
  fields.go        # forms and multipart at load: the kinds of a key, binary names, encodings, DOCUMENT_UNSUPPORTED and DOCUMENT_UNCHECKED
  strictform.go    # forms: the strict reading and its limits; forms and multipart: the rules of the names, one object for the check
  strictparts.go   # multipart: the boundary, the headers of a part, fields, files and JSON parts
  stricttext.go    # text/plain: the charset, UTF-8 and the string for the check
internal/wsdl/
  wsdl.go          # codes, Violation, Request, Options
  load.go          # Is, Load, Document; reading files, locations, the closure; findings; Bytes
  definitions.go   # WSDL 1.1: components with lines, inline schemas with the declarations in scope
  schemadocs.go    # one schema document: imports, includes, index, references, identity, declared names
  operations.go    # bindings to operations, body parts, actions, tables per SOAP version, rpc wrappers
  wellknown.go     # the embedded schemas, their namespaces and official locations
  xsd.go           # the narrow interface around the XSD library
  mediatype.go     # Content-Type, SOAPAction, Content-Encoding, requests for the WSDL
  mtom.go          # part headers, package rules, cid
  message.go       # pass 1: bound, envelope, operation, action, header attributes, xop:Include, edits
  stream.go        # the edit stream for pass 2
  check.go         # Checker: Cost and Check
  envelope11.xsd envelope12.xsd xmlmime.xsd xmldsig-core-schema.xsd exc-c14n.xsd xenc-schema.xsd xsdstub.xsd   # embedded
  testdata/        # tables and fixtures; w3c/library names the library the W3C suite last passed for
internal/mimeparts/   # the strict MIME splitter of MTOM and multipart: parts as offsets into the body
catalog/policy-definitions/gwr-oas-validation/1.0.0.yaml    # follows spec 014, The catalog
catalog/policy-definitions/gwr-wsdl-validation/1.0.0.yaml   # follows spec 014, The catalog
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

- `kin-openapi` loads the document, finds the operation with `routers/gorillamux` and checks the parameters with `ValidateParameter`. The bodies of both versions are checked with `jsonschema/v6` (tested, 2026-12-28):
  - The 3.1 check of the library compiles each schema with a copy of every schema it reaches: 500 schemas in a circle took 5 minutes.
  - On a body with many violations it calls `Error()` on every node and needed up to 1,360 bytes per value.
  - Its two versions differ in `discriminator`, `nullable` and a required `readOnly` property, and its 3.1 check lets every number above the range of `int64` pass.
- **Read function:** `openapi3.Loader.ReadFromURIFunc` is the only reader; with it, `IsExternalRefsAllowed` is not consulted. It reads from the `fs.FS` of the `@<digest>` directory and refuses every URL with a scheme, a host or a path outside it. The JSON Schema compiler of the library reads `file:` URLs for `$id`, `$dynamicRef` and `$schema`, and nothing can replace its loader, so `load.go` refuses these keywords (`DOCUMENT_UNSUPPORTED`).
- **Versions:** `OpenAPIMajorMinor()` knows only some patch releases, and Swagger 2.0 loads without an error. `load.go` reads `openapi` itself: `3.0.x` and `3.1.x` pass, `swagger` and every other version are `DOCUMENT_UNSUPPORTED`.
- **`doc.Validate`** takes quadratic time in a graph of connected schemas: 3.6 to 5.2 s of CPU for 500. It runs with every `$ref` target replaced by an empty schema, which takes 1 to 15 ms and still finds an invalid schema at the component that holds it. Patterns are checked by an own walk over the schemas that a request reaches, because `Validate` skips some of them and stops at the first.
- **Line numbers** for `gwr validate`: `Loader.IncludeOrigin`, `*yaml.LoadError` for syntax, and the last file that the read function returned.
- **Servers** are replaced by their paths, with server variables resolved, before the router is built. Each base path is a route for every path, so `Bytes()` counts 2.3 KB per extra route and 1.7 KB more per variable of its path (tested, 2026-12-28). `security` is removed, so the library reads the body only once.
- **Bodies:** `load.go` writes every schema that a request body reaches into one JSON resource, `{"$defs": ...}` with the references rewritten, converts 3.0 to JSON Schema 2020-12 (`nullable` next to a `type` and without `allOf`, `anyOf`, `oneOf` or `not` as `"null"` in the type list, every other as `if: {type: "null"}, then: <enum or true>, else: <the rest>`; `exclusiveMinimum`, `discriminator`, a required `readOnly` property; a `$ref` whose schema requires a name that is `readOnly` next to it gets a copy of its own, and the copies may add as many schemas as the document has, at least 10,000), drops every `format` that the spec does not check, and compiles each body once with a loader that refuses everything. `kin-openapi` reads `const: null` as no `const`; only the lines of the elements keep it. A 3.1 document whose files hold `const: null` is therefore loaded with its lines, which took 1.37 to 1.40 times the memory, and `Bytes()` counts them (tested, 2026-12-28). 500 bodies took 0.12 to 0.42 s of CPU (tested, 2026-12-28). A body schema whose check meets more than 10,000 schemas for one value is refused, as for parameters (below). The check of a body counts its work and stops above 5 million units plus 16 for each value that the scan counts and for each 16 bytes of the body, at most 20 million (`bodyWorkMax`), and when its context ends (`ValidateFirstWithin`, `bodyWork` in `schemas.go`). A unit is a schema met on a value, a name or an item that a keyword walks or looks up, 16 bytes of a string that a length, format or content keyword reads, or 256 bytes of a name or a string that a keyword hashes or compares; for each pattern of `patternProperties` a name counts one more unit. The costly kinds count more, as many units as their time takes (spec, Weights): a schema on the same value two (`sameValueUnits`), and each 16 schemas above it on the value that its check of cycles walks one more (`scopesPerUnit`), an error three (`errorUnits`), a name or an item copied into a map of more than 262,144 three (`largeCopyUnits`), four compares of a sort one (`sortUnits`), a number read exactly four and one more for each 16 of its decimal exponent (`exactUnits`, `exponentUnits`), its quotient for a `multipleOf` four more and half a unit for each 16 of the exponent and of the digits of the divisor, and a value that `uniqueItems` hashes three, a number as many more as its exact read. A number of an `enum` or a `const` member that is the shortest form of a `float64` becomes that `float64` at the load (`floatsIn`); each other counts four for each array or object that the check compares with the members. `nameCase` counts the names it folds, one unit for each 64 bytes and a byte outside ASCII 16 times (`foldUnits`, through `ValidatorContext.Take`). A pattern on a string or a name counts the steps of its match, eight to a unit (`StepsPerUnit`). The compiler of the bodies gets the copy in `third_party/regexp` through `UseRegexpEngine` (`countedPattern` in `bodies.go`), and the check hands its bound to the `MatchStringCounted` of a pattern that offers it (`CountedRegexp`); a pattern of another engine counts its bytes, 16 to a unit, before the match. The copy charges every 1,024 steps and the rest at the end, and each charge looks at the context. With eight steps, 8 MB of records with the patterns of real documents passed after 67 to 84 ms, and `a{0,1000}$` on 1 or 8 MiB was refused after 0.11 to 0.27 s, in the middle of the match (tested, 2026-12-29). The names of an object are visited in a fixed order, also where only valid or invalid counts, so the same body takes the same units. A schema whose names meet only `properties` looks up the names it declares, and there, where only valid or invalid counts, the names with a `const` or an `enum` first; the members of `anyOf` and `oneOf` count as such. For 8 MB, bodies whose values each meet a schema once needed 2 to 10 units per value; a `discriminator` with 20 branches needs 11.4 and passes up to 5.26 MB, a `oneOf` of 20 tagged objects 9 and up to 6.70 MB, in 3.1 with `unevaluatedProperties` 17.6 and up to 3.24 MB. The costly bodies of `TestCheckSchemasTime` end after 2 ms to 1.08 s on an Apple M4 (tested, 2026-12-29). The test checks them within 60 s, wants each verdict exactly, and wants each to take at most four times as long as the million items in the same run. An `enum` or a `const` looks a string or a `float64` up in a map. The body is decoded with `float64` numbers and checked with the changes in `third_party/jsonschema`: the check stops at the first violation, so a body full of violations holds no tree of errors, and it compares a `float64` without building a `big.Rat` where that gives the same result: also with a bound equal to it that is the shortest decimal form of a `float64`, such as `minimum: 0` (`numBound`). For 8 MB of `[0,0,…]` that cut the check from 0.9 to 0.7 s for `type: integer` and from 1.2 to 0.7 s for `maximum: 1e308`; `multipleOf: 0.01` keeps the exact path, 1.1 s (tested, 2026-12-28). The `if` of a `nullable` fails for every value that is not `null`; with a type list, `items: {type: integer, nullable: true}` took 0.63 s instead of 1.26 s, while `nullable: true, allOf: [{$ref: …}]` keeps the `if` and took 1.9 s (tested, 2026-12-28).
- **Parameters** go through the library's own check in both versions: `ValidateParameter` gets no route, so it does not switch to JSON Schema 2020. Own code before it: the strict query and cookies; a `POST` with a method override (`methodOverride`); a parameter sent more than once; a name in another spelling, folded by case and, for the query, `.`, space and `[` as `_`, without spaces in front, a NUL and what follows, a `!` in front and what follows the first `[` that a `]` follows; a declared name loses only `[]` and an index such as `[0]` at its end, and if it still holds an index, such as `page[size]`, a name must have the same text before the `[` and the same first index; a name that begins with `[c]` counts as `c` with the next `[…]` as its first index, as qs reads it (`queryParts` in `fold.go`); for headers `_` as `-`, for cookies `.` as `_` (`aliasNames`); the keys of a `deepObject`, with plain indexes that run from 0 without a gap, followed through every `allOf`, `anyOf` and `oneOf` member; names and keys with a control character in every object parameter; decoded path values, and a value with a `;` that the client did not encode checked again, cut at the `;`; a path with a segment `.` or `..`, decoded or cut, is `404`; header names as the library expects them. Own code instead of it: an object parameter whose schema has a `oneOf`, an `anyOf` or an `allOf` is checked against each member as a parameter of its own, or against the member that its discriminator chooses, because the library decodes it with the first member that reads it, or with each member of an `allOf` keeping only the last. The keywords next to the members are checked as a schema of their own, and a member of an `allOf` that the value has passed is not checked again. Own code after it: of the properties that the library cannot decode, the first by name, because it walks them in the order of a Go map; a missing discriminator property, which the library reports as `discriminator`; names in another case in the JSON value of a content parameter (`nameCase`); an undeclared query name that names a property at the top of a JSON, form or multipart body (`alias`). The walks through the members of a schema meet each schema once. The load fills the `mapping` of each discriminator with the component name of each branch, because the library chooses a branch only through `mapping`, and gives a value of a `mapping` that names a component outside the branches its schema. It reports a parameter schema that contains itself on the same value, and in a `deepObject` an `allOf`, `anyOf` or `oneOf` below the top, and a `not` there in a schema without a `type` or an `enum` (`DOCUMENT_UNSUPPORTED`). For parameters and bodies alike, it reports a schema whose check meets more than 10,000 schemas for one value and the values below it: each path through `allOf`, `anyOf`, `oneOf`, `not`, `if`, `then`, `else` and `dependentSchemas` counts, for a parameter each path through a member of a `oneOf` or an `anyOf` twice, because the library checks that member a second time (`newExpander` with `twice`), and so does each schema that the `mapping` of a discriminator names outside its branches; below the value the property, the other names, the items or the names themselves that meet the most count, added up over the schemas on the value, with every `patternProperties` and `unevaluatedProperties` for each name and `contains` and `unevaluatedItems` for each item. A schema that refers back to itself through a property or an item counts there with the schemas on its value only: the count finds the strongly connected components with Tarjan's algorithm, so it does not depend on the order of the document or of Go's maps (`expander` in `unsupported.go`). Before the library checks the parameters of a request, own code counts the schemas that their keys, items and JSON values can meet, and the work of the library beyond them, and stops above 100,000 (`schemaBudget` in `schemas.go`): at an object each declared name and each name of the object, at a `oneOf` or an `anyOf` the values that each member copies, under `uniqueItems` the values written as JSON, at an `enum` for each value one unit for each 8 members, times the values of the value where a member is an array or an object, and one more for each 2 values of the members (`enumComparesPerUnit`, `enumValuesPerUnit`), at an object the bytes of the declared names that the check of names in another case folds, one unit for each 64 and a byte outside ASCII 16 times (`foldBytesPerUnit`, `foldWeight`), and for each required name that an object lacks the search for a `readOnly` property in the members of `allOf`, one unit for each 256 compares (`visits`). Each member of a `oneOf` or an `anyOf` counts twice the paths of its schema (`sameValueSchemas`). The load compiles the patterns of the parameter schemas with the copy in `third_party/regexp`, after the rewrite of `\uXXXX` that the library applies (`parameterPatterns`, `kinPattern` in `params.go`). Each check sets `RegexCompiler` in the options of the library to a compiler that looks them up and charges their steps to the same budget; a match that the budget stops gives `request_too_complex`, whatever the library made of it. After the bodies are compiled, the load prepares the schemas of parameters: in 3.1, `type: [X, "null"]` becomes `type: X, nullable: true`, because the decoder knows an array or an object only by a type of its own; a `nullable` schema whose `enum` lacks `null` loses `nullable`, because the library lets `null` pass before it looks at the `enum`; every schema but a boolean one gets `AllowEmptyValue`, so that the library's `IsEmpty` answers at its first test instead of walking the schemas below.
- **Router per base path:** `Document.Checker` builds the router of a base path once. A request reads a router that exists without a lock; the build of a new one holds up only the requests for the same base path.
- **Router in another case:** each checker has a second router whose paths and server paths are folded by case, the variables left alone; paths that fold to the same become one route. A request whose folded path finds a route that folds differently from its own is `404` (`pathCase`). `Bytes()` counts this router as one route per path and server. `Checker.With` gives a checker with the options of a configuration; it shares the routers.
- **Violations:** the error values of both libraries are walked by their types; `Error()`, `Reason` and every field with a value are never read. A pointer is cut at the first name that the document does not declare.
- Media types that are not checked lose their schema when the document is loaded; without one, the library checks only that the media type is declared (its source, `ValidateRequestBody`). `text/json` counts as JSON, and a JSON body whose `charset` is not UTF-8 is `415` before the body is read. Its parameters are read as those of a form (`plainParams`), so an encoded parameter such as `charset*` is `415` too. A form, multipart or text body follows the charset list of the spec. A name outside it is `415` before the body is read. `us-ascii` or a superset of ASCII on the body, and a `text/plain` body without `utf-8` or `utf8`, are `415` once the scan finds a byte of 0x80 or more. In a form the scan reads the bytes after percent-decoding, and in a multipart body every field and JSON part, whether it names a charset of its own or not, never a file. A `415` comes before every fault of the body, so the scan reports a fault of the reading only once it has looked for such a byte to the end of the body, in a multipart body as far as the splitter reads.
- **Forms, multipart and text** (spec 010, Forms, multipart and text). Own code reads these bodies, and the body decoders of the library are not used.
  - The form scan reads the pairs in place: a `;` between pairs, an invalid escape and a control character in a name are `syntax`, a `+` is a space, and more than 10,000 pairs are `request_too_complex` with the rule `pairs`.
  - The multipart scan splits the body with the strict splitter of MTOM. Its grammar moves from `splitParts` in `internal/wsdl/mtom.go` into `internal/mimeparts`, which both validators import. Before the first delimiter and after the closing one, MTOM allows CRLF alone and multipart the white space of the spec. The splitter checks CRLF line ends, each header line, 100 parts (`parts`) and 16 KiB of headers per part (`headerSize`). A fault of the grammar is `attachment_invalid` for MTOM and `request_invalid` with `syntax` for multipart; a limit is `request_too_complex` in both. It decodes no part and gives each as offsets into the body, so a file stays a slice of the collected body. The scan checks the `boundary` of `Content-Type` before it splits, and a fault there is `415`. It then checks the headers that the spec names for each part; a second `Content-Type` or `Content-Transfer-Encoding` line is `syntax`, and a charset outside the list breaks `charset` before the content of the part is read. A part whose type begins with `multipart/mixed`, in any case, is `syntax`, because Tomcat splits it into files. `NextRawPart` of `mime/multipart` is not used: it reads lines that end with LF alone and skips text before the first delimiter, which the spec refuses, and it gives no offsets. It stays the comparison of the fuzz test.
  - The values become one object, each decoded by the type of its property as a parameter is: an empty value is absent for a type other than string. Each file puts a distinct string into the object as its placeholder, so `uniqueItems` on files never fails. The compiled schema of the body checks the object as a decoded JSON body. A JSON part goes through `ScanJSON` first, and a fault of the scan has the place of the part's property, cut as for a JSON body.
  - The work bound counts a pair of a form as often as its limit counts it, a field as one value, a JSON part as the values of its scan and a text body as one value. In a multipart body it counts the bytes of fields and JSON parts, never of files.
  - `repeated`, `alias`, `methodOverride`, `utf8`, `charset`, `filename`, `contentType` and `undeclared` are own checks on the names and parts, before the schema and in the order of the spec. `undeclared` counts the names that `properties` and `patternProperties` declare in any schema on the value of the body, through `$ref` and at any depth of `allOf`, `oneOf`, `anyOf`, `not`, `if`, `then`, `else` and `dependentSchemas`. Unlike the vocabulary of `nameCase`, it counts every member of a `oneOf` or `anyOf`, also with a `discriminator`. It stays silent where a schema on the value of the body sets `additionalProperties` or `unevaluatedProperties`.
  - The load compiles the schemas of these bodies as those of JSON bodies, with two changes. The top object of a form or multipart body gets no `nameCase`. The schema of a binary property becomes `true`, and for an array of binary the schema of its items, so `required` of the object and `minItems` and `maxItems` of the array still count. A binary schema under `patternProperties` or `additionalProperties`, in 3.1 also `unevaluatedProperties`, becomes `true` too. A key without a `schema` loads. Its body gets the reading, the charsets, `_charset_` and `methodOverride`, but none of the checks that judge a name by its property, also under `undeclaredFields: reject`. The load reports the bodies that the validator cannot check (`DOCUMENT_UNSUPPORTED`). It warns (`DOCUMENT_UNCHECKED`) for a replaced schema that asserted more than `type: string` with `format: binary`, for `uniqueItems` on an array of binary items, for `encoding.headers` that assert something or are given by `$ref`, and for an `encoding.contentType` on a field of a type that the validator does not read.
  - `configure` reads `undeclaredFields` strictly, as the other options.
  - `Checker.Cost` returns the bytes to reserve, by the Memory table of the spec, in place of a count of values: 128 per value and 3 per byte for a JSON body; 256 per pair and 3 per byte for a form; for a multipart body 512 per part, 3 per byte of the body but nothing for the bytes of a file, and 128 per value of each JSON part; 3 per byte for text; for a key without a `schema` nothing beyond the reading. The service reserves what Cost returns. It no longer multiplies by the length of the whole body, which would reserve 3 bytes for each byte of a file.
- Nothing may write temporary files (spec 011): `ReadForm` and `ParseMultipartForm` of the standard library must not be used, because they write large parts to disk.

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

- **Tables** for verdicts: `testdata/oas/<case>/` with a document in 3.0 and in 3.1 and a list of requests with the expected code and place, which both versions must give (`internal/oas/tables_test.go`); `internal/wsdl/testdata/` in the same form, with raw messages. Forms, multipart and text have a row for each of their rules, with both values of `undeclaredFields`, and a row for each case that `kin-openapi` v0.154.0 let pass or refused wrongly (tested, 2026-12-29):
  - forms: `qty=2&qty=99` against `maximum: 10`; `qty=2&role=admin` against `additionalProperties: false`; `qty=2&_method=DELETE`; `QTY=99&qty=2`; `note[]=…`; `charset=utf-7`; `%ff%fe`; an object property without `encoding`, which made every request fail; 10,001 pairs;
  - multipart: `qty` twice, `2` then `99`; an undeclared part, with and without `additionalProperties: true`; a part without a name, and one with two `name` parameters; an integer part with `Content-Type: text/plain; charset=utf-8`; `Content-Transfer-Encoding: quoted-printable` with the value `=32`; lines that end with LF alone; text before the first delimiter, and a second form after the closing one; a part with `filename` for an integer; a part `_method`; a JSON part with two names that differ only in case; a file of 32 MiB, for which the library allocated 179 MiB; 100,000 parts;
  - text: `charset=iso-8859-1`.
- **Two implementations agree:** for generated 3.0 schemas without the cases where the spec departs from it, the verdicts for JSON bodies are compared with the own check of `kin-openapi`.
- **W3C suite** for XSD 1.0, `github.com/w3c/xsdtests` at commit 3d686a51, with the library and its defaults. The test downloads it and checks its hash; it is not stored in the repository. A test applies if its version is empty or names 1.0, and the expected result is the one for 1.0, else the one without a version; only `valid` and `invalid` count. A refusal as unsupported and an instance without a compiled schema are mismatches. The totals must be 14,393 and 25,068, the matches at least 14,190 and 24,788. A run that passes records the version of the library in `internal/wsdl/testdata/w3c/library`, and an offline test in every `go test` compares it with the version in use. `make xsd-suite` runs the suite; a workflow of its own runs it when `go.sum`, the test, the workflow or the `Makefile` changes, not as a required check.
- **Fuzzing:** strict JSON, the form and the multipart scan of OpenAPI, the MIME splitter, pass 1 and the edits. Property for the edits: without edits the stream equals the input. The `Content-Type` parser of the WSDL validator is compared with `mime.ParseMediaType`, and the MIME splitter with `NextRawPart` of `mime/multipart`, for MTOM and for multipart.
- **Marker test** of acceptance criterion 12.
- **Memory:** a test process with a limit of 512 MiB and the bodies of the memory table, and a multipart body with a large file, for which Cost reserves nothing. `TestBodiesMemory` and `TestCheckFormMemory` measure each body in a test process of its own, at a `GOGC` of 10 with collections that stop the world (`gcstoptheworld=2`), as `TestCostCovers` does, and want the peak a tenth below the reserve. The lag of a concurrent collector depends on the number and the speed of the CPUs and decided the peak before.
- **End to end:** pinned Envoy, both services, a backend that records bytes and headers. Repeats every statement marked as tested, and the tests of spec 003 on collected bodies with the real library.
- **Samples:** WSDL documents and messages written by hand from published shapes, one per family of generators: WCF, ASMX, JAX-WS with and without MTOM, Axis2, SAP, Spring-WS and a document shaped like BiPRO. BiPRO documents are licensed and cannot be supplied, so the samples stay hand-written (decided, Andreas, 2026-12-28). A local test reads real files from `GWR_WSDL_SAMPLES` and is skipped without it.
