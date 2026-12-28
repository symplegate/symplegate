# 011 Plan

How `gwr workload render` is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Packages

```text
internal/index/gateways.go # merged Gateway for one bundle and environment
internal/gateway/      # local services with their memory, defaults, quantities, versions, bundles with their groups and hosts; used by render, workload render and validate
internal/workload/
  pod.go               # the pod as own types: local services, containers, probes, volumes, security contexts
  bootstrap.go         # Envoy bootstrap from go-control-plane types, overload manager, arguments
  agentconfig.go       # fills the configuration type of the agent
  names.go             # short names, quantities, escaping of "$", size of a variable
  format.go            # the four output formats
internal/validate/workload.go # which findings count, WORKLOAD_SECRET_STORE and WORKLOAD_ENV_SIZE, the overrides for the summary
cmd/gwr/workload.go    # cobra command "workload" with the subcommand "render", -o
cmd/gwr/gateway.go     # cobra command "gateway" with the subcommand "list"
schemas/               # v1alpha1/gateway.json, v1alpha1/gatewayoverride.json (named as in spec 001)
testdata/workload/     # one directory per golden case
test/e2e/workload/     # tests with a cluster
```

Reused:

- `internal/merge` (spec 001) for `Gateway` and `GatewayOverride`, with a switch that allows keys the base does not have and lists of another length.
- `internal/agent/config` (spec 004) for `GWR_AGENT_CONFIG`. Command and agent share one Go type, so a renamed field breaks the build and not the gateway. The package must not import anything else of the agent, or `gwr` would link its Vault and registry clients. Times have a `MarshalText`, and every field that may be left out has `omitzero`, because the agent refuses `null`. The workload reads what it wrote with `config.Read`, as the agent does, and stops with an internal error if the agent would refuse it.
- `internal/imageref` for names of images and repositories and for the sources that cover them.
- `internal/canonical` (spec 003) for canonical YAML.
- Reading images: tag and version come from one function that `render` uses for `RENDER_ENVOY_VERSION` and `BUNDLE_AGENT_VERSION` as well.

`internal/gateway` is a package of its own, so that `validate`, `render` and `workload render` import it without the pod or the types of Envoy.

## Own types instead of `k8s.io/api`

The output uses about 40 fields of the Kubernetes API. `k8s.io/api` would add a large dependency to `gwr`, and its types write fields nobody set, such as `status: {}` and `creationTimestamp: null` (assessed). The structs in `pod.go` have exactly the fields of the spec, in a fixed order. A test in CI checks them with a server-side dry run against a real API server, which also finds a misspelled field (`--validate=strict`).

`kubernetes.credentialsVolume` is passed on as a generic tree, because it can be any volume source.

## Formats

All formats get the same `Pod` value and only arrange it. The test for acceptance criterion 2 renders all of them, applies Helm and Kustomize and compares the resulting pod specs after sorting their maps.

- `kustomize-patch` is a strategic merge patch. Lists with a merge key (`containers`, `initContainers`, `volumes`, `volumeMounts`) merge by name, `args` is replaced. No JSON patch is needed (tested).
- `helm-values` contains no template syntax. Values are inserted with `toYaml`, so they are not evaluated again by Helm.

## Bootstrap

- Built as `bootstrapv3.Bootstrap`, checked with `Validate()` and written with `protojson` through the generic tree, so the bytes are stable (spec 005).
- The mode of the admin socket is a decimal number in the output (432 for 0660).
- `envoy --mode validate` runs on the bootstrap of every golden case in CI (`make envoy-validate`, which reads it from the format `containers`). The files named in `path_config_source` must exist for that, so the script puts an empty `lds.yaml` and `cds.yaml` (`resources: []`) into a directory of its own and names that one; the directory of the admin socket need not exist (tested).
- The end-to-end tests of spec 003 replace their fixture with this bootstrap.

## Testing

- **Golden tests:** `testdata/workload/<case>/repo/` holds the inputs, `<run>.args` the arguments of a run besides `--platform`, `--source` and `--format`. `<run>.err` is standard error, the same for every format, and `<run>.<format>.yaml` standard output, missing after an error.
- **Property test:** for generated strings with `$`, parentheses and quotes, a small reimplementation of the Kubernetes expansion gives back the original.
- **Independence test:** acceptance criterion 15, with a new API, contract and policy in a group, a group with errors and a `--source` that does not exist.
- **Cluster tests** (`kind`, native sidecars, a CNI that enforces network policies): acceptance criteria 2 to 7, 11, 12 and 16 to 19, all in a namespace that enforces the Pod Security Standard `restricted`. Until agent and validators exist, small stand-ins take their place: a service that opens its socket and answers `/ready`, and an agent that checks the sockets, writes a fixed configuration and answers `/ready`, `/envoy/ready`, `/envoy/metrics` and `/envoy/drain`.
- **Memory tests** are not part of CI, because their result depends on the machine. The four load cases of the spec are a documented manual test, repeated with every new Envoy version line.
