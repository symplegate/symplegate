---
title: "Helm chart"
description: "The options of the chart that runs a gateway in Kubernetes."
weight: 10
---

The chart `gatewright` runs one bundle of a gateway in Kubernetes 1.29 or newer. It takes the containers from the values file of [gwr workload render](/reference/cli/gwr-workload-render/) and adds what your cluster decides. [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/) installs a gateway with it.

The chart lies at `oci://ghcr.io/andreaseri/gatewright/charts/gatewright`. Its newest version is the [candidate](/docs/overview/status/#candidates) `0.1.0-rc.1`. Helm does not choose a candidate by itself, so name it with `--version`. The chart is private, so log in with `helm registry login ghcr.io` first. Helm 3 and Helm 4 give the same result.

## Two kinds of values

| Values | Written by | Hold |
| --- | --- | --- |
| `gatewright` | `gwr workload render --format helm-values` | the containers, their volumes, the names and the ports |
| every option below | you | what the cluster decides |

- **No option changes a container.** Images, memory and variables come from the gateway in your platform, where a pull request reviews them.
- **Without the values of gwr the chart stops.** It has no containers of its own.
- **An unknown key stops the chart,** also one below `gatewright`. If a newer gwr writes a key that your chart does not know, take the chart of that gwr.

## Resources

With its defaults the chart gives a ServiceAccount, a Deployment, a Service and a NetworkPolicy, the same as the format `kubernetes`. They are called `gatewright-<gateway>`, or `gatewright-<gateway>--<bundle>` with `bundles`, whatever the name of the release is. Only the ServiceAccount takes the name in `kubernetes.serviceAccount` of the gateway, if that is set. `helm upgrade --namespace` sets the namespace.

If several releases share a ServiceAccount, create it yourself and set `serviceAccount.create: false` in each. Helm gives a resource to one release only.

The chart creates no Secret. Create the ones that `kubernetes.registrySecret` and `kubernetes.credentialsVolume` of the gateway name before you install it.

## Options

| Option | Default | Effect |
| --- | --- | --- |
| `serviceAccount.create` | `true` | `false`: you own the ServiceAccount that `gatewright.pod.serviceAccountName` names |
| `serviceAccount.annotations` | `{}` | annotations of the ServiceAccount, such as the identity of a cloud |
| `service.type` | `ClusterIP` | the type of the Service: `ClusterIP`, `NodePort` or `LoadBalancer` |
| `service.port` | the port of the listener | the port that the Service offers; its target stays the listener |
| `service.annotations` | `{}` | annotations of the Service, such as those of a load balancer |
| `networkPolicy.create` | `true` | `false`: you write the network policies yourself |
| `podDisruptionBudget.create` | `false` | `true`: a PodDisruptionBudget for the pods |
| `podDisruptionBudget.maxUnavailable` | `1` | how many pods may be missing at once, as a number or a share such as `25%` |
| `autoscaling.create` | `false` | `true`: a HorizontalPodAutoscaler on the CPU of the pods |
| `autoscaling.minReplicas` | `2` | the fewest pods |
| `autoscaling.maxReplicas` | `10` | the most pods |
| `autoscaling.targetCPUUtilizationPercentage` | `80` | the share of the requested CPU that the autoscaler aims at |
| `pod.labels` | `{}` | further labels of the pods |
| `pod.annotations` | `{}` | annotations of the pods, such as those that a monitoring system reads |
| `pod.nodeSelector` | `{}` | labels that a node must have |
| `pod.tolerations` | `[]` | taints of nodes that the pods accept |
| `pod.affinity` | `{}` | rules about nodes and other pods |
| `pod.topologySpreadConstraints` | `[]` | how the pods spread over nodes and zones |
| `pod.priorityClassName` | `""` | the PriorityClass of the pods |
| `labels` | `{}` | further labels of every resource of the chart, but not of the pods or of `extraObjects` |
| `extraObjects` | `[]` | further manifests, written as they are and not read as templates |

- **The autoscaler needs a gateway without `replicas`.** With both, the chart stops, because two places would set the number of pods. If the gateway already runs with `replicas`, removing the number leaves one pod until the autoscaler raises it. Make this change at a quiet time.
- **An option without a value stops the chart** if its default is a switch, a number or a type. `networkPolicy: { create: }` would otherwise remove the policy.
- **gwr sets two labels,** `app.kubernetes.io/name` and `app.kubernetes.io/instance`, which select the pods. The chart stops if `labels` or `pod.labels` sets one of them.
- **`extraObjects`** carries what depends on your cluster, such as an Ingress or a PodMonitor. Helm removes these manifests with the release.

## See also

{{< next-steps "docs/guides/platform/deploy-kubernetes" "reference/cli/gwr-workload-render" "reference/resources/gateway" >}}
