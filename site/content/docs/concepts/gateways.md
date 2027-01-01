---
title: "Gateways and workloads"
description: "Which APIs a gateway serves and what runs in its pod."
weight: 9
---

A gateway is two things that change at different times: the bundle, which holds its APIs, and the workload, which runs it. A change to an API changes only the bundle, and the running pods load it. A change to the platform, such as a new Envoy, changes the workload and replaces the pods.

```text
platform/ + groups/ ──► spg render, bundle, push ──► registry ──► agent in the pod
platform/           ──► spg workload render     ──► Helm, Argo CD, Flux, kubectl ──► pod
```

## Which APIs a gateway serves

The platform team writes a [Gateway](/reference/resources/gateway/) below `platform/`. Its selector chooses APIs by their labels, as a binding does. Here `edge` serves the APIs that are reachable from outside, and `internal` all others:

{{< tabs >}}
{{< tab name="edge" >}}
{{< example "gateways/platform/gateways/edge.yaml" >}}
{{< /tab >}}
{{< tab name="internal" >}}
{{< example "gateways/platform/gateways/internal.yaml" >}}
{{< /tab >}}
{{< /tabs >}}

The API teams decide nothing about gateways. They set labels such as `exposure`, and the selectors of the platform do the rest. An API can be served by two gateways. It then has the same host and policies on both.

## Bundles

A gateway without `bundles` has one bundle per environment, with every API it serves. With `bundles`, each entry is a bundle with pods of its own. Here `edge` serves `billing` from the pods of `finance` and `sales` from those of `sales`. spg gateway list prints one line per gateway, environment and bundle:

{{< output "gateways/list" >}}

The split stands in Git, so spg can check it. An API that the gateway serves but no bundle holds is an error. A new top-level group therefore needs a line in `bundles`. [Define gateways](/docs/guides/platform/gateways/) shows how to split.

Each bundle has a repository of its own: `bundle.repository` with the name of the bundle appended. The agent follows the tag of its environment there, such as `prod`, and refuses a bundle with another name than its own.

## What runs in the pod

```text
Pod
├── service-body-check-1-0-0   one container per local service, sorted by name
├── gateway-agent
└── envoy
```

- **Envoy** receives the requests of clients and passes them to the backends. [How a request passes the gateway](/docs/concepts/request-flow/) follows one request.
- **The agent** loads the bundle from the registry, inserts the secrets and gives the files to Envoy. It also serves the metrics and the health of Envoy. See [Agent](/reference/agent/).
- **A local service** runs the code of a policy in a container of its own, such as a check of request bodies. Its definition has a `local` block with image and digest. The gateway calls it through a socket in the pod. See [Choose how to build a policy](/docs/guides/custom-policies/choose/#service).

Every pod runs every local service of the platform, so the first API that uses one needs no new pod. `policyContainers` limits them per bundle.

## The start order

The local services start first, then the agent, then Envoy. Kubernetes starts each one only when the one before it has started.

- The agent checks that the socket of each service exists before it gives the first bundle to Envoy.
- Envoy starts only when the agent has given it its configuration. A pod takes traffic only once both are there.
- If a service does not start, the new pod does not start either, and the old pods keep serving.

On shutdown the order turns around. Envoy drains for `drainTime` and stops. Then the agent stops, and then the services. A request that Envoy still finishes can still use a service.

## What each container may do

Each container runs as a user of its own, with a read-only root file system, no capabilities and no way to gain privileges. The pod meets the Pod Security Standard `restricted`.

- Only the agent has a token of the ServiceAccount, and only when the secret store is a Vault.
- A local service sees no secret, no token and no file of Envoy. It cannot replace the socket of another service.
- Envoy reads the files that the agent writes, and finds no token.

## Related pages

{{< next-steps "docs/guides/platform/gateways" "docs/guides/platform/deploy-kubernetes" "reference/resources/gateway" "docs/concepts/delivery" >}}
