---
title: "How it works"
description: "How a change goes from a pull request to a running gateway."
weight: 2
---

A change to your gateways is a change to YAML files in Git. spg validate checks it in the pull request. After the merge, [spg render](/reference/cli/spg-render/) turns it into files for Envoy. An agent loads them into the gateway.

```mermaid
flowchart LR
  write["Write YAML<br>in a branch"] --> validate["spg validate<br>in the pull request"]
  validate -->|errors| write
  validate -->|no errors| merge["Review<br>and merge"]
  merge --> render["spg render<br>per gateway and environment"]
  render --> push["spg bundle,<br>spg push"]
  push --> registry["Registry"]
  registry --> agent["Agent<br>next to Envoy"]
  agent --> envoy["Envoy"]
```

Your pipeline runs spg. spg reads only the files that its command line names. To check and render, it needs no Git and no network.

## Write YAML

Each team changes the files of its own group, in a branch of the configuration repository. The platform team changes the files of the platform. Nobody writes Envoy configuration.

Here the team billing renames its plan `gold` to `premium`:

{{< example "how-it-works-finding/groups/billing/group.yaml" >}}

## Check the pull request

The pipeline runs spg validate on the whole configuration, not only on the changed file. A change in one file can break another. Here the contract of `orders-app` and the override for `prod` still name `gold`:

{{< output "how-it-works-finding/validate" >}}

Each finding names the file, line and column, a code and the problem. An error makes spg exit with code 1. The check of the pull request then fails. The team corrects both files in the same pull request. The next run reports no error. [Fix validation findings](/docs/guides/api-teams/fix-findings/) shows how to read and correct a finding.

spg validate checks every environment, on the [reference date](/docs/overview/terms/#reference-date) and on each later date when a contract or an exemption ends. To see which policies an API gets and where each one comes from, reviewers run [spg explain](/docs/guides/api-teams/explain-policies/).

## Review and merge

Your Git hosting decides who approves a change, for example with a `CODEOWNERS` file that lets the API team approve every contract for its API. If the pipeline names the directory of each team as a bound [source](/docs/concepts/configuration/), spg reports a group that lies in another team's directory. A team can then change only its own group and the groups below it. After the merge, the main branch holds the configuration of your gateways.

## Render

The platform team describes each gateway in a resource of the kind `Gateway`. The resource also selects the APIs that the gateway serves. After the merge, the pipeline asks spg gateway list which gateways to render in which environment:

{{< output "how-it-works/gateway-list" >}}

For each line, the pipeline runs spg render. spg render first repeats the checks of spg validate. If they find an error, it writes nothing. Otherwise it resolves the policies of every API that the gateway serves. Then it writes the files that Envoy reads into the directory `out/`:

{{< output "how-it-works/render" >}}

The files hold no secrets. [spg bundle](/reference/cli/spg-bundle/) packs them into a [bundle](/docs/overview/terms/#bundle). [spg push](/reference/cli/spg-push/) uploads it to a registry and moves the [tag](/docs/overview/terms/#tag) of the environment to it. An environment can require that your pipeline [signs each bundle](/docs/concepts/signing/). The agents then apply only a bundle with a valid signature.

## Apply

In every pod of a gateway, an agent runs next to Envoy. It looks at the tag of its environment every 30 seconds. If the tag names another bundle, the agent loads it, reads the [secrets](/docs/concepts/credentials/) and writes the files for Envoy. Envoy loads them without a restart. If it refuses a file, the agent goes back to the previous files. [Check status and health](/docs/guides/operations/status-and-health/) shows which bundle a gateway runs.

## Related pages

{{< next-steps "docs/get-started/first-configuration" "docs/guides/platform/configuration-repository" "docs/concepts/delivery" "docs/guides/operations/status-and-health" "reference/cli/spg-validate" >}}
