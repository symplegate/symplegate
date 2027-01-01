# 019 External Policies

Status: implemented

Anyone can build a policy in a repository of their own, and a platform team can run it: as a Wasm module, as an `ext_proc` service in the pod of the gateway, or as an `ext_proc` service of its own. This spec says what such a policy consists of, what each way of running it needs, which helpers Symplegate offers its author, how examples prove every way, and how the documentation tests itself against them.

Background: [docs/concept.md](../../docs/concept.md), sections "Choosing an Implementation Type", "Custom Policy Contract" and "Layout of the Tool Repository", and open decision 33. The contract of a custom policy is in [spec 003](../003-renderer/spec.md) (Custom policies, Logging of custom policies) and [spec 010](../010-validators/spec.md) (Contract with the pod). The agent loads modules by [spec 004](../004-agent/spec.md), the pod gets its containers by [spec 011](../011-workload/spec.md), a release follows [spec 015](../015-release/spec.md), and the pages belong to [spec 012](../012-documentation-site/spec.md).

Decided (Andreas, 2026-12-31):

1. The community builds Wasm modules and `ext_proc` services in repositories of their own and uses them.
2. The modules and validators of Symplegate stay in the tool repository.
3. The platform team decides what it adopts.
4. The helpers stay optional.
5. All of this belongs to the MVP.
6. The session that builds it tries it once, with a demo for Wasm and for `ext_proc`.
7. An `ext_proc` service may run in a pod of its own. The platform team may put it into the pod of the gateway, and need not. This moves services outside the pod from V1 (2026-12-23) to the MVP.
8. The documentation says how to run each type, with several examples: what the digest, the signature and the definition need, what a policy is handed, how a Wasm module is packed for the registry, and how a service is added to the pod of the gateway.
9. The documentation tests itself against the examples.
10. `v0.1.0` waits for this spec.
11. The names stand as this spec writes them: the module `sdk` with the packages `policylog`, `wasmpolicy` and `extproc`, the field `Environment.spec.services.<name>.tls`, and the variables `SPG_PROC_ADDRESS` and `SPG_PROC_TLS_*`. From `v0.1.0` of `spg` on, the contract only grows.
12. There are five examples, two of them without the SDK.
13. Plain `http` to a service of its own is allowed, without a finding.
14. The line writer of the SDK stays internal for the first tag.
15. The SDK tests the built file of a Wasm policy, with `StartWasm` and `CheckWasm`, in the MVP.

What is not marked as decided is a proposal.

Statements are marked. **Tested** means tried on 2026-12-31 with Go 1.27.5, Envoy 1.40.2, oras 1.5.0 and an `spg` built from `main` (ba92105d), in a copy of the repository. **Documented** refers to the documentation of a project. **Assessed** is neither. The documentation session ran a design of its own for the helpers, with its own copy and tests, and posted the result on pull request #137. Where a statement rests on that run, it says so. What the renderer writes for a service of its own was tried on 2027-01-01, with the `spg` that renders it, and so were the test of a built file and the library on an address (A service of its own on the library).

## Requirements covered

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| E-15 | Policies built outside the tool repository, as Wasm modules and as `ext_proc` services | what such a policy consists of, how a platform adopts and runs it, the examples | MVP (decided, Andreas, 2026-12-31) |
| E-16 | Public, optional helpers for the authors of custom policies | the SDK, its versions, the consumer check | MVP (decided, Andreas, 2026-12-31) |
| E-02 | `ext_proc` services | a service of its own, outside the pod of the gateway | MVP (decided, Andreas, 2026-12-31; V1 before); `extAuthz` stays V1 |
| E-10 | SDK and test harness for custom Wasm policies | the helpers and the log test become E-16; the harness with fuzzing stays | V1 for the harness |
| E-14 | Uniform, complete logs of all custom policies | an author outside the repository can run the log test | MVP |
| D-05 | Examples whose commands and outputs are run | builds, packing and requests through a gateway join the commands of `spg` | MVP |
| E-01, E-11 | Wasm modules, and services in the pod | unchanged | MVP |

## Scope

In scope: the three origins of a policy, the three ways to run one, what an external policy consists of, how a module is packed, the service of its own with its fields and rules, what the platform does to adopt a policy, the SDK, the check that keeps it usable from outside, the examples and their trial, the pages of the documentation and the checks that hold them to the examples.

Out of scope:

- `extAuthz`. It stays V1 (spec 003).
- Verifying the signature of a module or an image. That is V1 (spec 007). This spec says who signs and what the pages tell a platform until then.
- The workload of a service of its own. The platform deploys it; `spg workload render` writes nothing for it.
- Data files and credentials for a service of its own.
- An index of external policies, and a command that imports their definitions. `spg catalog import --from <dir>` was rejected (Andreas, 2026-12-29; spec 014), and a platform copies a definition as a file.
- Helpers in other languages than Go, and a tool that tests a finished module of any language (E-10, V1). The SDK tests the built file of an author who writes Go (point 15).
- A library for policies that change a message or act on responses. The library of spec 010 checks complete requests.

## Overview

```text
author's repository                       tool repository
  code of the policy                        sdk/                optional helpers, tag sdk/v0.1.0
  <name>/<version>.yaml  (definition)       examples/policies/  five policies, built as an author builds
        │ build, publish                      │
        ▼                                     └─► the pages show these files, the tests run them
  OCI registry: Wasm artifact or image
        │
        │  platform team: review, copy the definition, choose where a service runs
        ▼
  configuration repository ──► spg validate, render, bundle, push ──► gateway ──► service of its own
```

## Three origins, one kind

| Origin | Built by | Lives in | Name | Reaches a platform by |
| --- | --- | --- | --- | --- |
| standard policy | Symplegate | the tool repository | prefix `spg-` | `spg catalog import` (spec 014) |
| own policy | the organization | its own repository | free, without `spg-` | a definition that the platform team writes |
| external policy | someone else | their repository | free, without `spg-` | a definition that the platform team copies |

- **`spg` knows two of them.** A name with `spg-` must stand on the list of standard policies (`POLICY_NAME_RESERVED`, spec 002). An own and an external policy are the same to `spg`: a `PolicyDefinition` among the platform inputs.
- **The platform team decides** (decided). `spg` reads definitions only from `--platform` (spec 001), so no team and no author can add a policy on their own.
- **The own modules stay** (decided). `spg-client-contract` and the two validators are built and released from the tool repository as before.

## Three ways to run a policy

The author chooses between a module and a service. The platform team chooses where a service runs (decided): it keeps the block `local` of the definition, or it removes the block and names an address.

| | Wasm module | Service in the pod | Service of its own |
| --- | --- | --- | --- |
| Definition | `type: wasm` | `type: extProc` with `local` | `type: extProc` without `local` |
| Artifact | OCI artifact with one layer `application/wasm` | container image | whatever the platform deploys |
| Pinned by | `implementation.digest`, the digest of the manifest | `local.digest` | the platform's own deployment |
| In the signed bundle | image and digest, in the manifest | image and digest, in the manifest; the workload starts `image@digest`, and the agent checks only that the socket exists | the address in `cds.yaml`, the `authority` made of it in the route files |
| Fetched by | the agent, when it loads a bundle | the cluster, when the pod starts | the platform |
| Platform allows | the repository in `bundle.allowedSources` | the definition in `policyContainers`, if the gateway lists them | the address in `Environment.spec.services` |
| Registry credentials | `kubernetes.registrySecret`, read by the agent; under Docker Compose `compose.registryAuthFile` | the same Secret, as `imagePullSecrets`; under Docker Compose the login of Docker | the platform's |
| Signature verified by | the agent, class `wasm`, from V1 on | the admission controller of the cluster (I-08) | the platform |
| Reached over | – | the Unix socket `/var/run/spg/proc/<service>.sock` | HTTP/2 to the address, with or without TLS |
| Gets its settings | the JSON document, as the configuration of the plugin | the JSON document, in `x-spg-config` of every call | the same |
| Gets from the pod | nothing | `SPG_PROC_SERVICE`, `SPG_PROC_MEMORY_LIMIT`, `SPG_PROC_LISTEN`; `/var/run/spg/proc/` and `/etc/spg/files/` | nothing |
| Data files (`x-type: file`) | no | yes | no |
| Credentials | settings marked `x-type: credential`, and the hashes of client secrets | none | none |
| A new version needs | a bundle | new pods, then a bundle | a deployment of the service; with a new `service`, also its address in each `Environment`, then a bundle |
| If it fails | `503`, or a cut-off response once it has begun; no `onFailure` | `onFailure` | `onFailure` |
| Health | – | the pod asks `/ready` and `/healthz` | the platform's probes |
| Its log lines go to | the log of Envoy | the container of the service | the service's own pod |

