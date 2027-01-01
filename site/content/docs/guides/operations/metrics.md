---
title: "Collect metrics"
description: "Scrape the metrics of Envoy and the agent."
weight: 3
---

Let your monitoring system read the metrics of every gateway pod, and alert when a gateway does not run what it should. The agent serves its own metrics and those of Envoy, in the text format of Prometheus.

## What you need

- A monitoring system that reads this format, such as Prometheus.
- Access from there to port 8081 of every gateway pod.

## Steps

{{% steps %}}

### Read both addresses of every pod

| Address | Metrics |
| --- | --- |
| `:8081/metrics` | of the agent: bundle, time slice, secrets, signatures, errors |
| `:8081/envoy/metrics` | of Envoy: requests, answers, latency, connections |

Each replica counts for itself, so read the pods and not their Service.

### Alert on a gateway that is behind

Alert when this holds for some minutes:

```promql
spg_agent_in_sync == 0
```

The replica then does not run the bundle that the [tag](/docs/overview/terms/#tag) named last, or not in the current [time slice](/docs/overview/terms/#time-slice), or its Envoy does not run. `/status` and the log of the agent give the cause.

The value stays 1 while the registry does not answer, because the agent then knows of no newer bundle. So add an alert for that:

```promql
increase(spg_agent_errors_total{code=~"AGENT_REGISTRY|AGENT_SECRET_STORE"}[15m]) > 1
```

### Alert on the rest

| Expression | Says |
| --- | --- |
| `spg_agent_credentials_missing > 0` | The store lacks a secret or holds it in the wrong form, or Envoy has refused its new value. If it is the hash of a client, the gateway denies that client. For any other secret, running pods keep the old value, and new pods do not start. |
| `spg_agent_certificate_expiry_timestamp_seconds - time() < 14 * 86400` | A certificate for a backend or for a service outside the pods expires within 14 days. |
| `spg_agent_envoy_live == 0` | Envoy does not answer. |
| `increase(spg_agent_apply_total{result="rejected"}[1h]) > 0` | Envoy refused new files or did not confirm them, and the agent went back to the previous ones. |

### Count requests

The metrics of Envoy carry the group and the API in their labels. For the API `invoices` of the group `billing`:

```text
envoy_http_downstream_rq_xx{envoy_response_code_class="2",envoy_http_conn_manager_prefix="billing"} 9
envoy_http_downstream_rq_xx{envoy_response_code_class="4",envoy_http_conn_manager_prefix="billing"} 4
envoy_cluster_upstream_rq_xx{envoy_response_code_class="2",envoy_cluster_name="upstream---billing---invoices"} 8
```

Envoy counts each request several times, so never add up all series of a metric. Select one label:

- **`envoy_http_downstream_rq_xx`** with the name of a group counts all answers of this group, also those of its policies. With `spg---ingress` it counts all answers of the gateway, also those for an unknown host. `admin` counts the calls of the agent.
- **`envoy_cluster_upstream_rq_xx`** with `upstream---<group>---<api>` counts the requests that the policies let through to the backend of an API. A `503` counts too if the backend cannot be reached. The clusters `hcm---<group>` count the answers of a group once more.

A `/` in a group path becomes `--`, so `sales/orders` is `sales--orders`.

A counter of Envoy, and `spg_agent_errors_total` for each code, appears with its first value, not with 0. So `rate()` and `increase()` miss the first increase after a start.

{{% /steps %}}

## Check that it works

Ask your monitoring system for `spg_agent_in_sync`. It shows one value for every pod, and 1 for a pod that is up to date. If a pod is missing, forward its port 8081 to your machine and ask the agent itself:

```sh
curl -s http://localhost:8081/metrics | grep in_sync
```

```text
# HELP spg_agent_in_sync 1 if Envoy runs the bundle that the tag names, in the time slice that holds.
# TYPE spg_agent_in_sync gauge
spg_agent_in_sync 1
```

## Related pages

{{< next-steps "reference/agent" "docs/guides/operations/status-and-health" "docs/guides/operations/troubleshooting" >}}
