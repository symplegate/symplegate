---
title: "Rotate a client secret"
description: "Replace a secret without an outage."
weight: 4
---

Give your client a new secret without a single failed request. For a while, the gateway accepts the old and the new secret, so your application can switch at any time in between.

## What you need

- Your client, registered in your group. Here it is `orders-app` of `sales/orders`. See [Register a client](/docs/guides/consumers/register-a-client/).
- The path of its hash in the secret store, and someone who may write there. Symplegate never writes to the store. See [Find the path of the secret](/docs/guides/consumers/register-a-client/#find-the-path-of-the-secret).
- The interval at which the agent reads the store: 15 minutes, unless the platform team sets [`agent.credentialRefreshInterval`](/reference/resources/gateway/#spec-agent) of the gateway. It can differ per environment.

## Steps

Each environment has a store of its own. Take these steps in each environment whose secret changes. Where the client sets `credential.version` for the environment, in `group.yaml` or `group.<env>.yaml`, take only the first step, then go on with [If the client pins a version](#if-the-client-pins-a-version).

{{% steps %}}

### Create the new secret and its hash

Your organization creates the secret with its own tools. The store holds only its SHA-256 hash. This command prints it:

```sh
printf %s "$secret" | sha256sum
```

For the new secret `orders-secret-2` of these pages, it prints:

```text
fc6eba076cf5f95cb4b7391f963f3ffbfe71407911b4484a8fa75ef55bdd9632  -
```

The hash is the part before the spaces. `echo` instead of `printf` would add a line break and give another hash.

### Write both hashes into the store

Put the hash of the new secret in `sha256`, and the hash of the old one in `sha256Previous`. In `prod`, this is the value at `kv/gateway/sales/orders/orders-app`:

```json
{
  "sha256": "fc6eba076cf5f95cb4b7391f963f3ffbfe71407911b4484a8fa75ef55bdd9632",
  "sha256Previous": "5ef32ff1ca87e7d17312fdc6695464f8d6e7f867eee0844fb240ad78a802c834"
}
```

Each hash has 64 characters, `0-9` and `a-f`. A value of another form, or one without `sha256`, locks the client out with both secrets until it is right. The agent then logs [`AGENT_CREDENTIAL_MALFORMED`](/reference/agent/#secrets).

### Wait until every pod has the value

The agent of each pod reads the store again at its interval, give or take a tenth. With the default of 15 minutes, wait 17 minutes. The gateway takes the new value without a restart.

Until then, a pod can still refuse the new secret:

```sh
curl -i https://invoices.example.com/invoices \
  -H 'x-client-id: orders-app' \
  -H 'x-client-secret: orders-secret-2'
```

```text
HTTP/1.1 401 Unauthorized
content-length: 90
content-type: application/problem+json
date: Tue, 29 Dec 2026 12:37:34 GMT

{"code":"invalid_client","requestId":"e9f4a37b-ebba-45b2-8b61-e461bbe575fa","status":401}
```

So one answer `200` speaks only for the pod that gave it. If the store does not answer, an agent keeps the old value. The sure sign is a line that the [agent](/reference/log-formats/#lines-of-the-agent) of every pod writes after your change: `the agent has applied new values of credentials`, or `the agent has applied the bundle` if a new bundle came first. The line names no client, so one from before your change says nothing. Whoever runs the gateway can also [tell every agent to read the store now](/docs/guides/operations/status-and-health/#apply-a-change-at-once).

### Switch your application to the new secret

Give every instance of your application the new secret. The same request now gets through:

```text
HTTP/1.1 200 OK
content-type: application/json
date: Tue, 29 Dec 2026 12:37:36 GMT
content-length: 66

{"invoices":[{"id":"INV-1001","total":"120.00","currency":"EUR"}]}
```

The old secret gets the same answer for as long as its hash stays in the store. The gateway sets no limit.

### Remove the old hash

Once no instance of your application sends the old secret, write the value with `sha256` alone:

```json
{
  "sha256": "fc6eba076cf5f95cb4b7391f963f3ffbfe71407911b4484a8fa75ef55bdd9632"
}
```

Each pod refuses the old secret after its next read of the store, with the default at most 17 minutes later.

{{% /steps %}}

### If the client pins a version

With [`credential.version`](/reference/resources/group-override/#spec-clients-name-credential), the agent reads exactly that version of the value in Vault. It reads it when it loads a bundle, not at its interval. So every new value takes a commit, and Git shows each change. The value has the same keys as above.

Have the value with both hashes written as a new version, and find out its number. Raise `credential.version` to that number in the override of the environment, here to 8:

{{< example "rotate-credentials/groups/sales/orders/group.prod.yaml" >}}

Check the configuration:

{{< output "rotate-credentials/validate" >}}

Only a `vault` store has versions. In an environment with a `file` or `env` store, spg validate reports `CLIENT_CREDENTIAL_VERSION`.

Commit the change and open a pull request. Once every pod runs the new bundle, switch your application to the new secret. [Check status and health](/docs/guides/operations/status-and-health/) shows which bundle a pod runs.

To remove the old hash, have the value with `sha256` alone written as the next version. Raise `credential.version` to its number in a second pull request. Each pod refuses the old secret once it runs that bundle.

Write each version before its commit reaches the gateway. A bundle that names a version the store lacks locks the client out with both secrets. The agent looks for the version again at its interval, and lets the client in once it has found it.

## Check that it works

After the agents have read the value without `sha256Previous`, send a request with the old secret:

```sh
curl -i https://invoices.example.com/invoices \
  -H 'x-client-id: orders-app' \
  -H 'x-client-secret: orders-secret-1'
```

```text
HTTP/1.1 401 Unauthorized
content-length: 90
content-type: application/problem+json
date: Tue, 29 Dec 2026 12:37:37 GMT

{"code":"invalid_client","requestId":"3db872cf-34a9-4fa7-a24a-d0ec9f2cf351","status":401}
```

The new secret still gets `200`. In the [log](/docs/guides/operations/logs/#find-the-lines-of-the-policies), the line of [`spg-client-contract`](/policies/spg-client-contract/) for the refused request says `wrong secret`.

## Related pages

{{< next-steps "docs/concepts/credentials" "docs/guides/consumers/register-a-client" "docs/guides/consumers/call-an-api" "docs/guides/operations/status-and-health" "reference/resources/group-override" >}}