The form of the JSON document, the names of the capabilities and the form of the log lines are the same for all three. A service also gets its time limit, `onFailure` and body limits in the document. Only a module can get hashes. The gateway enforces capabilities only for a service (spec 003).

## What an external policy consists of

An author publishes three things.

| Part | Wasm module | Service |
| --- | --- | --- |
| Artifact | the OCI artifact of Packing a module | a container image for the systems of the platform's nodes |
| Definition | one `PolicyDefinition` per version, with `type: wasm`, `image` and `digest` | the same with `type: extProc`, `service`, `needs`, `timeout`, `onFailure` and `local` with `image` and `digest` |
| Statement | the version of the contract or of the SDK it was built for, and how it was tested | the same, and whether the image can also run as a service of its own |

- **The registry delivers the artifact, a file delivers the definition.** The author keeps the definition next to the code, as `<name>/<version>.yaml`, the form of the catalog (spec 014). A released version never changes.
- **The definition of a service has `local`.** A platform that runs the service on its own removes the block.
- **`service` carries the version of the image,** such as `json-depth-limit-1-0-0`. A new image gets a new name, so that old and new run side by side. A new version of the definition with the same image keeps it (spec 010, Releases), unless some environments run it in the pod and others on its own (A service of its own).
- **An image runs under the rules of the pod** (spec 011): a user and a group that the pod sets, a read-only file system, no token and no secret. It needs a health check for Docker Compose: the agent waits for it, and without one `up` fails (tested, spec 016).

### Packing a module

A module is one file. It reaches a registry as an OCI artifact with exactly one layer of the type `application/wasm` (spec 004):

```sh
oras push <registry>/<repository>:<version> \
  --config config.json:application/vnd.wasm.config.v0+json \
  --annotation org.opencontainers.image.created=<date of the commit> \
  policy.wasm:application/wasm
```

- **Tested:** a module built outside the repository and pushed this way into an OCI image layout was accepted by `spg render` with `--validation-dir` and `--wasm-dir`, and Envoy ran it. `config.json` held `{}`.
- **The digest of the definition is that of the manifest,** which `oras push` prints and `oras resolve` returns. It is not the checksum of the file. The agent pulls `image@digest`, so the tag does not count (spec 004).
- **A fixed date gives a fixed digest.** Without the annotation, two pushes of one file gave two digests (tested, spec 015). Any tool that writes this form will do.
- **Limits.** One layer, at most 32 MiB by the agent's default (`limits.wasmBytes`, spec 004).
- **A copy keeps the digest.** `oras cp` moves the artifact into another registry, and the definition needs only another `image` (tested, spec 015). With `--include-referrers` the signature moves along.
- **Signing.** `cosign sign <image>@<digest>` attaches the author's signature. The agent verifies it from V1 on (spec 007). Until then a platform checks it by hand, in the review.

### The contract is the only requirement

Decided: the helpers are optional. A policy must keep the contract, by whatever means and in whatever language.

- **Nothing in the gateway knows the helpers.** No package of `spg`, the renderer, the bundle, the workload or the agent imports them (tested, by search). The renderer writes one generic filter per type and passes one JSON document (spec 003).
- **Tested with `spg` of `main`:** a Wasm definition whose image lies in `ghcr.io/acme/policies/` and an `extProc` definition whose image lies in `ghcr.io/acme/services/` pass `spg validate`, `spg render`, `spg bundle` and `spg workload render`. The manifest lists the module under `artifacts` and the service under `services`. The pod gets the container with its three variables and both probes. Without the source in `bundle.allowedSources`, the module is `GATEWAY_SOURCE`.
- **Tested with Envoy:** a Wasm policy built in a module outside the repository, against a version of the SDK, ran with the configuration that `spg render` wrote. Envoy answered `403 country_not_allowed` for a caller off the list and passed one on the list to the next policy. A route with a shorter list held its own. The module wrote its line with every fixed field.
- **Tested with a published `spg` and agent:** the agent pulled modules from a registry that is not that of Symplegate, and the images of an author ran in the pod (The demo).

What an author without the helpers builds alone:

| Way | The policy itself does |
| --- | --- |
| Wasm | reads the JSON document from the plugin configuration; acts only in the directions of `context.directions`; keeps the IDs of the request for later lines; answers a rejection with status and code; refuses a document it cannot use; writes the log lines of spec 003 with all fixed fields; catches its own crashes |
| Service | reads the document from `x-spg-config`; holds its answer to the headers until the verdict; enforces `context.timeoutMs` and its memory budget; never ends a stream with OK before its last answer; writes the log lines to standard output |
| Service in the pod, in addition | opens `/var/run/spg/proc/<service>.sock` with mode 0660 and removes an old one first; answers `/ready`, `/healthz` and `/metrics` on `SPG_PROC_LISTEN`; stops on `SIGTERM` within 10 seconds |

These lists are an extract, not new rules. The whole contract stands in specs 003 and 010, in A service of its own, and on the page Custom policy contract. A mistake in the list for a service lets requests pass unchecked or hang (tested, spec 003).

## A service of its own

An `extProc` definition without `local` names a service that the platform runs wherever it wants. Spec 003 calls it an external service. Its address stands in the `Environment`.

```yaml
# platform/environments/prod.yaml
kind: Environment
spec:
  services:
    word-filter-1-0-0:                       # implementation.service of the definition
      url: https://word-filter.policies.svc.cluster.local:8443
      tls:
        ca: certificates/policies-ca.pem     # optional, relative to this file
        clientCertificate: { credential: gateway/word-filter-client }   # optional
```

| Field | Rule |
| --- | --- |
| `services` | optional map. A key is the `service` of a definition (decided, Andreas, 2026-12-23: `Environment.spec.services.<name>.url`). It has the name pattern; any other key is `SCHEMA` |
| `url` | required. An `http` or `https` URL with a host of at most 253 characters and an optional port, 80 or 443 without one. A path, even a single `/`, a query or a user is `SCHEMA` |
| `tls` | only with `https`. `ca` and `clientCertificate`, with its `credential` and `version`, have the forms and rules of `upstreamTls` of an API (spec 001). `ca` is a named file like `agent.ca` of a `Gateway` |

