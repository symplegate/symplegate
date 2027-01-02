# 011 Plan

How `spg workload render` is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Packages

```text
internal/index/gateways.go # merged Gateway for one bundle and environment
internal/gateway/      # local services with their memory, defaults, quantities, versions, bundles with their groups and hosts; used by render, workload render and validate
internal/workload/
  pod.go               # the pod as own types: local services, containers, probes, volumes, security contexts
  bootstrap.go         # Envoy bootstrap from go-control-plane types, overload manager, arguments
  agentconfig.go       # fills the configuration type of the agent
  names.go             # short names, quantities, escaping of "$", size of a variable
  format.go            # the five output formats
  compose.go           # the format compose (spec 016)
internal/validate/workload.go # which findings count, WORKLOAD_SECRET_STORE and WORKLOAD_ENV_SIZE, the overrides for the summary
cmd/spg/workload.go    # cobra command "workload" with the subcommand "render", -o
cmd/spg/gateway.go     # cobra command "gateway" with the subcommand "list"
schemas/               # v1alpha1/gateway.json, v1alpha1/gatewayoverride.json (named as in spec 001)
testdata/workload/     # one directory per golden case
test/e2e/workload/     # tests with a cluster
```

Reused:

- `internal/merge` (spec 001) for `Gateway` and `GatewayOverride`, with a switch that allows keys the base does not have and lists of another length.
- `internal/agent/config` (spec 004) for `SPG_AGENT_CONFIG`. Command and agent share one Go type, so a renamed field breaks the build and not the gateway. The package must not import anything else of the agent, or `spg` would link its Vault and registry clients. Times have a `MarshalText`, and every field that may be left out has `omitzero`, because the agent refuses `null`. The workload reads what it wrote with `config.Read`, as the agent does, and stops with an internal error if the agent would refuse it.
- `internal/imageref` for names of images and repositories and for the sources that cover them.
- `internal/canonical` (spec 003) for canonical YAML.
- Reading images: tag and version come from one function that `render` uses for `RENDER_ENVOY_VERSION` and `BUNDLE_AGENT_VERSION` as well.

`internal/gateway` is a package of its own, so that `validate`, `render` and `workload render` import it without the pod or the types of Envoy.

## Own types instead of `k8s.io/api`

The output uses about 40 fields of the Kubernetes API. `k8s.io/api` would add a large dependency to `spg`, and its types write fields nobody set, such as `status: {}` and `creationTimestamp: null` (assessed). The structs in `pod.go` have exactly the fields of the spec, in a fixed order. A test in CI checks them with a server-side dry run against a real API server, which also finds a misspelled field (`--validate=strict`).

`kubernetes.credentialsVolume` is passed on as a generic tree, because it can be any volume source.

## Formats

The formats for Kubernetes get the same `Pod` value and only arrange it. `compose` gets one built for it, with other volumes for the bundle and the credentials (spec 016). The test for acceptance criterion 2 renders the formats for Kubernetes, applies Helm and Kustomize and compares the resulting pod specs after sorting their maps.

- `kustomize-patch` is a strategic merge patch. Lists with a merge key (`containers`, `initContainers`, `volumes`, `volumeMounts`) merge by name, `args` is replaced. No JSON patch is needed (tested).
- `helm-values` contains no template syntax. Values are inserted with `toYaml`, so they are not evaluated again by Helm.

## Bootstrap

- Built as `bootstrapv3.Bootstrap`, checked with `Validate()` and written with `protojson` through the generic tree, so the bytes are stable (spec 005).
- The mode of the admin socket is a decimal number in the output (432 for 0660).
- `envoy --mode validate` runs on the bootstrap of every golden case in CI (`make envoy-validate`, which reads it from the format `containers`). The files named in `path_config_source` must exist for that, so the script puts an empty `lds.yaml` and `cds.yaml` (`resources: []`) into a directory of its own and names that one; the directory of the admin socket need not exist (tested).
- The end-to-end tests of spec 003 replace their fixture with this bootstrap.

## Testing

- **Golden tests:** `testdata/workload/<case>/repo/` holds the inputs, `<run>.args` the arguments of a run besides `--platform`, `--source` and `--format`. `<run>.err` is standard error, the same for every format, `<run>.compose.err` that of `compose` if it differs, and `<run>.<format>.yaml` standard output, missing after an error.
- **Property test:** for generated strings with `$`, parentheses and quotes, a small reimplementation of the Kubernetes expansion gives back the original.
- **Independence test:** acceptance criterion 15, with a new API, contract and policy in a group, a group with errors and a `--source` that does not exist.
- **Cluster tests** (`kind`, native sidecars, a CNI that enforces network policies): acceptance criteria 2 to 7, 11, 12 and 16 to 19, the gateways in a namespace that enforces the Pod Security Standard `restricted`. `make cluster` runs them (`scripts/cluster.sh`; kind and kubectl are pinned in `scripts/cluster-tools.txt`, Helm in `scripts/helm-release.txt`), in CI as a step of the job `pod`. The cluster has a kubeconfig of its own and pulls the images from a registry on the machine. The image of the agent is built as for a release (spec 015, Images).
  - The agent of spec 004 runs as it is. It pulls the bundles from a registry in the cluster with TLS and logs in to Vault with its token; a backend that wants a client certificate from Vault proves the login.
  - `test/e2e/workload/helper` stands in for the services. It answers `ext_proc` on its socket, and it tells what no validator tells: what it can see and write in the pod, and whether Envoy and the agent ended before it. It also crashes on demand. The same program is the backend, and the client for the checks, which runs in pods of other namespaces.
  - One API of the bundle `sales` goes through the OpenAPI validator of spec 010, with its definition from the catalog and its image as a release builds it. `make e2e-validators` runs the validators in one container with Envoy. This case adds the pod: the validator starts in a container of its own under `restricted`, Envoy reaches its socket, and it reads its document from the volume of the agent. `policyContainers` keeps it out of the two gateways whose memory and connections the tests measure. The WSDL validator has no case of its own, because the same script builds its image and the same package starts it.
  - For criterion 11 the client sends uploads that wait behind a size limit for their last byte, so that their bodies lie in Envoy's heap and not in the kernel. It first measures the heap of one upload and then sends the headers of all uploads it still needs at once, while Envoy takes every request.
  - kindnet, the network of the cluster, rewrites its rules for network policies with every change of a pod and can lose the first packet of a connection meanwhile (tested: 2 of 2,360, both in such a moment, and neither reached the pod of the gateway). The kernel repeats it after a second. In the last second of a drain the pod is gone by then, and a request would end in its timeout, long after Envoy. So the client of the drain test opens a connection anew after 300 ms without an answer, counts these cases, and fails the test if there are more than three.
- **Memory tests** are not part of CI, because their result depends on the machine. The four load cases of the spec are a documented manual test, repeated with every new Envoy version line.
