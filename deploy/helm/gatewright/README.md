# Helm chart for a Gatewright gateway

This chart runs a gateway in Kubernetes 1.29 or newer. It takes the containers from the values file that `gwr workload render` writes, and it adds what only your cluster knows, such as the type of the Service.

It works with Helm 3 and Helm 4. The oldest `gwr` whose values file it takes is 0.1.0, with its candidates. A newer one may need a newer chart, see Options.

## Install a gateway

Write the values file, then install the chart with it. `<chart>` is this directory, or the `oci://` address of a released chart followed by `--version` and its version:

```sh
gwr workload render --platform platform --gateway main --env prod --format helm-values -o values.yaml
helm upgrade --install gatewright-main <chart> --namespace gateways -f values.yaml
```

With its defaults, the chart gives a ServiceAccount, a Deployment, a Service and a NetworkPolicy, the same as `gwr workload render --format kubernetes`. Their name comes from the `Gateway`, not from the release: `gatewright-main`, or `gatewright-main--finance` for a bundle `finance`. Only the ServiceAccount takes the name in `kubernetes.serviceAccount` of the `Gateway`, if that is set.

If several releases share a ServiceAccount, create it yourself and set `serviceAccount.create: false` in each. Helm gives a resource to one release only.

Put your options into a second file and add it with `-f`.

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
| `extraObjects` | `[]` | further manifests, such as an Ingress, written as they are and not read as templates |

- **No option changes a container.** Images, memory and variables come from the `Gateway`, where a pull request reviews them.
- **An unknown key stops the chart,** also one below `gatewright`. A newer `gwr` that writes a new key needs a newer chart.
- **`autoscaling.create` needs a `Gateway` without `replicas`.** With both, the chart stops. If the gateway already runs with `replicas`, removing the number leaves one pod until the autoscaler raises it.
- **The chart creates no Secret.** Create the ones that `kubernetes.registrySecret` and `kubernetes.credentialsVolume` of the `Gateway` name before you install it.

## License

Apache License 2.0, see `LICENSE` and `NOTICE`.
