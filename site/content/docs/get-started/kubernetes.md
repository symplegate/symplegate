---
title: "Deploy a first gateway to Kubernetes"
description: "Bring the gateway of the tutorial into a cluster."
weight: 4
---

You bring the gateway from [Run a gateway locally](/docs/get-started/local-gateway/) into a Kubernetes cluster with the [Helm chart](/reference/helm-chart/), and call its API there. You need the directory and the programs of that tutorial, kubectl, Helm 3 or 4, and a cluster for tests with Kubernetes 1.29 or newer, in which the namespaces `billing` and `gateways` do not exist yet. You also need a registry that you may push to and that the cluster reaches over HTTPS.

{{% steps %}}

### Log in to both registries

This page pushes to the repository `registry.example.com/gatewright/bundles/main`. Write one in its place that you may push to, such as `ghcr.io/<your-account>/bundles/main`.

The cluster loads the images of Gatewright from `ghcr.io` and your [bundle](/docs/overview/terms/#bundle) from your own registry. Keep the logins for both in one file, which you later give to the cluster. Run this in the directory `first-configuration`:

```sh
export DOCKER_CONFIG="$PWD/registry-login"
oras login ghcr.io
oras login registry.example.com
```

For `ghcr.io`, use the token of the last tutorial. If your own registry is `ghcr.io` too, log in only once, with a token that has the scopes `read:packages` and `write:packages`.

The logins now lie in `registry-login/config.json`. gwr and Helm read them there too, as long as you stay in this shell. Keep the directory out of Git.

### Start a backend

The gateway needs something to call. Start the backend of the last tutorial in the cluster, as the Service `invoices` in the namespace `billing`:

```sh
kubectl create namespace billing
kubectl create deployment invoices --image traefik/whoami:v1.11.0 --namespace billing
kubectl expose deployment invoices --port 80 --namespace billing
```

```text
namespace/billing created
deployment.apps/invoices created
service/invoices exposed
```

### Describe the environment

The cluster becomes the environment `test`. So far, `platform/environments/test.yaml` names a Vault. For your first gateway, a Secret of Kubernetes will do. The gateway reads it as files, so replace the store with one of the type `file`:

{{< example "kubernetes/platform/environments/test.yaml" >}}

In `test`, the API gets the backend that you just started. Write the override into `groups/billing/group.test.yaml`:

{{< example "kubernetes/groups/billing/group.test.yaml" >}}

### Tell the gateway about the cluster

Add the block `kubernetes` to `platform/gateways/main.yaml`, and name your repository in `bundle.repository`:

{{< example "kubernetes/platform/gateways/main.yaml" >}}

- `registrySecret` is the Secret with your logins. Kubernetes loads the images with it, and the agent loads the bundle and the Wasm module.
- `credentialsVolume` is the volume with the hashes of the clients' secrets. `path` puts the hash of `orders-app` where the agent looks for it: the path of the group, then the name of the client.

For a cluster, gwr ignores the block `compose`, so the same file still describes the gateway on your machine. Check the configuration:

{{< output "kubernetes/validate" >}}

### Push the bundle

Remove the files of the last tutorial, then render and pack the gateway for `test`:

```sh
rm -r out bundle
```

{{< output "kubernetes/render" >}}

{{< output "kubernetes/bundle" >}}

In a cluster, the agent loads the bundle from a registry. gwr push uploads it to the repository that `bundle.repository` names:

{{< output "kubernetes/push" >}}

The tag `test` always points to the current bundle of the environment. The agent follows it.

### Create the Secrets

Create a namespace for the gateway, and in it the Secret with the logins:

```sh
kubectl create namespace gateways
kubectl create secret generic gatewright-registry --namespace gateways \
  --type kubernetes.io/dockerconfigjson \
  --from-file .dockerconfigjson=registry-login/config.json
```

```text
namespace/gateways created
secret/gatewright-registry created
```

The second Secret holds the hash of the client's secret:

```sh
hash=$(printf %s "$(cat orders-app.secret)" | openssl dgst -sha256 -r | cut -d ' ' -f 1)
kubectl create secret generic gateway-credentials --namespace gateways \
  --from-literal orders-app="{\"sha256\":\"$hash\"}"
```

```text
secret/gateway-credentials created
```

### Install the gateway

gwr workload render writes the containers of the gateway as values for the chart:

{{< output "kubernetes/helm-values" >}}

Install the chart with them:

```sh
helm upgrade --install gatewright-main oci://ghcr.io/andreaseri/gatewright/charts/gatewright \
  --version 0.1.0-rc.1 --namespace gateways -f values.yaml --wait
```

Helm returns when the pod is ready. By then the agent has loaded the bundle and given it to Envoy. If Helm waits for minutes, look at the pod from another terminal:

```sh
kubectl get pods --namespace gateways
```

- `Init:ImagePullBackOff`: the login for `ghcr.io` is wrong. Log in again, delete the Secret `gatewright-registry` and create it again.
- `Pending`: no node has room for the pod. It asks for 1.1 CPUs and 832 MiB of memory.
- `Init:0/1`: the agent is not ready yet. Its log says why:

```sh
kubectl logs deployment/gatewright-main --container gateway-agent --namespace gateways
```

### Call the API

If the gateway of the last tutorial still runs on your machine, stop it first, because it answers on the same port. The Service `gatewright-main` is reachable only inside the cluster. Forward its port to your machine, and let the command run:

```sh
kubectl port-forward service/gatewright-main 8080 --namespace gateways
```

In another terminal, in the same directory, call the API as before:

```sh
curl -i http://127.0.0.1:8080/invoices -H 'host: invoices.example.com' \
  -H 'x-client-id: orders-app' -H "x-client-secret: $(cat orders-app.secret)"
```

The answer comes from the backend in the cluster. `Hostname` is the name of its pod:

```text
HTTP/1.1 200 OK
date: Thu, 31 Dec 2026 18:58:53 GMT
content-length: 446
content-type: text/plain; charset=utf-8

Hostname: invoices-778dc44dd6-2kbgx
IP: 127.0.0.1
IP: ::1
IP: 10.244.0.7
IP: fe80::bc80:49ff:fe3e:f12b
RemoteAddr: 10.244.0.8:59662
GET /invoices HTTP/1.1
Host: invoices.billing.svc.cluster.local
User-Agent: curl/8.14.1
Accept: */*
X-Client-Id: orders-app
X-Envoy-External-Address: 127.0.0.1
X-Forwarded-For: 10.244.0.8
X-Forwarded-Host: invoices.example.com
X-Forwarded-Proto: http
X-Request-Id: a2937f52-1ad1-4f20-ae41-b992eb9e1199
```

Without the secret, the gateway answers `401`, as on your machine.

Stop the port-forward with Ctrl+C and go on in the first terminal, which knows your logins. To change the API, render, pack and push again with a new revision. The agent looks for a new bundle every 30 seconds, and no pod restarts.

### Remove the gateway

The second command deletes both namespaces with everything in them:

```sh
helm uninstall gatewright-main --namespace gateways
kubectl delete namespace gateways billing
```

The file `registry-login/config.json` holds your logins in readable form. Delete the directory when you no longer need it:

```sh
rm -r registry-login
unset DOCKER_CONFIG
```

{{% /steps %}}

## Next steps

{{< next-steps "docs/guides/platform/deploy-kubernetes" "docs/concepts/delivery" "docs/guides/platform/environments-and-secrets" "docs/concepts/gateways" >}}
