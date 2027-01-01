# 011 Workload

Status: draft

`gwr workload render` turns the platform's `Gateway` into everything a cluster needs to run it: the containers of the pod (Envoy, agent, local services), their configuration, volumes and probes, and the Envoy bootstrap. The result is a container fragment, Helm values, a Kustomize patch, a complete set of manifests or a Compose file for one machine. This spec also defines the `Gateway` kind and how its values differ per environment.

Background: [docs/concept.md](../../docs/concept.md), sections "Agent as Sidecar", "Local ext_proc Services" and "Integrating Local Services". The agent is defined in [spec 004](../004-agent/spec.md), the validators, which are the first local services, in [spec 010](../010-validators/spec.md), the Envoy configuration itself in [spec 003](../003-renderer/spec.md).

Statements about Envoy and Kubernetes are marked: **tested** means tried in a throwaway cluster (Kubernetes 1.37, the official Envoy image 1.40.2, small stand-ins for agent and services), **documented** refers to the documentation or source of the project, **assessed** is neither. The content of this spec is decided as proposed (Andreas, 2026-12-23), except where it says proposal and the open questions at the end.

## Requirements covered

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| C-09 | `workload render` | command and output formats | MVP (decided, open decision 3) |
| E-11 | Local `ext_proc` services in the gateway pod | one container per service | MVP |
| R-02 | Pinned Envoy version | image and digest from the `Gateway` | MVP |
| R-03 | Deployment via Docker Compose and Kubernetes | formats for Helm, Kustomize, plain manifests and Docker Compose; the chart and the Compose file are in spec 016 | MVP |
| R-06 | Graceful connection draining | `preStop` hook, grace period | MVP |
| R-09 | Ready only after configuration is loaded | start order and probes | MVP |
| R-10 | Admin interface only via Unix socket | bootstrap | MVP |
| C-18 | `gateway list` | see Several bundles | MVP |
| R-11 | Several gateways from one repository | see Several bundles | MVP (decided, Andreas, 2026-12-23) |
| G-03 | Environments override values only | `GatewayOverride` | MVP |
| S-01, S-06 | No secrets in outputs | only names of Kubernetes Secrets | MVP |
| O-05 (part) | Envoy's own metrics | port and network policy; the endpoint is in spec 004 | MVP (decided, Andreas, 2026-12-23) |
| R-14 | Hardened pod | see Hardening | MVP (decided, Andreas, 2026-12-23) |
| C-10 | `workload verify` | not specified here | V1 (decided) |

## Scope

In scope: the `Gateway` and `GatewayOverride` kinds, the pod layout, UIDs and file permissions, ports, probes, memory and CPU, the Envoy bootstrap and arguments, the agent configuration, the output formats, and the order of workload and bundle changes.

Out of scope:

- `gwr workload verify` (C-10, V1) and the admission policy output (I-08, V1, spec 007).
- What a local service does with its environment variables, and its endpoints (spec 010).
- The reference Helm chart (R-03, [spec 016](../016-helm-and-compose/spec.md)). This spec defines the values it receives and shows the template lines for a chart of your own.
- What the format `compose` makes of the pod (R-03, [spec 016](../016-helm-and-compose/spec.md)). The containers, variables and paths are those of this spec.
- VMs (R-04).
- The load balancer, Ingress, autoscaling, disruption budgets, affinity and namespaces. The organization adds them, e.g. with the options of the reference chart or with Kustomize on top of the output.

## Overview

```text
platform/ ──► gwr workload render --gateway main --env prod ──► Helm, Argo CD, Flux, kubectl ──► pod
platform/ + groups/ ──► gwr render, bundle, push ──► OCI registry ──► agent in the pod
```

The command reads only platform resources: the `Gateway` with its `GatewayOverride`, the `Environment` and every `PolicyDefinition` with a `local` block (decided). It renders every local service, not only those an API uses at the moment, so the first OAS policy of a team needs no rollout (decided). `policyContainers` can limit them.

```text
gwr workload render --platform <path>... [--gateway <name>] --env <env> [--bundle <name>]
                    --format containers|helm-values|kustomize-patch|kubernetes|compose
                    [-o <file>] [--findings text|json|junit]
```

- One gateway and one environment, and with `--bundle` one of several bundles of the gateway, see Several bundles. `--gateway` can be left out if the platform inputs hold exactly one `Gateway` (decided, Andreas, 2026-12-23; spec 003). An unknown name in `--gateway` or `--env`, or no `Gateway` at all, ends with exit code 2 and lists the existing names, as with `--bundle`.
- The options name resources, not files. `gwr` reads everything below `--platform` and finds the `Gateway` by its `metadata.name` and the overrides by their gateway, environment and bundle. An override is never given on the command line, so a pipeline cannot forget one.
- The result goes to standard output or to `-o`.
- `--platform` is the input option of spec 001. `--source` is accepted, so that a pipeline can use the same options for every command, but its files are not read. There are no scope options.
- Findings go to standard error. `--findings` selects their format, because `--format` names the output. Exit codes as in spec 001; with an error nothing is written.
- No network, no Git, no secret store. The same input gives the same bytes.
- **Order of usage errors:** as in spec 001. In step 1, `--findings` and then `--format` take the place of `--format` there, and `--gateway`, `--bundle` and `-o` come after `--env`, in this order; a missing `--format` or `--env` counts at its place. A `--source` is checked for its form only: its path is not read, so it need not exist. In step 3, `-o` stands in the place of `--base`; it must not be a directory. In step 6, the gateway and then the bundle come after `--env`. A file that cannot be written comes after step 7, only if no finding is an error.
- **`-o`** names a file. The new content replaces it as a whole, and only after the report is written. Missing directories above it are created, and a link is followed. If the report cannot be written, `-o` stays as it was and the new directories are removed again (exit code 2).
- **The summary** names the merged overrides, in the order of merging: in the text after the environment as `overrides: <file>, <file>`, in JSON as the key `overrides` after `summary`, missing without overrides. JUnit has no summary and names none.

## The Gateway kind

```yaml
# platform/gateways/main.yaml
apiVersion: gatewright.org/v1alpha1
kind: Gateway
metadata:
  name: main
spec:
  apis:
    selector: {}                       # which APIs, spec 003
  listener:
    port: 8080
    trustedProxies: 1
    maxConnections: 10000
  bundle:
    repository: registry.internal/gatewright/bundles/main
    allowedSources: [registry.internal/gateway/policies/]
  envoy:
    image: envoyproxy/envoy:v1.40.2
    digest: sha256:8de97e65...
    maxSubscriptions: 60
  agent:
    image: registry.internal/gateway-agent:0.1.0
    digest: sha256:77aa01...
    ca: files/ca-certificates/internal.pem
  drainTime: 30s
  replicas: 2
  resources:
    envoy: { cpu: "1", memory: 1Gi }
    services:
      gwr-wsdl-validation-1-0-0: { memory: 1Gi }   # service names contain the image version (spec 010)
  kubernetes:
    registrySecret: gatewright-registry
    monitoringNamespaces: [monitoring]
```

| Field | Required | Default | Meaning |
| --- | --- | --- | --- |
| `apis.selector`, `apis.groups` | `selector` | – | which APIs the gateway serves (spec 003) |
| `bundles.<name>.groups`, `bundles.<name>.except` | no | – | splits the APIs into several bundles, each with pods of its own; without `bundles` there is one for everything, see Several bundles (decided, Andreas, 2026-12-23) |
| `policyContainers` | no | all | names of the `PolicyDefinition`s whose local services run in the pods, see Several bundles (decided, Andreas, 2026-12-23) |
| `logging.level`, `logging.policies.<definition>` | no | `info` | level of the log lines of custom policies, for all or for one definition: `error`, `warning`, `info` or `debug` (decided, Andreas, 2026-12-23; spec 003, Logging of custom policies). A change is a route change, not a rollout |
| `listener.port` | no | 8080 | port of the public listener, 1024 to 65535 (default decided, spec 003) |
| `listener.trustedProxies` | no | 1 | see spec 003 (decided) |
| `listener.maxConnections` | no | 10000 | connections of clients that Envoy accepts at the same time; more are closed at once |
| `bundle.repository` | yes | – | repository the agent follows (spec 005); if the gateway has `bundles`, the name of the bundle is appended |
| `bundle.allowedSources` | no | `[]` | further repositories, each with everything below it, needed for Wasm modules (see Agent configuration, Sources) |
| `envoy.image`, `envoy.digest` | yes | – | official image; its tag is the version (`v1.40.2`) |
| `envoy.maxSubscriptions` | no | 60 | see File subscriptions |
| `envoy.raw` | no | – | settings of Envoy in its own field names, for what has no field here; not accepted before V1 ([spec 020](../020-envoy-settings/spec.md), proposal) |
| `agent.image`, `agent.digest` | yes | – | its tag is the version of the agent, `0.4.0` or for a candidate `0.4.0-rc.1` (spec 004) |
| `agent.pollInterval`, `agent.credentialRefreshInterval` | no | `30s`, `15m` | at least `5s` and `1m`; decided, spec 004 |
| `agent.ca` | no | – | PEM file with CA certificates of the registry and the secret store, in addition to the public ones |
| `agent.status` | no | – | `{ repository, presenceInterval?, signingKey? }`, not accepted before V1 (spec 004) |
| `drainTime` | no | `30s` | how long Envoy drains before it stops; better not below `15s`, because requests can fail then while an API changes its group (spec 004, Stages) |
| `replicas` | no | – | without it the output has none, so an autoscaler can own the number |
| `resources.envoy`, `resources.agent`, `resources.services.<service>` | no | see Memory and CPU | `{ cpu?, memory? }` as Kubernetes quantities |
| `kubernetes.serviceAccount` | no | `gatewright-<gateway>`, or `gatewright-<gateway>--<bundle>` if the gateway has `bundles` | the ServiceAccount that Vault knows |
| `kubernetes.registrySecret` | no | – | name of a Secret of type `kubernetes.io/dockerconfigjson`, for the agent and for pulling images |
| `kubernetes.credentialsVolume` | with a `file` secret store | – | a Kubernetes volume source, e.g. `{ secret: { secretName: ... } }`, passed on unchanged and mounted at the `pathPrefix` of the secret store |
| `kubernetes.monitoringNamespaces` | no | `[]` | namespaces that may read metrics, see NetworkPolicy |
| `compose.layout`, `.credentialsEnvFile`, `.credentialsDirectory`, `.registryAuthFile` | `.credentialsDirectory` with a `file` secret store | – | paths on a machine with Docker Compose; only the format `compose` reads them (spec 016) |

