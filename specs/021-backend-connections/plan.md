# 021 Plan

How the cluster test, the guide and the adapter `spg.upstream` are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Two milestones

1. **The cluster test and the guide.** Nothing in `spg` changes. The test proves in Kubernetes what the spec tested with stand-ins, and the guide tells a backend team what to do.
2. **The adapter.** It starts when its phase is decided (spec, open question 1).

## Layout

```text
test/e2e/workload/helper/main.go     # the backend learns how to end: close, exit, linger, answer 404
test/e2e/workload/backend_test.go    # new: criteria 1 and 10
site/content/docs/guides/api-teams/remove-backend-instances.md
schemas/adapters/spg.upstream.json   # new: the schema of the adapter
internal/schema/adapter.go           # the adapter and its direction
internal/render/adapter.go           # the name of the adapter
internal/render/upstream_options.go  # new: the fields of the cluster, from the chains of an API
internal/render/clusters.go          # the API's cluster takes the options
internal/validate/rendering.go       # the added rule of RENDER_CONFLICT
internal/sitedata/policies.go        # the adapter in the reference of the site
testdata/render/upstream-options/    # the golden case of the spec's example
testdata/validate/render-conflict-upstream-*/
test/e2e/render/                     # criterion 9, with Envoy
```

## Milestone 1: the cluster test

- **The backend of the helper** gets an argument for how it ends after SIGTERM: `close` (the `Shutdown` of Go's server), `exit`, `linger=<duration>` (serve on, then exit) and `gone=<duration>` (answer `404`, then exit). Today it has one way, which is `exit`.
- **The client of the helper** has `watch`, which sends requests with keep-alive for a time and counts the answers by status. The test needs the same over several connections at once, and the time of the first and the last answer per status.
- **The test** installs the gateway as the other cluster tests do, starts a Deployment of three backends behind a Service, lets the client run, scales to one and reads the counts. It runs once per way of ending, and once more against a headless Service with a `preStop` sleep.
- **What it asserts** are the statements of criterion 1, with margins: "no request fails" is exact; "about 15 seconds" is 12 to 20.
- **`preStop` needs a sleep.** The image of the helper holds one command, so the hook cannot call `sleep` from a shell. Kubernetes has a `sleep` action for the hook (documented, [Container Lifecycle Hooks](https://kubernetes.io/docs/concepts/containers/container-lifecycle-hooks/)).
- **kind uses kube-proxy with iptables or nftables.** The test proves the behaviour for that data plane. The guide says so and tells the reader how to test their own cluster (spec, What a backend does, rule 4).

## Milestone 1: the guide

The page follows the form of a guide in spec 012. Its steps are the rules of What a backend does. It shows one server per common stack only where the graceful shutdown is not the default; the list is short and is checked against the documentation of each server when the page is written. Spec 012 gets the row of the page in the same change, and `test/site` its count of pages.

## Milestone 2: the adapter

- **The schema** `spg.upstream.json` has the form of `spg.route.json`: draft 2020-12, `additionalProperties: false`, `minProperties: 1` at the root and in `connection`. `maxAge` has the pattern of a duration without `ms`.
- **Reading the chains.** `upstream_options.go` gets the resolved chains of an API. For each chain it collects the instances of the adapter and their values per field. Two instances with the same field in one chain are a clash, as `route_options.go` finds them for a route. Then it compares the values of every declared route with those of the default route.
- **One place for the value.** The function returns the options of the cluster and the clashes. `clusters.go` calls it where it builds `upstream---<group>---<api>`; `internal/validate/rendering.go` turns the clashes into findings, with the two places that the spec states.
- **The cluster.** `typed_extension_protocol_options` is set only if an option is. `groupCluster` builds the same message for the cluster of a group today, with HTTP/1.1 stated in the same way.
- **Spec 020.** When fragments arrive, the age and the fields of outlier detection are entries of its table of protected fields. The test over that table covers them.

## Tests

- **Golden case** `testdata/render/upstream-options`: the definition, the binding and the group of the spec, one API without the policy, one environment with a `GroupOverride` (criteria 3, 4 and 7).
- **One case per form of the conflict** under `testdata/validate/`: two instances in a chain, an entry of a route, a `drop` of a route, a route that alone has the policy (criterion 6).
- **Values** (criterion 5) join the table tests of the adapter schemas.
- **`spg explain`** (criterion 8) joins its golden cases.
- **With Envoy** (`make e2e`): criterion 9, in the way the spec's test stand did it, with two servers behind one address.
- **`make envoy-validate`** reads the golden case (criterion 11).
