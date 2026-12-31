# 018 Plan

How `gwr guide` is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Packages

```text
internal/guide/
  guide.go        # package guide: embeds the two files
  guide.md        # the text that gwr guide prints
  agents.md       # the lines for AGENTS.md, which gwr guide --help prints
cmd/gwr/
  guide.go        # cobra command "guide"
  guide_test.go   # acceptance criteria 1 to 7; only this package can build the command tree
```

## Notes

- **The tests read the guide as Markdown.** They take the commands from its `sh` blocks and the API from its `yaml` block, so an example in the text cannot differ from what the test runs.
- **Commands run in the process of the test,** like the examples of the documentation site. The test replaces the group, the API and the paths of an example with those of the sample configuration.
- **No new package behind `validate` or `render`.** Only `cmd/gwr` imports `internal/guide`.

## The text of the trial

The build starts with this text. The table in the spec (Trial) belongs to the text before it. Since then, the first two bullets under "Add an API" say that another policy can identify the client, and the examples have new names.

````markdown
# Working in a Gatewright configuration

`gwr` checks and resolves the files of this repository. Ask `gwr` instead of working out the result from the files.

## Check every change

`--platform` names the platform's files, `--source` the files of the groups. The pipeline of the repository shows the paths. With the directories `platform/` and `groups/`:

```sh
gwr validate --strict --platform platform --source groups
gwr explain library:catalog --env test,prod --platform platform --source groups
```

- `gwr validate` says whether the configuration is valid. Exit code 0 is valid, 1 means findings, 2 a wrong call. It does not say whether the configuration does what was asked.
- `gwr explain <group>:<api> --env <env>` lists the policies that run, where each comes from, and the contracts with their status. What it does not list does not run in that environment, so name every environment that the task touches.

Run both after every change. Run each as a command of its own, without `;`, `&&`, a pipe or `$?`: the permission to run `gwr` often covers only that.

## Where things stand

| Kind | Holds |
| --- | --- |
| `Group` | the APIs of a team with host, upstream, plans and policies, and its clients |
| `GroupOverride` | other values for one environment |
| `Contract` | gives one client access to one API, with a plan of this API |
| `PolicyDefinition` | a policy; its `configSchema` lists the settings and says which are required |
| `PolicyBinding` | policies that the platform requires for many APIs |

`gwr schema export <dir>` writes the JSON Schema of every kind. Use a directory outside the repository. `group.json` holds the fields of an API, `policy.json` those of an entry under `policies`.

## Add an API

Add it under `spec.apis` of the group:

```yaml
    catalog:
      host: catalog.example.net
      upstream: https://catalog.example.internal
      plans:
        standard:
          rateLimit: { requests: 50, per: 1m }
      policies:
        - ref: gwr-jwt@1
          config:
            issuer: https://id.example.org/partners
            audiences: [catalog-api]
            jwksUri: https://id.example.org/partners/.well-known/jwks.json
        - ref: gwr-contract-rate-limit@1
```

- **A plan limits nothing by itself.** Its limit applies only where `gwr-contract-rate-limit` runs after a policy that identifies the client: `gwr-client-contract`, or one whose definition provides `client-identity`. If `gwr explain` lists only one of the two or none, add what is missing to the new API.
- **Where `gwr-client-contract` runs, only a client with a contract can call the API,** and a contract needs a plan. Where no policy identifies the client, contracts have no effect.
- **Write every policy that was asked for.** If a required setting was not given, write the most likely value and name it in your answer as a guess. A value that you built from a host name is a guess too.
- **A standard policy needs its `PolicyDefinition` in the platform.** If it is missing, do not write one: say that the platform team adds it with `gwr catalog import`.

## Fix a finding

A finding names the file, the line, a code and what is wrong. If there is more than one way to fix it, take the one that changes least, and name the others in your answer. Leave a finding that neither your change caused nor the task names, and report it.

## Explain an API

Report what `gwr explain` lists. With `--format json` it also shows the settings of each policy and the limit of each contract, with bindings and overrides applied. That limit has an effect only if `gwr-contract-rate-limit` is among the policies; if it is not, say so.

## Secrets and standard policies

- Write no secret into a file. A file holds only the path of a credential in the secret store.
- Do not change a `PolicyDefinition` whose name starts with `gwr-`. It is a copy of a standard policy.
````
