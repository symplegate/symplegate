# 010 Tasks

Work through in order, after the tasks of spec 003 up to the `ext_proc` adapter. Tick off each task when its tests pass.

## Library for local services

- [x] `go 1.27.0` in `go.mod`, `.tool-versions` and CI
- [x] gRPC server on the Unix socket: `GWR_PROC_*` variables, removal of an old socket file, mode 0660, `/ready`, `/healthz`, `/metrics`, `SIGTERM`
- [x] The argument `--probe` for the health check of the image (spec 016, criterion 14)
- [x] Request stream: collect, hold the answer to the headers, return in pieces of 64 KiB with the end on its own, trailers, requests without body
- [x] `x-gwr-config` with cache, `context.maxRequestBytes`, `context.timeoutMs`
- [x] Budgets for bodies and checks, waiting, `policy_overloaded`, Go memory limit
- [x] Rejection with status, code and `detail`
- [x] Mode `report`: violations pass, bodies above the limit are passed on
- [x] Documents: cache by path, polling, one load per document, removal, retry after an error, restriction to `/etc/gwr/files/`; `document_loaded` and `document_failed`, `gwr_proc_documents` and `gwr_proc_document_load_seconds`, the warning when documents take more than half of their share, a quarter of the memory limit
- [x] Logs by the ground rule of spec 003: fields, levels, results, buffer, life cycle of the service and its configurations; metrics per request; the log test for custom policies (`internal/extproc/proctest`)

## Renderer (spec 003)

- [x] `allow_content_length_header` for definitions without `modifies-body`
- [x] `metadata_options` for `detail`, field `detail` in the error format

## OpenAPI

- [x] Load: versions, references inside the directory, base path, regular expressions, compile everything
- [x] Strict JSON scan with depth and number of values
- [x] Operation: paths, methods, `HEAD`, base path, codes `404` and `405`
- [x] Parameters, repeated parameters
- [x] Media types: JSON, form, multipart, text, others; `Content-Encoding`
- [x] Violations as place and rule, without values and undeclared names
- [x] Forms (milestone 3b): the strict scan, 10,000 pairs (`pairs`), one object decoded by the types of the schema, empty values included, and checked as a JSON body, the reserve
- [x] Multipart (milestone 3b): the strict scan on the splitter of MTOM, moved into `internal/mimeparts`; faults of the `boundary` as `415`; 100 parts and 16 KiB of headers (`parts`, `headerSize`); a nested `multipart/mixed` part refused as `syntax`; fields, files and JSON parts, one JSON part for each item of an array of objects; the rules `filename`, `contentType` and `charset`, a part's charset judged before its content; files as slices of the body and as distinct placeholders in the object; the reserve
- [x] Forms and multipart (milestone 3b): `repeated`, `alias`, `methodOverride`, `utf8`, the charset list, also for the charset of a multipart body, and `_charset_`, in the order of the spec; `alias` for a query name that names a top property; undeclared names by the schema, and `undeclaredFields` in `configure` and in the log test cases
- [x] `text/plain` (milestone 3b): one string against the schema, the charset list, `charset=utf-8` beyond ASCII, the reserve
- [x] Load (milestone 3b): no `nameCase` on the top object of a form or multipart body, `true` for the schema of a file, also under `patternProperties` and `additionalProperties`, in 3.1 `unevaluatedProperties`; keys without a `schema`, whose bodies get no check that judges a name by its property; `DOCUMENT_UNSUPPORTED` for the form, multipart and text bodies that the validator cannot check, `DOCUMENT_UNCHECKED` for what their check skips
- [x] Tables in `testdata/oas/` for each rule of forms, multipart and text, for each case that the library let pass or refused wrongly (plan, Testing), and for both values of `undeclaredFields`; fuzzing for both scans; the memory test with a file (milestone 3b)
- [x] Table of acceptance criterion 4; comparison with the own 3.0 check of `kin-openapi`
- [x] Bodies of both versions through `jsonschema/v6`, with the check that stops at the first violation; load time of acceptance criterion 16
- [x] Patterns count the steps of their match on the work bound, in bodies and parameters (`third_party/regexp`)
- [x] The work bound has a fixed maximum, and the costly kinds of work count more units; the body decodes a string with an escape in one allocation

## WSDL

- [x] Load: WSDL imports, inline schemas with inherited prefixes, references checked against an own index, operations and actions per SOAP version
- [x] `Schemas` interface, embedded schemas, limits, error codes and paths
- [x] Pass 1: media type with a strict parser, encoding, processing instructions, schema hints, envelope, encrypted body and header blocks, operation, action, header attributes, the limits for XML
- [x] Pass 2 with the envelope schemas; `rpc/literal`
- [x] MTOM: strict splitter, parts, references, replacement stream, `attachment_invalid`
- [x] `wsdlRequests`
- [x] W3C suite in CI, with the counts of acceptance criterion 17

## Switches (`rules`), before the definitions of milestone 5

