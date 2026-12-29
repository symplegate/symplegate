# 010 Tasks

Work through in order, after the tasks of spec 003 up to the `ext_proc` adapter. Tick off each task when its tests pass.

## Library for local services

- [x] `go 1.27.0` in `go.mod`, `.tool-versions` and CI
- [x] gRPC server on the Unix socket: `GWR_PROC_*` variables, removal of an old socket file, mode 0660, `/ready`, `/healthz`, `/metrics`, `SIGTERM`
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
- [ ] Media types: JSON, form, multipart, text, others; `Content-Encoding` (JSON, others and `Content-Encoding` are done; form, multipart and text wait for milestone 3b)
- [x] Violations as place and rule, without values and undeclared names
- [ ] Table of acceptance criterion 4; comparison with the own 3.0 check of `kin-openapi` (waits for milestone 3b: the table needs form and multipart bodies)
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

## Pipeline and catalog

- [ ] `API_DOCUMENT_INVALID` (spec 008), `DOCUMENT_UNSUPPORTED` and `DOCUMENT_UNCHECKED` in `gwr validate`, with lines and hints
- [ ] `DOCUMENT_VERSION` (spec 009) in `gwr validate`, for every document that an API names
- [ ] Images for both validators, release with tag `validators/<name>/v1.0.0`, e.g. `validators/gwr-oas-validation/v1.0.0`
- [ ] Definitions `gwr-oas-validation/1.0.0.yaml` and `gwr-wsdl-validation/1.0.0.yaml` with a page each: options, example, error codes; the page of `gwr-wsdl-validation` recommends that a route to an Axis2 backend names the exact path of the endpoint
- [ ] Both definitions follow spec 014, The catalog: the image begins with the release prefix, every property has a `description`, and `gwr validate --platform catalog/policy-definitions/` reports no finding, also no warning
- [ ] Release order of spec 014, The first release: the images are published under their tags first, then a pull request writes their digests into the catalog

## Acceptance

- [ ] End-to-end tests for acceptance criteria 1 to 3, 5 to 10, 13, 14, 18 and 19
- [ ] Memory test of acceptance criterion 11, marker test of 12
- [ ] Fuzz tests in CI with a short run per pull request
- [ ] Set status in `spec.md` to "implemented"

## Documentation

- [ ] Its pages on the documentation site (spec 012): `gwr-oas-validation`, `gwr-wsdl-validation`, Validate requests against OpenAPI or WSDL, Build a policy as a service
