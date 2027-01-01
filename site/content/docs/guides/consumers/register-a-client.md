---
title: "Register a client"
description: "Add your application to your group as a client, so that it can get access to APIs."
weight: 1
---

Register your application as a client of your group. It then has a client ID, and you can request access to APIs for it.

## What you need

- The group of your team in the configuration repository, with its `group.yaml`. Here it is `sales/orders`. If your team has none, the platform team creates it. See [Set up a configuration repository](/docs/guides/platform/configuration-repository/).
- spg on your machine. See [Install spg](/docs/get-started/install/).

## Steps

{{% steps %}}

### Add the client to your group

List the client under `clients` in your `group.yaml`. The key is the [name](/docs/overview/terms/#name) of the client, of lower-case letters, digits and hyphens. `{}` keeps every default.

{{< example "register-a-client/groups/sales/orders/group.yaml" >}}

Other resources name the client by the path of its group and its name: `sales/orders:orders-app`.

### Choose the client ID

Your application [sends its client ID](/docs/guides/consumers/call-an-api/#send-the-client-id-and-the-secret) to the gateway. The ID is the name of the client, here `orders-app`, unless you set `clientId`. No two clients may share an ID, in any group. spg validate reports a clash as `CLIENT_ID_DUPLICATE`. Set `clientId` if the name is taken or your application already sends another ID. An excerpt:

```yaml
clients:
  orders-app:
    clientId: sales-orders-app
```

### Find the path of the secret

Every client has a secret. The [secret store](/docs/concepts/environments/#secrets) of each environment holds the hash of that secret at `<pathPrefix>/<group-path>/<client>`, where `pathPrefix` stands in the `secretStore` of the environment. With the environments of these pages, the hash of `orders-app` lies at `kv/gateway/sales/orders/orders-app` in `prod` and at `kv/gateway-test/sales/orders/orders-app` in `test`.

Give this path to the people who run your secret store. [Secrets and credentials](/docs/concepts/credentials/#what-the-store-holds) shows the form of the value. spg neither creates the secret nor reads the secret store, so it cannot tell whether the hash is there. If the hash must lie elsewhere, set [`credential.path`](/reference/resources/group/#spec-clients-name-credential), relative to `pathPrefix`. To change the secret later, see [Rotate a client secret](/docs/guides/consumers/rotate-credentials/).

### Check the configuration

Run spg validate from the root of the configuration repository, with the inputs of your repository. These pages use `platform/` and `groups/`:

{{< output "register-a-client/validate" >}}

### Open a pull request

Commit the change on a branch and open a pull request. In a repository that gives every team its place, your own team approves it.

{{% /steps %}}

## Check that it works

After the merge, your `group.yaml` on the main branch lists the client. A contract can then name it as `client: sales/orders:orders-app`.

## Related pages

{{< next-steps "docs/guides/consumers/request-access" "docs/guides/consumers/rotate-credentials" "docs/concepts/groups-apis-clients" "reference/resources/group" >}}
