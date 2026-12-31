---
title: "Run a gateway locally"
description: "Start Envoy and the agent on your machine and send a first request."
weight: 3
---

You run the API `invoices` behind a gateway on your machine, call it as a client and raise the client's limit while the gateway runs. You need gwr, the directory `first-configuration` from [Validate your first configuration](/docs/get-started/first-configuration/), [oras](https://oras.land/docs/installation), curl, OpenSSL, and Docker Engine 28 or newer with Docker Compose 2.36 or newer. You also need a GitHub account that can read the [repository](https://github.com/andreaseri/gatewright) of Gatewright.

{{% steps %}}

### Log in to the registry

The images and the Wasm module of Gatewright lie in the registry `ghcr.io`. They are private [candidates](/docs/overview/status/#candidates), so Docker and oras need a login. Create a [classic token](https://github.com/settings/tokens) of your GitHub account with the scope `read:packages`. Then log in with the name of the account, and with the token as the password:

```sh
docker login ghcr.io
```

oras uses the login of Docker.

### Import the standard policies

You wrote the definition of `gwr-client-contract` by hand. gwr carries the definitions of the [standard policies](/docs/overview/terms/#standard-policy), so remove yours. Run this and every later command in the directory `first-configuration`:

```sh
rm -r platform/policy-definitions/gwr-client-contract
```

Import three of them:

{{< output "local-gateway-import/import" >}}

- [`gwr-client-contract`](/policies/gwr-client-contract/) identifies the client and checks its contract. Its definition names the Wasm module that does the work.
- [`gwr-contract-rate-limit`](/policies/gwr-contract-rate-limit/) limits each client to the plan in its contract.
- [`gwr-rate-limit`](/policies/gwr-rate-limit/) says which limits a plan can hold.

### Describe the environment `local`

Create the directories for the new files:

```sh
mkdir -p platform/gateways groups/billing/contracts groups/sales/orders
```

Your machine becomes an environment of its own. Write it into `platform/environments/local.yaml`:

{{< example "local-gateway/platform/environments/local.yaml" >}}

With a store of the type `env`, the gateway takes its secrets from environment variables. That suits only a gateway on your own machine.

### Give the API a plan

A plan is a service level for clients. Replace `groups/billing/group.yaml`:

{{< example "local-gateway/groups/billing/group.yaml" >}}

The plan `bronze` allows three requests per minute, so few that you can reach the limit by hand. `gwr-contract-rate-limit` applies it.

In `local`, the API gets a backend on your machine. An override changes a group for one environment. Write it into `groups/billing/group.local.yaml`:

{{< example "local-gateway/groups/billing/group.local.yaml" >}}

You start the container `backend` later, together with the gateway.

### Register a client and give it access

The client `orders-app` belongs to the group `sales/orders`, which lies below the group `sales`. Write both groups:

{{< example "local-gateway/groups/sales/group.yaml" >}}

{{< example "local-gateway/groups/sales/orders/group.yaml" >}}

A contract gives the client access to the API, with one of its plans. It belongs to the group of the API:

{{< example "local-gateway/groups/billing/contracts/orders-app.yaml" >}}

### Describe the gateway

Write the gateway `main` into `platform/gateways/main.yaml`:

{{< example "local-gateway/platform/gateways/main.yaml" >}}

- `apis` selects the APIs that the gateway serves. `{}` selects every API.
- `bundle.repository` is the place in a registry where a pipeline puts the configuration of the gateway. On your machine, `compose.layout` takes its place: a directory.
- `bundle.allowedSources` lets the gateway load the module of `gwr-client-contract` from another repository.
- `envoy` and `agent` are the two images of the gateway. Envoy serves the requests. The [agent](/reference/agent/) gives Envoy its configuration.
- `compose.credentialsEnvFile` is the file with the environment variables that hold the hashes of the clients' secrets.

Check the configuration:

{{< output "local-gateway/validate" >}}

### Create a secret for the client

Write a random secret into `orders-app.secret` and its SHA-256 hash into `credentials.env`:

```sh
openssl rand -hex 24 > orders-app.secret
hash=$(printf %s "$(cat orders-app.secret)" | openssl dgst -sha256 -r | cut -d ' ' -f 1)
echo "GWR_CREDENTIAL_SALES_ORDERS_ORDERS_APP={\"sha256\":\"$hash\"}" > credentials.env
```

The name of the variable holds the path of the group and the name of the client. The gateway gets only the hash. Keep both files out of Git.

### Build the bundle

gwr render writes the files that configure Envoy:

{{< output "local-gateway/render" >}}

`--now` names the day for which gwr renders, so your files do not depend on today's date. gwr bundle packs the files into a [bundle](/docs/overview/terms/#bundle):

{{< output "local-gateway/bundle" >}}

`--revision` names the Git commit that you rendered. Your directory has no commit yet, so a made-up one will do. Your digest differs from this one, because a bundle also names the version of gwr.

Copy the bundle into the directory that `compose.layout` names, under the name of the environment:

```sh
oras cp --from-oci-layout bundle:local --to-oci-layout bundles/main:local
```

The bundle names the Wasm module but does not hold it. Copy it into the same directory, with the image and the digest from `platform/policy-definitions/gwr-client-contract/1.0.0.yaml`:

```sh
oras cp ghcr.io/andreaseri/gatewright/policies/gwr-client-contract@sha256:0858dd5ae2e7a658417ac7c845a254edccf6c450994f29821e17c9fdc17a050e --to-oci-layout bundles/main
```

### Write the Compose files

gwr workload render writes a Compose file with the containers of the gateway:

{{< output "local-gateway/compose" >}}

Write the backend into a file of its own, because gwr replaces `compose.yaml` on its next run. The image `traefik/whoami` answers every request with a list of what it received:

```yaml {filename="backend.yaml"}
services:
  backend:
    image: traefik/whoami:v1.11.0
```

### Start the gateway

```sh
docker compose -f compose.yaml -f backend.yaml up -d --wait
```

Compose loads the images and starts the agent, then Envoy as soon as the agent has loaded the bundle. If the command does not return, ask the agent for the reason. Open another terminal in the same directory:

```sh
docker compose logs gateway-agent
```

The last line names what is missing in `bundles/main`. Copy it there, and the start goes on by itself.

The gateway listens on port 8080 of your machine, and nobody else can reach it there. The agent answers on port 8081. Ask it whether Envoy is ready:

```sh
curl -i http://127.0.0.1:8081/envoy/ready
```

If the answer is not `200 OK`, wait a second and ask again.

### Call the API

Your machine does not know the host `invoices.example.com`, so call the gateway by its address and name the host in a header:

```sh
curl -i http://127.0.0.1:8080/invoices -H 'host: invoices.example.com'
```

The gateway does not know who is calling and refuses:

```text
HTTP/1.1 401 Unauthorized
content-length: 90
content-type: application/problem+json
date: Thu, 31 Dec 2026 18:44:03 GMT

{"code":"invalid_client","requestId":"4b3b5112-f797-4fef-a710-045202153aa9","status":401}
```

Send the ID and the secret of the client:

```sh
curl -i http://127.0.0.1:8080/invoices -H 'host: invoices.example.com' \
  -H 'x-client-id: orders-app' -H "x-client-secret: $(cat orders-app.secret)"
```

Now the answer comes from the backend:

```text
HTTP/1.1 200 OK
date: Thu, 31 Dec 2026 18:44:03 GMT
content-length: 377
content-type: text/plain; charset=utf-8

Hostname: 54e15686d771
IP: 127.0.0.1
IP: ::1
IP: 172.22.0.2
RemoteAddr: 172.22.0.4:37934
GET /invoices HTTP/1.1
Host: backend
User-Agent: curl/8.14.1
Accept: */*
X-Client-Id: orders-app
X-Envoy-External-Address: 172.22.0.1
X-Forwarded-For: 172.22.0.1
X-Forwarded-Host: invoices.example.com
X-Forwarded-Proto: http
X-Request-Id: a5e28c58-e583-449a-b904-9dd91301ffaa
```

The backend learns which client called, but not its secret. The gateway has removed that header.

Repeat the command until you reach the limit of the plan:

```text
HTTP/1.1 429 Too Many Requests
retry-after: 20
content-length: 88
content-type: application/problem+json
date: Thu, 31 Dec 2026 18:44:03 GMT

{"code":"rate_limited","requestId":"e6ef75d2-9c98-4f63-b542-a9d83f850f84","status":429}
```

### Change the plan while the gateway runs

In `groups/billing/group.yaml`, raise the limit of the plan to 100 requests. An excerpt:

```yaml
      plans:
        bronze:
          rateLimit:
            requests: 100
            per: 1m
```

Remove the files of the last run, then render and pack again:

```sh
rm -r out bundle
```

{{< output "local-gateway/render-more" >}}

{{< output "local-gateway/bundle-more" >}}

Copy the new bundle over the old one. The module is still there:

```sh
oras cp --from-oci-layout bundle:local --to-oci-layout bundles/main:local
```

The agent looks for a new bundle every 30 seconds and gives it to Envoy without a restart. Ask the agent which revision Envoy runs:

```sh
curl http://127.0.0.1:8081/status
```

The answer holds the revision under `applied`. An excerpt:

```json
  "applied": {
    "digest": "sha256:61d0b8673dafedca8f7a031c792b88d3d3ef688253127cfe4df98fc77287088b",
    "revision": "222222222222",
    "at": "2026-12-31T19:05:10Z",
```

Once it is `222222222222`, call the API more than three times. The gateway passes every request on.

### Stop the gateway

```sh
docker compose -f compose.yaml -f backend.yaml down -v
```

The command removes the containers and their volumes. Your configuration stays as it is.

{{% /steps %}}

## Next steps

{{< next-steps "docs/get-started/kubernetes" "docs/guides/api-teams/publish-an-api" "docs/guides/operations/status-and-health" "reference/cli/gwr-workload-render" >}}