- [x] `configure` of both validators reads `rules` strictly: an unknown switch, another value and a `rules` that is no object, each also as `null`, are refused with fixed texts; `aliasNames`, `pathCase`, `methodOverride`, `undeclaredFields` and `wsdlRequests` at the top are gone
- [x] `oas.Options` and `wsdl.Options` with one field for each switch, whose zero value is its default; `RejectWSDLRequests` in place of `AllowWSDLRequests`
- [x] OpenAPI: `rules.alias`, `rules.pathCase`, `rules.methodOverride` and `rules.undeclaredField` in place of the old options; `path: pathCase` on the `404`; the rule `undeclaredField` for the switch, `undeclared` for a body that the operation does not declare
- [x] OpenAPI: `rules.nameCase` through the context of `ValidateFirstWithin`, the seventh change of `third_party/jsonschema` with its entry and test in `third_party/README.md`; `contentCase` of content parameters
- [x] OpenAPI: `rules.repeated` checks a repeated parameter once for each of its values, and a form or multipart body once for each value of the name sent most often, on one work bound, where each check after the first counts again the reading of the body or the names of the query, the cookies and the keys; a spelling next to the declared name breaks `alias`, and under `rules.alias: allow` still `repeated`
- [x] OpenAPI: `rules.charset` and `rules.charsetMissing` on JSON, form, multipart and text bodies, fields, parts and `_charset_`; `header Content-Type: charset` and `header Content-Type: charsetMissing` on the `415`
- [x] WSDL: `rules.wsdlRequests` with `path: wsdlRequests` on its `405`; `rules.targetAction` for the target as a carrier and for a request for the WSDL, with `path: targetAction`, also for an empty `Body` whose target names an operation with body parts; under `allow` the target still chooses among the candidates and never refuses; `rules.charsetMissing`, `rules.encryptedHeader` and `rules.schemaLocation`, each with its own rule
- [x] Tables in `testdata/oas/` and `internal/wsdl/testdata/` with the marks `[rules.<switch>: allow]` and `[rules.<switch>: reject]` and the rows of plan, Testing, Switches, in both versions (acceptance criterion 25)
- [x] The golden case of the merge in `testdata/validate/` and the case in `testdata/explain/` (acceptance criterion 26)
- [x] `TestConfigure`, the log test and the marker test of both commands with `rules`; the work and memory tests of `rules.repeated`
- [x] OpenAPI: a rule of its own for each rule of the table Without a switch: `dotSegment`, `encodedSlash` and `pathSemicolon` on the `404`; `semicolon` in the query and in a form; `encodedParameter`, `quotedPair` and `repeatedParameter` on the `415` of `Content-Type` and in the headers of a part, and `phpBoundary` on the `415`; `encodedWord`, `emptyFilename`, `mixedPart`, `nameWhiteSpace`, `apostrophe` and `transferEncoding` in the headers of a part; rows in `testdata/oas/` that pin each detail in both versions, and `TestLogRules` with a `404` and a `415` of them, and `TestQueryRule` (acceptance criterion 27)
- [x] WSDL: a rule of its own for each of its rules of the table: `restType`, `repeatedParameter`, `unknownParameter`, `actionInValue`, `boundaryCase`, `boundaryInValue`, `charsetCase`, `charsetInValue`, `repeatedAction` and `afterBody`, and `wsdlBody` and `singleWsdl` on the `405`; rows in `internal/wsdl/testdata/` in both versions, `TestTablesCoverTheFixedRules`, and `TestLogRules` with a `405` and a `415` of them (acceptance criterion 27)
- [x] OpenAPI: the debug steps of the media type and the base path through `Request.Step`, and `TestSteps` and `TestCheckSteps` (Logs and metrics)
- [x] WSDL: the debug steps of the media type and the elements from Cost, and `TestSteps` and `TestCostSteps` (Logs and metrics)

## Pipeline and catalog

