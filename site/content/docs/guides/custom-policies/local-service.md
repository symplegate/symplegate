---
title: "Build a policy as a service"
description: "Read bodies or use large libraries, in a process of its own."
weight: 5
---

Build a policy as a service, in a Go module of your own, with the package `extproc` of the SDK. Here you build `json-depth-limit`, which rejects a request whose JSON body is nested deeper than its setting `maxDepth`. At the end its log test passes, and the program is ready for its image.

## What you need

- Go 1.26 or newer.
- The SDK, the Go module `github.com/symplegate/symplegate/sdk`. [Require the module](/reference/sdk/#require-the-module) says how to fetch it.
- A policy that checks requests. The package `extproc` covers no responses, and it changes no header or body. For those, see [Build a policy without the SDK](/docs/guides/custom-policies/without-sdk/).

## Steps

{{% steps %}}

### Create the module

Create a Go module in a repository of your own, and require the SDK by its version:

{{< example "policies/json-depth-limit/go.mod" >}}

- The path of the module is yours, and it needs no `replace`.
- The SDK serves every way of running a policy, but Go fetches only what a service needs. The indirect lines are the libraries of a service, such as gRPC. None of them is a module of the proxy-wasm SDK.

### Write the policy

{{< example "policies/json-depth-limit/main.go" >}}

- `extproc.Main` runs the whole service. It reads the variables of the pod, opens the socket, speaks the protocol of the gateway, collects the body, keeps the time limit and the memory budgets, writes the log lines, serves the endpoints and stops on `SIGTERM`. It returns the exit code.
- `configure` reads the settings of one API or route from the document of its instance, once per document. It returns an `Instance`, or an error. After an error, every request of the instance fails. The text of the error goes into the log, so it holds no value of the document.
- `Check` gets the complete request: method, path, headers and body. An empty `Outcome` lets the request pass. Otherwise the first violation decides the answer, with its status and code. Its context ends when the time limit has passed.
- `Cost` returns the bytes that `Check` holds besides the body. The library reserves them before `Check` runs.
- `Report` returns `true` for a policy that only logs a violation and lets the request pass.
- The last argument of `extproc.Main` loads data files. `json-depth-limit` reads none, so it passes `nil`.

`In`, `At` and `Rule` of a violation form the `detail` of the answer, here `body: maxDepth`. Never put a value of the request into them. A compressed body hides its JSON, so the policy answers `415 media_type_unsupported` for any `content-encoding` but `identity`.

### Test the log

The service writes one line for each request that it checks. The log test checks these lines:

{{< example "policies/json-depth-limit/main_test.go" >}}

- `proctest.Check` sends each case to the service as the gateway does: the headers, then the body in pieces.
- It runs every case at each of the four log levels, and checks every field of the lines.
- The test puts `logtest.Marker` into every part of the request that the policy does not read, and the cases put it into the body. No line may hold it.
- The cases must give every result that the policy can give, here `passed`, `rejected` and `failed`.

Run the tests with this script:

{{< example "policies/json-depth-limit/test.sh" >}}

[Log from a policy](/docs/guides/custom-policies/logging/) explains the lines and the cases.

### Build the program

{{< example "policies/json-depth-limit/build.sh" >}}

- The program runs on Linux and needs no C library, so the image needs nothing else.
- `-trimpath` leaves the paths of your machine out. With the same version of Go, two clones of one commit then give the same program, and a platform team can build it again and compare.
- For nodes with another processor, set `GOARCH`, such as `amd64`.

### Write the Dockerfile

{{< example "policies/json-depth-limit/Dockerfile" >}}

The image holds the program and nothing else. It runs under the rules of [the pod](/reference/custom-policy-contract/#the-pod), and the package `extproc` keeps them:

- **User and files.** The pod sets the user and the group. The file system is read-only and has no directory for temporary files. The container gets no token and no secret.
- **The socket.** The service listens on `/var/run/spg/proc/<service>.sock`, with the name from `SPG_PROC_SERVICE`. It removes a socket that an earlier container left, and gives the new one the mode 0660, so that Envoy, a user of the same group, can connect.
- **Memory.** The service keeps its work in memory, within `SPG_PROC_MEMORY_LIMIT`, the limit of its container in bytes.
- **Endpoints.** It answers `/ready`, `/healthz` and `/metrics` at the address in `SPG_PROC_LISTEN`. The pod asks `/ready` until the service has started, and then `/healthz`.
- **The stop.** On `SIGTERM` the service takes no new calls, lets running checks end, and stops within 10 seconds.
- **The health check.** `HEALTHCHECK` runs the program with `--probe`. It then starts no service, but asks the one in the same container for `/ready`. It ends with 0 if that one is ready, otherwise with 1. Docker Compose needs this check, and Kubernetes ignores it.

{{% /steps %}}

## Check that it works

`test.sh` ends without an error once every case passes.

In a gateway, the policy rejects a body that is nested too deep. With `maxDepth: 5`, a body nested six deep gets this answer:

{{< example "external-policies/trial/answers/deep-body.http" >}}

For a request that passes, the service writes this line:

{{< example "external-policies/trial/lines/json-depth-limit.json" >}}

To push the image and write its definition, see [Publish a service image](/docs/guides/custom-policies/publish-service/).

## Related pages

{{< next-steps "docs/guides/custom-policies/publish-service" "reference/sdk" "docs/guides/custom-policies/logging" "docs/guides/custom-policies/without-sdk" "reference/custom-policy-contract" >}}
