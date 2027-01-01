---
title: "spg workload render"
description: "Produce the workload of a gateway."
weight: 8
---

spg workload render writes the [workload](/docs/overview/terms/#workload) of one bundle of a gateway in one environment: the pod with Envoy, the agent and the local services, ready for Kubernetes, or the same containers for Docker Compose. It reads only the platform. It needs no network, no Git and no secret store, and the same input gives the same bytes.

The workload changes when the platform changes, not when an API changes. [spg render](/reference/cli/spg-render/) writes the bundle, which the agent in the running pod loads. [Gateways and workloads](/docs/concepts/gateways/) explains the split.

## Synopsis

{{< synopsis "spg-workload-render" >}}

## Examples

### Write the manifests of a bundle

The gateway `main` has the bundles `finance` and `sales`:

{{< example "deploy-kubernetes/platform/gateways/main.yaml" >}}

{{< output "deploy-kubernetes/kubernetes" >}}

The file holds a ServiceAccount, a Deployment, a Service and a NetworkPolicy, all called `symplegate-main--finance`. The report names the override for `prod`, which spg merged.

### Name the bundle

A gateway with several bundles needs `--bundle`:

{{< output "deploy-kubernetes/no-bundle" >}}

### Write a Compose file

To run the containers on one machine, say in an override where the bundle and the secrets lie there:

{{< example "deploy-kubernetes/platform/gateways/main.local.yaml" >}}

{{< output "deploy-kubernetes/compose" >}}

[Docker Compose](#docker-compose) shows how to start it.

### A store that a pod cannot use

The environment `local` keeps its secrets in environment variables, which suits a run on your machine but no pod:

{{< output "deploy-kubernetes/local" >}}

## Inputs

- `--platform` names the platform, where spg finds the gateway, its overrides, the environment and the policy definitions with a `local` block.
- `--source` is accepted, so that a pipeline can pass the same inputs to every command. spg does not read it. An error in a group never stops spg workload render.
- The command takes no scope options.

spg finds the [overrides](/reference/resources/gateway-override/) of the gateway by their names and merges them. You never name one.

## Options

{{< options "spg-workload-render" >}}

`--gateway` can be left out if the platform holds one gateway. `--bundle` can be left out if the gateway has no `bundles` or only one.

`-o` replaces its file only after the report is written. If the report fails, the file stays as it was.

## Output

All five formats hold the same containers. The bootstrap of Envoy and the [settings of the agent](/reference/agent/#settings) stand in environment variables of the agent's container.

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
The same map below the key `symplegate`, as a values file for the [Helm chart](/reference/helm-chart/). For a chart of your own, [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/#with-a-chart-of-your-own) shows the lines of the template.
{{< /tab >}}

{{< tab name="kustomize-patch" >}}
A strategic merge patch for a Deployment with the name of the format `kubernetes`. Its Envoy container must be called `envoy`. The patch puts the sidecars in front of the init containers that the Deployment has, and replaces image and arguments of Envoy.
{{< /tab >}}

{{< tab name="kubernetes" >}}
A ServiceAccount, a Deployment, a Service of type `ClusterIP` for the listener port, and a NetworkPolicy, separated by `---`. They are called `symplegate-<gateway>`, or `symplegate-<gateway>--<bundle>` with `bundles`, and name no namespace. Only the ServiceAccount takes the name in `kubernetes.serviceAccount`, if that is set.
{{< /tab >}}

{{< tab name="compose" >}}
A Compose file for one machine. The project has the name of the format `kubernetes`. Its services are:

- `spg-volumes` prepares the volumes and ends.
- `service-<service>` is a local service, as in the pod.
- `gateway-agent` and `envoy` are the agent and Envoy.

The format reads the block `compose` of the gateway and ignores `kubernetes` and `replicas`.
{{< /tab >}}

{{< /tabs >}}

## Docker Compose

The format `compose` serves a first gateway, development and tests. It runs one Envoy, so a restart interrupts traffic. The oldest versions known to work are Docker Engine 28.0 and Docker Compose 2.36.

Write the bundle with [spg bundle](/reference/cli/spg-bundle/) into `compose.layout`. With `bundles`, the name of the bundle is appended, here `bundles/main/finance`. Then start the containers:

```bash
docker compose -f compose.yaml up -d --wait
```

- **Paths.** Compose reads a relative path from the directory of the Compose file. spg reads none of the files. Compose itself reads `credentialsEnvFile`, so only you need access to it. The agent, user 10001 in group 101, must be able to read the others.
- **Images.** The image of the agent and of every local service needs a `HEALTHCHECK`. If you build the image of the agent yourself, add `HEALTHCHECK CMD ["/spg-agent", "--probe"]`, with the path of the binary in your image. Compose starts the agent only when the services are healthy, and Envoy only when the agent is.
- **Without a bundle** the agent does not become healthy, and `up` waits. If the directory above the layout is missing too, `up` stops and names it.
- **Wasm modules** are not in the layout that spg bundle writes. Copy each one with `oras cp <image>@<digest> --to-oci-layout <layout>`, here into `bundles/main/finance`. See [the settings of the agent](/reference/agent/#settings).
- **Ports.** The listener and port 8081 of the agent answer on `127.0.0.1` only. `http://127.0.0.1:8081/envoy/ready` answers 200 once Envoy serves, about a second after `up` returns.
- **A backend on the same machine** has the host `host.docker.internal`.
- **A new bundle** needs no `up`. Write it into another directory, such as `bundle/`, and copy it into the layout under the name of the environment: `oras cp --from-oci-layout bundle:local --to-oci-layout bundles/main/finance:local`. The Wasm modules stay there, and the agent loads the bundle. Do not remove the layout first: Docker Desktop for Mac may then hide the new files from the agent for minutes.
- **A new workload** needs `docker compose -f compose.yaml up -d --wait --remove-orphans` with the new file, which interrupts traffic. Without `--remove-orphans`, a local service that the new file no longer names keeps running. `docker compose stop` cuts open requests.

Put your own settings into a second file, because the next run replaces the first. This one opens the listener to the network, for a load balancer in front of it that ends TLS:

```yaml
services:
  envoy:
    ports: !override ["8080:8080"]
```

Start both with `docker compose -f compose.yaml -f site.yaml up -d --wait`.

A second gateway or bundle on the same machine needs other ports. For its agent, write `ports: !override ["127.0.0.1:8082:8081"]` below `gateway-agent`. Do the same for `envoy` if both listeners have the same port.

## Findings

spg workload render reports the findings of what it reads: the gateway, the overrides that it merges, the environment, the policy definitions with a `local` block, and files that it cannot read. Two codes only this command reports:

| Code | Severity | Meaning |
| --- | --- | --- |
| `WORKLOAD_SECRET_STORE` | error | The agent cannot use the secret store of the environment. In a pod, `env` does not work and `file` needs `kubernetes.credentialsVolume` in the gateway. With Docker Compose, `vault` does not work and `file` needs `compose.credentialsDirectory`. |
| `WORKLOAD_ENV_SIZE` | error | The bootstrap of Envoy or the settings of the agent do not fit into the 128 KiB that Linux takes for an environment variable, mostly because of a large `agent.ca` or trusted root. |

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | the workload is written |
| 1 | an error; spg writes the findings to standard error and no workload |
| 2 | spg could not run: an unknown option or value, an input that it cannot read, an unknown gateway, bundle or environment, or a file `-o` that it cannot write |

## See also

{{< next-steps "docs/guides/platform/deploy-kubernetes" "reference/helm-chart" "reference/resources/gateway" "reference/agent" >}}
