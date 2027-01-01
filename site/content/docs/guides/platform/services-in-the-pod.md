---
title: "Add a service to the pod of the gateway"
description: "Run a policy service next to Envoy, on Kubernetes or with Compose."
weight: 12
---

Run the service of a policy in a container of its own, next to Envoy, in every pod of a gateway. Here the gateway `main` runs the [local services](/docs/overview/terms/#local-service) `json-depth-limit` and `request-tag`, on Kubernetes and with Docker Compose.

## What you need

- A definition of type `extProc` with a `local` block for each service. See [Adopt a policy from another repository](/docs/guides/platform/adopt-a-policy/).
- The image of each service, in a registry that your cluster or your machine can pull from.
- A gateway, on a cluster with Kubernetes 1.29 or newer, or on a machine with Docker Compose. See [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/) and [Docker Compose](/reference/cli/spg-workload-render/#docker-compose).

## Steps

{{% steps %}}

### Check the definitions

{{< tabs >}}
{{< tab name="json-depth-limit" >}}{{< example "policies/json-depth-limit/definition/json-depth-limit/1.0.0.yaml" >}}{{< /tab >}}
{{< tab name="request-tag" >}}{{< example "policies/request-tag/definition/request-tag/1.0.0.yaml" >}}{{< /tab >}}
{{< /tabs >}}

- `local` says that the service runs in the pod, from `image` and `digest`. The pod starts `image@digest`, so the tag does not count.
- `local.resources` gives the CPU and the memory of its container.
- `service` names the container and its socket. It carries the version of the image, as `json-depth-limit-1-0-0`, so that a new image can run next to the old one.
- `needs`, `timeout` and `onFailure` say what the service gets, how long it may take, and what happens when it fails.

Definitions that name the same `service` must name the same image and digest. spg reports another one, or a `local` block in only some of them, as [`DEF_SERVICE_IMAGE_CONFLICT`](/reference/findings/#DEF_SERVICE_IMAGE_CONFLICT).

`json-depth-limit` is built on the SDK. `request-tag` keeps the contract by its own code. The pod runs both the same way.

spg and the agent check no signature of an image. The agent checks only that the socket of each service exists. An admission controller of your cluster can check the signature when a pod starts. With Docker Compose, check each image before you start it, as [Review the policy](/docs/guides/platform/adopt-a-policy/#review-the-policy) shows.

### Choose the pods that run them

Without `policyContainers`, every pod of every gateway runs every local service. The gateway `main` lists the two definitions:

{{< example "policies/configuration/platform/gateways/main.yaml" >}}

- `policyContainers` names definitions, without a version. The pods run the service of each of their versions.
- If no version of a definition there has `local`, spg reports [`GATEWAY_POLICY_CONTAINER`](/reference/findings/#GATEWAY_POLICY_CONTAINER).
- An API that uses a local service that the pods of its bundle do not run is [`GATEWAY_SERVICE_MISSING`](/reference/findings/#GATEWAY_SERVICE_MISSING).

### Size the containers

- `local.resources` of the definition sets the CPU and the memory of the container. `resources.services` of the [gateway](/reference/resources/gateway/) wins over it, by the name of the service. Without either, a service gets 250m of CPU and 512 MiB.
- Memory is request and limit. A service on the SDK holds bodies up to a quarter of it at the same time.
- Envoy gets a quarter of the memory of each service on top of its own, because it may hold the same bytes again on the way back. Below 256 MiB plus these quarters, spg reports `GATEWAY_ENVOY_MEMORY`.

[Memory and CPU](/docs/guides/platform/deploy-kubernetes/#memory-and-cpu) lists the defaults of the other containers.

### Render the workload

The formats for Kubernetes refuse a secret store of type `env`. So here the environment `prod` has a Vault. It also names the address of `word-filter`, which runs outside the pods:

{{< change "external-policies/validate-prod/configuration/platform/environments/prod.yaml" >}}

{{< output "external-policies/validate-prod" >}}

`--format containers` writes the containers of the pod:

{{< output "external-policies/containers" >}}

Each service gets a container `service-<service>`. The pod gives it:

- **A start before the others.** Kubernetes starts the services as sidecars, then the agent, then Envoy. The agent gives Envoy no bundle before the socket of each service exists.
- **A user of its own,** 10101 for the first service by name and 10102 for the next, in the group 101. spg numbers users and ports in the order of the names, so a new service can shift them.
- **The rules of the pod:** a read-only root file system, no capabilities, no token and no secret.
- **Three variables.** `SPG_PROC_SERVICE` is the name of the service. `SPG_PROC_MEMORY_LIMIT` is the limit of its memory, in bytes. `SPG_PROC_LISTEN` is the address of `/ready`, `/healthz` and `/metrics`, from port 8091 on.
- **Two volumes.** The service opens its socket in `/var/run/spg/proc/`. It reads the [data files](/docs/overview/terms/#data-file) of its settings below `/etc/spg/files/`, which the agent writes.
- **Two probes.** The startup probe asks `/ready` every 2 seconds, for up to 30 minutes. The liveness probe asks `/healthz`.

Install the workload as [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/#install-it) shows.

### Roll out the pods, then the bundle

A new local service, or a new entry in `policyContainers`, needs its pods before the bundle that uses it. If the bundle comes first, the agents refuse it with `AGENT_SERVICE_MISSING`. They keep their configuration until the new pods run. To remove a service, go the other way round: the bundle first, then the pods. See [Workload and bundle together](/docs/guides/platform/deploy-kubernetes/#workload-and-bundle-together).

With every call, a service gets the JSON document of its instance, in the gRPC metadata `x-spg-config`. This is the document of `json-depth-limit` on the API `invoices` in `test`:

{{< example "external-policies/documents/json-depth-limit.json" >}}

`timeoutMs` and `onFailure` come from the definition, and `maxRequestBytes` from the size limits of the route, 1 MiB without one. A setting with `x-type: file` holds the path of its data file. A service gets no credentials. [Custom policy contract](/reference/custom-policy-contract/#the-document) lists the fields.

{{% /steps %}}

## Check that it works

A body nested deeper than `maxDepth` gets `400` with the code `json_too_deep`:

{{< example "external-policies/trial/answers/deep-body.http" >}}

A service writes its lines to standard output of its container, here `service-json-depth-limit-1-0-0`. This is its line for a flat body that passed:

{{< example "external-policies/trial/lines/json-depth-limit.json" >}}

`runtime` is the name of the service. [Lines of a service](/reference/log-formats/#lines-of-a-service) says more.

## When a service fails

With `onFailure: deny`, the client gets `503` with the code `policy_unavailable`. Here `json-depth-limit` did not run:

{{< example "external-policies/trial/answers/without-json-depth-limit.http" >}}

With `onFailure: allow`, the request goes on unchecked, as long as no part of a body that the service reads has arrived at the gateway. After that, the client gets `503` either way.

If a service does not start, a new pod does not start either, and the old pods keep serving.

## With Docker Compose

spg workload render writes the same containers into a Compose file:

{{< output "external-policies/compose" >}}

{{< written "external-policies/compose/gateway.yaml" >}}

- Each service gets the same user, variables and volumes as in a pod. The container `spg-volumes` prepares the volumes before the others start.
- Docker pulls the images with the login of the machine.
- A new workload replaces the containers, which interrupts traffic. See [Docker Compose](/reference/cli/spg-workload-render/#docker-compose).
- Compose starts the agent only when every service is healthy, and Envoy only when the agent is. Docker asks the health check of the image every 2 seconds while a service starts.

So the image of each service needs a `HEALTHCHECK`, or `up` fails. The image of `json-depth-limit` asks the service itself:

{{< example "policies/json-depth-limit/Dockerfile" >}}

## A new version

The author of a new image gives it a new `service`, such as `json-depth-limit-1-1-0`, in a new version of the definition. While both versions lie in your platform inputs, the pods run both services:

1. Add the definition of the new version, and roll out the pods.
2. Deliver the bundle. Entries such as `json-depth-limit@1` move to the new version.
3. Delete the definition of the old version once no entry names it. Deliver the bundle, then roll out the pods without the old container.

A new version of the definition with the same image keeps its `service`, and needs only a bundle.

## Related pages

{{< next-steps "docs/guides/platform/deploy-kubernetes" "docs/guides/platform/services-of-their-own" "docs/concepts/gateways" "reference/custom-policy-contract" >}}