- [x] `third_party/kin-openapi`: a copy of the packages of `kin-openapi` v0.154.0 in use, without the generators, under its own `go.mod` with a `replace`; `ReadFromHTTP` gone, both default readers refusing every URI, and `path_item.go` with the method names of `internal/httpmethod`, so that `gwr` links no function that opens a socket; its entry in `third_party/README.md`; the router's variables match whole escapes, with `TestCheckPathEscapes` and `FuzzPathEscapes` (the own router replaces this change, see R1 and S4)
- [x] `internal/oasload`: the load of `internal/oas`, which builds the router but checks no request, and which `gwr` links (decided, Andreas, 2026-12-30); it refuses what the router reads otherwise than the library or cannot build, such as a template variable with a `:` or without a name, and a path or a server path that no request reaches, such as `/a%2Fb`; `TestLoadRoutes` and `FuzzLoadRoutes` show that every document the load accepts also routes
- [x] The import guard lets `internal/value` of the XSD library import `unsafe` for `unsafe.Sizeof` alone, which it checks; its header names the loaders that `gwr` links, and the plan of spec 001 says so in CI
- [x] `API_DOCUMENT_INVALID` (spec 008), `DOCUMENT_UNSUPPORTED` and `DOCUMENT_UNCHECKED` in `gwr validate`, with lines and hints, also for form, multipart and text bodies: for each value of a property with `x-from: api.openapi` or `x-from: api.wsdl`, also one that an entry sets, loaded once from the files of the bundle
- [x] `DOCUMENT_VERSION` (spec 009) in `gwr validate`, for every document that an API names
- [x] `xs:redefine` counts as a reference (spec 001), so its file reaches the bundle
- [x] `gwr render` stops at a document with an error: a finding of a load in a route chain of an API that it renders, and `DOCUMENT_VERSION` in a group that it can contain
- [x] Golden cases of the four codes in `testdata/validate/`, the test of acceptance criterion 15, and `site/data/findings/codes.yaml` written again by `make site-data`
- [x] The notices of `gwr` name `kin-openapi`, the XSD library and the W3C schemas of `internal/wsdl`, and `TestNoticesOf` has a row for `./cmd/gwr-oas-validation` (agreed with the spec 015 session); `test/release/image_test.go` builds and runs the image of `gwr-oas-validation`
- [x] Images for both validators, built by the scripts of spec 015, Images: first the candidates, under the tags `validators/<name>/v1.0.0-rc.1`, e.g. `validators/gwr-oas-validation/v1.0.0-rc.1`, each pushed on its own once the owner agrees; `v1.0.0` comes with the first release (spec 015, Candidates)
- [x] Definitions `gwr-oas-validation/1.0.0.yaml` and `gwr-wsdl-validation/1.0.0.yaml`, which name the newest candidate image with its digest
- [x] Both definitions follow spec 014, The catalog: the image begins with the release prefix, every property has a `description`, and `gwr validate --platform catalog/policy-definitions/` reports no finding, also no warning
- [x] Release order of spec 014, The first release: the images are published under their tags first, then a pull request writes their digests into the catalog

## The order of the paths and the work of a lookup

- [x] `internal/oasload/router.go`: the tree of the paths with fixed text, complex segments and lone variables; `Lookup` with the order of the segments, `before` for ties and the search for rivals of Spring, Jakarta REST and find-my-way, empty values included; `Rank` among the routes with the method, with the reading of ASP.NET Core; `Bind` with the greedy, the lazy and ASP.NET Core's reading, without regard to case; the meter of 1,048,576 units
- [x] `internal/oasload/find.go`: `Find` with the lookups of `find`, moved from `internal/oas`: dot segments, the path as sent, the folded path, ASP.NET Core, the values and the path cut at each `;`, with a verdict for each refusal
- [x] `internal/oasload/routeorder.go`: the classes of base paths, the routes that meet across base paths, the request of each operation with a fresh unit, reached under one of its base paths, the check under one base path, the messages, and the bound of 4,000,000 steps; `adjacentVariables` in `routePaths`
- [x] `internal/oasload/rewrite.go`: an empty segment in `unreachable`, the messages of the colon and of `{}`, the reasons of `braceRun` and `falseScheme`; no `escapeRoutes`
- [x] `internal/oasload/load.go`: `routeOrder` after `routePaths`, and the memory of the routers in `Bytes()`
- [x] `internal/oas`: `find` wraps `oasload.Find`; `pathOrder`, `complexSegment` and `routing`; the checker holds the two routers of `oasload`; `prepare` checks each other reading of the values
- [x] `third_party/kin-openapi` without `routers/gorillamux` and without the third change; `third_party/README.md`; `go.mod` without `gorilla/mux`
- [x] Tests of the router, the load and the check (plan, Testing, Router), the rows of `pathOrder` and `complexSegment` in `testdata/oas/rules/`, the golden cases `adjacent`, `order`, `same-route` and `empty-segment` of `document-unsupported`
- [x] The comparison with the router of `gorilla/mux` over the documents of the repository and of the APIs.guru directory, and the measurements of the work per request, for the pull request

## Acceptance

- [x] End-to-end tests for acceptance criteria 1 to 3, 5 to 10, 13, 14, 18 and 19
- [ ] Memory test of acceptance criterion 11, marker test of 12
- [ ] Fuzz tests in CI with a short run per pull request
- [x] The statements marked as tested: repeated end to end, or named as an exception at the head of `spec.md`
- [x] The messages of both loaders name what a reference above the files of the bundle can mean, not the directory of the document
- [x] Both validators read `Content-Encoding` as a list, on one line or on several
- [ ] Set status in `spec.md` to "implemented"

## Documentation

- [x] Its pages on the documentation site (spec 012): `gwr-oas-validation` and `gwr-wsdl-validation`, each with its options, the switches of `rules`, an example and the error codes, and the page of `gwr-wsdl-validation` states that a name by which Axis2 takes the operation from the path, and which the document does not hold, passes, and that a route cannot stop it; Validate requests against OpenAPI or WSDL
- [ ] Its page Build a policy as a service (spec 012), once a service can use the helpers of `internal/extproc` outside the repository

## Later, when a client needs it

- [ ] A switch for a rule of the table Without a switch, named like its detail, as a minor version of the definition (spec 014, Versions of a definition)
- [ ] A switch for operations that no request reaches: the document loads with a warning that names them, and no request for them passes unchecked. `gwr validate` then needs the rules of a binding (decided, Andreas, 2026-12-30)
