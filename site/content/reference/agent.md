---
title: "Agent"
description: "Settings, endpoints and metrics of the agent."
weight: 8
---

The agent, the program `spg-agent`, runs next to Envoy in every pod of a gateway. It comes as a container image, which [Project status](/docs/overview/status/#candidates) names. The agent loads the [bundle](/docs/overview/terms/#bundle) that the [tag](/docs/overview/terms/#tag) of its environment names, inserts the secrets and writes the files for Envoy. If Envoy refuses the new files, the agent goes back to the previous ones.

## Settings

The agent takes its settings from two environment variables. [spg workload render](/reference/cli/spg-workload-render/) writes both, from the gateway and its environment:

| Variable | Content |
| --- | --- |
| `SPG_AGENT_CONFIG` | the settings below, as one JSON object |
| `SPG_ENVOY_BOOTSTRAP` | the file with which Envoy starts, as YAML. It opens the admin socket at `/var/run/envoy/admin.sock`, takes the listeners from `/etc/envoy/generated/lds.yaml` and the clusters from `/etc/envoy/generated/cds.yaml`, loads the extension `envoy.bootstrap.internal_listener`, and sets the runtime value `re2.max_program_size.error_level` to 1000. The agent writes it to `/etc/envoy/generated/bootstrap.yaml`. |

An example of `SPG_AGENT_CONFIG`:

```json
{
  "gateway": "main",
  "environment": "prod",
  "envoy": { "version": "1.40.2" },
  "bundle": { "repository": "registry.example.com/gateway/bundles/main" },
  "registry": {
    "authFile": "/var/run/secrets/spg/registry/config.json",
    "allowedSources": [
      "registry.example.com/gateway/bundles/main",
      "registry.example.com/gateway/policies/"
    ]
  },
  "secretStore": {
    "type": "vault",
    "address": "https://vault.example.com:8200",
    "auth": { "method": "kubernetes", "role": "gateway-agent" },
    "pathPrefix": "kv/gateway"
  }
}
```

| Field | Required | Default | Meaning |
| --- | --- | --- | --- |
| `gateway`, `environment` | yes | | The gateway and the environment that the agent serves. It refuses a bundle for another one. |
| `envoy.version` | yes | | The version of Envoy in the pod, such as `1.40.2`. |
| `bundle.repository` | one of the two | | The repository with the bundles of this gateway. |
| `bundle.layout` | one of the two | | A directory with an OCI image layout instead of a registry, such as [spg bundle](/reference/cli/spg-bundle/) writes. The agent then takes the Wasm modules from it too. spg bundle does not put them there, so copy each one with `oras cp <image>@<digest> --to-oci-layout <directory>`. |
| `bundle.name` | no | | The name of the bundle, if the gateway has several. |
| `bundle.tag` | no | the environment | The tag that names the current bundle. |
| `bundle.pollInterval` | no | `30s` | How often the agent looks at the tag, from `5s` to `24h`. |
| `registry.allowedSources` | yes | | The repositories from which the agent loads bundles and Wasm modules, each with everything below it. |
| `registry.authFile` | no | | The login for the registry, in the format of Docker. Without it, the agent reads as an anonymous user. |
| `caBundle` | no | | CA certificates in PEM for the registry and the secret store, besides the public ones. |
| `trust` | no | | The [signers](/docs/concepts/signing/#the-trust-of-an-environment) whose signature a bundle needs, in the form of the [environment](/reference/resources/environment/), but with only `bundle` and `wasm` under `verify`. Without `verify.bundle`, the agent checks no signature. A bundle that only a keyless signer has signed counts as unsigned. The agent checks no signature of a Wasm module. |
| `secretStore` | yes | | The secret store, as in the [environment](/reference/resources/environment/). |
| `credentials.refreshInterval` | no | `15m` | How often the agent reads the secrets again, from `1m` to `24h`. See [Rotate a client secret](/docs/guides/consumers/rotate-credentials/). |
| `confirmTimeout` | no | `2m` | How long Envoy may take to confirm a file. |
| `limits.bundleBytes` | no | 64 MiB | The size of all files in a bundle, in bytes. |
| `limits.files` | no | 10000 | The number of files in a bundle. |
| `limits.wasmBytes` | no | 32 MiB | The size of one Wasm module, in bytes. |
| `listen` | no | `:8081` | The address of the endpoints. |
| `drainListen` | no | `:8082` | The address of `/envoy/drain`. |
| `drainTime` | no | `30s` | How long Envoy keeps old connections open when a pod ends or its configuration changes, in whole seconds. It must equal the option `--drain-time-s` of Envoy, and should be at least `15s`. Set `terminationGracePeriodSeconds` of the pod about 15 seconds higher. |

A time is a whole number with `ms`, `s`, `m` or `h`. An unknown field is an error.

If you raise `limits`, raise the memory of the agent's container and the size of the volume `/etc/envoy/generated` by the same factor. The files for Envoy lie in memory and count for the agent. For the defaults, 320 MiB and a volume of 128 MiB suffice.

These paths are fixed:

| Path | Content |
| --- | --- |
| `/etc/envoy/generated` | the files for Envoy, with the secrets in them. Mount a volume in memory, in Kubernetes an `emptyDir` with `medium: Memory` and 128 MiB. The agent writes the files with the mode `0640`, so Envoy has to run in the same group. |
| `/etc/spg/files` | the files for services. The agent writes them, and the services read them. |
| `/var/lib/spg` | the volume of the agent, with the last bundle |
| `/var/run/envoy/admin.sock` | the admin socket of Envoy. Without it, the agent takes Envoy for stopped. |
| `/var/run/spg/proc/<service>.sock` | the socket of a service |
| `/var/run/secrets/spg/vault/token` | the token of the ServiceAccount of the pod, for the login to Vault |

## Endpoints

On `listen`:

| Path | Method | Answer |
| --- | --- | --- |
| `/status` | GET | What the gateway runs, as JSON. [Check status and health](/docs/guides/operations/status-and-health/) explains it. |
| `/sync` | POST | `202`: the agent looks at the registry and the secret store now. `429` within 5 seconds of the last call. |
| `/ready` | GET | `200` once the files for Envoy are written, or if Envoy runs already. For the startup probe of the agent. The health check of the image calls it with `spg-agent --probe`. |
| `/healthz` | GET | `200` as long as the agent runs. For the liveness probe of the agent. |
| `/envoy/ready` | GET | `200` if Envoy serves requests with a confirmed bundle and does not drain. For the readiness probe of Envoy. |
| `/metrics` | GET | The metrics of the agent. |
| `/envoy/metrics` | GET | The metrics of Envoy. |

On `drainListen`:

| Path | Method | Answer |
| --- | --- | --- |
| `/envoy/drain` | GET | Lets Envoy finish its connections, and answers `200` after `drainTime`. For the `preStop` hook of Envoy. |

### Answer of /status

| Field | Meaning |
| --- | --- |
| `gateway`, `bundle`, `environment` | What the settings name. |
| `desired` | The bundle that the tag named last, with its digest. Its `revision` follows once the agent has loaded it. |
| `applied` | The bundle that Envoy runs: its digest, its Git commit as `revision`, the time when the agent applied it as `at`, and the time slice as `slice`. |
| `nextSlice` | The number of the next time slice, and when it begins. |
| `inSync` | `true` if `applied` is `desired`, in the current time slice, and Envoy runs the files. |
| `agent` | The version of the agent, and the formats of bundles that it reads. |
| `envoy.live` | `true` if Envoy answers that it is ready. |
| `envoy.confirmed` | `true` once Envoy has loaded a bundle. |
| `envoy.version` | The version that Envoy names. |
| `credentials.total` | The number of secrets that the running bundle needs. |
| `credentials.missing` | Those that the store does not have or has in the wrong form, and those whose new value Envoy has refused. |
| `certificates` | For each certificate for a backend or for a service outside the pods, when it expires. |
| `lastError` | The last code that the agent reported, and when. |

A field without a value is absent.

No answer holds a secret. No endpoint asks for a login, so let a network policy decide who reaches the ports.

## Metrics

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `spg_agent_in_sync` | gauge | | 1 if Envoy runs the bundle that the tag named last, in the current time slice. |
| `spg_agent_bundle_info` | gauge | `state`, `digest`, `revision` | Always 1. The bundle that the tag named last (`state="desired"`) and the one that Envoy runs (`state="applied"`). |
| `spg_agent_build_info` | gauge | `version`, `formats`, `envoy` | Always 1. The version of the agent, the formats of bundles that it reads, and the version of Envoy in its settings. |
| `spg_agent_apply_total` | counter | `result` | Bundles, time slices and new secrets that were `applied`, `refused` by the agent, or `rejected` by Envoy. |
| `spg_agent_apply_duration_seconds` | histogram | | The time from the look at the registry to the last confirmation of Envoy. |
| `spg_agent_last_apply_timestamp_seconds` | gauge | | When the agent applied the bundle that runs. |
| `spg_agent_slice` | gauge | | The number of the time slice that runs. |
| `spg_agent_slice_from_timestamp_seconds` | gauge | | When this time slice began. Absent in slice 0. |
| `spg_agent_next_slice_timestamp_seconds` | gauge | | When the next time slice begins. Absent if there is none. |
| `spg_agent_credentials_missing` | gauge | | The number of secrets in `credentials.missing` of `/status`. |
| `spg_agent_certificate_expiry_timestamp_seconds` | gauge | `credential` | When a certificate for a backend or for a service outside the pods expires. |
| `spg_agent_signature_checks_total` | counter | `class`, `result` | [Checks of signatures](/docs/concepts/signing/#when-the-agent-refuses-a-bundle), by `class`: `bundle` for one from the registry, `state` for the stored one after a restart. The result is `valid`, `invalid` or `missing`. |
| `spg_agent_registry_throttled_total` | counter | | Answers with `429` from a registry. |
| `spg_agent_errors_total` | counter | `code` | Status codes with the level warning or error. |
| `spg_agent_envoy_live` | gauge | | 1 if Envoy answers that it is ready. |

## Status codes

The agent reports these codes in its [log](/reference/log-formats/#lines-of-the-agent), in `lastError` of `/status` and in `spg_agent_errors_total`. Unless a table says otherwise, the gateway keeps running what it has.

### Start

| Code | Level | Meaning | What the agent does |
| --- | --- | --- | --- |
| `AGENT_CONFIG` | error, warning | A setting is wrong or missing. As a warning: `trust` names a keyless signer or `verify.wasm`, which the agent does not check. | It ends with code 1. After a warning it runs on without this check. |
| `AGENT_BOOTSTRAP` | error | `SPG_ENVOY_BOOTSTRAP` is missing or is no YAML mapping, or its file cannot be written. | It ends with code 1. |
| `AGENT_STATE_SIGNATURE` | error | After a restart, the bundle in the volume of the agent is damaged or [its signature does not hold](/docs/concepts/signing/#after-a-restart). | It loads the bundle from the registry again. |

### Bundle

The agent does not try a refused bundle again until the tag names another one, unless the table says so.

| Code | Level | Meaning | What the agent does |
| --- | --- | --- | --- |
| `AGENT_REGISTRY` | warning | The registry does not answer, refuses the login, asks to wait, or does not have the bundle. | It tries again, less and less often. |
| `AGENT_SIGNATURE` | error, warning | The bundle lacks a valid signature. As a warning: `trust` only warns. | It [refuses the bundle](/docs/concepts/signing/#when-the-agent-refuses-a-bundle) and looks for a signature that comes later. After a warning, it applies the bundle. |
| `AGENT_TARGET` | error | The bundle is for another gateway, bundle or environment. | It refuses the bundle. |
| `AGENT_PARTIAL` | error | The bundle holds only a part of the APIs, from a run of [spg render for a preview](/reference/cli/spg-render/#render-a-preview). | It refuses the bundle. |
| `AGENT_FORMAT` | error | The tag names something that is no bundle, its [`bundle.json`](/reference/bundle/#manifest) is invalid, or it has a format that the agent does not know. | It refuses the bundle. |
| `AGENT_FORMAT_UNKNOWN_FIELD` | warning | The manifest has a field that the agent does not know. | It ignores the field and applies the bundle. |
| `AGENT_VERSION` | error | The bundle needs a newer agent. | It refuses the bundle. |
| `AGENT_ENVOY_VERSION` | error | The bundle was rendered for a newer minor version of Envoy than `envoy.version`. | It refuses the bundle. |
| `AGENT_CONTENT` | error | A file does not match its digest, has a path that is not allowed, or breaks a limit. | It refuses the bundle. If a part of it arrived damaged, it tries again. |
| `AGENT_SOURCE` | error | The bundle or a Wasm module lies outside `registry.allowedSources`. | It refuses the bundle. |
| `AGENT_ARTIFACT` | error | A Wasm module does not exist, has another digest, or is no Wasm module. | It refuses the bundle. If the module is missing or arrived damaged, it tries again. |
| `AGENT_SERVICE_MISSING` | error | A [local service](/docs/overview/terms/#local-service) that the bundle needs does not run in the pod. | It refuses the bundle and looks again every 5 seconds. |
| `AGENT_STORAGE` | error | A volume takes no more files, or does not give one back. The message names it. | It refuses the bundle and tries again. If `/etc/envoy/generated` is full, it does not try again: deliver a smaller bundle, or give the pod a larger volume. |

### Secrets

| Code | Level | Meaning | What the agent does |
| --- | --- | --- | --- |
| `AGENT_SECRET_STORE` | warning | The store does not answer, refuses the login, or knows none of several paths. | It changes nothing and tries again. |
| `AGENT_CREDENTIAL_MISSING` | warning, error | The store has no value at the path. | For the hash of a client: the client is denied. For any other secret: it refuses the bundle and tries again, or keeps the old value. |
| `AGENT_CREDENTIAL_MALFORMED` | warning, error | The value has the wrong form, or a key does not match its certificate. | As above. |
| `AGENT_CERTIFICATE_EXPIRED` | warning | A certificate for a backend or for a service outside the pods has expired. | It still uses the certificate. The backend or the service decides. |

### Envoy

| Code | Level | Meaning | What the agent does |
| --- | --- | --- | --- |
| `AGENT_ENVOY_REJECTED` | error | Envoy refused a file, or ended during the change. | It goes back to the previous files, and does not try the refused ones again. |
| `AGENT_ENVOY_TIMEOUT` | error | Envoy did not confirm a file within `confirmTimeout`. | It goes back and tries again later. |
| `AGENT_SLICE_REJECTED` | error | Envoy refused the files of a time slice. | It keeps the previous time slice, so a contract that has expired still counts. It tries again only with a new bundle or a changed secret. |
| `AGENT_ENVOY_UNAVAILABLE` | warning | Envoy does not run, is not ready, or does not answer. | It writes the files, and Envoy reads them when it starts. If Envoy only does not answer, the agent waits. |
| `AGENT_ENVOY_WARMING` | warning | DNS does not answer for a backend or for a service outside the pods. The message names it. | It goes on. Requests that need it can get `503`. |
| `AGENT_ENVOY_MISMATCH` | warning | Envoy has another minor version than `envoy.version`. | It only reports it. |
| `AGENT_DRIFT` | warning | A file on the disk or in Envoy differs from what the agent wrote. | It writes the file again. A changed `bootstrap.yaml` counts too. |

## Related pages

{{< next-steps "docs/guides/operations/status-and-health" "docs/guides/operations/troubleshooting" "docs/concepts/delivery" "reference/bundle" "docs/concepts/credentials" "docs/concepts/signing" "reference/resources/environment" >}}
