---
title: "SDK"
description: "The packages that help a policy keep the contract, and their versions."
weight: 7
---

The SDK of Symplegate is a Go module with helpers for the authors of custom policies. Its path is `github.com/symplegate/symplegate/sdk`. Its packages keep much of the [custom policy contract](/reference/custom-policy-contract/) for a policy in Go, and its log test checks the lines that a policy writes. The helpers are optional. Nothing in the gateway knows them, and a policy can keep the contract without them, in any language. [Build a policy without the SDK](/docs/guides/custom-policies/without-sdk/) shows how.

## Packages

Each path below starts with the path of the module, such as `github.com/symplegate/symplegate/sdk/wasmpolicy`.

| Package | Takes off the author |
| --- | --- |
| `policylog` | The document as Go types, and the verdicts about a message. |
| `policylog/logtest` | The log test: every case at all four log levels, complete lines, and no content of a message in any line. |
| `wasmpolicy` | The frame of a Wasm policy: the directions, one line per message, the rejection, the IDs of the request and the catch for crashes. |
| `wasmpolicy/policytest` | The log test of a Wasm policy, against its Go code and against the built file. |
| `extproc` | The whole service: socket or address, protocol, time limit, memory budgets, data files, log lines, metrics, endpoints, `--probe` and the stop. |
| `extproc/proctest` | The log test of a service, and single requests as the gateway sends them. |

The standard policies that run as a Wasm module or a service use the same packages.

### policylog

- `Document` holds the `Context`, the `Config` as raw JSON, and the `Contracts`.
- `Pass`, `Reject`, `Report` and `Fail` return a `Verdict`. A verdict for a message that passes unchecked has the result `Unchecked` and no function of its own.
- A rejection needs a status from 400 to 599 and a code of the form `[a-z][a-z0-9_]{0,63}`. Any other rejection is a failure, and the client gets `503`.
- The package needs only the standard library of Go, so it builds into a Wasm module too.

### policylog/logtest

- A `Case` is a message and the verdict that the policy must give.
- The test runs every case at each of the four log levels. It checks the answer, the number of lines, their level, their fields and their reason. The sender puts `Marker` into every part of the request that the policy does not read, and a line that holds it fails the test.
- It wants a case for each result that the policy can give.
- The packages `policytest` and `proctest` run it for the two frames.

### wasmpolicy

- `Register` makes the module a policy. Call it once, from an `init` function. The function `main` stays empty, because Envoy calls the module and never runs it as a program.
- The frame calls your `Configure` with the document of each instance. It returns a `Policy` with a `Handler` for `Request`, `Response` or both. An error refuses the document.
- A handler decides by the headers of the message, with `Header` and `Headers`. It can remove a header with `RemoveHeader`, and write a step at `debug` with `Step`.
- A policy with `Identifies: true` states the client and its plan with `Identify`.
- The frame acts only in the directions of the document, writes the line of each message, answers a rejection, keeps the IDs of the request for the response, and catches a panic in `Configure` and in a handler.
- Build the module with `-buildmode=c-shared`, for the system `wasip1` and the architecture `wasm`.

### wasmpolicy/policytest

- `Check` runs the log test against the Go code of the policy, in the emulator of the proxy-wasm SDK.
- `CheckWasm` runs it against the built file, in the WebAssembly runtime wazero. All cases run in one VM, as in each worker of Envoy. For a file that does not start as a policy, the error names the command that builds one. It is the one check of the file without an Envoy.
- Build the file before the test, and keep it inside the module. Go does not notice that a file outside has changed, and repeats its old result.
- `Start` and `StartWasm` load one instance with a document. `Host.Started` says whether the policy took the document, and `Host.Lines` returns what it logged.

### extproc

- `Main` runs a service as the pod starts it. It reads the variables below, sets the soft memory limit of Go to 90 % of `SPG_PROC_MEMORY_LIMIT` and serves until `SIGTERM`. It returns the exit code.
- With the argument `--probe`, `Main` starts no service. It asks the service in the same container for `/ready`, and ends with 0 if it is ready, otherwise with 1. Any other argument ends it with 2.
- Your `Configure` turns a document into an `Instance`. `Cost` says how many bytes its check of a request will hold, and `Check` decides about the complete request: headers and body. `Report` says whether a violation is only logged.
- A policy that reads data files, such as an OpenAPI document, passes a `Loader`. Such a policy runs only in the pod, because only the pod has the files.
- The package holds at most a quarter of the memory limit for bodies, and a quarter for the checks.

| Variable | Meaning |
| --- | --- |
| `SPG_PROC_SERVICE` | The name of the service, the `service` of its definition. |
| `SPG_PROC_MEMORY_LIMIT` | The memory limit of the container, in bytes. |
| `SPG_PROC_LISTEN` | The address of `/ready`, `/healthz` and `/metrics`, such as `:8091`. |
| `SPG_PROC_ADDRESS` | Only outside the pods: the address on which the service listens for the gateway, such as `:8443`. The service then opens no socket. |
| `SPG_PROC_TLS_CERT`, `SPG_PROC_TLS_KEY` | Only outside the pods: PEM files with the certificate and its key. With them the service speaks TLS, without them plain HTTP/2. |
| `SPG_PROC_TLS_CLIENT_CA` | Only outside the pods: a PEM file of CA certificates. With it, only a caller with a certificate of one of them gets in. |

