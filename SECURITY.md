# Security policy

This page says how to report a vulnerability in Symplegate and what happens next.

## Report a vulnerability

1. Open the **Security** tab of this repository.
2. Click **Report a vulnerability**.
3. Fill in the form and submit it.

Only the maintainers see the report. Do not open an issue, a discussion or a pull request for a vulnerability, and do not describe it in public before a fix is released.

A good report contains:

- the versions of `spg`, the agent and Envoy;
- the smallest configuration that shows the problem;
- the request or the steps that trigger it;
- what an attacker gains.

Test against your own installation only. Symplegate runs no hosted service.

## What happens next

| Step | When |
| --- | --- |
| A first answer | within 5 working days |
| An assessment: confirmed or not, and how severe | within 14 days |
| A fix, or a plan with a date | within 90 days |

The fix is prepared in private and released. Then the advisory is published. It credits you unless you prefer otherwise. The project pays no reward.

## Supported versions

Until the first release, only the newest candidate gets security fixes. From then on until version 1.0, only the latest release does.

## What counts

Everything this repository releases: `spg`, the agent, the validators, the Wasm modules, the policy catalog, the Helm chart and the SDK for policies. The Envoy configuration that `spg` renders counts too.

Examples:

- A request passes a policy that should stop it: authentication, a contract, a rate limit, validation.
- A policy lets requests through when it fails, although it should reject them.
- A secret reaches the bundle, a log or Envoy's configuration dump.
- The agent applies a bundle that verification should refuse.
- A team's configuration changes the gateway outside its own group.
- One request makes a validator or the agent stop or run out of memory.

## What does not count

- **Envoy.** Report it to [Envoy](https://github.com/envoyproxy/envoy/security/policy). Tell us too if Symplegate's configuration makes it worse.
- **Other dependencies.** Report them to their projects. Tell us if a release of Symplegate contains the affected version.
- **A configuration that ignores a documented warning.**
- **Limits the documentation states.** One example: Envoy recommends its Wasm extension only for trusted clients and backends, and Symplegate says how it reduces that risk.
