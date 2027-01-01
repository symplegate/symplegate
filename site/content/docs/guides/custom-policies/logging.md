---
title: "Log from a policy"
description: "The lines every policy must write, and the test that checks them."
weight: 8
---

Make your policy write the lines that every [custom policy](/docs/overview/terms/#custom-policy) must write, and prove it with the log test. For each message that it handles, a policy writes one line. The line names the policy and the request, and says what the policy decided and why, or what went wrong. A policy without these lines is not finished.

## What you need

- A policy on the SDK, such as `country-allow-list` from [Build a Wasm policy](/docs/guides/custom-policies/wasm/), or a service from [Build a policy as a service](/docs/guides/custom-policies/local-service/).
- Or a policy without the SDK, such as `request-tag` from [Build a policy without the SDK](/docs/guides/custom-policies/without-sdk/).

## Steps

{{% steps %}}

### Return the result and the reason

A policy on the SDK writes no line itself. Its handler returns a verdict, and the package `wasmpolicy` or `extproc` writes the line. The package adds the names of the gateway, the API, the route and the policy, the IDs of the request, the client and the time that the policy took. A trial ran the examples in Envoy. This is the line of `country-allow-list` for its first request, with the time, the IDs and the duration replaced by fixed values:

{{< example "external-policies/trial/lines/country-allow-list.json" >}}

The verdict sets the field `result`:

| Verdict | `result` |
| --- | --- |
| `policylog.Pass` | `passed` |
| `policylog.Reject` | `rejected` |
| `policylog.Report` | `reported` |
| a `policylog.Verdict` with the result `policylog.Unchecked` | `unchecked` |
| `policylog.Fail` | `failed` |

[Results](/reference/log-formats/#results) gives the level of the line for each result.

- `message` says which rule decided. "Rejected" alone is not enough. `country-allow-list` gives one of two reasons: `the country is not on the list` or `the request does not name one country`.
- Every line but `passed` needs a `message`.
- `data` holds more about the reason. Each policy has fields of its own. Describe them for the teams that use your policy.

These lines need no capability, and no binding can forbid them.

### Name rules, not values

No line holds a value of the request: no value of a header, the query or the body, no secret and no hash. Name the rule and the place. `country-allow-list` says that the country is not on the list, not which country it is. This holds at every level, for `message` and `data`, for the steps and for the error of `configure`.

The log test checks this with `logtest.Marker`. It puts the marker into every part of the request that the policy does not read, such as the path, the host and the cookies. Put it into the values that your policy reads, as the case `another country` of `country-allow-list` does. If the log holds the marker, the test fails and shows the log.

### Log the steps at debug

`Message.Step` of `wasmpolicy` and `Request.Step` of `extproc` write a line with the event `policy_step` at the level `debug`. Use them for a step on the way to the verdict, such as a header that the policy has read. Give the step a text and data that name counts and places, such as the number of values of a header, not the values. At `info`, the default, a policy writes no steps.

### Refuse a document that you cannot use

When an instance reads its document, the package writes `config_loaded` at the level `debug`. If `configure` returns an error, it writes `config_failed` at the level `error`, with the error in `message`.

- A Wasm instance then does not start. Envoy refuses the new routes of the group and keeps the previous ones, and the agent reports [`AGENT_ENVOY_REJECTED`](/reference/agent/#envoy).
- A service fails every request of the instance instead, and `onFailure` of the definition decides.
- Refuse only a document that the policy cannot use. A policy has to start with every document that its `configSchema` allows.
- The error stands in the line, so it names no value. `country-allow-list` returns `a setting has another type than in the definition`. Its test `TestSettings` checks that such a document keeps it from starting.

### Leave crashes to the package

If a handler panics, the package catches the panic. It writes a line `failed` that names the type of the error, such as `internal error: runtime.boundsError`, never its text. A Wasm policy then answers `503` with the code `policy_unavailable`. For a service, `onFailure` decides. A panic in `configure` gives `config_failed` in the same form.

The package `wasmpolicy` cannot catch a lack of memory, a stack overflow, a deadlock or a panic in another goroutine. The policy then writes no line of its own, only the text of Go, and Envoy writes [`policy_failed`](/reference/log-formats/#when-a-policy-cannot-run) instead. So a Wasm policy starts no goroutine.

### Run the log test

`policytest.Check` and `policytest.CheckWasm` run the log test for a Wasm policy, as in [Build a Wasm policy](/docs/guides/custom-policies/wasm/#test-the-module). The package `proctest` runs it for a service. The test sends each case at the levels `error`, `warning`, `info` and `debug`, and checks:

- that a case exists for each result that you list;
- the answer to the client, with its status and code;
- that the log holds no marker;
- that no line has a field or an event that the format does not know, and that no line of the instance lies below its level;
- that each line about the request has every fixed field, with the names and IDs of the request;
- that a step comes only at `debug`;
- one line for the message if the level writes its result, and none if not, with the result, the level, the code, the status and `durationMs`;
- that every line but `passed` has a `message`.

The test names the policy `tested`, and gives each request fixed IDs. For a Wasm policy, go test with `-v` shows the lines that the policy wrote in each case.

spg cannot see whether a policy logs. A platform team therefore asks for a passing log test when it reviews your policy.

### Show the lines of a policy without the SDK

A policy without the SDK writes its lines itself. `request-tag` is a local service that imports nothing of Symplegate. Its file `log.go` builds each line with every fixed field:

{{< example "policies/request-tag/log.go" >}}

- It takes the names from the `context` of the document, and the route, the IDs and the client from the attributes that Envoy sends with each call.
- It copies the header `x-correlation-id` and the trace ID of `traceparent` only in the forms that [Lines of policies](/reference/log-formats/#lines-of-policies) gives. Any other value could be one that does not belong in a log.
- It leaves out a line below the level of the instance.
- Its file `main.go` writes the lines to standard output from a goroutine of its own, so that a slow output never holds a request. A line that finds no room is dropped and counted in the metric `spg_proc_log_dropped_total`.

Its own test checks the lines of its cases and searches them for a marker. It does not run the log test of the SDK, so a platform team sees its lines from a run instead. This is the line of `request-tag` for the first request of the trial. The trial checks that all five example policies wrote a line for this request, with the same request ID:

{{< example "external-policies/trial/lines/request-tag.json" >}}

Give platform teams such lines from a run, together with the definition.

### Follow the log level

The platform team sets the log level of each policy in the `Gateway`, `info` by default. The document hands it to the instance as `context.logLevel`. A policy writes no line below this level. On the SDK, the packages leave such lines out. To see the steps of your policy on a gateway, ask the platform team for `debug` for its definition. [Log level](/reference/log-formats/#log-level) shows the settings and the lines of each level.

{{% /steps %}}

## Check that it works

The log test passes at every level, with a case for each result. On the gateway, the lines of a Wasm policy stand in the log of the container `envoy`, behind a prefix of Envoy. [Lines of a Wasm module](/reference/log-formats/#lines-of-a-wasm-module) shows how to take the JSON from it. The lines of a service stand in the standard output of its container. [Read the logs](/docs/guides/operations/logs/) shows how to find the lines of one request by its ID.

## Related pages

{{< next-steps "reference/log-formats" "docs/guides/operations/logs" "docs/guides/custom-policies/wasm" "reference/custom-policy-contract" >}}
