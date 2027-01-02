---
title: "Check status and health"
description: "See which version a gateway runs and whether it is healthy."
weight: 1
---

Ask the agent which bundle a gateway runs, whether it is the latest one, and whether Envoy serves requests. Each replica of a gateway has its own agent and answers for itself.

## What you need

- Access to port 8081 of the pod, for example with `kubectl port-forward`. The commands below expect it at `localhost:8081`.
- The [digest](/docs/overview/terms/#digest) of the bundle that should run. [spg push](/reference/cli/spg-push/) prints it.

## Steps

{{% steps %}}

### Ask for the status

```sh
curl http://localhost:8081/status
```

```json
{
  "gateway": "main",
  "environment": "prod",
  "desired": {
    "digest": "sha256:237c6a1e9492dd45a5d158e0fb43fbe7437852fcb562d724c1d4159853f89234"
  },
  "applied": {
    "digest": "sha256:e0c038ac73c873994826a89fa2bfbd983a07ae0a6dab10954f76870d4778fe78",
    "revision": "71ee59d769f88422a89cc2ac8b9af7affe3a7d2d",
    "at": "2026-12-28T06:46:49Z",
    "slice": {
      "index": 0
    }
  },
  "nextSlice": {
    "index": 1,
    "from": "2027-04-01T00:00:00Z"
  },
  "inSync": false,
  "agent": {
    "version": "dev",
    "formats": [
      1
    ]
  },
  "envoy": {
    "live": true,
    "confirmed": true,
    "version": "1.40.2"
  },
  "credentials": {
    "total": 4,
    "missing": [
      "sales.orders.returns-app"
    ]
  },
  "certificates": [
    {
      "id": "upstream/billing/invoices/certificate",
      "notAfter": "2026-12-29T06:46:47Z"
    }
  ],
  "lastError": {
    "code": "AGENT_SIGNATURE",
    "at": "2026-12-28T06:46:54Z"
  }
}
```

### Compare what runs with what should run

- **`inSync`** is `true` if Envoy runs the bundle that the [tag](/docs/overview/terms/#tag) of this environment names, in the current [time slice](/docs/overview/terms/#time-slice). Here it is `false`.
- **`desired`** is the bundle that the tag names. Its digest must be the one that spg push printed. While the registry does not answer, `desired` is the bundle that the tag named last. Envoy may not run this bundle yet, or the agent may have refused it. So a script that waits for a change must compare `applied`.
- **`applied`** is the bundle that Envoy runs. Its `revision` is the Git commit that the pipeline gave [spg bundle](/reference/cli/spg-bundle/).
- **`lastError`** is the last code that the agent reported, even if the problem is over or concerns something else. Here the new bundle [has no valid signature](/docs/guides/platform/sign-and-verify/#when-a-bundle-has-no-valid-signature), so the gateway keeps the previous one. The [reference](/reference/agent/#status-codes) lists every code.
- **`nextSlice`** says when the configuration changes next by itself: a contract or an exemption expires, or an API with [`afterSunset: gone`](/reference/resources/group/#spec-apis-name-lifecycle) has passed its last day.

A new bundle takes a moment. The agent looks at the registry every 30 seconds, unless its settings name another interval.

### Look for missing secrets

`credentials.missing` lists the secrets of the running bundle that the store does not have or has in the wrong form, and those whose new value Envoy has refused. Here it has no hash for `returns-app` of the group `sales/orders`. The gateway denies a client on this list wherever an API asks for its secret. For any other secret it keeps the old value, but a new pod does not start.

A secret that stops a new bundle is not on this list. The log of the agent names it.

`certificates` says until when each certificate for a backend or for a service outside the pods is valid.

### Apply a change at once

The agent looks at the registry every 30 seconds and at the secret store every 15 minutes. If a suspended contract or a [new secret](/docs/guides/consumers/rotate-credentials/) cannot wait, tell the agent of every pod to look now:

```sh
curl -X POST http://localhost:8081/sync
```

The agent answers `202`, asks the registry for the current bundle and reads all secrets again. It answers `429` if you asked less than 5 seconds ago.

Then check in each pod that the change has arrived:

- **A new bundle:** the digest in `applied` is the one that spg push printed.
- **A new secret:** the log of the agent says `the agent has applied new values of credentials`.

`inSync` does not show this. It stays `true` while the registry or the store does not answer. The log then has `AGENT_REGISTRY` or `AGENT_SECRET_STORE`.

### Ask whether Envoy serves requests

```sh
curl -i http://localhost:8081/envoy/ready
```

`200` means that Envoy serves requests. With `503`, the pod gets no traffic. The [reference](/reference/agent/#endpoints) lists the other addresses that the probes of Kubernetes use.

An outage of the registry or of the secret store does not change this answer, because a pod that runs keeps serving. A new pod needs both to start, so delete no pods during an outage.

{{% /steps %}}

## Check that it works

`/status` shows `"inSync": true` and in `applied` the digest that spg push printed, and `/envoy/ready` answers `200`. After a restart of the agent, `inSync` is `false` until the registry has answered.

## Related pages

{{< next-steps "docs/guides/operations/troubleshooting" "docs/guides/operations/metrics" "reference/agent" "docs/concepts/delivery" >}}