`Gateway` is a platform kind: it is accepted only from a platform input. Images are always written as `<image>@<digest>`.

**Forms.** A value of another form than the following is `SCHEMA` (spec 001, Common envelope) (decided, Andreas, 2026-12-26):

- `listener.port` is an integer from 1024 to 65535; `listener.trustedProxies` and `replicas` are integers from 0, `listener.maxConnections` and `envoy.maxSubscriptions` from 1, each up to 2147483647.
- `envoy.image` and `agent.image` have the form of `local.image` in a `PolicyDefinition`, `envoy.digest` and `agent.digest` that of `local.digest` (spec 001). The schema does not require a tag; the findings below do.
- `bundle.repository` has the form of such an image without a tag. `gwr push` and the agent also need a host in it (specs 004 and 005). An entry of `bundle.allowedSources` is such a repository, or only a host with an optional port, each with an optional `/` at the end.
- `agent.pollInterval` and `agent.credentialRefreshInterval` have the form of `implementation.timeout` (spec 001) and are at least `5s` and `1m`. `drainTime` has the same form without `ms`, because Envoy and Kubernetes take whole seconds. Each of the three is at most `24h`, so that a value which no program can read is found here (decided, Andreas, 2026-12-26).
- An item of `apis.groups`, `bundles.<name>.groups` and `bundles.<name>.except` is a group path without a leading `/` whose segments have the name pattern.
- `kubernetes.serviceAccount` and `kubernetes.registrySecret` have the form of an API's `host`, an item of `kubernetes.monitoringNamespaces` has the name pattern.
- `kubernetes.credentialsVolume` is a map with exactly one key, a volume kind that the Pod Security Standard `restricted` allows: `configMap`, `csi`, `downwardAPI`, `emptyDir`, `ephemeral`, `persistentVolumeClaim`, `projected` or `secret` (documented, [Pod Security Standards](https://kubernetes.io/docs/concepts/security/pod-security-standards/)). Any other key, such as `hostPath`, is `SCHEMA` at the key; a map without a key or with several of these kinds is one `SCHEMA` at the value. A key that is no such kind, for example the `name` of an entry copied from a pod, does not count as one of several, so it is one finding. What stands below the key is a map that is passed on and not checked, except that `null` is `SCHEMA` in an override also there, as in a `config` (spec 001) (decided, Andreas, 2026-12-26).
- The four fields of `compose` are strings of 1 to 1024 characters without control characters. `compose.layout` holds no backslash either, and its last segment is a name, not empty, `.` or `..` (spec 016).
- `agent.status` is an unknown field until the status records of spec 004 are implemented (V1), so that nobody relies on a field without effect.
- `envoy.raw` is an unknown field until spec 020 is implemented (V1, proposal), for the same reason.

**Lists.** `[]` is none and a value listed twice counts once, as for `environments` in spec 001. `policyContainers: []` thus runs no local service, `apis.groups: []` lists no group, and a bundle with `groups: []` contains no API. `bundles: {}` is `SCHEMA`, because it could mean one bundle for everything or none (decided, Andreas, 2026-12-26).

### Values per environment

```yaml
# platform/gateways/main.prod.yaml
apiVersion: gatewright.org/v1alpha1
kind: GatewayOverride
metadata: { gateway: main, environment: prod }
spec:
  replicas: 4
  agent: { pollInterval: 10s }
```

Decided (Andreas, 2026-12-23). `GatewayOverride` works like `GroupOverride` (spec 001): maps are merged, single values and lists are replaced, `null` is not allowed. Like `group` there, `metadata.gateway` refers to the `Gateway` that is changed. An override has no name of its own, so `metadata.name` is not allowed (`SCHEMA`), and the file name means nothing (decided, Andreas, 2026-12-23). Two overrides for the same gateway, environment and bundle are `LOAD_DUPLICATE`. It differs in four points (decided, Andreas, 2026-12-26):

- A key need not exist in the `Gateway`, because the schema or a finding of its own checks every name, and the platform team owns both resources.
- A list replaces the list of the `Gateway` whatever its length, because the lists of a `Gateway` hold values and no structure. A `GatewayOverride` therefore never gets `OVERRIDE_STRUCTURE`.
- `kubernetes.credentialsVolume` is one choice and is replaced as a whole: merging `secret` with `csi` would give a volume with two sources.
- `apis` and `bundles` are not allowed (`SCHEMA`), so a gateway serves the same APIs in the same bundles in every environment (G-03).

The `Gateway` itself must be complete. In an override no field is required, except that `image` and `digest` of `envoy`, and those of `agent`, are only set together. One without the other is `SCHEMA` at the field that is set: the version is read from the tag, and `gwr` cannot see that a new tag and the old digest name different images (decided, Andreas, 2026-12-26). `gwr render` uses the merged result as well, e.g. for `BUNDLE_AGENT_VERSION`.

**Identity and references** (decided, Andreas, 2026-12-26). The `metadata` of an override holds `gateway`, then `environment`, `bundle` or both (see Several bundles), and optionally `labels`.

- The three names are its identity, and a missing one counts as a value of its own: overrides for `main` and `prod`, for `main` and `finance`, and for `main`, `prod` and `finance` are three resources. The identity cannot be read if `gateway` is missing, if one of the three is not a string, or if both `environment` and `bundle` are missing; the last is one `SCHEMA` at the key `metadata`. `LOAD_DUPLICATE` points to the value of `metadata.gateway`.
- `LOAD_NAME` checks `metadata.name` of a `Gateway`, the keys of its `bundles`, and the three names of an override.
- Each wrong reference is one finding at its value: `REF_NOT_FOUND` for a `gateway` that no `Gateway` has, `OVERRIDE_ENVIRONMENT` for an unknown `environment`, and `REF_NOT_FOUND` for a `bundle` that the `Gateway` does not have, also if it has no `bundles`. The bundle is not looked up if the `Gateway` does not exist, if the load stage leaves it out, or if its `bundles` is unknown because of a `SCHEMA` finding.
- An override with one of these findings is not merged, and neither, without a finding, is one whose `Gateway` or `Environment` the load stage leaves out.

**Why a kind of its own** and not a map `environments` inside the `Gateway`: it is the form teams already know from groups, the merge exists, and the production values can have their own approver, because approval works by file (`CODEOWNERS`).

### Several bundles

A `Gateway` is the definition for all APIs it selects. Whether one set of pods serves all of them differs between organizations: one for everything, one per group, one per area. Gatewright prescribes none of these. All are possible from the first version (R-11), each bundle has a name of its own, and `--bundle` selects one (all decided, Andreas, 2026-12-23).

Without `bundles` a gateway has one bundle per environment. With `bundles` the platform states which bundles there are and which groups each contains (decided, Andreas, 2026-12-23). An entry is an object and not just a list of groups, so that it can get more fields later:

```yaml
kind: Gateway
metadata: { name: main }
spec:
  apis: { selector: {} }
  bundles:
    finance: { groups: [billing, accounting] }
    sales: { groups: [sales] }
```

```text
gwr render          --gateway main --env prod --bundle finance ...
gwr workload render --gateway main --env prod --bundle finance ...
```

The first command renders the content of the bundle `finance`, the second the pods that load it. `workload render` writes the name into the configuration of the agent, and the agent in the running pod pulls the bundle. A bundle is therefore identified by gateway, name and environment.

| | Without `bundles` | `--bundle finance` |
| --- | --- | --- |
| Contains | every API the `Gateway` serves | those of them that belong to `billing`, `accounting` or their subgroups |
| Bundle in the registry | `…/bundles/main:prod` | `…/bundles/main/finance:prod` |
| Kubernetes resources | `gatewright-main` | `gatewright-main--finance` |
| Manifest | `gateway: main` | `gateway: main`, `bundle: finance` |

- **Why in the `Gateway`.** What runs must follow from Git. If only the call in the pipeline named the groups of a bundle, a forgotten group would lose its APIs with the next push, and `gwr` could not notice.
- **Every entry stands for itself** (decided, Andreas, 2026-12-23). `groups` is required and lists group paths, each with all its subgroups. `except` is optional and lists subgroups that the bundle does not contain, again with theirs. To see what a bundle contains, nobody has to read the other entries, and a new entry changes no other bundle:

  ```yaml
  bundles:
    sales: { groups: [sales], except: [sales/orders] }
    orders: { groups: [sales/orders] }
  ```

  Each item of `groups` and `except`, like each of `apis.groups`, is a reference to a group: without a `Group` among the inputs it is `REF_NOT_FOUND` at the item, with `--context platform` `SCOPE_UNCHECKED` instead. A group that the load stage leaves out but whose name can be read exists. `gwr workload render` reads no groups and does not check this. An item of `except` that lies strictly below none of the items of `groups` is `GATEWAY_BUNDLE_EXCEPT`, also if it repeats an item of `groups`, because it would leave nothing of it; one that is `REF_NOT_FOUND` gets no second finding. Only paths are compared, so the rule holds for groups that are not loaded as well (decided, Andreas, 2026-12-26).
- **What a bundle contains.** A bundle contains an API that the gateway serves (spec 003) if an item of its `groups` names the API's group or a group above it and no item of its `except` does. `except` always wins, also over an item of `groups` that names the same group (decided, Andreas, 2026-12-26).
- **The same API in two bundles** is allowed, but a warning (`GATEWAY_BUNDLE_OVERLAP`), because it is usually a forgotten `except`. Paths that overlap without an API are no finding. It is needed while a group moves: add the new bundle, switch the load balancer, then take the group out of the old one. Rate limits count in each bundle separately.
- **No API is forgotten.** An API that the gateway serves and that is in no bundle is an error of `gwr validate` (`GATEWAY_BUNDLE_MISSING`), like a selected API of a group that `apis.groups` does not list. A new top-level group therefore needs a line here.
- **The name** is free and follows the name pattern of spec 001, without `--` (`SCHEMA`). The name of a `Gateway` must not contain `--` either (`SCHEMA`), so two bundles never get the same Kubernetes name. Names of more than 63 characters are shortened like the names of spec 003: cut to 50 characters and extended by `-` and the first 12 hex characters of the SHA-256 of the full name.
- **`--bundle`** can be left out if there is no `bundles` or only one entry. Otherwise a missing or unknown name ends with exit code 2 and lists the names (spec 003, Command).
- **Why a repository of its own.** The agent follows a tag named after the environment, e.g. `prod`. If several bundles shared a repository, each push would replace the configuration of all others. The agent also refuses a bundle with another name than its own.
- **Scope.** `gwr render --bundle finance` reports only findings of the platform and of the groups in the bundle with their contracts, so an error in `sales` does not stop it. What counts in detail is defined in spec 003, Command. An error that `gwr explain` lists for an API in the bundle stops the run also if it points outside the bundle, e.g. to a group above the API or to the client of a contract (decided, Andreas, 2026-12-27). All inputs are still needed, because contracts name clients of other groups. `--group` is a preview here as everywhere (spec 005).
- **Policies, contracts and clients** are the same in every form. A bundle contains every contract for its APIs, also of clients from other groups.
- **The load balancer** must send each host to pods that serve it. That lies outside Gatewright.
- **Removing.** If none of its groups has an API any more, the bundle has no group and the gateway answers `unknown_host`. If an entry is removed from `bundles`, the pipeline must remove the pods from the cluster; until then they keep serving the last bundle.

**Values for one bundle.** A `GatewayOverride` names a `bundle`, an `environment` or both; naming neither is `SCHEMA`:

```yaml
kind: GatewayOverride
metadata: { gateway: main, bundle: finance }
spec:
  replicas: 4
  policyContainers: [gwr-oas-validation, gwr-wsdl-validation]
```

The order is `Gateway`, override for the environment, for the bundle, for both; the later one wins. `bundle.repository` can differ per environment, but not per bundle, because the name is appended to it: it is `SCHEMA` at its key in every override that names a `bundle`, also in one that names an environment as well (decided, Andreas, 2026-12-26). `gwr workload render` names the overrides it merged on standard error.

**`policyContainers`.** It concerns only policies whose code runs in a container of its own in the pod (`ext_proc` with a `local` block), today the two validators. Wasm policies need no entry: the bundle names image and digest, and the agent loads the module into the running pod. A container cannot be loaded that way, so the pod must state it beforehand. The name says container and not sidecar, because the same definitions apply to Docker Compose and VMs ([concept](../../docs/concept.md)). Without the field every local service runs in every pod, and that adds up with many bundles: with both validators a pod needs about 2.7 GiB of memory by default, without them 832 MiB. For 100 bundles with 2 replicas each these are about 538 or 163 GiB per environment. The entries are names of `PolicyDefinition`s without a version, so a new release of a validator needs no change here. If an API uses a policy whose service does not run in the pods of its bundle, `gwr validate` reports `GATEWAY_SERVICE_MISSING` in the pull request. Without this check only the agent would notice and refuse the bundle.

An item of `policyContainers` and a key of `logging.policies` are definition references of the form `name`, like `Exemption.ref` (spec 001): `gwr-jwt@1` is `REF_FORM`, `sales:audit` is `REF_CROSS_GROUP`, any other form `SCHEMA`, and a name that no `PolicyDefinition` has is `REF_NOT_FOUND`, at the item or at the key. `GATEWAY_POLICY_CONTAINER` is reported if no version of the definition has `local`; one version with it is enough. It is not reported while the load stage leaves out a version or a `SCHEMA` finding leaves its `implementation` or `local` unknown. An entry in `logging.policies` for a definition that writes no log lines has no effect and is no finding (decided, Andreas, 2026-12-26).

**The services of a bundle** in an environment are the `service` of every definition with `local` that the merged `policyContainers` names, in any version; without the field, of every definition with `local` (decided, Andreas, 2026-12-26).

**What a bundle uses.** A bundle uses the definition of every instance in a route chain of an API that it contains, in every slice from the validation date on (spec 002); without `bundles` this holds for every API that the gateway serves. An API that is `gone` runs no policy and uses none. If the renderer ever adds a module of its own, it belongs to what a bundle uses (decided, Andreas, 2026-12-26).

**List for the pipeline** (C-18, decided, Andreas, 2026-12-23):

```text
gwr gateway list --platform <path>... [--source [<group-path>=]<path>]... [--env <env>,...] [--format text|json]
```

It prints one line per gateway, environment and bundle, sorted, e.g. `main prod finance`, or `main prod` without `bundles`. `json` is a flat array: `{"gateway": "main", "environment": "prod", "bundle": "finance", "hosts": ["invoices.example.com"]}`. A pipeline can use it as its job matrix, so a new bundle needs no change to the pipeline. The hosts help to configure the load balancer; they are empty if the bundle has no API in this environment.

In detail (decided, Andreas, 2026-12-26):

- **Entries.** One per `Gateway`, environment and entry of `bundles`, or per `Gateway` and environment without `bundles`, sorted by these three, byte by byte. An entry of `bundles` is listed also if it is the only one or contains no API in the environment, because its pods run all the same. `--env` works as in spec 001; the default is every environment. The command takes no scope options.
- **Text:** the names separated by one space, one line per entry, without a header or a summary. The text shows no hosts.
- **JSON:** an array in the layout of spec 001 with the keys in the order `gateway`, `environment`, `bundle`, `hosts`. `bundle` is missing without `bundles`; `hosts` is always there, `[]` if empty.
- **Hosts:** the `host` of every API that the bundle contains in the environment (without `bundles`, that the gateway serves there), after merging `group.<env>.yaml`, each host once, sorted byte by byte. An API after its sunset counts, because the gateway still answers for it. The list therefore depends on no date.
- **Exit codes** as in spec 001. In step 6 of their order, no `Gateway` among the inputs, then no `Environment`, then an unknown `--env` is exit code 2: an empty list would look like success, and a pipeline would deploy nothing. A resource exists if its name can be read, also if the load stage leaves it out.
- **Errors.** An error that can change the output ends the run with exit code 1. These findings go to standard error, one line each in the form of spec 001 and sorted as there, and nothing goes to standard output, so that no pipeline works with an incomplete list. They are
  - `LOAD_*`, `SOURCE_KIND` and `SCHEMA` in a `Gateway`;
  - an error about the name of an environment of the list, or one that leaves the environment out;
  - an error in a file or document that cannot be read and could hold a `Gateway` or, without `--env`, an `Environment`;
  - with `--format json`, also `REF_NOT_FOUND`, `SELECTOR_*` and `LABEL_RESERVED` in `apis` and `bundles` of a `Gateway`, and the errors in label definitions and groups that `gwr explain --binding` lists for a platform binding (spec 002).
- Every other finding is left to `gwr validate` and not shown. The text form therefore needs only the platform inputs, and an error in a group does not stop it.

**Rejected:**

- A field `deployment: perGroup` in the `Gateway`: it prescribes one structure (Andreas, 2026-12-23).
- Groups named only by the pipeline, `--bundle finance --group billing,accounting` (first version of this spec): the split would not be in Git, and `gwr` could not check it (objection by Andreas, 2026-12-23).
- One `Gateway` file per group: many nearly identical files.
- The bundle as a field in `group.yaml`: every team would have to know how the platform deploys, and a new split would change the files of many teams. The concept rejects a `gateways` field in the API for the same reason.
- The longest path decides, as for `--source`, so that an entry for `sales/orders` takes this group out of `sales`: whoever reads `sales` alone would not see it, and a new entry would silently change another bundle (objection by Andreas, 2026-12-23).
- A kind `Bundle` of its own: it would only help if single bundles had approvers of their own, and the gaps between bundles are easier to see in one place.

**Several `Gateway`s** are needed only if the definitions differ, e.g. an internal and an external one with their own selectors. Two gateways must not share a bundle repository, nor may one lie below the other, where the named bundles are (`GATEWAY_REPOSITORY_DUPLICATE`). The rule compares each gateway with all earlier ones in sort order, on the `Gateway`s as they are and in each environment on the merged values, by whole path segments and whether or not they have `bundles`. Values of different environments are not compared, because the tag of the environment keeps them apart (decided, Andreas, 2026-12-26). An API can be served by both (decided, concept); it then has the same `host`, policies and contracts on both, and rate limits count on each separately. If it needs another host name or other policies inside than outside, the team defines two APIs with the same `upstream`, e.g. `invoices` and `invoices-internal`, and bindings distinguish them by a label such as `exposure`.

## Pod layout

```text
Pod
├── service-gwr-oas-validation-1-0-0    native sidecar  ┐ one per local service, sorted by name
├── service-gwr-wsdl-validation-1-0-0   native sidecar  ┘
├── gateway-agent                       native sidecar
└── envoy                               main container
```

### Start order

**Local services, agent, Envoy.** This changes the concept, which had the agent first. The agent checks before its first apply that the socket of every service in the bundle exists (spec 005, step 5), and in a new pod `/ready` answers 200 only after that apply. Kubernetes starts the next sidecar only when the startup probe of the previous one has succeeded (documented, [sidecar containers](https://kubernetes.io/docs/concepts/workloads/pods/sidecar-containers/)). With the agent first, both wait for each other and the pod never starts (tested).

- Services start without documents. The agent writes them during its first apply, exactly as it does later while the gateway runs.
- Envoy starts when the agent is ready, so it accepts traffic only once configuration and sockets are there (R-09).
- If a service does not start, the new pod does not start either, and the old pods keep serving.
- On shutdown Kubernetes stops Envoy first and then the sidecars in the opposite order: agent, then services (documented, tested). A request that Envoy still finishes can therefore still be validated.

### Containers

| | `service-<service>` | `gateway-agent` | `envoy` |
| --- | --- | --- | --- |
| Image | `local.image` and `local.digest` | `agent.image` and `agent.digest` | `envoy.image` and `envoy.digest` |
| User and group | 10101, 10102, … and 101 | 10001 and 101 | 101 and 101, as in the official image (tested) |
| Ports | 8091, 8092, … | 8081, and 8082 for draining | `listener.port` |
| Startup probe | `/ready` on its port | `/ready` on 8081 | – |
| Liveness probe | `/healthz` on its port | `/healthz` on 8081 | – |
| Readiness probe | – | – | `/envoy/ready` on 8081, every 10 s, limit 1 s, 3 failures |
| `preStop` | – | – | `GET /envoy/drain` on 8082 |

- **Numbers:** users and ports of the services are assigned in the order of their names. They mean nothing outside the pod, so a new service may shift them.
- **Startup probes** run every 2 seconds and give up after 30 minutes; the agent then restarts and tries again. A long limit is needed because the agent waits for registry and secret store by itself.
- **The workload writes the three values of the readiness probe,** although they are the defaults of Kubernetes, because the agent answers within half of the limit (spec 004, Endpoints).
- **No readiness probe on sidecars.** Its result would count for the readiness of the whole pod (documented, same page). A document that breaks a validator would then take every pod out of service, not only the APIs that use it.
- **No liveness probe on Envoy.** The kubelet cannot reach the admin socket, and a probe through the agent would restart Envoy when the agent has a problem. An Envoy that hangs becomes unready, during a change after at most `confirmTimeout` (spec 004).
- A service name of more than 55 characters is shortened in the container name like the names of spec 003.

### Local services

Agreed with spec 010, which defines what a service does with these values:

| Variable | Value |
| --- | --- |
| `GWR_PROC_SERVICE` | the service name; the socket is `/var/run/gwr/proc/<service>.sock` |
| `GWR_PROC_MEMORY_LIMIT` | the memory limit of the container in bytes; the byte budget is a quarter of it (decided, spec 003) |
| `GWR_PROC_LISTEN` | `:8091` and so on, for `/ready`, `/healthz` and `/metrics` |

- One container per `service` that belongs to a definition in `policyContainers`, or to any definition without that field. If several definitions name the same service, they have the same image (`DEF_SERVICE_IMAGE_CONFLICT`), and the largest `cpu` and `memory` of their `local.resources` count.
- **The socket needs mode 0660.** It is created with 0755 (tested), which does not let Envoy connect. After a container restart the old socket file is still there (tested), so the service removes it before it binds.
- A service gets no secret, no token and no access to the files of Envoy (tested).

### Volumes

| Volume | Kind | Path | Services | Agent | Envoy |
| --- | --- | --- | --- | --- | --- |
| `gwr-generated` | memory, 128 MiB | `/etc/envoy/generated` | – | writes | reads |
| `gwr-admin` | memory, 1 MiB | `/var/run/envoy` | – | uses the socket | creates the socket |
| `gwr-proc` | memory, 1 MiB | `/var/run/gwr/proc` | write | reads | reads |
| `gwr-files` | disk | `/etc/gwr/files` | read | writes | – |
| `gwr-state` | disk | `/var/lib/gwr` | – | writes | – |
| `gwr-vault-token` | projected token | `/var/run/secrets/gwr/vault` | – | reads | – |
| `gwr-registry` | Secret | `/var/run/secrets/gwr/registry` | – | reads | – |
| `gwr-credentials` | `credentialsVolume` | `pathPrefix` | – | reads | – |

"Reads" is a read-only mount; connecting to a socket works through one (tested). The last three exist only if they are needed: the token with a `vault` store, the registry Secret with `registrySecret`, the credentials with a `file` store.

- **Shared group 101.** The agent writes files with mode 0640 (spec 004), and Envoy reads them through the group. The admin socket has mode 0660, because the agent runs with another user than Envoy; the concept had 0600. Both tested.
- **`gwr-proc` is a memory volume for a reason.** Its directory has the sticky bit, so one service cannot replace the socket of another and receive its requests. In a disk volume it can (both tested).
- **Files in memory volumes count as memory of the containers** (documented, [memory-backed volumes](https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/#memory-backed-emptydir)), here of the agent, which writes them (tested). Its memory therefore includes the Wasm modules (spec 004, Memory).
- **Vault token:** a ServiceAccount token for this purpose only, valid for one hour and renewed by the kubelet. Its audience is the optional field `auth.audience` of the environment's `secretStore`; without it the token has the cluster's default audience. If the Vault role names an `audience`, the two must be equal (documented, [Vault API](https://developer.hashicorp.com/vault/api-docs/auth/kubernetes)).

## Memory and CPU

| Container | CPU | Memory |
| --- | --- | --- |
| `envoy` | 1 | 512 MiB plus the budgets of all services |
| `gateway-agent` | 100m | 320 MiB |
| `service-<service>` | 250m | 512 MiB, i.e. a budget of 128 MiB |

These are the defaults. The 320 MiB of the agent are tested with bundles as large as its limits allow (spec 004, Memory), the other values are assessed. For a service, the order is `Gateway.spec.resources.services`, then `local.resources` of the definition, then the default. The output writes memory in the largest binary unit that holds it exactly, such as `640Mi`, and CPU in whole CPUs or in thousandths, such as `1500m`.

- **Quantities** are greater than 0, here and in `local.resources`; `0` is `SCHEMA`. They are compared by size, so `1Gi` equals `1024Mi`. Memory is rounded up to whole bytes and a budget, a quarter of it, down. A quantity above 2^63-1 counts as 2^63-1; one that is written as a number and not as a string is `SCHEMA` there (spec 001, Common envelope). A quantity has at most 64 characters (decided, Andreas, 2026-12-26).
- **`cpu` and `memory` have their defaults on their own:** a service whose `resources.services` entry states only `memory` still gets its `cpu` from the definitions. There the largest value counts that a definition with this service states, whatever its name and version and whether or not `policyContainers` lists it; if none states one, the default of the table applies (decided, Andreas, 2026-12-26).

- **Memory** is request and limit, so a pod never gets less than it was planned with. **CPU** is the request only: a CPU limit would throttle Envoy during short peaks (assessed). An organization that requires CPU limits adds them on top.
- **Workers:** `--concurrency` is the CPU value rounded up. Without it Envoy would take the number of threads of the node, because the container has no CPU limit (documented, [command line](https://www.envoyproxy.io/docs/envoy/latest/operations/cli)).
- **Envoy's memory includes the budgets** (decided, spec 003), because Envoy may hold on the way back what the services hold. If `resources.envoy.memory` is set and smaller than 256 MiB plus the budgets of the services of the bundle, it is `GATEWAY_ENVOY_MEMORY`; an equal value passes. A service outside the pods (spec 019) does not count, because `gwr` does not know its memory. If it reads bodies, the platform adds its budget to `resources.envoy.memory`.
- **A route may not allow more than the budget.** A request larger than the byte budget of a service could never be accepted. A route whose size limit exceeds the budget of a service it uses is `RENDER_SERVICE_BUDGET` (spec 003).
- **Wasm modules** count as memory of Envoy. During a change it holds the old and the new ones. The default of 512 MiB fits two Go modules of 5 MB (tested). Each further one needs about 150 MiB more (assessed). With too little, Envoy ends during the change, and the agent goes back (spec 004).
- **Sizing:** every upload on a route with a size limit can occupy that size in Envoy until it is complete (spec 003). Rule of thumb: 512 MiB plus budgets plus parallel uploads times size limit.

### Overload protection

Answers the open question of spec 003. The bootstrap configures Envoy's overload manager from the memory limit:

| Heap in use | Reaction |
| --- | --- |
| 63 % of the memory limit | Envoy returns free memory to the system and starts to reject new requests with `503`, few at first |
| 81 % of the memory limit | every new request gets `503` |

Tested with a limit of 512 MiB, uploads of 8 MB and Envoy's `buffer` filter:

| Load | Without protection | With these values |
| --- | --- | --- |
| uploads arrive in 0.3 s, the backend starts to read after 4 s; 200 uploads, one every 40 ms | peak 463 MB, all succeed | peak 388 MB, 39 of 200 get `503` |
| the same, one every 25 ms | Envoy is killed, all fail | peak 420 MB, 93 of 200 get `503`, the others succeed |
| uploads take 4 s, the backend reads at once; 200 uploads, one every 38 ms | peak 495 MB, all succeed | peak 467 MB, 55 of 200 get `503` |
| the same, one every 33 ms or faster, or 100 at the same moment | Envoy is killed | Envoy is killed |

- **It protects against requests that wait, not against uploads that grow.** If a backend becomes slow or hangs, complete requests pile up in Envoy, and rejecting new ones keeps it alive. Slow uploads are accepted while they are still small and grow afterwards, so rejecting new requests comes too late. Lower thresholds (50 % and 80 % of a smaller maximum) did not save Envoy there either and rejected more (tested). The sizing above therefore remains necessary.
- **The price** is that Envoy rejects some requests that would just have fitted.
- **Both connection managers reject.** A request passes the public listener and the listener of its group, and between the two thresholds each of them rejects the same share. A request therefore gets through less often than the share says: at a share of 90 %, one in a hundred (tested in the cluster test, where the rejections of both listeners rise). Above the upper threshold both reject every request.
- **The kernel's buffers are not heap.** A body that Envoy sends to a backend that does not read lies partly in the socket buffers of the kernel: in a cluster with Linux, 50 uploads of 8 MiB took 126 MiB there. These count as memory of the container but not as heap, so Envoy was killed before it rejected every request (tested).
- Envoy's documentation recommends the overload manager and a connection limit for a proxy at the edge ([edge best practices](https://www.envoyproxy.io/docs/envoy/latest/configuration/best_practices/edge)).
- **The heap is measured, not the container's memory.** Envoy also has a monitor for the memory of the container (`cgroup_memory`), which would follow the limit by itself. It counts everything the container uses, including file caches the system can drop (documented in the source, `cgroup_memory_monitor.cc`), so it could reject requests without need.
- The admin interface still answers during overload (tested), so the pod stays ready and serves what it can.
- The answer passes through the error format of spec 003 with `overload` as its cause (tested). It gets the code `gateway_overloaded`, added to spec 003.
- **Connections:** `maxConnections` limits the connections of clients. The internal connections to the groups do not count (tested).

## Envoy bootstrap

```yaml
node: { id: main, cluster: main-prod }                        # with --bundle finance: main/finance, main/finance-prod
admin:
  address:
    pipe: { path: /var/run/envoy/admin.sock, mode: 432 }      # 0660
bootstrap_extensions:
  - name: envoy.bootstrap.internal_listener                   # spec 003
    typed_config: { "@type": type.googleapis.com/envoy.extensions.bootstrap.internal_listener.v3.InternalListener }
typed_dns_resolver_config:
  name: envoy.network.dns_resolver.cares
  typed_config: { "@type": type.googleapis.com/envoy.extensions.network.dns_resolver.cares.v3.CaresDnsResolverConfig,
                  query_timeout_seconds: 2, query_tries: 2 }
layered_runtime:
  layers: [{ name: gwr, static_layer: { re2.max_program_size.error_level: 1000 } }]
dynamic_resources:
  lds_config: { resource_api_version: V3, path_config_source: { path: /etc/envoy/generated/lds.yaml } }
  cds_config: { resource_api_version: V3, path_config_source: { path: /etc/envoy/generated/cds.yaml } }
overload_manager:
  refresh_interval: 0.25s
  resource_monitors:
    - name: envoy.resource_monitors.fixed_heap
      typed_config: { "@type": type.googleapis.com/envoy.extensions.resource_monitors.fixed_heap.v3.FixedHeapConfig,
                      max_heap_size_bytes: 966367641 }        # 90 % of 1 GiB
    - name: envoy.resource_monitors.global_downstream_max_connections
      typed_config: { "@type": type.googleapis.com/envoy.extensions.resource_monitors.downstream_connections.v3.DownstreamConnectionsConfig,
                      max_active_downstream_connections: 10000 }
  actions:
    - name: envoy.overload_actions.shrink_heap
      triggers: [{ name: envoy.resource_monitors.fixed_heap, threshold: { value: 0.7 } }]
    - name: envoy.overload_actions.stop_accepting_requests
      triggers: [{ name: envoy.resource_monitors.fixed_heap, scaled: { scaling_threshold: 0.7, saturation_threshold: 0.9 } }]
```

Arguments: `-c /etc/envoy/generated/bootstrap.yaml --concurrency <n> --drain-time-s <drainTime> --file-flush-interval-msec 1000 --disable-hot-restart`.

- Envoy collects access log lines and writes them after 64 KiB or 10 s by default (documented). With 1 s a line is visible soon, and fewer lines are lost if the container is killed (decided, Andreas, 2026-12-27).
- The bootstrap reaches the agent as `GWR_ENVOY_BOOTSTRAP` (decided), written as JSON on one line, which is valid YAML. Envoy reads it only at startup, so every change is a rollout.
- It is built from the types of `go-control-plane` and checked like the files of spec 003.
- Envoy refuses a regular expression whose compiled size is over 100, and with it the whole route file. The expression for the `methods` of a route (spec 003) can be larger, so `layered_runtime` raises the limit to 1000 (tested) (decided, Andreas, 2026-12-27).
- **DNS** has a limit of 2 seconds for a question and asks twice. Envoy starts only once every host has an answer or has failed. With the defaults of Envoy, one host whose DNS server never answers held a new pod back for 118 seconds, and with these values for 10 (tested). The price: an answer that takes longer than a few seconds is lost.
- Hot restart is off, because a pod replaces Envoy with a new container.
- **Log.** The arguments leave Envoy's log level at `info`, its default. The log lines of Wasm policies go through Envoy's log on standard error, and a higher level would drop them (spec 003). The level of these policies is `logging` in the `Gateway`, not an argument.
- There are no statistics sinks. The monitoring system reads Envoy's metrics through the agent, see Metrics.
- **Nothing else can be set.** The bootstrap and the arguments are fixed, apart from what `drainTime`, `listener.maxConnections` and `resources.envoy` decide. [Spec 020](../020-envoy-settings/spec.md) proposes how a platform adds to both (V1), and which of the fields above stay fixed then.

## Agent configuration

`GWR_AGENT_CONFIG` (spec 004) is JSON on one line:

| Field | Source |
| --- | --- |
| `gateway`, `environment` | `--gateway`, `--env` |
| `bundle.name` | the name of the bundle if the gateway has `bundles`, also if `--bundle` is left out; the same holds for the repository, the names of the resources and the field `bundle` of the manifest (decided, Andreas, 2026-12-27) |
| `envoy.version` | tag of `envoy.image`, without `v` |
| `bundle.repository`, `bundle.pollInterval` | `bundle.repository` with the name of the bundle appended, `agent.pollInterval` |
| `registry.authFile` | `/var/run/secrets/gwr/registry/config.json` with `kubernetes.registrySecret` |
| `registry.allowedSources` | the same repository, with the name of the bundle appended, and `bundle.allowedSources`; see Sources |
| `trust` | `Environment.spec.trust`, reduced to the classes `bundle` and `wasm` and the signers that they name, in the order of `signers`, with the trusted roots embedded (spec 007); missing if neither class is there |
| `secretStore` | `Environment.spec.secretStore` |
| `credentials.refreshInterval` | `agent.credentialRefreshInterval` |
| `caBundle` | content of the file `agent.ca`; replaces `credentials.caFile` of spec 004, because the registry needs it as well |
| `status` | `agent.status` (V1) |
| `drainTime` | `drainTime` |
| `confirmTimeout`, `limits`, `listen` | not written, the defaults of spec 004 apply |
| `drainListen` | not written; with `compose` `127.0.0.1:8082` (spec 016) |

- **Sources.** An image or a repository matches an entry of `allowedSources` if it equals the entry or lies below it: without its tag it is the same text or continues it after a `/`, where a `/` at the end of the entry does not count. Whole path segments are compared, so `registry.internal/gateway/pol` does not cover `registry.internal/gateway/policies/x`, and `registry.internal` does not cover `registry.internal.example.org/x`. The text is compared byte by byte as it is written; no host is added. A module below `bundle.repository` but outside the repository of a named bundle is therefore `GATEWAY_SOURCE`, because the agent of this bundle would refuse it (decided, Andreas, 2026-12-26).
- **Dollar signs.** Kubernetes replaces `$(NAME)` in the values of environment variables and arguments and turns `$$` into `$` (tested). A regular expression in `trust` can contain both. The command therefore writes every `$` as `$$` in all formats of this spec.
- **Control characters.** The comment of a certificate can hold characters such as U+0091, which YAML takes only with an escape. `toYaml` of Helm gives nothing at all for a value that holds one (tested with Helm 3 and 4). The command writes U+007F to U+009F, U+FFFE and U+FFFF as `\u` escapes of JSON.
- **Size.** Linux accepts at most 128 KiB per environment variable, counted as `NAME=value` with a zero byte at its end; with 140 KB the container does not start, although Kubernetes accepts the manifest (tested). A variable that does not fit is `WORKLOAD_ENV_SIZE`.
- **Defaults.** `bundle.pollInterval`, `credentials.refreshInterval` and `drainTime` are written also if the `Gateway` leaves them out, with the defaults of the `Gateway`.
- Neither variable contains a secret.

## Draining

`drainTime` is the only number to set. From it follow Envoy's `--drain-time-s`, the agent's `drainTime` and `terminationGracePeriodSeconds`, which is 15 seconds longer. Tested with 8 seconds: requests on new connections succeed during the whole drain, more and more answers carry `connection: close`, Envoy gets `SIGTERM` right after the drain, then the agent and the services.

## Metrics

Every container except Envoy serves its metrics itself, and the agent serves those of Envoy as well (decided, Andreas, 2026-12-23):

| Port | Path | Metrics of |
| --- | --- | --- |
| 8081 | `/metrics` | agent (spec 004) |
| 8081 | `/envoy/metrics` | Envoy, read through the admin socket (spec 004) |
| 8091, 8092, … | `/metrics` | one local service each (spec 010) |

The output contains no scrape configuration, e.g. annotations or a `PodMonitor`, because that depends on the monitoring system. The organization adds it.

## Output formats

All five contain the same containers.

| Format | Content | For |
| --- | --- | --- |
| `containers` | `name`, `labels`, `service`, `networkPolicy`, `pod`, `initContainers`, `envoy`, `volumes`, and `replicas` if the `Gateway` sets it | own tooling |
| `helm-values` | the same below the key `gatewright` | the reference chart (spec 016) or a chart the organization maintains |
| `kustomize-patch` | strategic merge patch for a Deployment | a chart or manifest that cannot be changed |
| `kubernetes` | ServiceAccount, Deployment, Service, NetworkPolicy | no chart at all |
| `compose` | a Compose file with the same containers (spec 016) | one machine without a cluster |

`pod` holds the settings of the whole pod: `terminationGracePeriodSeconds`, `serviceAccountName`, `automountServiceAccountToken` and `imagePullSecrets`. `replicas` belongs to the Deployment and not to the pod: `kustomize-patch` and `kubernetes` write it there, and a chart takes it over from `gatewright.replicas` (proposal).

Four keys of `containers` and `helm-values` hold what the format `kubernetes` writes around the pod, so that a chart computes no name and no rule itself (spec 016):

| Key | Value |
| --- | --- |
| `name` | the name of the resources, as in the format `kubernetes` |
| `labels` | the two labels of the resources, which also select the pods |
| `service.port` | `listener.port` |
| `networkPolicy.ingress` | the rules of the NetworkPolicy below |

They come first in the output, in this order. A chart that does not read them gives the same pod as before.

**`helm-values`.** The chart takes the values over once, as below (tested with Helm 3.22 and 4.3, same result). `gatewright.envoy` holds image, arguments, ports, mounts, probe, hook, resources and security context of the Envoy container.

```yaml
{{- $g := required "pass the values file of gwr workload render" .Values.gatewright }}
metadata:
  name: {{ $g.name }}
spec:
  selector:
    matchLabels: {{- toYaml $g.labels | nindent 6 }}
  template:
    metadata:
      labels: {{- toYaml $g.labels | nindent 8 }}
    spec:
      {{- toYaml $g.pod | nindent 6 }}
      initContainers: {{- toYaml $g.initContainers | nindent 8 }}
      containers:
        - name: envoy
          {{- toYaml $g.envoy | nindent 10 }}
      volumes: {{- toYaml $g.volumes | nindent 8 }}
```

**`kustomize-patch`.** It names the Deployment as the format `kubernetes` does. The Envoy container of the target must be called `envoy`. The patch replaces its image and arguments and adds mounts and volumes. The sidecars are placed in front of init containers that already exist and keep their order (tested with Kustomize 5.8 and `kubectl patch`). Applied to a rendered chart it works as a post-renderer; Helm 4 expects the name of a plugin there, no longer a program (documented, [Helm 4](https://helm.sh/docs/overview/)).

**`kubernetes`.** All resources are called `gatewright-<gateway>`, or `gatewright-<gateway>--<bundle>` if the gateway has `bundles`, and have the labels `app.kubernetes.io/name: gatewright` and `app.kubernetes.io/instance` with the same name without `gatewright-`. Only the ServiceAccount takes the name of `kubernetes.serviceAccount` if that is set, because the pod uses it. They name no namespace. The Service is a `ClusterIP` for the listener port. The Deployment replaces pods with `maxUnavailable: 0`.

**NetworkPolicy** (required by spec 004; the format `kubernetes` writes it, `containers` and `helm-values` hold its rules):

| Port | Reachable from |
| --- | --- |
| `listener.port` | everywhere |
| 8081 and the ports of the services | `kubernetes.monitoringNamespaces` |
| 8082 (drain) | no other pod |

The reference chart writes the policy as well. With a chart of its own or with `kustomize-patch`, the organization adds it, and the ServiceAccount that the pod names.

**Kubernetes version.** Native sidecars are on by default from 1.29 and stable from 1.33 (documented).

## Rollout and bundle

A changed workload replaces the pods, a changed bundle does not. Some changes need both. Except for `listener.port`, neither order breaks the gateway, but one is faster:

| Change | First | If the other comes first |
| --- | --- | --- |
| New local service | workload | the agents refuse the bundle (`AGENT_SERVICE_MISSING`) and keep the old configuration until the rollout is done |
| Local service removed | bundle | new pods do not become ready until the new bundle is there; the old pods keep serving |
| New release of a validator | as for a new service, because it has a service name of its own (spec 010); the old one is removed later | |
| Newer Envoy | workload (spec 004) | the agents refuse the bundle (`AGENT_ENVOY_VERSION`) |
| Newer agent | workload (spec 004) | `gwr render` fails (`BUNDLE_AGENT_VERSION`) |
| New entry in `policyContainers` | workload | as for a new service |
| New gateway, or a new named bundle | bundle | the pods wait for the first bundle |

**`listener.port` cannot be changed without an interruption** (assessed). The port of the listener comes from the bundle, the port of the container, the Service and the NetworkPolicy from the workload. Until both are there, traffic goes to a port on which Envoy does not listen, and the pods still count as ready. A change is rarely needed, because a Service can offer any port to the outside. Whoever needs it adds a second `Gateway` with the new port and switches the load balancer.

These cause a rollout: every field of the `Gateway` except `apis`, `bundles`, `logging`, `listener.trustedProxies`, `envoy.maxSubscriptions`, `kubernetes.monitoringNamespaces`, `compose` and `replicas`, which only changes the number of pods; the secret store and trust of the `Environment`; image, digest or resources of a local service; and a new `gwr` release that changes the bootstrap, which its release notes state. Groups, APIs, contracts and policies never do.

## File subscriptions

Envoy opens one inotify instance per xDS file, Linux allows 128 per user and node by default, and Envoy aborts above it (spec 003). All gateway pods of a node run Envoy with the same user and share this number. The default of 60 fits two pods per node, as long as a change adds at most four files to each. A bundle with a single group has only a few files. For more pods or more groups, the nodes need a higher `fs.inotify.max_user_instances` and the `Gateway` a higher `envoy.maxSubscriptions`. The workload cannot set the kernel value itself.

During a change Envoy watches the files of both bundles until the old listeners are drained (tested). So the kernel value has to cover, for every gateway pod of a node, `maxSubscriptions` plus the files that one change adds. If it does not, Envoy ends during the change, and the agent goes back (tested).

## Hardening

R-14 is part of the MVP (decided, Andreas, 2026-12-23). All formats contain these settings:

- every container: `runAsNonRoot`, `readOnlyRootFilesystem`, `allowPrivilegeEscalation: false`, all capabilities dropped, seccomp profile `RuntimeDefault`;
- the pod: `automountServiceAccountToken: false`, so that only the agent has a token.

Tested with all of these settings: the pod starts and serves requests in a namespace that enforces the Pod Security Standard `restricted`. Without them, such a namespace refuses the pod.

- **No switch.** The `Gateway` has no field that turns a setting off. Whoever needs an exception changes the output, e.g. with Kustomize, where it is visible in review.
- **Consequence for local services:** the root file system is read-only and there is no directory for temporary files. A service keeps its working data in memory.
- **`kustomize-patch` changes the whole pod in one point:** with `automountServiceAccountToken: false`, containers that the chart brings along lose the default token as well. One that needs it mounts a projected token of its own. The other settings apply only to the containers of this spec, so in a `restricted` namespace the chart's own containers must meet the standard themselves.
- **`kubernetes.credentialsVolume`** must be of a kind the standard allows, e.g. `csi` or `secret`, not `hostPath` (see The Gateway kind, Forms).
- `gwr workload verify` (C-10), which checks a final manifest for these settings, stays in V1 (decided).

## Findings

| Code | Severity | Command | Rule |
| --- | --- | --- | --- |
| `GATEWAY_AGENT_VERSION` | error | all | the tag of `agent.image` is no version of a release or a candidate |
| `GATEWAY_PORT` | error | all | `listener.port` is 8081, 8082 or the port of a local service |
| `GATEWAY_REPOSITORY_DUPLICATE` | error | all | two gateways have the same bundle repository, or one lies below the other |
| `GATEWAY_POLICY_CONTAINER` | error | all | `policyContainers` names a definition without a `local` block, e.g. a Wasm policy |
| `GATEWAY_SERVICE_MISSING` | error | `validate`, `render` | an API uses a policy whose local service does not run in the pods of its bundle |
| `GATEWAY_BUNDLE_MISSING` | error | `validate` | the `Gateway` has `bundles` and serves an API that is in none of them |
| `GATEWAY_BUNDLE_OVERLAP` | warning | `validate` | an API is in several bundles of the same gateway; one finding per group, naming the bundles |
| `GATEWAY_BUNDLE_EXCEPT` | error | all | a path in `except` lies strictly below none of the paths in `groups` of the bundle |
| `GATEWAY_SERVICE_UNKNOWN` | error | all | `resources.services` names a service that no `PolicyDefinition` with a `local` block has; one that only does not run for this bundle is ignored |
| `GATEWAY_ENVOY_MEMORY` | error | all | `resources.envoy.memory` below 256 MiB plus the budgets of the services of the bundle |
| `GATEWAY_CA` | error | all | the file `agent.ca` does not hold PEM certificates and nothing else in PEM |
| `GATEWAY_SOURCE` | error | `validate`, `render` | a Wasm module that a bundle uses lies outside its repository and `bundle.allowedSources`; the agent would refuse it (`AGENT_SOURCE`) |
| `WORKLOAD_SECRET_STORE` | error | `workload render` | with a format for Kubernetes, secret store `env`, which is for local runs, or `file` without `kubernetes.credentialsVolume`; with `compose`, `vault`, or `file` without `compose.credentialsDirectory` (spec 016) |
| `WORKLOAD_ENV_SIZE` | error | `workload render` | `GWR_ENVOY_BOOTSTRAP` or `GWR_AGENT_CONFIG` does not fit into 128 KiB |

- "all" means `workload render`, `render` and `validate`. `validate` checks every gateway in every environment, with each of its bundles, and reports the same finding once (see When a rule runs).
- An override for an unknown gateway or bundle, an unknown group in `apis.groups` or `bundles` and an unknown definition in `policyContainers` or `logging.policies` are `REF_NOT_FOUND`, one for an unknown environment `OVERRIDE_ENVIRONMENT`. A missing file `agent.ca` is `POLICY_FILE_NOT_FOUND`; the rules for files of spec 001 apply.
- `workload render` reports only findings of the resources it reads. An error in a group or in a binding does not stop it. These are findings in the `Gateway`, in an override that it merges, in the `Environment` of `--env`, in a `PolicyDefinition` with `local` or one whose `local` cannot be read, and in a file below an input that cannot be read. A finding that involves two resources counts if one of them does. `SCOPE_UNCHECKED` is not shown, because the command never reads groups.

What the rules check in detail (decided, Andreas, 2026-12-26):

- `GATEWAY_AGENT_VERSION`: the tag of a release has the form of `metadata.version` of a `PolicyDefinition` (spec 001): `MAJOR.MINOR.PATCH` without `v`, leading zeros or a suffix. That of a candidate has a pre-release part behind it, as semantic versioning defines it, e.g. `0.4.0-rc.1` (spec 015, Candidates; decided, Andreas, 2026-12-29). Every other tag, and an image without a tag, is this finding.
- `RENDER_ENVOY_VERSION` (spec 003): the tag of `envoy.image` must be `v` and a release version `MAJOR.MINOR.PATCH` without leading zeros or a suffix, e.g. `v1.40.2`, and not older than the minimum of spec 003. A newer version is accepted. Every other tag, and an image without a tag, is this finding. Like `GATEWAY_AGENT_VERSION` it reads one field of the `Gateway`, so `validate` reports it as well.
- `GATEWAY_PORT`: with n services of the bundle, the ports 8081, 8082 and 8091 to 8090 + n are taken.
- `GATEWAY_ENVOY_MEMORY`, `GATEWAY_PORT`: a service that is unknown because of a finding, and for the memory one whose memory is unknown, is not counted. The number or the sum can then only be too small, so what is reported is always true.
- `GATEWAY_SERVICE_UNKNOWN`: CPU and memory of an external service, one without `local`, have no effect. It is one finding per key, and it is not reported while the load stage leaves out a definition whose identity can be read or a `SCHEMA` finding leaves the `service` or `local` of one unknown.
- `GATEWAY_CA`: `agent.ca` is a file of the resource that sets it (spec 001, Files), so its path is relative to the override for a value in an override. The file holds one or more PEM blocks, each of type `CERTIFICATE`, without header lines, with one X.509 certificate that can be parsed; other text between the blocks is allowed. A file without a block, with a block of another type, with a certificate that has header lines or cannot be parsed or with a block that does not end is one finding. A line that starts or ends a block counts wherever it stands, so an indented block is one that does not end, and a private key whose first line is damaged is a block that does not start (decided, Andreas, 2026-12-26). A block of another type is refused because the whole file goes into the configuration of the agent, which must hold no secret. Whether a certificate has expired or belongs to a CA is not checked. A value with `FILE_LOCATION` or `POLICY_FILE_NOT_FOUND` gets no `GATEWAY_CA`.
- `GATEWAY_REPOSITORY_DUPLICATE`: one finding per pair of gateways, at the later one in sort order, whose repository equals that of the earlier one, lies below it or above it; the message names the earlier gateway, not the repository. Every pair counts, because two gateways below a third need not conflict with each other (decided, Andreas, 2026-12-26).
- `GATEWAY_SERVICE_MISSING`: a definition that the bundle uses has `local`, and its `service` is none of the services of the bundle. The services are compared and not the names of the definitions, so an own definition with the service of a listed one passes. An instance in an incomplete chain counts, because it is there. An API in no bundle is only `GATEWAY_BUNDLE_MISSING`.
- `GATEWAY_SOURCE`: the `implementation.image` of a definition of type `wasm` that the bundle uses matches no entry of the `registry.allowedSources` that the agent of this bundle gets (see Agent configuration, Sources). Nothing has to be rendered for this.

### When a rule runs

For findings about a gateway, the `Gateway` takes the place of `group.yaml` and its `GatewayOverride`s that of `group.<env>.yaml` in the rules of spec 001 (Overrides) and spec 002 (Reporting) (decided, Andreas, 2026-12-26).

| Code | Runs | Points to | Further places |
| --- | --- | --- | --- |
| `RENDER_ENVOY_VERSION` (spec 003) | gateway | the value of `envoy.image` | – |
| `GATEWAY_AGENT_VERSION` | gateway | the value of `agent.image` | – |
| `GATEWAY_PORT` | gateway | the value of `listener.port`; `policyContainers` takes part | – |
| `GATEWAY_REPOSITORY_DUPLICATE` | gateway | the value of `bundle.repository`; involves two resources (spec 001) | – |
| `GATEWAY_POLICY_CONTAINER` | gateway | the item of `policyContainers` | – |
| `GATEWAY_SERVICE_UNKNOWN` | gateway | the key in `resources.services` | – |
| `GATEWAY_ENVOY_MEMORY` | gateway | the value of `resources.envoy.memory`; `policyContainers` and the `memory` of the services of the bundle in `resources.services` take part | – |
| `GATEWAY_CA` | gateway | the value of `agent.ca` | – |
| `BUNDLE_AGENT_VERSION`, `BUNDLE_AGENT_BEHIND` (spec 005) | only `render`, for its environment and bundle | the value of `agent.image` | – |
| `RENDER_SUBSCRIPTIONS` (spec 003) | only `render`, for its environment and bundle | the value of `envoy.maxSubscriptions`, or the key `envoy` without it | – |
| `BUNDLE_SIZE` (spec 005) | only `render`, for its environment and bundle | the key of the bundle in `bundles`, or the key `apis` without `bundles` | – |
| `GATEWAY_BUNDLE_EXCEPT` | once | the item of `except` | – |
| `GATEWAY_GROUP_NOT_LISTED` (spec 003) | environment | the key `groups` of `apis` | the key of the API |
| `GATEWAY_BUNDLE_MISSING` | environment | the key `bundles` | the key of the API |
| `GATEWAY_BUNDLE_OVERLAP` | environment | the first item of `groups` through which the last of these bundles in the file contains the group | – |
| `GATEWAY_SERVICE_MISSING` | slices | the `ref` or `policy` of the first entry of the instance | the key `policyContainers`; the key of the API |
| `RENDER_CONFIG_SIZE` (spec 003) | slices | the `ref` or `policy` of the first entry of the instance | the key `apis`, where the value of `logging` that sets the level of the definition takes part; the key of the API |
| `RENDER_SERVICE_BUDGET` (spec 003) | slices | the entry of the smallest size limit, otherwise the `ref` or `policy` of the policy | the value of the memory, otherwise the key `apis`; the key of the API |
| `GATEWAY_SOURCE` | slices | the same | the key `allowedSources`, or the key `bundle` without it; the key of the API |
| `GATEWAY_API_UNSERVED` (spec 003) | all environments together | the key of the API | – |
| `WORKLOAD_SECRET_STORE` | only `workload render` | the value of `secretStore.type`; for `file`, the key `kubernetes` of the `Gateway`, with the format `compose` its key `compose`, or its key `spec` without it | – |
| `WORKLOAD_ENV_SIZE` | only `workload render` | for the bootstrap the key `envoy`; for the configuration of the agent the value of `agent.ca`, `publicKey` or `trustedRoot` that adds the most bytes, the first of them if several add as many, otherwise the key `agent` | – |

- **gateway:** once on the `Gateway` as it is and once per environment and bundle on the merged result, like the rules of spec 001. A finding that occurs on the `Gateway` has no environments in its message. An override that names only a bundle takes part in every environment, and in none if there is no `Environment`. The references in `policyContainers` and `logging.policies` are checked in the same way.
- **once:** on the `Gateway`, because no override can change `apis` and `bundles`. The references in both are checked once as well.
- **environment:** per environment at the validation date, always with the environments in the message.
- **slices:** per environment, bundle and slice, with all suffixes and further places that spec 002 states for a finding of resolution.
- At the keys `groups` and `bundles` it is one finding per gateway and owning group, which names the group and no API; at the key of an API it is one per gateway and API. `GATEWAY_BUNDLE_OVERLAP` is one per gateway and owning group and names the bundles. `GATEWAY_SERVICE_MISSING` and `RENDER_SERVICE_BUDGET` are one finding per gateway, service and place, `GATEWAY_SOURCE` one per gateway, definition and place.
- A place in `group.yaml` moves to `group.<env>.yaml` as spec 002 states (Overrides); a label that `apis.selector` reads counts there like one that the selector of a binding reads.
- **Bundles in the message.** If a finding occurs in an environment only for some of the bundles of the gateway, the last suffix names them as `<env>/<bundle>` instead of `<env>`: ` (in prod/finance, test)` means the bundle `finance` in `prod` and every bundle in `test`. A gateway without `bundles` always has `<env>`. The items are sorted by environment, then by bundle, and like the environments they do not count when two findings are compared. For ` from <date>` the earliest slice counts per environment and bundle.

**Follow-up findings.** One mistake gives one finding (spec 001, Follow-up findings) (decided, Andreas, 2026-12-26):

- An entry of `bundles` is a named entry: a `SCHEMA` finding in it leaves out the entry, but its name still counts as a reference target.
- A `Gateway` whose `apis.selector` is unknown or has a finding selects an unknown set of APIs. None of the codes that run per environment or per slice is reported for it.
- While an item of `apis.groups` has a finding, `GATEWAY_GROUP_NOT_LISTED` is not reported for this gateway, and an API that no other item lists is not judged as served.
- While `bundles` or an entry of it has a `SCHEMA` or `REF_NOT_FOUND` finding, `GATEWAY_BUNDLE_MISSING` and `GATEWAY_BUNDLE_OVERLAP` are not reported for this gateway. For the entry with the finding, `GATEWAY_BUNDLE_EXCEPT`, `GATEWAY_SERVICE_MISSING`, `GATEWAY_SOURCE`, `RENDER_CONFIG_SIZE` and `RENDER_SERVICE_BUDGET` are not reported either, except that a `REF_NOT_FOUND` on an item of `except` does not hide `GATEWAY_BUNDLE_EXCEPT` at the other items.
- `GATEWAY_SERVICE_MISSING` and `RENDER_SERVICE_BUDGET` are not reported for a bundle while an item of its `policyContainers` has a finding, or a definition named there is left out by the load stage or has a `SCHEMA` finding that leaves its `implementation`, `local` or `service` unknown.
- A rule that reads a value that a `SCHEMA` finding leaves out is skipped; a default never takes its place. A key of `resources.services` or `logging.policies` whose value has a `SCHEMA` finding is not checked either (decided, Andreas, 2026-12-26).
- While `bundles` is unknown because of a `SCHEMA` finding, an override that names a bundle is not merged, and no rule that reads the merged result runs for the gateway in the environments to which such an override applies (decided, Andreas, 2026-12-26).
- If the load stage leaves out an override whose identity can be read, or a `SCHEMA` finding leaves out its `spec`, no rule that reads the merged result runs for the environments and bundles it applies to. As in spec 002, the load stage leaves a resource out only if it leaves out every document with its identity: a copy with `LOAD_DUPLICATE` next to one that is used hides nothing (decided, Andreas, 2026-12-26). The rules on the `Gateway` as it is and those on `apis` and `bundles` still run.
- `SCOPE_UNCHECKED` hides nothing.

## Acceptance criteria

1. For the example `Gateway` with the environment `prod` and definitions with the services `gwr-oas-validation-1-0-0` and `gwr-wsdl-validation-1-0-0`, `--format containers` gives the sidecars `service-gwr-oas-validation-1-0-0`, `service-gwr-wsdl-validation-1-0-0`, `gateway-agent` in this order, and `replicas: 4` and `pollInterval: 10s` from the override take effect. Two runs give identical bytes, also with networking disabled and with `--source` pointing to a group with errors.
2. A Kubernetes API server accepts the output of `kubernetes` (server-side dry run). `helm-values` with the template above, for Helm 3 and 4, and `kustomize-patch` on a minimal Deployment give the same containers and volumes. `name`, `labels`, `service.port` and `networkPolicy.ingress` in `helm-values` and `containers` are those of the format `kubernetes`.
3. In a cluster, a pod with two local services becomes ready, and a request passes through Envoy to both sockets.
4. With the sidecar order changed to agent first, the same pod does not become ready (guards against changing the order back).
5. The agent reads the admin socket, a local service sees neither `/etc/envoy/generated` nor the admin socket nor a token, and one service cannot replace the socket of another.
6. After a local service crashed, its container restarts and requests succeed again without a new pod.
7. Deleting a pod drains it: requests succeed for `drainTime`, then Envoy, agent and services stop in this order within the grace period.
8. A trust configuration with the pattern `^a$(b)$$c$` reaches the agent unchanged.
9. `resources.envoy.memory: 256Mi` with one service of 512 MiB gives `GATEWAY_ENVOY_MEMORY`; without the field, Envoy gets 640 MiB. `resources.envoy.cpu: 1500m` gives `--concurrency 2`.
10. A route with a size limit of 200 MiB and a policy whose service has 512 MiB gives `RENDER_SERVICE_BUDGET`; with 1 GiB in `resources.services` it passes.
11. With a heap above the upper threshold, a request gets `503 gateway_overloaded` in the format of spec 003, and `/envoy/ready` still answers 200.
12. With `maxConnections: 2`, the third connection of a client is closed, while the two others reach their group.
13. `apis`, `bundles` or `metadata.name` in a `GatewayOverride` gives `SCHEMA`; `listener.port: 8081` gives `GATEWAY_PORT`; an `env` secret store gives `WORKLOAD_SECRET_STORE` with every format for Kubernetes; an embedded trusted root of 130 KB gives `WORKLOAD_ENV_SIZE`.
14. The output contains no value from a secret store, only names of Secrets and paths.
15. Adding an API, a contract or a policy to a group leaves the output unchanged, byte by byte.
16. In the format `kubernetes`, a pod in another namespace reaches the listener port but not 8082, and 8081 only from a namespace in `monitoringNamespaces` (in a cluster that enforces network policies).
17. In a namespace that enforces the Pod Security Standard `restricted`, the output of `kubernetes` is accepted and the pod becomes ready. No container can write outside its volumes, and only the agent finds a ServiceAccount token.
18. A pod in a monitoring namespace reads `/metrics` and `/envoy/metrics` on 8081 and `/metrics` of every local service.
19. With the bundles `finance` (`billing`, `accounting`) and `sales` (`sales`), `gwr render --bundle sales` gives the APIs of `sales` and `sales/orders` and none of `billing`, with `partial: false`, and `gwr push` accepts it. With `--group sales` in addition it has `partial: true`. The pods of both bundles run in one namespace, and the agent of `finance` refuses the bundle `sales`.
20. The files of a group are the same in the bundle for everything and in a named one, and no group file differs between the two forms. An error in `sales` does not stop the bundle `finance`. A third bundle for `sales/orders` leaves the bundle `sales` unchanged, byte by byte, and `validate` gives `GATEWAY_BUNDLE_OVERLAP`, until `sales` has `except: [sales/orders]` and no longer contains these APIs.
21. An override with `bundle: finance` changes only the output for `--bundle finance`, and standard error of `gwr workload render` names it; one with `bundle: finanze` is `REF_NOT_FOUND`. An API with a WSDL policy in a bundle whose pods do not run this validator gives `GATEWAY_SERVICE_MISSING`.
22. An API in the new group `support` gives `GATEWAY_BUNDLE_MISSING` until a bundle lists the group. `--bundle finanze`, and with several bundles no `--bundle`, end with exit code 2 and list the names. Two gateways with the same repository give `GATEWAY_REPOSITORY_DUPLICATE`. `gwr gateway list --env prod` prints `main prod finance` and `main prod sales`.
23. Changing `logging` leaves the output of `gwr workload render` unchanged; `logging.policies` with an unknown definition gives `REF_NOT_FOUND`.
24. With one `Gateway` among the platform inputs, `render` and `workload render` give the same output with and without `--gateway`. With two, a call without it, or with an unknown name, ends with exit code 2 and names both.
25. Every finding has at least one test case.

## Changes in other specs

| Spec | Change | State |
| --- | --- | --- |
| concept | R-11, R-14 and Envoy's metrics in the MVP, start order, mode of the admin socket, `GatewayOverride`, formats, Helm 4 | in this pull request |
| 001 | `GroupOverride` refers to its group with `metadata.group` instead of `metadata.name`, like `gateway` here (decided, Andreas, 2026-12-23) | in spec 001 |
| 003 | `--gateway` optional with a single `Gateway` (decided, Andreas, 2026-12-23) | in this pull request |
| 003, 005 | `bundles` in the `Gateway` instead of groups named by the pipeline (decided, Andreas, 2026-12-23) | in this pull request |
| 003, 004, 005 | `--bundle`, the name in manifest, push receipt and agent configuration, repository of a named bundle (decided, Andreas, 2026-12-23) | in this pull request |
| 003 | `RENDER_SERVICE_BUDGET`, error code `gateway_overloaded`, answer to the open question on the overload manager | in this pull request |
| 004 | R-14 in the MVP, `/envoy/metrics`, start order, `caBundle` instead of `credentials.caFile`, reduced copy of `trust` | in this pull request |
| 002, 005, 007 | pointers to the specs that define the `Gateway` and the trust configuration of the agent | in this pull request |
| 001 | schemas: `Gateway`, `GatewayOverride` as platform kinds (identity of an override: `metadata.gateway`, `environment` and `bundle`), `secretStore.auth.audience`; `agent.ca` as a field that names a file; `local.resources` greater than 0; scope options and references for both kinds | in spec 001 |
| 002 | `GATEWAY_*` belongs to the codes of `gwr validate`; only `GATEWAY_SERVICE_MISSING` and `GATEWAY_SOURCE` are evaluated in every slice; an unreadable `Gateway` changes no result of `gwr explain` | in spec 002 |
| 003, 004 | selected and served APIs, `GATEWAY_API_UNSERVED`; how an image matches `allowedSources` | in specs 003 and 004 |
| 016 | the four keys above for the reference chart | in this spec |

## Open questions

- **A Vault role per bundle.** The pods of all bundles use the role of the environment and can therefore read the secrets of all clients. In the MVP these are only hashes. Recommendation: an optional role in the `Gateway` together with the private keys of S-07 (V1).
- **A repository without a host** passes `gwr validate`, and the agent refuses it at its start. Recommendation: `gwr workload render` reports it.
- **OpenShift** assigns users itself and refuses the fixed ones by default (assessed). It would need the security context constraint `nonroot-v2` or an option without fixed users.
