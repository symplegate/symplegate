---
title: "gwr workload render"
description: "Produce the workload of a gateway."
weight: 8
---

gwr workload render writes the [workload](/docs/overview/terms/#workload) of one bundle of a gateway in one environment: the pod with Envoy, the agent and the local services, ready for Kubernetes. It reads only the platform. It needs no network, no Git and no secret store, and the same input gives the same bytes.

The workload changes when the platform changes, not when an API changes. gwr render writes the bundle, which the agent in the running pod loads. [Gateways and workloads](/docs/concepts/gateways/) explains the split.

## Synopsis

{{< synopsis "gwr-workload-render" >}}

## Examples

### Write the manifests of a bundle

The gateway `main` has the bundles `finance` and `sales`:

{{< example "deploy-kubernetes/platform/gateways/main.yaml" >}}

{{< output "deploy-kubernetes/kubernetes" >}}

The file holds a ServiceAccount, a Deployment, a Service and a NetworkPolicy, all called `gatewright-main--finance`. The report names the override for `prod`, which gwr merged.

### Name the bundle

A gateway with several bundles needs `--bundle`:

{{< output "deploy-kubernetes/no-bundle" >}}

### A store that a pod cannot use

The environment `local` keeps its secrets in environment variables, which suits a run on your machine but no pod:

{{< output "deploy-kubernetes/local" >}}

## Inputs

- `--platform` names the platform, where gwr finds the gateway, its overrides, the environment and the policy definitions with a `local` block.
- `--source` is accepted, so that a pipeline can pass the same inputs to every command. gwr does not read it. An error in a group never stops gwr workload render.
- The command takes no scope options.

gwr finds the [overrides](/reference/resources/gateway-override/) of the gateway by their names and merges them. You never name one.

## Options

{{< options "gwr-workload-render" >}}

`--gateway` can be left out if the platform holds one gateway. `--bundle` can be left out if the gateway has no `bundles` or only one.

`-o` replaces its file only after the report is written. If the report fails, the file stays as it was.

## Output

All four formats hold the same containers. The bootstrap of Envoy and the [settings of the agent](/reference/agent/#settings) stand in environment variables of the agent's container.

{{< tabs >}}

{{< tab name="containers" >}}
A map with these keys:

- `name` and `labels` are those of the format `kubernetes`. The labels also select the pods.
- `service.port` is the port of the listener.
- `networkPolicy.ingress` holds the rules of the NetworkPolicy.
- `replicas` is there only if the gateway sets it.
- `pod` holds the settings of the whole pod: the grace period, the ServiceAccount, `automountServiceAccountToken: false` and the pull Secret.
- `initContainers` are the local services and the agent, which keep running.
- `envoy` is the main container, and `volumes` are the volumes of the pod.
{{< /tab >}}

{{< tab name="helm-values" >}}
The same map below the key `gatewright`, as a values file for the [Helm chart](/reference/helm-chart/). For a chart of your own, [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/#with-a-chart-of-your-own) shows the lines of the template.
{{< /tab >}}

{{< tab name="kustomize-patch" >}}
A strategic merge patch for a Deployment with the name of the format `kubernetes`. Its Envoy container must be called `envoy`. The patch puts the sidecars in front of the init containers that the Deployment has, and replaces image and arguments of Envoy.
{{< /tab >}}

{{< tab name="kubernetes" >}}
A ServiceAccount, a Deployment, a Service of type `ClusterIP` for the listener port, and a NetworkPolicy, separated by `---`. They are called `gatewright-<gateway>`, or `gatewright-<gateway>--<bundle>` with `bundles`, and name no namespace. Only the ServiceAccount takes the name in `kubernetes.serviceAccount`, if that is set.
{{< /tab >}}

{{< /tabs >}}

## Findings

gwr workload render reports the findings of what it reads: the gateway, the overrides that it merges, the environment, the policy definitions with a `local` block, and files that it cannot read. Two codes only this command reports:

| Code | Severity | Meaning |
| --- | --- | --- |
| `WORKLOAD_SECRET_STORE` | error | A pod cannot use the secret store of the environment: `env` is for local runs, and `file` needs `kubernetes.credentialsVolume` in the gateway. |
| `WORKLOAD_ENV_SIZE` | error | The bootstrap of Envoy or the settings of the agent do not fit into the 128 KiB that Linux takes for an environment variable, mostly because of a large `agent.ca` or trusted root. |

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | the workload is written |
| 1 | an error; gwr writes the findings to standard error and no workload |
| 2 | gwr could not run: an unknown option or value, an input that it cannot read, an unknown gateway, bundle or environment, or a file `-o` that it cannot write |

## See also

{{< next-steps "docs/guides/platform/deploy-kubernetes" "reference/helm-chart" "reference/resources/gateway" "reference/agent" >}}