- **The address belongs to the environment.** One definition then serves every environment, and test and production reach different services. An environment without the entry cannot use the policy: that stays `RENDER_SERVICE_ADDRESS` (spec 003). An entry with a `SCHEMA` finding gets no other finding, and neither does a use of its policy.
- **`ENV_SERVICE_TLS`** (error) reports `tls` with an `http` URL, and what `API_UPSTREAM_TLS` reports for a backend.
- **`ENV_SERVICE_UNUSED`** (warning) reports an entry whose key no definition names as `service`, or only definitions with `local`. Such an entry does nothing, and a typing mistake would otherwise show only where a team uses the policy. The warning is left out while an error leaves open what a definition names (spec 001), and in `spg push`, which checks only the `Environment` (spec 005).
- **No files.** A service of its own cannot read `/etc/spg/files/`. A mark `x-type: file` in the `configSchema` of a definition without `local` is `DEF_ADAPTER_SCHEMA`, as it is for a Wasm module (spec 003).
- **No credentials,** as for every service (`RENDER_CREDENTIAL_TARGET`, spec 003).
- **The cluster** is `service---<name>---<12 hex>`. Its address follows the rules of a backend (spec 003, Clusters): a host name gives `STRICT_DNS` with `dns_lookup_family: V4_PREFERRED`, an IP address `STATIC`; HTTP/2; a connect timeout of 5 s. With `https`, Envoy checks the certificate against `tls.ca`, or against the certificates of its image, and against the host, which it also sends as SNI unless it is an IP address. Like the cluster of a service in the pod it limits nothing: with Envoy's default of 1024 calls at the same time, the next one would get `503` (spec 003).
- **A change of the entry makes a new cluster.** The 12 hex digits are a hash of scheme, host, port, the certificates of `tls.ca` and whether the entry has a client certificate. Envoy ends every call that is open on a cluster whose content changes: with an unchanged name, a new address cost 11 requests in four runs, each a `503`. With a new name the agent keeps the old cluster for `drainTime` (spec 004, The wait before stage 5), and 15 runs lost none (tested). A call that is still open after that ends with `503` (tested). A cluster for a JWKS host has such a name as well (spec 003).
- **A client certificate** reaches Envoy as that of a backend does. Each service has one secret, in a file `sds/` with the name of the cluster, whatever number of APIs use it. Another path or version changes only this secret, and the cluster stays. Its ids are `service/<name>/certificate` and `service/<name>/private-key`.
- **The call names the host.** Envoy sends the name of the cluster as `:authority` (tested). The renderer sets `authority` to the host of the URL, so that a proxy in front of the service can route the call (tested). It is written like the `Host` header for a backend (spec 003, Host and port): with the port only if it is not the default of the scheme.
- **The rest of the filter does not change.** Document, body modes, time limit and `onFailure` are those of a service in the pod.
- **The agent does not ask whether the service is there.** The manifest lists only the services of the pod under `services` (spec 005). A service of its own may be down when a bundle arrives, and `onFailure` decides. A client certificate is a credential like any other: without its value the agent refuses the bundle (spec 004, Missing values).
- **A new address needs no rollout.** Adding or removing a service of its own, or giving it another address, needs only a bundle (tested). The address stands in `cds.yaml`. The name of the cluster and the `authority` stand in the route files of the groups that use the policy. A new address, other certificates in `tls.ca`, or a client certificate that is added or removed therefore resets the rate limit counters of these groups and loads their Wasm policies again (spec 003).
- **Moving a service into the pod or out of it needs a rollout.** A service that leaves the pod is a removed local service of spec 011: first the bundle, then the pods. One that enters it is a new local service: first the pods. A definition holds in every environment, and `DEF_SERVICE_IMAGE_CONFLICT` refuses a `service` with and without `local`. Environments that move at different times need a second version of the definition with a `service` of its own.
- **Envoy's memory.** Envoy may hold on the way back what a service has collected, wherever the service runs. `spg` does not know the memory of a service of its own and does not count it (spec 011). The platform adds its budget to `resources.envoy.memory`.
- **The network.** The NetworkPolicy of spec 011 limits only incoming traffic. A platform that limits outgoing traffic opens the way itself.
- **Plain `http` is allowed** (decided, point 13). Bodies of clients then cross the network unencrypted. The page for platform teams says so and shows `https` first.

Tested with Envoy 1.40.2 and a service on TCP, first with a hand-written configuration, then with what the renderer writes (`test/e2e/render`):

| Case | Result |
| --- | --- |
| `http`, host name, `STRICT_DNS` | a request passed with `200`, a rejection came back as `400` with its body; the service read the document from `x-spg-config`; a body of 5 MiB passed, because the service accepts messages of any size (spec 003) |
| `http`, IP address, `STATIC` | the same |
| `https`, CA, host checked and sent as SNI | the same |
| `https` with a client certificate that the service requires | the same; the service saw the name of the certificate. Without the certificate: `503`; the response details say only `connection_termination` |
| Certificate for another host, or from an unknown CA | `503`; the response details name the failed check |
| `https` to a port without TLS, or `http` to a port with TLS | `503` |
| Nobody listens | `503`. With `failure_mode_allow`, a request without a body passed, and one with a body got `503`, as spec 003 says for a service in the pod |
| A host name that does not resolve | Envoy started; every request got `503` |
| The service stopped, then started again | `503`, then `200`, without a new configuration |
| A service that never answers | the request got no answer: not within 8 s with a `message_timeout` of 2 s, and not within 20 s with a `timeout` of 3 s on the gRPC service as well. A service enforces its own time limit (decided, spec 003) |

The response details stand in the line of `spg-access-log`. The line `policy_failed` has only `ext_proc_error_gRPC_error_14`, because its details end before the first `{` (spec 003, If a policy cannot run at all).

**A connection that dies without a word.** Envoy then waits for an answer that never comes, and every further call joins the wait. HTTP/2 can ask whether the peer is alive ([`connection_keepalive`](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/protocol.proto)). The clusters of these services have `connection_idle_interval: 10s` and `timeout: 5s`: if nothing has arrived for 10 s, Envoy asks before it sends the next call, and gives the connection up if no answer comes within 5 s.

Tested with Envoy 1.40.2, a service on grpc-go 1.84.0 with its default settings, and a proxy that stops forwarding:

| Case | Without a question | A question every 10 s | A question before a call |
| --- | --- | --- | --- |
| The service is well, an upload takes 60 s | `200` | `503` after 43 s | `200` |
| The connection dies under traffic | no answer | `503`, from 17 s on `200` | `503`, from 15 s on `200` |
| It dies while nothing is sent | no answer | `200` | the first call `503` after 5 s, then `200` |
| It dies with one call open, and a second one comes after 12 s | no answer | not tested | `503` for both, 5 s after the second |
| It dies with one call open, and no other comes | no answer | `503` after 16 s | no answer |

- **A policy that reads no body.** The two tables hold for one that reads a body. Without a body, Envoy ends every call after the `timeout` of the definition with `503`. That also holds for a dead connection, until Envoy gives it up (tested).
- **Why not every 10 s,** which was the first proposal: a gRPC server with default settings accepts a question every 5 minutes. It counts the ones that come too early and closes the connection at the third, with every call on it. Only an answer to a call resets the count. The service of another author has these settings.
- **What stays open.** A single call on a dead connection waits until the next one comes, like a call to a service that never answers.
- **The limit.** The count can also fill up with questions before calls: four calls begin more than 10 s apart, and the service answers none of them in the meantime. Of seven uploads of 60 s that began 11 s apart, five got `503` (tested, with the fixed windows of the library of spec 010). A service that accepts a question every 5 s passed all seven (tested). The library therefore accepts them, and the pages Publish a service image and Build a policy without the SDK name the setting.
- **Later:** more than one address per service, health checks of Envoy, and limits on the calls.

## Adopting a policy

The platform team takes these steps. None needs a release of `spg`.

1. **Review.** See below.
2. **Copy the definition** into the platform inputs and commit it. The name may change, as long as it has no `spg-`: the name of a definition belongs to the platform.
3. **Mirror, if wanted.** `oras cp` copies a module or an image into the platform's registry and keeps its digest (tested, spec 015; for an image tested with oras 1.5.0). The definition then needs only another `image`. With `--include-referrers` the author's signature comes along, and `cosign verify` accepts the copy (tested with cosign 3.1.7, for a module and an image). Without it the platform signs the copy with its own key (spec 007). A mirror also keeps the gateway independent of the author's registry.
4. **Give access.** A module: its repository in `Gateway.spec.bundle.allowedSources` (spec 011). A private registry: one entry per host in the Secret of `kubernetes.registrySecret`, which serves the agent and the image pulls (specs 004 and 011). Under Docker Compose the agent reads `compose.registryAuthFile`, and the images need the login of Docker on the machine (spec 016).
5. **Place a service.** In the pod: keep `local`, name the definition in `policyContainers` if the gateway lists them, and roll out the pods before the bundle (spec 011). On its own: remove `local` from every version with that `service`, deploy the service, and name its address in each `Environment`. If it ran in the pod before, take the service out of `resources.services`, and the definition out of `policyContainers` once no version of it keeps `local`. The bundle then goes first, and the pods without the container follow (spec 011).
6. **Check.** `spg validate`, and `spg render --validation-dir --wasm-dir` with the real module (spec 003).

What the review asks, because nothing else does:

- **The source at a commit, and how it was built.** A build with `-trimpath` gives the same module from two clones (tested, spec 015), so a platform can build it again and compare.
- **The capabilities.** Envoy enforces those of a service as far as it can and those of a Wasm module not at all (tested, spec 003). The definition must state what the code does.
- **The logs.** `spg` cannot see whether a policy logs (spec 003). A policy on the SDK shows a passing log test. Any other shows its lines from a run.
- **For a service without the library:** that it sends no `StreamedImmediateResponse` and changes no body without `modifies-body` (spec 003).
- **The signature.** `cosign verify` with the author's key, by hand. From V1 on the platform names the signer in `Environment.spec.trust` and the agent verifies each module (spec 007). Until then the digest in the definition pins the bytes, and the signed bundle pins the digest.

