---
title: "Gateway"
description: "A gateway: its APIs, images, bundles and resources."
weight: 11
---

A `Gateway` describes one gateway: which APIs it serves, how they split into bundles, and what runs in its pods. [gwr render](/reference/cli/gwr-render/) writes a bundle of it. gwr workload render writes its pods, or the same containers for Docker Compose. [Gateways and workloads](/docs/concepts/gateways/) explains how the two fit together.

| Property | Value |
| --- | --- |
| `apiVersion` | `gatewright.org/v1alpha1` |
| `kind` | `Gateway` |
| Identity | `metadata.name`, such as `main` |
| Input | `--platform`; in the arrangement of these pages `platform/gateways/<gateway>.yaml` |
| Schema | [gateway.json](/schemas/v1alpha1/gateway.json) |

## Example

The gateway `main` serves every API, in the bundles `finance` and `sales`:

{{< example "resource-gateway/platform/gateways/main.yaml" >}}

## Fields

Only a platform input holds a `Gateway`. A [GatewayOverride](/reference/resources/gateway-override/) changes its values for one environment or one bundle.

- **APIs.** `apis.selector` chooses the APIs by their labels, as a binding does. `{}` matches every API. `apis.groups` limits the gateway to some groups; an API that the selector matches outside them is an error.
- **Bundles.** Without `bundles`, the gateway has one bundle with every API it serves. Each entry of `bundles` is a bundle with pods of its own. `groups` lists the groups whose APIs it holds, each with its subgroups. `except` takes subgroups out again. Every API that the gateway serves must be in a bundle.
- **Images.** `envoy` and `agent` name an image and its digest. The tag of `envoy.image` is the version of Envoy, such as `v1.40.2`. The tag of `agent.image` is the version of the agent, such as `0.1.0`, or `0.1.0-rc.1` for a candidate.
- **Repository.** The agent follows `bundle.repository`. With `bundles`, it follows the repository with the name of its bundle appended, such as `registry.example.com/gatewright/bundles/main/finance`.
- **Pods.** `drainTime`, `replicas`, `resources` and `kubernetes` shape the pods. Without `replicas`, the output names no number, so an autoscaler can own it.
- **Docker Compose.** `compose` holds paths on the machine that runs the containers. Only the format `compose` of [gwr workload render](/reference/cli/gwr-workload-render/#docker-compose) reads it, so it usually stands in the override of one environment. `layout` names the bundle on the disk. Without it the agent follows `bundle.repository`.
- **Services.** Without `policyContainers`, every policy definition with a `local` block runs its service in every pod. `policyContainers` names the definitions whose services run.
- **Logging.** `logging` sets the log level of the policies built as a Wasm module or a service, such as [`gwr-client-contract`](/policies/gwr-client-contract/). [Log formats](/reference/log-formats/#log-level) shows which lines each level writes.
- **Agent.** `agent.ca` names a PEM file with the certificates of the authorities that signed the registry and the secret store, besides the public ones. Its path is relative to the file of the gateway. An excerpt:

```yaml
agent:
  image: registry.example.com/gatewright/gateway-agent:0.1.0
  digest: sha256:77aa010000000000000000000000000000000000000000000000000000000000
  ca: files/internal-ca.pem
```

The defaults of memory and CPU are in [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/#memory-and-cpu).

{{% fields "gateway" %}}

## Findings

gwr validate, gwr render and gwr workload render report these codes for a gateway. Any resource can also get `SCHEMA` when it breaks the JSON Schema of its kind. Any file can also get `LOAD_YAML`.

| Code | Severity | Meaning |
| --- | --- | --- |
| `GATEWAY_AGENT_VERSION` | error | The tag of `agent.image` is neither a release such as `0.4.0` nor a candidate such as `0.4.0-rc.1`. |
| `RENDER_ENVOY_VERSION` | error | The tag of `envoy.image` is no version such as `v1.40.2`, or the version is older than 1.40.0. |
| `GATEWAY_PORT` | error | `listener.port` is 8081, 8082 or the port of a service in the pod. |
| `GATEWAY_REPOSITORY_DUPLICATE` | error | Two gateways have the same `bundle.repository`, or the repository of one lies below that of the other. |
| `GATEWAY_POLICY_CONTAINER` | error | `policyContainers` names a policy definition of which no version has a `local` block. |
| `GATEWAY_SERVICE_UNKNOWN` | error | `resources.services` names a service that no policy definition with a `local` block has. |
| `GATEWAY_ENVOY_MEMORY` | error | `resources.envoy.memory` is less than 256 MiB plus a quarter of the memory of each service in the pod. |
| `GATEWAY_CA` | error | The file of `agent.ca` holds no PEM block, or a block that is no usable certificate, such as a private key. |
| `GATEWAY_BUNDLE_EXCEPT` | error | A group in `except` lies below none of the groups of its bundle. |
| `GATEWAY_GROUP_NOT_LISTED` | error | The selector matches an API, but `apis.groups` lists neither its group nor a group above it. |
| `GATEWAY_BUNDLE_MISSING` | error | The gateway serves an API that none of its bundles holds. |
| `GATEWAY_BUNDLE_OVERLAP` | warning | The APIs of a group are in several bundles of the gateway. |
| `GATEWAY_SERVICE_MISSING` | error | An API uses a policy whose service has a `local` block but does not run in the pods of its bundle. |
| `GATEWAY_SOURCE` | error | An API uses a Wasm module from outside the repository of its bundle and `bundle.allowedSources`, so the agent would refuse it. |
| `RENDER_SUBSCRIPTIONS` | error | Envoy has to watch more files of the bundle at once than `envoy.maxSubscriptions` allows. |
| `WORKLOAD_SECRET_STORE` | error | The agent cannot use the secret store of the environment. In a pod, `env` does not work and `file` needs `kubernetes.credentialsVolume` in the gateway. With Docker Compose, `vault` does not work and `file` needs `compose.credentialsDirectory`. |
| `WORKLOAD_ENV_SIZE` | error | The bootstrap of Envoy or the settings of the agent do not fit into the 128 KiB that Linux takes for an environment variable. |

A name in `apis.groups`, `bundles`, `policyContainers` or `logging.policies` that does not exist is `REF_NOT_FOUND`. A file `agent.ca` that does not exist is `POLICY_FILE_NOT_FOUND`. `GATEWAY_API_UNSERVED` warns about an API that no gateway serves in any environment.

## Related kinds

{{< next-steps "reference/resources/gateway-override" "reference/resources/environment" "reference/resources/policy-definition" >}}
