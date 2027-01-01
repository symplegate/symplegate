---
title: "Deploy to Kubernetes"
description: "Produce the workload of a gateway and install it."
weight: 10
---

Run spg workload render once per bundle and install what it writes with the [Helm chart](/reference/helm-chart/). The pods then load their bundle from the registry by themselves. Here the gateway `main` runs the bundle `finance` in `prod`.

## What you need

- A gateway in the platform. See [Define gateways](/docs/guides/platform/gateways/).
- A cluster with Kubernetes 1.29 or newer. The local services and the agent run as sidecars, which Kubernetes starts by default from 1.29 on.
- Helm 3 or Helm 4. [Other formats](#other-formats) work without it.
- A GitHub account that can read the [repository](https://github.com/symplegate/symplegate), and a [classic token](https://github.com/settings/tokens) of this account with the scope `read:packages`. The chart and the images of Symplegate are private.
- A namespace for the gateways. The pods meet the Pod Security Standard `restricted`, so the namespace may enforce it.
- The bundle in the registry, pushed by your pipeline with [spg push](/reference/cli/spg-push/). Until it is there, the pods wait.

## Steps

{{% steps %}}

### Give the agent its secrets

The agent reads the secrets from the store of the environment. With a Vault, it logs in with a token of the ServiceAccount of its pod:

{{< example "deploy-kubernetes/platform/environments/prod.yaml" >}}

- The Vault role, here `gateway-agent`, must accept the ServiceAccount `symplegate-main--finance`, or the one that `kubernetes.serviceAccount` names. [Define environments and the secret store](/docs/guides/platform/environments-and-secrets/#let-the-pods-log-in) creates the role.
- `auth.audience` sets the audience of the token. If the role names an audience, the two must be equal.
- With a store of type `file`, the secrets lie in a volume that you name in `kubernetes.credentialsVolume`, such as `{ secret: { secretName: gateway-credentials } }`. The pod mounts it at `pathPrefix`.

An `env` store is for runs on your machine with [Docker Compose](/reference/cli/spg-workload-render/#docker-compose). The formats for Kubernetes refuse it.

If the images or the bundles need a login, create a Secret of type `kubernetes.io/dockerconfigjson` and name it in `kubernetes.registrySecret`. The agent uses it for the registry, and Kubernetes for the images. [Run Wasm policies](/docs/guides/platform/run-wasm-policies/) shows what the agent loads with it.

### Render the workload of each bundle

spg gateway list prints the bundles of the environment, one per line:

{{< output "deploy-kubernetes/list" >}}

Render each of them:

{{< output "deploy-kubernetes/helm-values" >}}

The report names the overrides that spg merged. The file holds everything about the pod: its containers, volumes, names and ports.

### Install it

The chart lies in the registry `ghcr.io`. Log in with the name of your GitHub account, and with the token as the password:

```bash
helm registry login ghcr.io
```

Then install it:

```bash
helm upgrade --install symplegate-main--finance oci://ghcr.io/symplegate/charts/symplegate --version 0.1.0-rc.2 --namespace gateways -f finance.yaml
```

You get a ServiceAccount, a Deployment, a Service and a NetworkPolicy, all called `symplegate-main--finance`.

If several bundles or gateways name the same `kubernetes.serviceAccount`, create that ServiceAccount yourself and set `serviceAccount.create: false` in every release. Helm gives a resource to one release only.

The Deployment takes an old pod away only when a new one is ready. A new pod is ready once the agent has given Envoy the bundle. Point the load balancer at the Service, or at an Ingress that you add, for the hosts of the bundle. `spg gateway list --format json` with `--source` lists them.

### Set what your cluster decides

Write your options into a second file, such as `options.yaml`:

```yaml
service:
  type: LoadBalancer
podDisruptionBudget:
  create: true
```

Run the same command with `-f options.yaml` at its end. [Helm chart](/reference/helm-chart/#options) lists every option. None of them changes a container.

{{% /steps %}}

## Other formats

The containers are the same in every format.

### Without Helm

`--format kubernetes` writes the four resources of the chart as plain manifests:

{{< output "deploy-kubernetes/kubernetes" >}}

They name no namespace. Apply them:

```bash
kubectl apply -n gateways -f symplegate-main--finance.yaml
```

### With a chart of your own

A chart of yours takes the same values file. Take its keys over once in the template of the Deployment. An excerpt:

```yaml
{{- $g := required "pass the values file of spg workload render" .Values.symplegate }}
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

Then install the chart with `-f finance.yaml`. Helm 3 and 4 give the same pod. Your chart needs four more things from the file:

- `symplegate.pod.serviceAccountName` is the name of the ServiceAccount, which must exist.
- `symplegate.replicas`, if the gateway sets it, is the number of pods.
- `symplegate.service.port` is the port of the Service.
- `symplegate.networkPolicy.ingress` holds the rules of the NetworkPolicy.

### On a Deployment that you cannot change

`--format kustomize-patch` writes a patch for a Deployment called `symplegate-main--finance`, whose Envoy container is called `envoy`:

{{< output "deploy-kubernetes/kustomize-patch" >}}

Name it in the `kustomization.yaml` of the Deployment. An excerpt:

```yaml
resources: [deployment.yaml]
patches:
  - path: patch.yaml
```

The patch puts the sidecars in front of the init containers that the Deployment has, and replaces image and arguments of Envoy. It also sets `automountServiceAccountToken: false` for the whole pod, so a container of yours that needs a token must mount one itself. Add the ServiceAccount that the patch names and a NetworkPolicy yourself.

### With tooling of your own

`--format containers` writes the same map as `helm-values` without the key `symplegate`.

## Network and metrics

| Port | Serves | Reachable from |
| --- | --- | --- |
| `listener.port`, 8080 by default | the requests of clients | everywhere |
| 8081 | `/metrics` of the agent and `/envoy/metrics` of Envoy | the namespaces in `kubernetes.monitoringNamespaces` |
| 8091, 8092, … | `/metrics` of each local service | the same namespaces |
| 8082 | the drain of Envoy, for Kubernetes only | no other pod |

The NetworkPolicy opens the ports this way. The output has no scrape settings, such as annotations, because they depend on your monitoring. See [Monitor with metrics](/docs/guides/operations/metrics/).

## Memory and CPU

| Container | CPU | Memory |
| --- | --- | --- |
| `envoy` | 1 | 512 MiB plus a quarter of the memory of each local service |
| `gateway-agent` | 100m | 320 MiB |
| `service-<service>` | 250m | 512 MiB |

These are the defaults. `resources` in the gateway changes them, and for a service also `local.resources` of its definition. Memory is request and limit, so a pod never gets less than it was planned with. CPU is a request only, so Envoy is not slowed down during short peaks.

- **A service holds bodies** up to a quarter of its memory at the same time. Envoy may hold the same bytes again on the way back, so its memory includes these quarters. Below 256 MiB plus the quarters, spg reports `GATEWAY_ENVOY_MEMORY`.
- **A service outside the pods** does not count here, because spg does not know its memory. If it reads bodies, add what it holds at the same time to `resources.envoy.memory`. See [Run a policy service of its own](/docs/guides/platform/services-of-their-own/).
- **An upload on a route with a size limit** can occupy that size in Envoy until it is complete. As a rule: 512 MiB, plus the quarters of the services, plus the parallel uploads times their size limit.
- **When memory runs short,** Envoy answers new requests with `503` and the code `gateway_overloaded`. It starts with a few at 63 % of the limit and answers every new request this way at 81 %. The pod stays ready and serves what it can. This protects against requests that wait for a slow backend, not against uploads that grow, so the sizing above stays necessary.
- **Without `policyContainers`,** every pod runs every local service. With many bundles this adds up. List in `policyContainers` the policy definitions whose services a bundle needs. See [Add a service to the pod of the gateway](/docs/guides/platform/services-in-the-pod/#choose-the-pods-that-run-them).

## Many gateway pods on one node

Envoy opens one inotify instance for each file of the bundle that it watches. Linux allows 128 of them per user and node by default, and all gateway pods of a node share this number. `envoy.maxSubscriptions`, 60 by default, fits two pods per node.

For more pods per node, raise `fs.inotify.max_user_instances` on the nodes, then `envoy.maxSubscriptions` in the gateway. During a change, Envoy watches the files of the old and the new bundle, so the kernel value must cover, for each gateway pod of the node, `maxSubscriptions` plus the files that one change adds. spg workload render cannot set the kernel value.

## Workload and bundle together

A changed workload replaces the pods. A changed bundle does not. Some changes need both, and one order is faster:

| Change | First | If the other comes first |
| --- | --- | --- |
| A new entry in `bundle.allowedSources` | workload | the agents refuse the bundle with `AGENT_SOURCE` and keep the old configuration |
| A new local service, or a new entry in `policyContainers` | workload | the agents refuse the bundle and keep the old configuration until the new pods run |
| A local service removed | bundle | the new pods do not become ready until the new bundle is there; the old pods keep serving |
| A newer Envoy | workload | the agents refuse the bundle |
| A newer agent | workload | [spg render](/reference/cli/spg-render/) stops, because the bundle needs the newer agent |
| A new gateway or bundle | bundle | the pods wait for their first bundle |

`listener.port` cannot change without an interruption, because the bundle and the workload both hold it. Add a second gateway with the new port instead, and switch the load balancer.

These replace the pods: a change to the gateway, except to `apis`, `bundles`, `logging`, `listener.trustedProxies`, `envoy.maxSubscriptions`, `kubernetes.monitoringNamespaces`, `compose` and `replicas`; a change to the secret store or to [`trust`](/docs/concepts/signing/#who-checks) of the environment; and a new image or new resources of a local service. A change to a group, an API, a contract or a policy never does.

## Draining

`drainTime` in the gateway, 30 seconds by default, is the only number to set. When Kubernetes deletes a pod, Envoy keeps serving for `drainTime` and asks clients to close their connections. Then it stops, and after it the agent and the services. The grace period of the pod is 15 seconds longer than `drainTime`. Keep `drainTime` at 15 seconds or more, because requests can fail below it while an API moves to another group.

## Related pages

{{< next-steps "reference/helm-chart" "reference/cli/spg-workload-render" "docs/concepts/gateways" "docs/guides/operations/status-and-health" >}}