## The SDK

The SDK is a Go module of its own in the tool repository. It holds the helpers that lay in `internal/` and in `wasm/policy` before.

| Package | Before | Takes off the author |
| --- | --- | --- |
| `sdk/policylog` | `internal/policylog` | the JSON document as Go types; the verdicts, with a constructor for pass, reject, report and fail |
| `sdk/policylog/logtest` | `internal/policylog/logtest` | the log test: every case at all four levels, complete lines, no content of a message in the log |
| `sdk/wasmpolicy` | `wasm/policy` | the frame of a Wasm policy: the directions, one line per message, the rejection, the IDs, the catch for crashes |
| `sdk/wasmpolicy/policytest` | `wasm/policy/policytest` | runs the log test for a Wasm policy, in the emulator of the proxy-wasm SDK and against the built file |
| `sdk/extproc` | `internal/extproc` | the whole service: socket, protocol, time limit, memory budgets, data files, log lines, metrics, endpoints, `--probe`, the stop |
| `sdk/extproc/proctest` | `internal/extproc/proctest` | runs the log test for a service, and sends single requests as Envoy does |

- **Why a module of its own.** Go lets only code below the repository's path import a package below `internal/` (documented, [internal directories](https://pkg.go.dev/cmd/go#hdr-Internal_Directories)). An author could import `wasm/policy`, but its `Configure` and `Handler` named types of `internal/policylog`, whose import Go refuses. The library `internal/extproc` could not be imported at all (both tested). A `replace` counts only in the main module (documented, [go.mod reference](https://go.dev/ref/mod#go-mod-file-replace)), so the one in `wasm/go.mod` did not reach an author, and `go` then failed on the root module's version `v0.0.0` (tested).
- **Tested in a copy of the repository:** with the six packages moved into `sdk/`, the SDK passes its tests, the root module builds, and `spg-client-contract` builds and passes its tests. A Wasm policy and a service, each in a module `example.com/acme/…` outside the copy and without a `replace`, build against the version `v0.1.0-rc.1` and pass the log test with `go test`. The service answers `--probe`.
- **The author requires one module.** `go mod tidy` adds the libraries of that way as indirect lines, 3 for a Wasm policy (the proxy-wasm SDK, and wazero with `golang.org/x/sys` for `CheckWasm`) and 17 for a service (the go.mod files of the examples). Go loads only the modules a build needs (documented, [graph pruning](https://go.dev/ref/mod#graph-pruning)). The Wasm policy's `go.sum` named no gRPC module, and the service's named no proxy-wasm module (tested). The libraries of the other way still stand in the author's module graph and set the lowest version the author may choose of each (tested by the documentation session). That is accepted: nothing of them is downloaded or linked.
- **The SDK depends on nothing else of Symplegate.** Its `go.mod` has no `replace` and does not require the root module. No exported name of the SDK has a type from a package below `internal/`.
- **The root module requires the SDK** with a `replace` to `./sdk`, as it already replaces two libraries with their copies in `third_party/`. Its `go.mod` and `go.sum` then name no proxy-wasm module (tested), and the binary of `spg` links none. `go mod graph` does list the proxy-wasm SDK, because it prints every requirement of every module (both tested by the documentation session). The rule of the concept, that `spg` must not depend on the proxy-wasm SDK, therefore reads: `go.mod`, `go.sum` and the binaries of the root module name no proxy-wasm module.
- **The module in `wasm/` requires only the SDK** and the three libraries that come with it as indirect lines, with a `replace` to `../sdk`. It no longer needs the root module (tested). The decision of 2026-12-27 that `internal/` serves both modules ends with this.
- **The own policies use the SDK** like any author: `spg-client-contract`, the probe module and both validators import the packages above and nothing in their place. So every release of Symplegate tests the SDK.
- **`--probe` of the agent stays** in `internal/probe`. The SDK holds its own copy of these 45 lines below `sdk/internal/`. A test runs both copies and compares their exit codes.
- **The bytes change.** A package path is part of a binary. The module of `spg-client-contract` built from the copy differed from the one built from `main` (tested). Each module and validator therefore gets a new candidate, with a new digest in the catalog (spec 015).
- **The contract states every rule that the library enforces.** An author without the library must be able to keep them. One was missing: the library leaves out a `detail` that holds `<`, `>`, `&` or U+FFFD. Spec 003 now states the full rule. It also refuses U+FFFE and U+FFFF, which XML does not allow; the library let them pass until then (tested).
- **The line writer lies below `sdk/internal/`.** It builds the line with every fixed field. Only the two frames and the log test use it; the validators, the commands and the renderer use the types of the document and the verdicts alone (read by the documentation session). It stays internal for the first tag (decided, point 14). A name can be added in any version, and one that authors use cannot be taken back. A policy outside the limits of the frames writes its lines itself, as two of the examples do.
- **A constructor for a verdict that only reports.** `policylog.Report` joins `Pass`, `Reject` and `Fail`. Without it a policy that reports writes the struct by hand. `unchecked` has none: a policy writes it as a struct.
- **`policytest.Host.Started()`** says whether the policy started. A test of the start then imports no package of the proxy-wasm SDK.
- **A test of the built file** (proposed by the documentation session; decided, point 15). `policytest.StartWasm` and `CheckWasm` run the log test against the `.wasm` file that the author pushes, in the WebAssembly runtime that the proxy-wasm SDK brings for tests. That runtime is wazero, and `sdk/go.mod` asks for a newer version than the proxy-wasm SDK does, because the old one breaks a correct module on some Intel processors (tested, plan.md). The emulator alone runs the Go code and never the file. All cases run in one VM, as each worker of Envoy keeps one for all instances of a module: nearly all the time of a start goes into compiling the file. The log test of `spg-client-contract`, 10 cases at four levels, passed against its file in 0.9 s (tested). The file of another policy failed with the answer it gave, and one built without `-buildmode=c-shared` failed with `module closed with exit_code(0)` (tested). The helper names the build command when the file does not start. It is the one check an author has of the file without an Envoy. A tool for modules of other languages stays V1 (E-10).
- **`go 1.26.0` in `sdk/go.mod`,** the rule of 2026-12-22 (concept, Tool chain). The root module needs 1.27 for the XSD library and for `encoding/json/v2`. The packages of the SDK use neither, and `go vet` reports a name that is newer than the line. Every library that the SDK names asks for 1.26.0 or less (read from their `go.mod` files at the versions of the root module). The tests of the SDK pass with Go 1.26.0 (tested). A test fails when the line changes, so that each raise is a choice. `wasm/go.mod` keeps its line.
- **`sdk/NOTICE`.** Go puts the `LICENSE` of the repository's root into the archive of a module in a subdirectory, but not `NOTICE` (documented, [LICENSE files](https://go.dev/ref/mod#vcs-license); read by the documentation session in the source of `go`). The license wants `NOTICE` passed on (spec 013). So `sdk/` holds a copy, and `make licenses` compares it with the one in the root.
- **The name.** In this spec "the SDK" is Symplegate's. The other one is always "the proxy-wasm SDK". Spec 003 said "the SDK" for both, and follows.
- **Pinned libraries.** The SDK names the Envoy types, gRPC and its other libraries in the versions of the root module, and the proxy-wasm SDK in that of `wasm/`. Dependabot reads `/sdk` as it reads `/` and `/wasm`, and leaves to a person what it leaves there (spec 013).

### A service of its own on the library

One image runs both ways, unless its policy reads documents. The variables decide. Their names are decided (point 11).

| Variable | Effect |
| --- | --- |
| `SPG_PROC_ADDRESS` | an address such as `:8443`. The library then listens there for the gateway and opens no socket |
| `SPG_PROC_TLS_CERT`, `SPG_PROC_TLS_KEY` | PEM files with the certificate and the key. With them the library speaks TLS, without them plain HTTP/2 |
| `SPG_PROC_TLS_CLIENT_CA` | a PEM file of CA certificates. With it the library accepts only callers with a certificate of one of them |

- **The other variables stay.** `SPG_PROC_SERVICE`, `SPG_PROC_MEMORY_LIMIT` and `SPG_PROC_LISTEN` keep their meaning (spec 010). The platform's deployment sets them.
- **Half a configuration is refused** (decided, Andreas, 2027-01-01). The service does not start with only one of certificate and key, with a client CA but no certificate, with a TLS variable but no `SPG_PROC_ADDRESS`, or with one of the four variables set but empty. A mistake in the deployment would otherwise leave it without TLS, or open to every caller, and no request would show it. It does not start either with files that it cannot use: a key that does not fit the certificate, a certificate that has ended, or a file with a damaged block, which Go would leave out without a word. The message on standard error names the variable or the file. A misspelt variable is not refused, so `started` says in `data` how the service listens: `address`, `tls` and `clientCertificates`.
- **No documents.** A policy that reads documents does not start with `SPG_PROC_ADDRESS`: the agent writes them only into the pod.
- **New certificates need no restart** (decided, Andreas, 2027-01-01). The library reads the files again every minute. A new connection gets what they say then, and one that is open stays as it is. The library then writes `certificates_loaded` at `info`, with the end of the certificate in `data.notAfter`. If it cannot use the files, it keeps what it has and writes `certificates_failed` at `error`, every minute until it can, and then `certificates_loaded` again. It writes `certificates_failed` also once the certificate in use has ended. The start gives no such line. No connection resumes a TLS session: the service shows no certificate then, and the caller would go on with the old one.
- **A CA that leaves the file ends no connection at once.** A caller that is connected stays until its connection ends. Only a restart of the service locks it out at once.
- **A question every 5 s is accepted,** also without an open call (see A connection that dies without a word). Of 30 calls that began in five rounds, 11 s apart, with no answer before the last round, each got its answer; with the default settings of gRPC, calls got `503` (tested with Envoy).
- **The library does not judge who calls** (decided, Andreas, 2027-01-01). Without a client CA everyone who reaches the port can call the service and fill its memory for bodies. With one, every certificate of that CA gets in that is valid for client authentication. Run a policy service of its own therefore asks for a NetworkPolicy, or for a CA that signs only for gateways.
- **A caller that is refused leaves a line** (decided, Andreas, 2027-01-01). Its gateway then answers with `503`, or with `onFailure: allow` lets a request without a body pass unchecked (spec 003), and Envoy does not name the reason. Once a minute the library writes `handshake_failed` at `warning`, if the handshake of TLS has failed since the last look. `message` is the reason of the last failure, cut to 1024 bytes because Go quotes what the caller sent, and `data.count` is their number. So nobody can flood the log. The line also comes when a gateway refuses the certificate of the service. A connection that closes or says nothing does not count, such as the check of a load balancer.
- **A silent connection does not hold up the stop.** gRPC waits for a connection that has not begun before it ends the others, by default for up to two minutes, and everyone who reaches the port can open one. The library gives a connection 3 s to begin.
- **A connection takes new calls for about 5 minutes** (decided, Andreas, 2027-01-01). A Kubernetes Service picks a pod for each connection, and Envoy keeps one connection per thread. Without a limit, new replicas get nothing from a gateway that is connected: in 20 s, one service got 153,686 calls and two new ones none (tested with Envoy and a proxy that picks a service for each connection). The library therefore tells the gateway after 5 minutes, give or take a tenth, to open a new connection, and closes the old one once its calls have ended. No call is cut, however long it takes. With a limit of 3 s, three services shared the calls, none of 470,000 requests was lost, and 30 calls of up to 45 s each got their answer (tested with Envoy). The socket in the pod has no such limit. A service without the library has to set its own.
- **A rollout of the service needs a pause before the stop** (decided, Andreas, 2027-01-01). Kubernetes stops a pod at the same time as it takes its address out of use (documented, [Termination of Pods](https://kubernetes.io/docs/concepts/workloads/pods/pod-termination/)). If the service stops first, every new connection fails until the address is gone: in nine runs each lost thousands of requests in half a second. If the address goes first, every call that ends within 9 s of the stop gets its answer: nine runs lost none of 165,000 requests (tested with Envoy and a proxy in the place of the Kubernetes Service). A longer call fails, in most cases with `503` (spec 003, What `onFailure: allow` covers). A pause of some seconds more does not help it, because Envoy calls over its open connection until the service stops or the connection ends after about 5 minutes (tested). Run a policy service of its own therefore shows `preStop` with `sleep` of 5 s. Kubernetes has that action on by default from 1.30 (documented, [feature gate `PodLifecycleSleepAction`](https://kubernetes.io/docs/reference/command-line-tools-reference/feature-gates/)); with 1.29 a rollout can cost requests. The library does not wait by itself: every stop would take longer, also in the pod, where Envoy stops first.

### What the helpers do not cover

| Helper | Covers | Does not cover |
| --- | --- | --- |
| `sdk/wasmpolicy` | decisions by the headers of a request or a response, removing a header, the identity of the client | adding or changing a header, bodies, calls to other services |
| `sdk/extproc` | checks of a complete request, headers and body, with pass, reject and report | responses, changed headers or bodies |

A policy outside these limits keeps the contract by its own code. `sdk/policylog` still gives it the types of the document.

### Versions

| What | Rule |
| --- | --- |
| Tag | `sdk/v0.1.0`. Go finds a module in a subdirectory by a tag with the directory in front (documented, [versions and tags](https://go.dev/ref/mod#vcs-version)) |
| Fetch | `go get <repository>/sdk@v0.1.0`. Tested with a Git repository that held the tags `sdk/v0.1.0-rc.1` and `wasm/spg-client-contract/v1.0.0-rc.9`: `go` listed the one version of the SDK and built against it |
| Import path | the address of the repository at GitHub, none at a host of the project (decided, Andreas, 2027-01-01; spec 013, Home of the project) |
| Own version | the SDK does not share the version of `spg`, like modules, validators and the chart |
| Candidates | until the first release, the SDK is published only as a candidate, such as `sdk/v0.1.0-rc.1` (spec 015). The path of the module holds owner and project, so a new name changes every import |
| Private repository | while the tool repository is private, an author needs access to it and `GOPRIVATE` (documented, [private modules](https://go.dev/ref/mod#private-modules)); tested with a local Git repository |
| A tag never moves | once the repository is public, Go's module mirror can keep a version even after its tag is deleted (documented, [versions and tags](https://go.dev/ref/mod#vcs-version)) |

- **Releases around this spec.** `v0.1.0` waits for it (point 10). The tags of rc.1 do not wait, because nothing changes for a gateway that runs. That is a proposal; the release session reports on pull request #137 that Andreas agreed. The build then needs candidates of its own. The move changes the bytes of the module (tested) and of both validators (assessed: a Go binary holds the paths of its packages). So each gets a new candidate, and the catalog gets their digests. `spg` carries the catalog and gains the schema and the clusters of a service of its own, so a further candidate of `spg` follows them, `v0.1.0-rc.2` as things stand. `v0.1.0` comes after it.
- **When the candidates come.** Proposal: none of them before parts A and B are on `main` and the name is final (spec 013, F-09), because the name is in the path of the module and in the addresses of the images. The SDK comes first: the examples name a published version, and `word-filter` needs the variables of part B. The module, the validators and `spg` follow after the trial, so that their candidates hold what it corrects. They come before the demo, because `v0.1.0-rc.1` of `spg` refuses `Environment.spec.services` (read: its schema). Until then the catalog names artifacts that do not exist under the final name. No test fails for that; a tag of `spg` does (`scripts/catalog-digests.sh`). The chart gets a candidate before that `spg`, because the rename changes a key of its values (spec 015, Order of a release).
- **A tag of the SDK is checked before it is pushed.** For a module of Go the tag is the release. A check that fails after the push takes nothing back, and once the repository is public the mirror can keep the version (see the table). The plan names the steps.
- **Semantic versions.** A patch version changes no exported name. Before `v1.0.0`, a minor version may change one. The message of the tag says which (spec 015, The SDK).
- **The contract only grows** (decided, point 11). A policy ignores fields of the document that it does not know (decided, spec 003). From `v0.1.0` of `spg` on, a release adds to the contract and removes or renames nothing. The release notes of `spg` name each change to the contract under a heading of its own.
- **One version covers three APIs.** A break in `extproc` is a new minor version for the author of a Wasm policy too. The SDK stays at `v0` at least until the first release, which fixes the names (spec 015, Candidates). If it is ever split into several modules, that happens before `v1`.
- **Types of others in the API.** `wasmpolicy` and `policytest` show types of the proxy-wasm SDK, which has no tagged version, and `extproc` shows types of go-control-plane, which are pinned to Envoy. The promise of `v0` leaves these types out. What `v1` promises about them is decided before `v1`.

## The examples

Five small policies lie in the tool repository (decided, point 12), each built as an author outside it builds. They serve three ends: the pages show their files, the tests run them, and the demo proves every way with them.

| Policy | Way | Built on | What it does |
| --- | --- | --- | --- |
| `country-allow-list` | Wasm | `sdk/wasmpolicy` | passes only callers whose header `x-country` is on its list, else `403 country_not_allowed`; with `reject: false` it only logs the others |
| `response-stamp` | Wasm | the contract alone | sets the response header `x-demo-stamp` to a value of its settings |
| `json-depth-limit` | service in the pod | `sdk/extproc` | rejects a body whose JSON is nested deeper than `maxDepth` with `400 json_too_deep` |
| `request-tag` | service in the pod | the contract alone | adds the request header `x-demo-tag` for the backend |
| `word-filter` | service of its own, with TLS | `sdk/extproc` | rejects a body that holds a word of its list with `400 word_not_allowed` |

```text
examples/policies/
├── <policy>/
│   ├── go.mod, *.go            # a module example.com/policies/<policy>, without a replace
│   ├── build.sh, test.sh       # the commands of an author, a few lines each
│   ├── pack.sh                 # a module: oras push; a service: the image; its arguments say where to
│   ├── sign.sh                 # cosign sign, for the digest that pack.sh has printed
│   ├── definition/<policy>/1.0.0.yaml
│   └── deploy/                 # word-filter: kubernetes.yaml with apply.sh, compose.yaml with up.sh
└── configuration/              # platform/ and groups/: one API that uses all five
    └── verify.sh, mirror.sh    # the author's signature, and a copy in the registry of the platform
```

- **Two keep the contract by their own code,** to prove that the helpers are optional. They import no package of Symplegate, and each does something the helpers do not cover.
- **They are not part of the root module.** Each has its own `go.mod`, whose path does not start with that of the tool repository, and names the SDK by a published version.
- **The definitions hold the digests of a real run.** The trial and the demo work on a copy and write the digests of their own builds into it.
- **`configuration/` holds no copy of a definition.** `spg` reads them where they lie, with one `--platform` for each example.
- **`country-allow-list` is the definition that Write a policy definition shows** (spec 012). That page is published with an invented digest; part D lets it show the file of the example.
- **A compressed body** would pass both checks of a body unseen. `json-depth-limit` and `word-filter` therefore answer `415 media_type_unsupported`, as the validators do (spec 010).

### The consumer check

A check in the tool repository runs on every commit.

- A script copies `examples/policies/` to a directory outside the clone. It packs `sdk/` of the working tree as a version into a directory in the form of a module proxy and points `GOPROXY` at it, before the public proxy. All five then run `build.sh` and `test.sh`, the three on the SDK against this version. This is how the tests of this spec ran.
- The packed version has a name of its own, which no release has. So the hashes of the published version in a `go.sum` do not stand against it, and `go` adds the new ones with `-mod=mod` (tested). The check runs no `go mod tidy`: that fetches the modules of the tests of every library, which no other check needs, so the check would need a network (tested). Each run starts with an empty module cache, so that no run meets the version an earlier run packed.
- The check fails for an exported name with an internal type, for a `replace` in `sdk/go.mod`, for a requirement on the root module anywhere in the graph of an example, and for a `go` line in `sdk/go.mod` that the test does not expect. It fails when the `go.sum` of a Wasm example names a gRPC module, or that of a service example a proxy-wasm module. It runs in `make check`.
- It builds both Wasm examples for `wasip1` and runs `CheckWasm` against the file of `country-allow-list`. `response-stamp` imports nothing of Symplegate, so the trial alone tests its file. With warm caches the check takes about 17 s, `CheckWasm` included (measured with all five).

### The trial

A test sends requests through a gateway that runs all five policies. `make e2e-validators` runs it on every pull request that changes code, in the container of the Envoy image that also serves the validators (spec 010, plan).

1. Run `build.sh` of every example for Linux, and `pack.sh` of the two modules into an OCI image layout.
2. `spg validate`, and `spg render` with `--validation-dir` and `--wasm-dir`, for `configuration/`.
3. Start Envoy, the two services of the pod on their sockets, each as a user of its own, and `word-filter` on a TCP port with TLS.
4. Send the requests of the table and compare.

- **Why in that container.** A service opens its socket below `/var/run/spg/proc/` and nowhere else, which is the contract. The container has the paths, the users and the group of a pod. It also runs on a Mac.
- **The SDK is that of the working tree,** packed as for the consumer check. So a change of the SDK meets all three ways before it is merged, and CI needs no access to a published version while the repository is private. The demo takes the published version.
- **The trial builds no image.** It starts the binaries; `pack.sh` of a service runs in the demo.

| Request | Expected |
| --- | --- |
| `x-country: DE`, a flat JSON body | `200`; the backend receives `x-demo-tag`; the answer carries `x-demo-stamp` |
| `x-country: FR` | `403` with the code `country_not_allowed`, in the error format of spec 003 |
| `x-country: DE`, a JSON body deeper than `maxDepth` | `400` with the code `json_too_deep` |
| `x-country: DE`, a body with a word of the list | `400` with the code `word_not_allowed` |
| the first request, with `json-depth-limit` stopped | `503 policy_unavailable` |
| the first request, with `word-filter` stopped, then started again | `503 policy_unavailable`, then `200` without a new configuration |

For the first request, each of the five policies writes its line with the same request ID. Tested, 2027-01-01, with Envoy 1.40.2 on arm64: all six results and the five lines. The test takes about 9 s, and building and packing 20 s before it.

### The demo

Decided: the session that builds this spec tries it once with a demo. `make demo` runs it on one machine, with Docker Compose (spec 016) and a registry on that machine. The `spg`, the agent and the Envoy are those of a candidate, unchanged.

1. Copy `examples/policies/` out of the clone and build there. `go` fetches the SDK by its published version.
2. As the author, push the two modules and the three images to the registry with `pack.sh`, and sign each digest with `sign.sh` and a key pair of the demo.
3. As the platform, check each signature with `verify.sh`, copy the policy to repositories of its own with `mirror.sh`, check the signature there too, and write the digests into the definitions, for `word-filter` into its `compose.yaml`.
4. `spg validate`, `spg render`, `spg bundle` and `spg push`. The `Gateway` allows the repository of the modules.
5. `spg workload render --format compose`, and start the file together with the Compose service of `word-filter`, with `up.sh`. The agent pulls the bundle and both modules from the registry, and Docker the images.
6. Send the requests of the trial and compare.

- **The registry has two fronts.** Docker and `spg push` speak plain HTTP only with a registry on their own machine, and the agent speaks only TLS. Two containers therefore serve one volume: one at `localhost:5003`, and one with a certificate in the network of the gateway, as `registry.example.com`. `Gateway.spec.agent.ca` names the CA.
- **The services come from `localhost:5003`.** Docker pulls them, and it cannot resolve `registry.example.com`. In the copy, the definitions of the two services in the pod and the `compose.yaml` of `word-filter` name that address. The modules keep theirs.
- **The platform changes the configuration in few places:** the image of the agent, its `ca`, the address of the backend, the port of the Compose tests, and a name for the gateway that no other on the machine has. `make demo` and `make compose` therefore run one after the other.
- **No public log.** cosign writes into the log of Sigstore by default, also with a key pair. The demo signs with an empty signing configuration and verifies with `--rekor-threshold=0`, as spec 007 does. The scripts keep the default and name both flags, and the demo passes them on.
- **The demo names the candidate.** If an example needs a newer `spg`, the same pull request raises the version. `SPG_DEMO_SPG` and `SPG_DEMO_AGENT` name others, for a run before the release.
- **Access in CI.** While the repository is private, the job reads the SDK and the binary of `spg` with its token, and the image of the agent with the right `packages: read`.

The demo also runs in the job that tests Compose, before those tests restart Docker.

**Tested,** 2027-01-01, with `spg` and agent `v0.1.0-rc.2`, `sdk/v0.1.0-rc.1`, Envoy 1.40.2, Docker Engine 29.10.2, cosign 3.1.7 and oras 1.5.0, on arm64:

- All three ways work, with artifacts that the published programs do not know. The six results and the five lines are those of the trial.
- The agent pulled the bundle and both modules from a registry with TLS and a CA of its own. Docker pulled the three images.
- The signatures of the modules and of the images were valid at the author's repositories, and after `mirror.sh` at those of the platform too.
- The gateway served 14 s after `up.sh` began. The whole demo took 53 s.

**In Kubernetes,** the same artifacts ran once by hand, in kind with Kubernetes 1.37, both namespaces under the Pod Security Standard `restricted` (tested, 2027-01-01):

- The pod started with the author's images of `json-depth-limit` and `request-tag`, from the output of `spg workload render --format kubernetes`. `word-filter` started from `apply.sh` and a Secret with its certificate. The results and the lines were the same.
- With `word-filter` scaled to zero, the answer was `503 policy_unavailable`. Once it was back, requests passed again without a new configuration.
- During a rollout of `word-filter`, 120 requests in a row got `200`.
- Its NetworkPolicy let the pods of the gateways in, and neither another pod of their namespace nor one of another namespace. The port of the probes was closed to all three.

What failed on the way:

- One registry for all does not work on one machine, hence the two fronts.
- `up --wait` waited 30 s for the first health check of `word-filter`. Its `compose.yaml` now has a `start_interval`.
- cosign refuses `--tlog-upload=false` together with its default signing configuration, and oras calls `-r` deprecated.
- The environment of the examples has a secret store of type `env`, which is for local runs. `spg workload render` refuses it for Kubernetes with `WORKLOAD_SECRET_STORE`, so a platform sets `file` or `vault` there.

## Documentation

The pages belong to spec 012 and keep its page types and writing rules. Authors read the first group, platform teams the second. Their sources are the specs, not `docs/runtime`, which is older than spec 003.

| Page | Path | State | Says | Shows |
| --- | --- | --- | --- | --- |
| Choose how to build a policy | `docs/guides/custom-policies/choose` | changed | the three ways to run a policy, and who chooses | – |
| Build a Wasm policy | `docs/guides/custom-policies/wasm` | outline today | a module in a repository of your own, with `sdk/wasmpolicy`: create the module, write the policy, build, test | `country-allow-list` |
| Publish a Wasm module | `docs/guides/custom-policies/publish-wasm` | new | Packing a module: the push, the digest, the fixed date, the limits, the signature, the definition file | `country-allow-list` |
| Build a policy as a service | `docs/guides/custom-policies/local-service` | outline today | a service with `sdk/extproc`, and what its image must keep to | `json-depth-limit` |
| Publish a service image | `docs/guides/custom-policies/publish-service` | new | the image, its digest, the health check, the signature, the definition with `local`, the variables for a service of its own, and how often it must accept a question of Envoy | `json-depth-limit`, `word-filter` |
| Build a policy without the SDK | `docs/guides/custom-policies/without-sdk` | new | the rows of The contract is the only requirement, step by step, and that the whole contract stands on Custom policy contract; for a service of its own, how often it must accept a question of Envoy, and that it must end its connections from time to time | `response-stamp`, `request-tag` |
| Log from a policy | `docs/guides/custom-policies/logging` | outline today | the lines, the log test, and how a policy without the SDK shows them | `country-allow-list`, `request-tag` |
| Adopt a policy from another repository | `docs/guides/platform/adopt-a-policy` | new | the steps and the review of Adopting a policy | `country-allow-list` |
| Run Wasm policies | `docs/guides/platform/run-wasm-policies` | new | sources and credentials, what the agent pulls and checks, a mirror, a new version, the limits, what a failure does, where the lines are | `country-allow-list` from the author's registry; from a mirror; a new version; `response-stamp` |
| Add a service to the pod of the gateway | `docs/guides/platform/services-in-the-pod` | new | `local`, `policyContainers`, resources, user and volumes, the variables, the probes, the order of a rollout, a new version, Kubernetes and Compose | `json-depth-limit` on Kubernetes; on Compose; `request-tag` next to it |
| Run a policy service of its own | `docs/guides/platform/services-of-their-own` | new | the deployment with its `preStop`, who may call the service, `Environment.spec.services`, TLS, the client certificate and their renewal, the line `handshake_failed`, time limit and `onFailure`, what such a service does not get, a change without a rollout | `word-filter` with TLS on Kubernetes and on Compose; `json-depth-limit` moved out of the pod |
| Custom policy contract | `reference/custom-policy-contract` | published, changed | the table of Three ways to run a policy; variables, volumes, endpoints; the recorded documents in place of the typed one; that the helpers are optional | the document of each example |
| SDK | `reference/sdk` | new | the packages, what each covers and does not, the versions | – |
| Environment | `reference/resources/environment` | changed | `services` | the entry of `word-filter` in `configuration` |

- **Each page for platform teams answers the same five questions** (decided, in substance): what pins the artifact, who verifies its signature and when, what the definition must hold, what the platform sets, and what the policy is handed. The table of Three ways to run a policy is the source.
- **Custom policy contract is published.** It names the packages of the SDK already. Its typed document of `spg-client-contract` breaks rule 1 and gives way to the recorded documents of the examples. The fields of `contracts` then stand in its table only, because no example needs them.
- **Two guides exist as drafts** in the documentation session: Build a Wasm policy and Log from a policy. They build the module in a clone, below `wasm/policies/`. The build of this spec rewrites them for a repository of one's own and keeps what holds: the push with oras and the fixed date. The output of the log test gives way to what the test checks, because no test records it and rule 1 forbids typing it.
- **Pages that exist follow.** Deploy to Kubernetes names definitions in `policyContainers`, and it and Import and adapt the policy catalog link the new pages. The other published pages that change stand in the tasks of spec 012.
- **Published with the feature** (spec 012, D-04). Until then a page is an outline.

## The documentation tests itself

Decided: the documentation tests itself against the examples. Spec 012 already runs the commands of `spg` that a page shows and compares their output (Checks, 4). These rules extend that to builds, packing and requests.

1. **A page types nothing.** Every command, file and output on the pages of this spec comes from a file, through the shortcodes `example`, `output` and `written`. A test of the site fails for a fenced block on these pages that is no diagram.
2. **Commands are scripts.** What a reader types stands in a script of the examples, and the page shows the script (decided, Andreas, 2027-01-01, also for cosign, `oras cp`, `kubectl apply` and `docker compose up`). The checks run these files as they are: the consumer check `build.sh` and `test.sh`, the trial `build.sh` and `pack.sh` of the modules, the cluster tests `apply.sh` as a server-side dry run, and the demo `build.sh`, `pack.sh`, `sign.sh`, `verify.sh`, `mirror.sh` and `up.sh`. A flag that only a check needs is an argument of the check.
3. **Answers are recorded.** The trial writes each answer of its table, and the line of each policy for the first request, into files below `site/examples/external-policies/trial/`, with times and IDs replaced by fixed values. It fails if a file differs from the committed one. `SPG_UPDATE_GOLDEN=1 make e2e-validators` rewrites them, and the message of the failure names that command. The document that each policy gets needs no Envoy: a test of `spg` writes it, formatted, below `site/examples/external-policies/documents/`, and `make golden-update` rewrites it.
4. **`spg` runs as before.** `site/examples/external-policies/commands.yaml` holds the commands of `spg` against `examples/policies/configuration/`, which the test of spec 012 runs on every pull request. The test copies `examples/policies/` into each fresh copy of the example, so a command reads the configuration and the five definitions where the trial reads them: `--platform configuration/platform --source configuration/groups --platform country-allow-list/definition` and so on.
5. **Nothing is left over.** Every example is shown by a published page, and every page of the table above that names an example shows a file of it. A test of the site checks both.
6. **A change to an example counts as code.** `examples/` and `site/examples/external-policies/` start the trial in CI, also in a pull request that otherwise changes only documents.

## Acceptance criteria

1. A Go module whose path does not start with the path of the tool repository, and whose `go.mod` has no `replace`, requires the SDK by a version, builds a Wasm policy for `wasip1` and passes the log test with `go test`.
2. Such a module builds a service on `sdk/extproc`, passes the log test, and its binary answers `--probe` with 1 while nothing listens.
3. `sdk/go.mod` has no `replace`, no requirement on the root module and the line `go 1.26.0`. No exported name of the SDK has a type from a package below `internal/`. The consumer check fails if one of these is broken.
4. `internal/policylog`, `internal/extproc` and `wasm/policy` no longer exist. `spg-client-contract`, the probe module and both validators import the SDK.
5. `go.mod` and `go.sum` of the root module name no proxy-wasm module, and `spg` and `spg-agent` link none. The `go.sum` of `country-allow-list` names no gRPC module, and that of `json-depth-limit` no proxy-wasm module.
6. `go get <repository>/sdk@<version>` works from a copy of the examples outside the clone, for the tag `sdk/<version>` of a commit on `main`.
7. An `Environment` with `services` passes `spg validate`. A path in `url`, `tls` with `http`, and an entry that no definition without `local` names each give their finding. A use of the policy in an environment without the entry is `RENDER_SERVICE_ADDRESS`.
8. For a service of its own, `cds.yaml` holds the cluster `service---<name>---<12 hex>` with the address, HTTP/2 and, with `https`, the checks of the table; the filter names the host as `authority`. The manifest holds a client certificate under `credentials`. `spg workload render` writes no container for it, and the manifest lists it nowhere under `services`.
9. A definition without `local` whose `configSchema` marks a file is `DEF_ADAPTER_SCHEMA`.
10. With Envoy, a service of its own gives every result of the table under A service of its own, and a connection that dies silently is given up 5 s after the first call that follows 10 s of silence. A new address loses no request that ends within `drainTime`.
11. A service on `sdk/extproc` with `SPG_PROC_ADDRESS` listens on TCP, with and without TLS, refuses a caller without a certificate when a client CA is set, and passes the log test. It does not start with half a configuration, uses new certificates without a restart, names the reason when it refuses a caller, ends a connection after about 5 minutes without cutting a call, and loses no request that ends within 9 s when it stops after its address has left.
12. The trial gives the six results of its table, and the five policies each write a line for the first request with the same request ID.
13. The demo gives the same results with an `spg`, an agent and an Envoy that know nothing of the examples, and with artifacts that the agent and Compose pull from a registry.
14. The definitions of the examples pass `spg validate`. Without the entry in `bundle.allowedSources`, each Wasm policy gives one `GATEWAY_SOURCE`.
15. `response-stamp` and `request-tag` import no package of Symplegate.
16. After the move, every test of the tool repository passes, and each module and validator has a new candidate whose digest stands in the catalog.
17. The pages of Documentation are published. None holds a typed command, file or output. A changed script, answer, log line or document of an example fails a test until the page's file follows.
18. Each page for platform teams states the digest, the signature, the definition, the settings of the platform and what the policy is handed, for its way of running a policy.
19. `policytest.CheckWasm` passes for the built file of `country-allow-list`. It fails for the file of another policy, and for a file built without `-buildmode=c-shared` it names the build flags.
20. `sdk/NOTICE` equals the `NOTICE` in the root, and `make licenses` fails when it differs.

## Alternatives considered

| Alternative | Why not |
| --- | --- |
| Leave the helpers internal and document only the contract | every author writes the protocol and the lines again; the platform reviews that code each time; nobody outside can run the log test |
| Names of its own in `wasm/policy` that stand for the internal types | an author still needs the root module, at a version that `wasm/go.mod` reaches only through its `replace`; it does nothing for `internal/extproc` |
| Public packages in the root module | the helpers would share the version of `spg`, and every author would require all of `spg`; a Wasm helper there makes `spg` name the proxy-wasm SDK, which the concept excludes |
| Three modules: log, Wasm, service | three tags and requirements between them; graph pruning already keeps the libraries of one way out of the other (tested) |
| The version of the SDK in the line `config_loaded` | the line is written at `debug`, and the default level is `info` (read: `wasm/policy/policy.go`, `internal/extproc/config.go`, spec 003); the own policies would state `v0.0.0`, because they build with a `replace` (tested by the documentation session) |
| The line writer as a public package | six more names to keep, used by nobody but the frames today; it can become public when an author needs it |
| A repository of its own for the SDK | the contract changes with the renderer; one pull request should change both, and the own modules should test the SDK |
| A workspace file (`go.work`) in place of `replace` | the root module has `replace` lines already, and release builds would need the workspace too |
| The examples in a repository of their own | the pages could not show their files, and a test of the tool repository could not hold the pages to them; the consumer check and the demo build them outside the clone |
| The address of a service in the definition | one definition could not serve two environments |
| An entry in `services` that wins over `local` in one environment | the pod, `policyContainers` and the agent's check would depend on the environment; a platform removes `local` instead |
| Data files for a service of its own | the agent would have to publish files of the bundle to another pod; the first policy that needs it brings the design |
| Typed examples on the pages, checked by review | a page then differs from what runs as soon as a script changes |
| An import command for foreign definitions | rejected for `--from` on 2026-12-29; copying one file needs no command |

## Changes needed in other specs

| Spec | Change | State |
| --- | --- | --- |
| concept | features E-02, E-10, E-15 and E-16; open decision 33; Choosing an Implementation Type names who decides and the service of its own; Repositories, Layout of the Tool Repository and Versions and Releases get the SDK and the examples | in this pull request |
| 007 | the inventory names a third party as the producer of a module and of the image of a service | in this pull request |
| 001 | `Environment.spec.services` in the schema and the text; `ENV_SERVICE_TLS` and `ENV_SERVICE_UNUSED` in the findings; the lists of named files, named entries, rules that run once and what `--changed-files` selects | with the implementation: a test counts the codes of its table |
| 003 | Logging of custom policies names the lines of the certificates; External services gets the address, the cluster, `authority` and the rule for files, also where `DEF_ADAPTER_SCHEMA`, the cluster limits, the placeholders and the file subscriptions are described; the phase of E-02; How the rule is enforced names the packages of the SDK; the full rule for `detail`; "the proxy-wasm SDK" wherever it means that one | with the implementation |
| 010 | Library for local services names `sdk/extproc` and the variables of A service of its own on the library; the plan and the tasks follow | with the implementation |
| 012 | the rows of the pages above, with Custom policy contract as a published page; Checks, 4 names the rules of The documentation tests itself; the shortcode `example` reads `examples/policies/`; Out of scope names the SDK; 107 pages; the keys `source` and `recorded` of `commands.yaml`, in the spec and its plan | done before the build |
| 015 | the tag family `sdk/v…` with its checks before the push and a job of its own in the workflow (plan, Release); a row for the SDK in the table of What a release publishes; Order of a release, Candidates and The first release name the SDK, the new candidates of the module and the validators, and the further candidate of `spg`; the ruleset for tags in its tasks gets the pattern `sdk/*` | with the implementation |
| 013 | Dependabot reads `/sdk`; `sdk/NOTICE` and its check in `make licenses` | with the implementation |
| 004, 005 | a client certificate can belong to a service of its own; a new address makes a new cluster; `spg push` leaves out `ENV_SERVICE_UNUSED` | with the implementation |
| 011 | Envoy's memory does not count a service of its own | with the implementation |
| 004, 016, plan of 001 | the plans name `sdk/extproc`, the copy of the probe and the checks of `sdk/` | with the implementation |
| 002, 014 | none | – |

## Open questions

Andreas answered five of the eight questions on 2026-12-31; they are points 11 to 15 at the top. On 2027-01-01 he decided the import path (Versions). He set the other two aside for later:

1. **A public copy of the examples.** Once the project is public, a template repository could mirror `examples/policies/`. Proposal: later; the pages show the files either way.
2. **Another language.** An example in Rust would prove that the contract needs no Go. Proposal: after the MVP, with the test for finished modules (E-10).