The pod sets the first three. Outside the pods, the deployment of the service sets them too, with the others that it needs. [Custom policy contract](/reference/custom-policy-contract/#the-pod) says what else the pod gives.

- **Half a configuration does not start.** The service stops with a message on standard error if a variable is set but empty, if only one of certificate and key is set, if a client CA has no certificate, or if a TLS variable has no `SPG_PROC_ADDRESS`. It stops as well for a key that does not fit the certificate, a certificate that has ended, and a file with a damaged block. The message names the variable or the file.
- **A misspelt variable is not refused.** The line [`started`](/reference/log-formats/#events) says in `data` how the service listens: `address`, `tls` and `clientCertificates`.
- **New certificates need no restart.** The service reads the files again every minute, and a new connection gets what they hold then. It writes `certificates_loaded` or `certificates_failed`.
- **A refused caller leaves a line.** Once a minute the service writes `handshake_failed` if a TLS handshake has failed since the last look.
- **Connections.** The service accepts a ping every 5 seconds and gives a new connection 3 seconds to begin. On an address, it tells the gateway after about 5 minutes to open a new connection, and closes the old one once its calls have ended.
- **Stop.** On `SIGTERM` the service takes no new call, waits at most 9 seconds for the running ones, writes `stopped` and ends within 10 seconds.
- **The package does not judge who calls.** Without a client CA, everyone who reaches the address can call the service and fill its memory for bodies.

### extproc/proctest

- `Check` runs the log test of a service. It calls the service as Envoy does: the headers, the body in pieces, and its end as an empty piece of its own.
- `Do` sends one request in the same way and returns the whole answer and the lines, for tests that the log test cannot express.

## What the helpers do not cover

| Package | Covers | Does not cover |
| --- | --- | --- |
| `wasmpolicy` | decisions by the headers of a request or a response, removing a header, the identity of the client | adding or changing a header, bodies, calls to other services |
| `extproc` | checks of a complete request, headers and body, with pass, reject and report | responses, changed headers or bodies |

A policy outside these limits keeps the contract by its own code. `policylog` still gives it the types of the document. It writes its log lines itself, because the writer of the lines is internal to the SDK.

## Versions

| What | Rule |
| --- | --- |
| Tag | Each version has a tag `sdk/v<version>` in the repository of Symplegate, such as `sdk/v0.1.0-rc.1`. Go names the version without the directory: `v0.1.0-rc.1`. |
| Own version | The SDK does not share the version of spg. |
| Patch version | It changes no exported name. |
| Minor version | Before `v1.0.0`, it may change an exported name. The message of the tag names each name that has changed. |
| One version for all packages | A change that breaks `extproc` gives the author of a Wasm policy a new minor version too. |
| Types of other modules | `wasmpolicy` and `policytest` show types of the proxy-wasm SDK, which has no tagged versions. `extproc` shows types of go-control-plane, which follow Envoy. The promise of `v0` leaves these types out. |
| Go | `sdk/go.mod` names `go 1.26.0`, so your module needs Go 1.26.0 or newer. |

A published version never changes. From spg 0.1.0 on, the contract only grows: a release of spg adds to it, and removes or renames nothing. Its release notes name each change to the contract under a heading of its own. A policy ignores the fields of the document that it does not know.

## Require the module

Your module requires the SDK by a version, and needs no `replace`. `go get` fetches it, with the path of the module, `@` and a version, such as the one in the files below. Once your code imports a package of the SDK, `go mod tidy` adds the libraries of that package as indirect requirements. The example policies of Symplegate require it so:

{{< tabs >}}
{{< tab name="Wasm module" >}}{{< example "policies/country-allow-list/go.mod" >}}{{< /tab >}}
{{< tab name="Service" >}}{{< example "policies/json-depth-limit/go.mod" >}}{{< /tab >}}
{{< /tabs >}}

- Go loads only the modules that a build needs. So the `go.sum` of a Wasm policy names no module of gRPC, and that of a service no module of the proxy-wasm SDK.
- The module graph still holds the libraries of the other way. The SDK therefore sets the lowest version of each that your module can choose. Go downloads and links none of them.

The repository of Symplegate is private, so Go fetches the module only with a login to GitHub that can read the repository, and only if the variable `GOPRIVATE` names `github.com/symplegate/symplegate`.

## Related pages

{{< next-steps "reference/custom-policy-contract" "docs/guides/custom-policies/wasm" "docs/guides/custom-policies/local-service" "docs/guides/custom-policies/without-sdk" "docs/guides/custom-policies/logging" >}}
