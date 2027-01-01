---
title: "Troubleshooting"
description: "From a symptom to its cause."
weight: 4
---

Start with what you see, and follow it to its cause. Most answers stand in `/status` of the agent, in its log, or in the answer of the gateway. [Check status and health](/docs/guides/operations/status-and-health/) and [Read the logs](/docs/guides/operations/logs/) show how to get them.

## What you need

- Access to port 8081 of the pod.
- The logs of the containers in the pod, and of each [service outside the pods](/docs/overview/terms/#service-outside-the-pods) that a policy uses.

## A new pod does not become ready

The agent lets Envoy start only once it has written its files. Look in the log of the agent for the last line with the level `error`, or for `AGENT_REGISTRY` and `AGENT_SECRET_STORE`:

| Code | Cause | What to do |
| --- | --- | --- |
| `AGENT_CONFIG`, `AGENT_BOOTSTRAP` | The agent cannot read its settings. It ends, and Kubernetes starts it again. | Correct the settings that the message names. |
| `AGENT_REGISTRY` | The registry does not answer, refuses the login, or has no bundle with the tag of this environment. | Check the address, the login and the tag. The agent tries again by itself. |
| `AGENT_SECRET_STORE` | The store does not answer, refuses the login, or knows none of several paths. | Check the [role of the agent in Vault](/docs/guides/platform/environments-and-secrets/#let-the-pods-log-in) and `pathPrefix`. For a new gateway, write the hash of the first client. |
| `AGENT_SERVICE_MISSING` | The bundle needs a service that does not run in this pod. | Add the service to the pod, or remove the policy that uses it. |
| `AGENT_ENVOY_REJECTED` | Envoy refused the files. | Read in the log of `envoy` why. Deliver a corrected bundle, or correct `GWR_ENVOY_BOOTSTRAP`. |

Any other code with the level `error` means that the agent refused the bundle. The [next table](#a-change-does-not-reach-the-gateway) has the usual ones, and the [reference](/reference/agent/#status-codes) lists all.

If `/ready` answers `200`, the agent has written its files, and Envoy does not start. Read the log of `envoy`.

## A change does not reach the gateway

Compare `desired` and `applied` in `/status`.

- **`desired` is the old bundle.** Either the tag still names it: look at the last step of your pipeline, because [gwr push](/reference/cli/gwr-push/) has to move the tag of the environment. Or the agent does not reach the registry: its log then has `AGENT_REGISTRY`.
- **`desired` is the new bundle and `applied` the old one.** If `envoy.live` is `false`, the new bundle waits for Envoy: read the log of `envoy`. Otherwise the agent or Envoy refused it, or the secret store does not answer. Search the log of the agent for the digest of `desired`: the agent reports a cause once and not with every try.
- **Both are the new bundle, and `inSync` is `false`.** If `envoy.live` is `false`, Envoy does not run or is not ready, and its log says why. Otherwise the agent could not apply the current time slice (`AGENT_SLICE_REJECTED`), or it is repairing a file (`AGENT_DRIFT`).

After an outage of the registry or of the secret store, the agent tries again by itself. The other causes need you:

| Code | Cause | What to do |
| --- | --- | --- |
| `AGENT_SIGNATURE` | No signer from `trust` in the settings of the agent has signed the bundle. | Check the [step of your pipeline that signs](/docs/guides/platform/sign-and-verify/#sign-in-the-pipeline). After a [new key](/docs/guides/platform/sign-and-verify/#change-the-key), check that the pods have its signer. A signature that comes late [still counts](/docs/guides/platform/sign-and-verify/#when-a-bundle-has-no-valid-signature). |
| `AGENT_TARGET` | The bundle was rendered for another gateway or environment. | Render and push it for this one. |
| `AGENT_VERSION` | The bundle needs a newer agent. | Upgrade the agent. |
| `AGENT_ENVOY_VERSION` | The bundle was rendered for a newer Envoy than the setting `envoy.version` names. | Upgrade Envoy and raise `envoy.version`. |
| `AGENT_SOURCE` | A Wasm module comes from a repository that the gateway does not allow. | Add the repository to `registry.allowedSources`, or take the module from an allowed one. |
| `AGENT_CREDENTIAL_MISSING` or `AGENT_CREDENTIAL_MALFORMED` with the level `error` | A policy, a backend or a service outside the pods needs a secret that the store does not have, or has in the wrong form. | Write the secret into the store. The log of the agent names its path. The agent then goes on by itself. |
| `AGENT_ENVOY_REJECTED`, `AGENT_SLICE_REJECTED` | Envoy refused the files. The agent does not try them again. | Read the log of `envoy`, and deliver a corrected bundle. |
| `AGENT_ENVOY_TIMEOUT` | Envoy did not confirm the files in time. The agent tries again by itself. | If the code comes back, give Envoy more CPU or raise `confirmTimeout`. If somebody has replaced a directory below `/etc/envoy/generated`, delete the pod. |

## A client gets 401 or 403

Look at `code` in the answer. [Gateway error responses](/reference/error-responses/#codes) lists every code. The client team finds what to do in [Call an API through the gateway](/docs/guides/consumers/call-an-api/#read-the-answer).

| Code | Status | Cause |
| --- | --- | --- |
| `invalid_client` | 401 | The client ID or the secret is missing, empty or sent more than once, or the secret is wrong. A client sends both with HTTP Basic, or in the headers `x-client-id` and `x-client-secret`. If `credentials.missing` in `/status` names the client, the store has no usable hash for it, or `pathPrefix` is wrong. |
| `no_contract` | 403 | No contract gives this client access to the API, or the contract has expired. A misspelt client ID gets this answer too. |
| `contract_suspended` | 403 | The contract is suspended. |
| `token_invalid` | 401 | The JSON Web Token is missing or not sent as `Authorization: Bearer <token>`, or it fails a check: signature, expiry, issuer or audience. |
| `access_denied` | 403 | [`gwr-ip-allow-list`](/policies/gwr-ip-allow-list/) rejected the request: the address of the client lies outside `allow` or inside `deny`, or a header of `requireHeaders` is missing or empty. |

[`gwr-client-contract`](/policies/gwr-client-contract/) gives the reason in `message` of its line in the log of `envoy`. [`gwr-jwt`](/policies/gwr-jwt/) and `gwr-ip-allow-list` write no line of their own. If the API has the policy [`gwr-access-log`](/policies/gwr-access-log/), its line gives their reason in `details`.

If the client has just changed its secret, check that the store holds [both hashes](/docs/guides/consumers/rotate-credentials/#write-both-hashes-into-the-store). `POST /sync` makes the agent of a pod read them at once. Send it to every pod.

## A client gets another error

| Code | Status | Cause |
| --- | --- | --- |
| `request_invalid` | 400 | The request breaks the OpenAPI or WSDL document of the API, or a strict rule of its validator. `detail` names the place and the rule, such as `body /amount: required`. [`gwr-oas-validation`](/policies/gwr-oas-validation/#answers-a-caller-can-get) and [`gwr-wsdl-validation`](/policies/gwr-wsdl-validation/#answers-a-caller-can-get) list their other codes. |
| `unknown_host` | 404 | No API of this gateway has the host of the request. Check the spelling of the host, and whether the change that adds the API has arrived. |
| `api_sunset` | 410 | The API has `afterSunset: gone`, and its last day has passed. |
| `request_too_large` | 413 | The body is larger than [`gwr-size-limit`](/policies/gwr-size-limit/) allows, or than a policy that reads the body takes. |
| `rate_limited` | 429 | The limit of the API, of the route or of the client's plan is used up. The header [`retry-after`](/reference/error-responses/#retry-after) says how many seconds to wait. |
| `upstream_unavailable` | 503 or 502 | The gateway does not reach the backend. |
| `upstream_timeout` | 504 | The backend did not answer in time. The gateway waits 15 seconds, unless a policy sets another time. |
| `idle_timeout` | 504 or 408 | No byte of the request or its answer moved for 5 minutes, unless a policy sets another time. |
| `policy_unavailable` | 503 | A policy could not run. Look for [`policy_failed`](/reference/log-formats/#when-a-policy-cannot-run) in the log of `envoy`, and for [`"result":"failed"`](/reference/log-formats/#results) there or in the log of the service. For a service outside the pods, look for [`handshake_failed`](/reference/log-formats/#events) in its log. If the service refused the gateway, only this line gives the reason. If there is none of these, `gwr-jwt` could not fetch the keys of your identity provider. |
| `policy_overloaded` | 503 | A policy that runs as a service has no memory left for another body. |
| `gateway_overloaded` | 503 | Envoy is running out of memory and refuses new requests. |
| `gateway_error` | any | Envoy refused the request for another reason, for example because of `%2F` in the path. |

If the log of the agent has `AGENT_ENVOY_WARMING`, it names the backends and the services outside the pods whose host names DNS does not resolve.

## Somebody changed a file in the pod

The agent compares the files of Envoy once a minute with what it wrote, writes back what differs, and reports `AGENT_DRIFT`. Change the configuration in Git instead.

## Check that it works

`/status` shows `"inSync": true`, and the request that failed gets the answer of the backend.

## Related pages

{{< next-steps "docs/guides/operations/status-and-health" "docs/guides/operations/logs" "reference/agent" "reference/error-responses" "docs/guides/platform/rollback" >}}
