# 020 Plan

How `spg` reads, checks and merges the fragments of `envoy.raw`. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Layout

```text
internal/raw/                    # new: everything that knows a fragment
  merge.go                       # the merge of a fragment into a message
  check.go                       # names, forms, protected fields, along the descriptors of the Envoy API
  protected.go                   # the table Protected fields and the accepted arguments, as data
  types_gen.go                   # blank imports of every package of the Envoy API, generated
internal/gateway/                # raw in the merged Gateway, the references of groups and apis
internal/render/listeners.go     # publicListener, allGroups and groups, after the listener is built
internal/render/upstream.go      # the cluster fragments, after the cluster is built
internal/render/validation.go    # the check file takes the bootstrap of the workload
internal/workload/bootstrap.go   # the layer raw, the fragment bootstrap
internal/workload/pod.go         # the accepted arguments behind the own ones
internal/validate/gateways.go    # the four findings; the fragments merged into a bare resource
schemas/v1alpha1/                # envoy.raw in gateway.json and gatewayoverride.json
testdata/render/raw/, testdata/workload/raw/, testdata/validate/gateway-raw-*/
test/e2e/render/                 # the cases with Envoy
```

No new Go module. The types are those of `go-control-plane`, which `spg` has already.

## Merge

A fragment meets a message that `spg` built from Go types. Both go through the JSON form:

1. Write the message with `protojson` and the field names of the proto files.
2. Read it as a tree of maps, lists and single values.
3. Merge the fragment into the tree by the rule of the spec. `internal/merge` has that rule for overrides; the one addition is a map with another `@type`.
4. Read the tree back into a new message of the same type, and call `ValidateAll` on it.

A throwaway program did this for an HCM, a `Listener` with a listener filter in an `Any`, and a `Cluster` with `typed_extension_protocol_options` (tested on 2027-01-01 with the module versions of `main`). `ValidateAll` refused `max_request_headers_kb: 999999` with a message that names the field and the range.

- **The fragment is checked before step 3,** not by the error of step 4. `protojson` accepts `streamIdleTimeout` as well as `stream_idle_timeout` (documented), and the text of its errors differs between builds on purpose, so no finding may quote it (spec 003, Time slices and manifest).
- **The check walks the fragment along the message descriptors.** A key must be the proto name of a field. Below a field of the type `Any`, `@type` selects the descriptor from the registry of linked types. A value must fit the kind of its field: a map for a message, a list for a repeated field, a string for a duration, a name for an enum. The walk gives the path of the first fault per key, which is the place of `GATEWAY_RAW_FIELD`. The same program found `max_requests_per_conection`, `streamIdleTimeout`, an unknown field inside an `Any` and an unknown `@type` this way (tested).
- **`types_gen.go` links the whole API.** A type is known to the registry only if its package is linked, and the listener filter of the PROXY protocol, for one, is not linked today. A generator lists the packages of the module and writes one blank import each. The binary grows; measure it before the first release with this feature.
- **The message of `GATEWAY_RAW_INVALID`** is built from the field and the rule that the validation error carries, not from its text.

## Where the fragments are applied

- **Listeners and clusters:** in `internal/render`, on the finished message and before the self-check, so that the self-check, the files and the check file see the same message. The order is `allGroups`, the group, the API.
- **Bootstrap:** in `internal/workload`. The layer `raw` is written in front of the layer `spg`. The fragment `bootstrap` is merged last.
- **The check file:** `internal/render/validation.go` builds on the bootstrap of the workload in place of its own small one. It leaves out `dynamic_resources`, which the inline resources replace, and it keeps `node`, the runtime layers, the overload manager and whatever the fragment adds. `render` reads the `Gateway` and the definitions with `local` already, which is all the bootstrap needs.
- **`spg validate`** has no rendered listener. It merges each fragment into a bare resource of its kind, as `spg` writes it for a group without an API, and reports what `ValidateAll` finds. Rules that need a real resource are left to `render`.

## Findings

The four codes run with the rules marked "gateway" in spec 011, so `internal/validate/gateways.go` is their place. `GATEWAY_RAW` is one finding per gateway with the keys of `raw` that hold something, sorted.

## Tests

- **Table tests** for the merge: map into map, list replaced, single value replaced, another `@type`, an empty fragment.
- **Golden cases** `testdata/render/raw` and `testdata/workload/raw` with the `Gateway` of the spec, and one case per finding under `testdata/validate/`.
- **A test over the table Protected fields:** every entry of `protected.go` gives the finding, and every entry is a field of its message, so a name that Envoy renames fails the build of the tests.
- **With Envoy** (`make envoy-validate` and `make e2e`): the check file of the golden case, and criteria 11 to 13.

## Order

The schema and the checks come first, so that `spg validate` refuses a wrong fragment before anything merges one. The merge for listeners and clusters follows, then the bootstrap and the arguments, then the check file. The specs 001, 003 and 011 change before the code of each step (Changes needed in other specs).
