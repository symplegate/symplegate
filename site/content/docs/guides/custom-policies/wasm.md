---
title: "Build a Wasm policy"
description: "Small, fast logic on headers, inside Envoy, in a repository of your own."
weight: 3
---

Build a policy as a Wasm module in Go, in a repository of your own, and test the file that Envoy loads. Here you build `country-allow-list`. It lets a request pass only if its header `x-country` names a country on its list. Any other caller gets `403` with the code `country_not_allowed`. With `reject: false`, the policy only logs such callers.

## What you need

- Go 1.26 or newer.
- The SDK of Symplegate, the Go module `github.com/symplegate/symplegate/sdk`. [SDK](/reference/sdk/) says how to fetch it.
- A policy that decides by headers. A policy that reads bodies is a service, see [Choose how to build a policy](/docs/guides/custom-policies/choose/).

## Steps

{{% steps %}}

### Create the module

Give the policy a Go module of its own, with a path of your own. The module of `country-allow-list` requires the SDK by a published version:

{{< example "policies/country-allow-list/go.mod" >}}

- Create the module with `go mod init`, and add the SDK with `go get` and a version that [SDK](/reference/sdk/) names.
- Once you tidy the module, `go.mod` also lists the libraries of the SDK's Wasm packages, as indirect lines: the proxy-wasm SDK, the WebAssembly runtime wazero for the test, and `golang.org/x/sys`.

### Write the policy

{{< example "policies/country-allow-list/main.go" >}}

- `wasmpolicy.Register` in an `init` function makes the module a policy. `main` stays empty, because Envoy calls the module and never runs it as a program.
- Envoy calls `configure` for every [instance](/docs/overview/terms/#instance), with the document of that instance. An error refuses the document. The instance does not start, and Envoy keeps the routes of the group that it has. The error goes into the log, so it names no value.
- `Request` handles the requests, `Response` the responses. An instance that acts in a direction without a handler does not start.
- `Headers` returns every value of a header, `Header` only the first. A client can send a header twice, and the backend gets both values. So the policy decides by `Headers`, and passes a request only with exactly one value.
- The handler returns a verdict: `policylog.Pass`, `policylog.Reject`, `policylog.Report` or `policylog.Fail`. The package `wasmpolicy` writes the log line and sends the answer. A rejection needs a status from 400 to 599 and a code such as `country_not_allowed`. [Answers](/reference/custom-policy-contract/#answers) lists what the gateway accepts.
- The reason names the rule, never the country. [Log from a policy](/docs/guides/custom-policies/logging/) says why.
- Start no goroutine, and never call `os.Exit` or `log.Fatal`. The package cannot catch a panic in another goroutine. After `os.Exit`, the request goes on unchecked.
- The policy trusts the header `x-country`. A proxy in front of the gateway sets it and removes what the caller sent.

This is the document that `country-allow-list` gets on the API `invoices` of the examples, indented. `config` holds the settings of the route, merged from every level, with the defaults of the `configSchema` filled in. So `reject` is there, although the API does not set it:

{{< example "external-policies/documents/country-allow-list.json" >}}

[The document](/reference/custom-policy-contract/#the-document) lists every field. A policy ignores fields that it does not know, because spg can be newer than the policy.

The package `wasmpolicy` covers decisions by the headers of a request or a response, the removal of a header and the identity of the client. It does not add or change a header, read a body or call another service. For that, see [Build a policy without the SDK](/docs/guides/custom-policies/without-sdk/).

### Build the module

{{< example "policies/country-allow-list/build.sh" >}}

- `GOOS=wasip1` and `GOARCH=wasm` build for WebAssembly. `-buildmode=c-shared` builds a library that Envoy can call.
- `-trimpath` leaves the paths of your machine out of the file. Two clones of one commit then give the same file, so a platform team can build it again and compare.
- The script writes `policy.wasm` next to the code.

### Test the module

The tests run the log test that every custom policy has to pass, first against the Go code, then against the built file:

{{< example "policies/country-allow-list/main_test.go" >}}

- Each case is a request and the verdict that the policy must give. `Want` counts for the result, the code and the status, not for `message` and `data`.
- `results` lists every result that the policy can give. The test fails if no case has one of them.
- The test puts `logtest.Marker` into every part of the request that the policy does not read. A case puts it into the values that the policy reads, as `another country` does. The test fails if the log holds the marker.
- `policytest.Check` runs the Go code in an emulator of Envoy. It refuses a case with a body, because a Wasm policy reads none.
- `policytest.CheckWasm` runs the same cases against `policy.wasm`, in wazero. It is the one test of the file without an Envoy. If the file cannot be a policy, such as one built without `-buildmode=c-shared`, the test names the command that builds one.
- `policytest.Start` loads one instance with a document, and `Started` says whether the policy took it. Here a setting of the wrong type must keep the policy from starting.

Run `build.sh` first, then `test.sh`, both in the directory of the module:

{{< example "policies/country-allow-list/test.sh" >}}

`CheckWasm` reads the file that `build.sh` wrote. Keep the file inside the module. go test does not notice that a file outside has changed, and repeats its old result.

{{% /steps %}}

## Check that it works

`test.sh` ends without an error, and go test reports `ok` for the module. [Log from a policy](/docs/guides/custom-policies/logging/#run-the-log-test) says what the log test has checked.

On a gateway, a caller from a country off the list gets `403` in the [form of the gateway's errors](/reference/error-responses/). A trial of the examples ran the module in Envoy, with the document above. This is the answer to a caller from `FR`:

{{< example "external-policies/trial/answers/another-country.http" >}}

## Related pages

{{< next-steps "docs/guides/custom-policies/publish-wasm" "docs/guides/custom-policies/logging" "docs/guides/custom-policies/policy-definition" "reference/sdk" "reference/custom-policy-contract" >}}
