---
title: "Run a policy service of its own"
description: "Reach a policy service outside the pod, with or without TLS."
weight: 13
---

Run the service of a policy in a deployment of your own, outside the pods of the gateways, and give each environment its address. The gateways then call this [service outside the pods](/docs/overview/terms/#service-outside-the-pods) over the network. Here `word-filter` runs with TLS, on Kubernetes and with Docker Compose. Then `json-depth-limit` moves out of the pod.

## What you need

- A definition of type `extProc` without a `local` block. See [Adopt a policy from another repository](/docs/guides/platform/adopt-a-policy/).
- An image that listens on an address. One built on the [SDK](/reference/sdk/) can, unless its policy reads data files. Ask the author of any other.
- A certificate for the host of the service, and the CA that signed it.
- A cluster or a machine where the gateways reach the service.

## Steps

{{% steps %}}

### Check the definition

{{< example "policies/word-filter/definition/word-filter/1.0.0.yaml" >}}

Without `local`, the pods of the gateway do not run the service. You deploy it, pin its image by digest in your deployment, and check its signature there. The definition holds the rest: `service`, `needs`, `timeout` and `onFailure`.

A service outside the pods gets no data files and no credentials. spg reports `x-type: file` in its `configSchema` as [`DEF_ADAPTER_SCHEMA`](/reference/findings/#DEF_ADAPTER_SCHEMA), and `x-type: credential` as [`RENDER_CREDENTIAL_TARGET`](/reference/findings/#RENDER_CREDENTIAL_TARGET).

### Deploy the service

On Kubernetes, `word-filter` runs as a Deployment with a Service and a NetworkPolicy in the namespace `policies`:

{{< example "policies/word-filter/deploy/kubernetes.yaml" >}}

Four variables let the service listen on an address, with or without TLS:

| Variable | Effect |
| --- | --- |
| `SPG_PROC_ADDRESS` | The address for the calls of the gateways, such as `:8443`. The service then opens no socket. |
| `SPG_PROC_TLS_CERT`, `SPG_PROC_TLS_KEY` | PEM files with the certificate of the service and its key. With them the service speaks TLS, without them plain HTTP/2. |
| `SPG_PROC_TLS_CLIENT_CA` | A PEM file with CA certificates. With it, the service accepts only callers with a certificate of one of them. |

The other three mean what they mean in the pod, and your deployment sets them: `SPG_PROC_SERVICE`, `SPG_PROC_MEMORY_LIMIT` with the limit of the memory in bytes, and `SPG_PROC_LISTEN` for the probes and the metrics.

The service does not start with half a configuration: with only one of certificate and key, with a client CA but no certificate, with a TLS variable but no `SPG_PROC_ADDRESS`, or with one of the four set but empty. Nor does it start with files that it cannot use, such as a key that does not fit the certificate, or a certificate that has ended. It names the variable or the file on standard error. A misspelt variable goes unnoticed, so read the line `started`: its `data` says how the service listens.

The rest of the Deployment keeps calls from failing during a rollout:

- **`preStop` waits 5 seconds.** Kubernetes stops a pod at the same moment as it takes its address out of use. The pause lets the address go first, so that new connections reach the other pods. Kubernetes has the action `sleep` on by default from version 1.30. With 1.29, a rollout of the service can cost requests.
- **After the pause, the service stops.** Calls that are open then get 9 seconds to end. A call that is still open after that fails, in most cases with `503`. `terminationGracePeriodSeconds` leaves room for the pause and the stop.
- **A connection takes new calls for about 5 minutes.** The service then tells the gateway to open a new one, and closes the old one once its calls have ended. No call is cut. So new replicas get calls too.
- **`maxUnavailable: 0`** keeps both replicas serving while new ones start.

Apply the files to the namespace `policies`, which exists already:

{{< example "policies/word-filter/deploy/apply.sh" >}}

The Secret `word-filter-tls` holds the certificate for `word-filter.policies.svc.cluster.local` and its key. cert-manager or you write it.

### Limit who may call it

The service does not judge who calls. Without a client CA, everyone who reaches its port can call it and fill its memory with bodies. Limit the callers in one of two ways:

- **A NetworkPolicy,** as in `kubernetes.yaml`. It lets in only the pods of the gateways in the namespace `gateways`, and only on the port `policy`. For the metrics, add a rule that lets Prometheus reach the port `probes`.
- **A CA that signs only for gateways,** in `SPG_PROC_TLS_CLIENT_CA`. Every certificate of that CA that is valid for client authentication gets in. The gateways then need a client certificate, as the step after the next shows.

The NetworkPolicy of the gateway limits only what comes in. If you also limit what leaves the pods of the gateways, let them reach the port of the service.

### Name its address in each environment

{{< example "policies/configuration/platform/environments/test.yaml" >}}

- The key under `services` is the `service` of the definition.
- `url` is an `http` or `https` URL with a host and an optional port. Without a port, it is 80 or 443. A path, even a single `/`, a query or a user is `SCHEMA`.
- `tls.ca` names a file of CA certificates, relative to the file of the environment. The gateway checks the certificate of the service against them, and against the host of the URL. Without `ca`, it checks against the CA certificates of the Envoy image.
- `tls` is allowed only with `https`. Otherwise spg reports `ENV_SERVICE_TLS`.
- Plain `http` is allowed, without a finding. The bodies of clients then cross the network unencrypted.

Each environment that uses the policy needs the entry. Without it, spg reports each use as [`RENDER_SERVICE_ADDRESS`](/reference/findings/#RENDER_SERVICE_ADDRESS). An entry that no definition without `local` names gets the warning [`ENV_SERVICE_UNUSED`](/reference/findings/#ENV_SERVICE_UNUSED).

{{< output "external-policies/validate" >}}

[Environment](/reference/resources/environment/#fields) lists every field.

### Give the gateways a client certificate

Skip this step if the service has no client CA. Otherwise add `clientCertificate` below `tls` of the entry. Its `credential` names a path in the secret store, and `version` can pin a version in Vault. The value there holds `certificate` and `privateKey`, both in PEM. See [What the store holds](/docs/concepts/credentials/#what-the-store-holds).

Without this value, the agent refuses the bundle. A certificate that has ended gives `AGENT_CERTIFICATE_EXPIRED`, and the agent still uses it: the service decides.

### Deliver the bundle

Render, bundle and push as for any change. The pods of the gateway stay. The agent does not ask whether the service runs. While it is down, `onFailure` decides.

With every call, the service gets the JSON document of its instance, as a local service does. This is the document of `word-filter` on the API `invoices` in `test`:

{{< example "external-policies/documents/word-filter.json" >}}

`timeoutMs` and `onFailure` come from the definition. For a service that reads no bodies, the gateway waits at most `timeout` for each answer. A service that reads bodies enforces `timeoutMs` itself, as one on the SDK does. If it never answers, the client waits.

{{% /steps %}}

## Check that it works

A body with a word of the list gets `400` with the code `word_not_allowed`:

{{< example "external-policies/trial/answers/word-of-the-list.http" >}}

The service writes its lines to standard output of its own container. This is its line for a body that passed:

{{< example "external-policies/trial/lines/word-filter.json" >}}

## When the service fails

If the gateway cannot reach the service, `onFailure` decides. With `deny`, the client gets `503` with the code `policy_unavailable`:

{{< example "external-policies/trial/answers/without-word-filter.http" >}}

Once the service runs again, requests pass, without a new bundle. With `onFailure: allow`, a request passes unchecked, as long as no part of a body that the service reads has arrived at the gateway. After that, it gets `503` either way.

The same holds when nobody listens, when the host does not resolve, or when TLS fails. The agent reports a host that does not resolve as [`AGENT_ENVOY_WARMING`](/reference/agent/#envoy).

If the service refuses a gateway in the TLS handshake, `onFailure` decides, and Envoy does not say why. The service does. Once a minute, if a handshake has failed since its last look, it writes `handshake_failed` at the level `warning`, with the reason of the last failure. The line also comes when a gateway refuses the certificate of the service. [Events](/reference/log-formats/#events) lists its fields.

## Renew the certificates

- **The certificate of the service.** Replace its files, such as through the Secret. The service reads them again every minute. New connections get the new certificate, and open ones keep the old one until they end, within about 5 minutes. The service then writes `certificates_loaded`, with the end of the new certificate in `data.notAfter`. If it cannot use the new files, it keeps the old certificate and writes `certificates_failed` every minute until it can. It writes that line also once the certificate in use has ended.
- **The CA certificates of the callers.** The service reads the file of `SPG_PROC_TLS_CLIENT_CA` every minute too. A CA that leaves the file locks out no caller that is connected, until its connection ends. Only a restart of the service locks it out at once.
- **The client certificate of the gateways.** The agent reads the secret store every 15 minutes, and Envoy takes a new value without a restart. A value with `version` changes only with a commit and a bundle.
- **The CA in `tls.ca`.** Add a new CA to the file, and deliver the bundle, before the service gets a certificate from it.

## Change the address without a rollout

Adding a service outside the pods, removing one, or giving it another address needs only a bundle. Calls that began before the new bundle keep the old address for `drainTime`, 30 seconds by default. A call that is still open after that breaks off, and `onFailure` decides.

A new address, other certificates in `tls.ca`, or a client certificate that you add or remove change the routes of each group that uses the policy. The rate limit counters of these groups start again, and their Wasm modules load again.

## Move a local service out of the pod

`json-depth-limit` runs in the pod. Its image is built on the SDK and reads no data files, so it also runs on its own. Deploy it as `word-filter` above, then change three files.

Remove `local` from every version of the definition with that `service`:

{{< tabs >}}
{{< tab name="In the pod" >}}{{< example "policies/json-depth-limit/definition/json-depth-limit/1.0.0.yaml" >}}{{< /tab >}}
{{< tab name="Outside the pods" >}}{{< change "external-policies/validate-outside/json-depth-limit/definition/json-depth-limit/1.0.0.yaml" >}}{{< /tab >}}
{{< /tabs >}}

Take the definition out of `policyContainers` of the gateway, once no version of it keeps `local`. Otherwise spg reports [`GATEWAY_POLICY_CONTAINER`](/reference/findings/#GATEWAY_POLICY_CONTAINER). If `resources.services` names the service, take it out there too:

{{< change "external-policies/validate-outside/configuration/platform/gateways/main.yaml" >}}

Name the address in each environment:

{{< change "external-policies/validate-outside/configuration/platform/environments/test.yaml" >}}

{{< output "external-policies/validate-outside" >}}

Deliver the bundle first, then roll out the pods without the container. The old pods keep the container until then, and the new bundle no longer calls it.

A definition holds in every environment, and spg refuses a `service` with and without `local` as [`DEF_SERVICE_IMAGE_CONFLICT`](/reference/findings/#DEF_SERVICE_IMAGE_CONFLICT). If your environments move at different times, write a second version of the definition, with a `service` of its own.

spg does not know the memory of a service outside the pods, but Envoy may still hold on the way back what the service has collected. If the service reads bodies, add what it holds at the same time to `resources.envoy.memory` of the gateway.

## With Docker Compose

spg workload render writes the gateway for the environment `test` into `gateway.yaml`, which [Add a service to the pod of the gateway](/docs/guides/platform/services-in-the-pod/#with-docker-compose) shows:

{{< output "external-policies/compose" >}}

A second file adds `word-filter`:

{{< example "policies/word-filter/deploy/compose.yaml" >}}

- The alias gives the service the host of the URL in `test.yaml`, so the environment works unchanged.
- `tls/` holds the certificate for that host and its key.
- Docker asks the health check of the image every 2 seconds while the service starts, for at most 30 seconds, then every 30 seconds.
- Every container on the network `default` of the project reaches the service, because Compose has no NetworkPolicy.

This script starts both files. Put `gateway.yaml` next to it:

{{< example "policies/word-filter/deploy/up.sh" >}}

`--wait` waits until the agent and the services are healthy. Envoy serves a few seconds later, once it has loaded the bundle. The agent answers `200` on `/envoy/ready` of port 8081 once it does.

## Related pages

{{< next-steps "docs/guides/platform/services-in-the-pod" "reference/resources/environment" "docs/concepts/credentials" "docs/guides/platform/adopt-a-policy" >}}
