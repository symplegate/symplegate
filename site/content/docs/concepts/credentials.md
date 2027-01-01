---
title: "Secrets and credentials"
description: "Why no secret stands in a file and how the gateway gets them."
weight: 7
---

No secret stands in your files. They hold only paths. The secret store of the environment holds the values, such as the hash of each client's secret, the keys of policies and the certificates for backends. The [agent](/docs/overview/terms/#agent) reads the values just before it writes the files for Envoy.

```mermaid
flowchart LR
  git["Configuration<br>paths only"] --> gwr["gwr render,<br>gwr push"]
  gwr --> bundle["Bundle<br>placeholders only"]
  bundle --> agent["Agent"]
  store["Secret store<br>values"] --> agent
  agent --> envoy["Envoy"]
```

So nobody finds a secret in Git, in the log of a pipeline or in the registry. A secret can also change without a commit.

## What the store holds

Every value is a JSON object at a path below the `pathPrefix` of the store. Your organization creates it. Gatewright never writes to the store.

| For | Path | Keys |
| --- | --- | --- |
| a client | `<group-path>/<client>`, unless the client sets `credential.path` | `sha256`, and `sha256Previous` while the secret changes |
| a setting of a policy | the path in `{ credential: <path> }` | `value` |
| a certificate for a backend | the path in `upstreamTls.clientCertificate` | `certificate` and `privateKey`, both in PEM |
| a certificate for a service outside the pods | the path in `services.<name>.tls.clientCertificate` of the environment | `certificate` and `privateKey`, both in PEM |

The store does not hold a client's secret, only its SHA-256 hash: `sha256`, 64 lower-case hexadecimal characters. For `orders-app` of the group `sales/orders` this is the value at `sales/orders/orders-app`:

```json
{ "sha256": "<64 characters>" }
```

`printf %s "$secret" | sha256sum` prints the hash. `echo` would add a line break and give another one.

The agent ignores every other key, so a value can hold notes for people.

## Where the agent reads

The field `secretStore` of the [environment](/reference/resources/environment/) names one of three stores:

- **`vault`** is a HashiCorp Vault with version 2 of its KV secrets engine. The first segment of `pathPrefix` is the mount. The agent logs in with the method `kubernetes`, as the ServiceAccount of its pod. Its role needs a policy that lets it read everything below `pathPrefix`. [Define environments and the secret store](/docs/guides/platform/environments-and-secrets/) sets up both.
- **`file`** is a directory in the pod, such as mounted Kubernetes Secrets. A path is a file with the JSON object, or a directory with one file per key. A mounted TLS Secret with `tls.crt` and `tls.key` works as it is.
- **`env`** is meant for a gateway on your own machine. The path `sales/orders/orders-app` becomes the variable `GWR_CREDENTIAL_SALES_ORDERS_ORDERS_APP`.

The agent keeps the values in memory and writes them only into the files that Envoy reads, which lie in memory if the pod is set up as the [reference](/reference/agent/#settings) says. No log line, metric or answer of the agent holds one.

## When a secret changes

The agent reads all values again every 15 minutes, unless its settings name another interval. If a value has changed, it writes the files with the new value, and Envoy loads them without a restart.

A client changes its secret without an outage, because the store can hold two hashes, `sha256` for the new secret and `sha256Previous` for the old one, and the gateway accepts both. Until the agent of a pod has read the new value, that pod can still refuse the new secret.

**Pinned versions.** A client or a certificate can name one version of its value in Vault, with the field `version`. The gateway then uses exactly that version. Every new secret takes a commit, so Git shows each change.

[Rotate a client secret](/docs/guides/consumers/rotate-credentials/) shows both ways.

## When a value is missing

- **The hash of a client:** the gateway denies this client and serves all others.
- **Any other value:** the agent refuses the whole bundle. The gateway keeps the one it has. A policy without its key could let requests through. If the value disappears later, pods that run keep the old one, but a new pod does not start until the value is back.
- **The store does not answer:** the agent changes nothing and tries again. An outage of the store locks nobody out. But no new bundle reaches the gateway while it lasts, not even one that suspends a contract.
- **A Vault or a directory knows none of several paths:** the agent treats that as an outage, because it mostly means a wrong `pathPrefix`. A new gateway that needs two or more values therefore starts only once the store holds the first one. If it needs only one, the agent cannot tell a wrong `pathPrefix` from a missing value, and starts.

## Related pages

{{< next-steps "docs/guides/platform/environments-and-secrets" "docs/guides/consumers/rotate-credentials" "docs/concepts/environments" "docs/guides/operations/status-and-health" "reference/agent" "reference/resources/environment" "reference/bundle" >}}
