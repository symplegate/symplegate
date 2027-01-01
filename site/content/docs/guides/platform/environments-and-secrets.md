---
title: "Define environments and the secret store"
description: "Describe test and production and connect Vault."
weight: 3
---

Describe the environments `test` and `prod`, each with a Vault for its secrets, and let the agents of the gateway read there. When you are done, spg checks every group in both environments, and the gateways read their secrets from the Vault of their environment.

## What you need

- The platform of your configuration repository, here the directory `platform/`. See [Set up a configuration repository](/docs/guides/platform/configuration-repository/).
- A HashiCorp Vault for each environment, here `vault.test.example.com` and `vault.example.com`, and a login that may set it up.
- A Kubernetes cluster for the pods of the gateways. See [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/).
- spg on your machine. See [Install spg](/docs/get-started/install/).

## Steps

{{% steps %}}

### Describe each environment

Write one resource of the kind `Environment` for each environment:

{{< tabs >}}
{{< tab name="test" >}}{{< example "environments-and-secrets/platform/environments/test.yaml" >}}{{< /tab >}}
{{< tab name="prod" >}}{{< example "environments-and-secrets/platform/environments/prod.yaml" >}}{{< /tab >}}
{{< /tabs >}}

- The name, such as `prod`, is what `--env`, overrides and contracts use.
- `secretStore` names the store of the environment. `type: vault` takes `address`, `auth` and `pathPrefix`.
- `auth` says how the agent logs in: with the method `kubernetes` and the Vault role `gateway-agent`.
- `pathPrefix` is where the secrets of the environment lie. Its first segment, `kv`, is the mount of the secrets engine. Every path in groups and policies starts below it, so one path works in both environments.

The hash of the secret of `orders-app` of the group `sales/orders` lies at `kv/gateway-test/sales/orders/orders-app` in `test` and at `kv/gateway/sales/orders/orders-app` in `prod`.

[Environment](/reference/resources/environment/) lists every field. A store of the type `file` or `env` works without Vault. See [Where the agent reads](/docs/concepts/credentials/#where-the-agent-reads). To require signed bundles, see [Sign and verify bundles](/docs/guides/platform/sign-and-verify/).

### Validate

{{< output "environments-and-secrets/validate" >}}

spg checks every group once for each environment. It checks the form of the store, but never connects to it. In another version of `prod.yaml`, the address lacks `https://`, and `pathPrefix` starts with `/`:

{{< output "environments-and-secrets/validate-mistakes" >}}

### Enable the secrets engine

In the Vault of `prod`, enable version 2 of the KV secrets engine at the mount that `pathPrefix` names:

```sh
vault secrets enable -path=kv -version=2 kv
```

The agent reads only version 2. With version 1, Vault answers every path as if it held no value.

Take this step and the next three in the Vault of `test` as well. There `gateway-test` takes the place of `gateway` in every path.

### Let the agent read

Write a Vault policy that lets the agent read everything below `pathPrefix`. In its path, `data/` follows the mount:

```sh
vault policy write gateway - <<'EOF'
path "kv/data/gateway/*" { capabilities = ["read"] }
EOF
```

The agent never writes to Vault. If Vault refuses a read, the agent counts it as an error of the store, not as a missing value, and changes nothing.

### Let the pods log in

The agent logs in with the [Kubernetes auth method](https://developer.hashicorp.com/vault/docs/auth/kubernetes) of Vault, as the ServiceAccount of its pod. Enable the method in Vault and create the role that `auth.role` names. The role:

- accepts the ServiceAccount of the gateway's pods: `symplegate-main` for the gateway `main`, `symplegate-main--finance` for its bundle `finance`, or the name in `kubernetes.serviceAccount` of the [gateway](/reference/resources/gateway/);
- grants the policy `gateway`;
- gives its tokens a short lifetime, such as one hour, because Vault keeps a token until it ends;
- does not limit how often a token can be used.

Before a read, the agent logs in again if two thirds of the lifetime of its token have passed.

Some settings depend on your Vault:

- If the role names an audience, set the same one in `auth.audience`.
- Vault needs one auth method for each cluster. If one Vault serves several clusters, name the path of each method in `auth.mount`. Without it, the path is `kubernetes`.
- `address` must lead to the active node of Vault, unless the nodes forward requests. The agent follows no redirect, so that its token never goes to another host.
- If the certificate of Vault comes from a CA of your own, name a file with the CA in `agent.ca` of the gateway.
- Namespaces of Vault Enterprise do not work.

### Write the first values

Your organization writes the secrets. Each value is a JSON object, as [What the store holds](/docs/concepts/credentials/#what-the-store-holds) shows. This writes the hash of the secret of `orders-app` in `prod`:

```sh
vault kv put kv/gateway/sales/orders/orders-app sha256=5ef32ff1ca87e7d17312fdc6695464f8d6e7f867eee0844fb240ad78a802c834
```

Write at least one value before the first bundle arrives. If Vault knows none of two or more paths of a bundle, the agent takes it for a wrong `pathPrefix` and applies nothing.

### Deploy the gateways

spg workload render copies `secretStore` into the settings of the agent, and gives only the agent a token of the pod's ServiceAccount. Render and install the workload of each environment, as [Deploy to Kubernetes](/docs/guides/platform/deploy-kubernetes/) shows. A later change to `secretStore` needs new pods, so render and install the workload again.

{{% /steps %}}

## Check that it works

spg gateway list prints one line for each gateway, environment and bundle. Your pipeline renders a bundle for each line, so the new environment needs no change to the pipeline:

{{< output "environments-and-secrets/list" >}}

Once the pods run, ask the agent of a pod for `/status`. `credentials.missing` names the values that the store lacks, and `lastError` shows [`AGENT_SECRET_STORE`](/reference/agent/#secrets) if the agent cannot log in or read. [Check status and health](/docs/guides/operations/status-and-health/#look-for-missing-secrets) explains the answer, and [Troubleshooting](/docs/guides/operations/troubleshooting/) the codes.

## Related pages

{{< next-steps "docs/concepts/credentials" "docs/concepts/environments" "reference/resources/environment" "docs/guides/platform/deploy-kubernetes" >}}
