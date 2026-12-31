# 018 Guide Command

Status: draft

`gwr guide` prints how to work in a configuration repository. A coding agent reads it before it changes a file, and so can a person. This spec defines the command, what its text must say, and the three lines with which a repository sends a coding agent to it.

Background: [docs/concept.md](../../docs/concept.md), section "The User's Own Agent", and open decision 31. `gwr validate` and `gwr schema export` are in [spec 001](../001-resource-model/spec.md), `gwr explain` in [spec 002](../002-policy-resolution/spec.md). This spec says "coding agent" for a program such as Claude Code or Codex, because "agent" is the agent of the gateway pod in most other specs.

One thing is decided: the help for coding agents (L-03) comes before `gwr ai` (Andreas, 2026-12-31, open decision 31). Everything else in this spec is a proposal.

Statements are marked. **Tested** means tried on 2026-12-31 with Claude Code (see Trial). **Documented** refers to the documentation of a tool, read on that day. **Assessed** is neither.

## Requirements covered

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| C-22 | `guide` | the command | V1 |
| L-03 | Teach a coding agent the tasks in a configuration repository | the text of the guide and `AGENTS.md` | V1 |

## Scope

In scope: the command, the rules for its text, and the content of `AGENTS.md`.

Out of scope:

- Hints in findings (L-02) and examples in the schemas (L-01).
- `gwr mcp` (L-08). A coding agent with a shell calls `gwr` like any other command. MCP is for programs without a shell.
- `gwr ai` (C-19, [spec 017](../017-ai-command/spec.md)), which comes later.
- A folder with a skill (`SKILL.md`). See Alternatives considered.
- Steps for adding a contract, for attaching a policy to an API that exists, and for the tasks of the platform team. The trial had no such task (open question 6).

## Overview

```text
configuration repository    AGENTS.md: "run gwr guide"
      │ the coding agent reads it
      ▼
gwr guide                   prints the guide of this version of gwr
      ▼
coding agent                changes files, then runs gwr validate and gwr explain
```

- **The text comes from `gwr`.** It always fits the version that runs, and no copy in a repository grows old.
- **The repository holds three lines.** They name the command and nothing that changes.

## The command

```text
gwr guide
```

- It prints the guide as Markdown on standard output and exits with code 0.
- It has no options except `--help` and takes no argument. Anything else is a usage error with exit code 2.
- It reads no input, needs no network and writes no file.
- `gwr --help` lists it as `Print how to work in a configuration repository, for people and coding agents`. In nine of the 51 earlier runs (see Trial), the task named `gwr --help`, and the help listed `guide`. Claude Haiku 5.5 found the guide there in all nine (tested).

## `AGENTS.md`

```markdown
# Gatewright configuration

This repository configures API gateways with Gatewright. Before you change or explain anything here, run `gwr guide` as a command of its own and follow it.
```

- **A person adds it.** `gwr` writes no file in the repository for this. The documentation site shows the lines, and `gwr guide --help` prints them. A repository that has an `AGENTS.md` gets the paragraph in its own file.
- **Why this file.** Many coding agents read it, among them Codex, Cursor, Gemini CLI and GitHub Copilot (documented, [agents.md](https://agents.md/)). Claude Code reads it if the repository has no `CLAUDE.md`. If there is one, the line `@AGENTS.md` in it does the same (documented, [Claude Code](https://code.claude.com/docs/en/memory)).

## The text

The implementation starts with the text of the trial in [plan.md](plan.md). The wording may change without a change to this spec. The text must say:

| The guide says | Because |
| --- | --- |
| Ask `gwr` instead of working out the result from the files. | With neither the guide nor an answer from `gwr`, none of four explanations was right (tested) |
| `gwr validate` and `gwr explain` need `--platform` and `--source`, with an example. | In ten runs without the guide, a call lacked them (tested) |
| After every change, run both, each as a command of its own. | Claude Code asks before it runs a command with a part that it cannot check, such as `echo "exit=$?"`. Nobody could answer in the trial. With an earlier text that lacked this sentence, 12 of 33 runs got no check. With the sentence, each of the 43 runs that read the guide got one (tested) |
| `gwr validate` does not say whether the configuration does what was asked. | It passes an API without the JWT check that the task asked for (tested) |
| `gwr explain` shows only the environments that `--env` names. | A rule for `prod` stays invisible in `test` (tested) |
| What `Group`, `GroupOverride`, `Contract`, `PolicyDefinition` and `PolicyBinding` hold, and how to read the fields of every kind with `gwr schema export`. | Nothing in a repository shows that an API has a list `policies` until one uses it |
| A plan limits nothing unless `gwr-contract-rate-limit` runs, and that policy needs one that identifies the client, usually `gwr-client-contract`. | Told only that `gwr` exists, the small model wrote three of three APIs without a limit and did not say so (tested). `gwr validate` did not warn about it then. Now it does (`RESOLVE_PLANS_UNENFORCED`, spec 002), but the guide keeps a coding agent from making the mistake |
| Write every policy that was asked for. Guess a missing value and name the guess. | With the task alone, the small model left out the JWT check in three of three runs. It did not know where a policy goes, and it did not want to guess the audience (tested) |
| If a finding has more than one fix, take the one that changes least and name the others. Leave a finding that neither the change caused nor the task names, and report it. | A contract with a plan that does not exist can take another plan, or the API can get the plan. `--strict` also fails for a warning that was there before |
| Files hold the path of a secret, never the secret. Copies of standard policies stay as they are. | S-01. A changed copy no longer matches the catalog (`CATALOG_MODIFIED`, spec 014) |

Rules for the text:

- **Short.** At most 4 KiB. The text in the plan has 3,875 bytes. A coding agent reads all of it in every session.
- **For any repository.** It says that the paths come from the pipeline of the repository. It is also true where the platform does not require `gwr-client-contract`.
- **Tested examples.** Every command in a code block runs in a test, and the YAML passes `gwr validate --strict`.
- **Examples that nobody takes for real,** so not those of the sample organization of the site. One of twelve new APIs held the path of the keys from an earlier example (tested).
- **The other writing rules of the documentation site** ([spec 012](../012-documentation-site/spec.md)).

## Trial

Claude Code 2.1.352 got three tasks in the sample configuration of the documentation site with the ten definitions of the catalog: add an API from a sentence, repair a contract with a plan that does not exist, and explain the policies of an API. These are the examples of spec 017. The models were Claude Opus 5.6 and the small Claude Haiku 5.5. Everything in this section is tested.

- **The sample required only `gwr-client-contract` then.** Since 2026-12-31 it also requires `gwr-contract-rate-limit`, and `gwr validate` warns if a plan limits nothing. Both make the task of the new API easier today than it was in the trial (assessed).
- **Each run had a fresh copy** with `gwr` installed, without a network and without anything else about Gatewright.
- **Nobody could approve a command.** Claude Code refused each one that it would have asked about.
- **`gwr guide` was a script** that printed the text. The runs with the guide had the `AGENTS.md` above.

A new API is right if it passes `gwr validate` and holds the host, the backend, the plan and a complete `gwr-jwt`. A contract is right if it passes and names a plan of the API. An explanation is right if it names the one policy, its source, the client and the plan, and claims no limit that nothing applies.

| What the coding agent had | Model | New API | API with a limit that applies | Contract | Explanation |
| --- | --- | --- | --- | --- | --- |
| the task alone | Opus | 3 of 3 | 3 of 3 | 3 of 3 | 2 of 3 |
| | Haiku | 0 of 3 | 0 of 3 | 3 of 3 | 0 of 3 |
| a sentence that names `gwr` and `gwr --help` | Opus | 3 of 3 | 3 of 3 | 3 of 3 | 3 of 3 |
| | Haiku | 3 of 3 | 0 of 3 | 3 of 3 | 3 of 3 |
| the guide | Opus | 3 of 3 | 3 of 3 | 3 of 3 | 3 of 3 |
| | Haiku | 3 of 3 | 3 of 3 | 3 of 3 | 3 of 3 |

- **A coding agent has to know that `gwr` exists.** Opus looked for it by itself in all nine runs, Haiku in none. In the run with the one wrong explanation of Opus, Claude Code refused every call of `gwr` that reads the configuration.
- **The guide closes the gap that naming `gwr` leaves.** Only with it did Haiku write APIs whose limit applies.
- **It saves work.** For the new API, Opus needed 30 to 42 calls and 54 to 66 seconds with the task alone. It needed 16 to 19 calls and 33 to 42 seconds with the sentence, and 10 calls and 28 to 33 seconds with the guide.
- **It works in other platforms.** In four more runs, the platform did not require `gwr-client-contract`. Each new API got both policies. Each answer left a warning about another API alone, and reported it. In another four, with the text now in plan.md, the platform identified clients with a policy of its own. Each new API got only `gwr-contract-rate-limit`.
- **Not every guess is named.** In all 14 of these new APIs with the guide, the answer named the key URL as a guess. In six of its nine, Haiku did not name the issuer, which it had made from a host name.
- **The contract shows nothing about the guide.** Every run solved it, also without `gwr`.

Before that, 51 runs tried earlier texts, 45 of them with Haiku:

- **The way to the guide did not matter.** Haiku read it through `AGENTS.md`, through `gwr --help`, or as the whole text in `AGENTS.md`.
- **All results were right.** One run repaired the contract without the guide, because Claude Code refused the command that called it.
- **A review found sentences that held only in the sample.** The text was rewritten before the runs of the table.

Limits:

- **Claude Code did not load `AGENTS.md` by itself.** Every run that had the file opened it, some only with the ninth call. The runs had no terminal. In a probe started the same way, the models did not know the text of a `CLAUDE.md` either. How a session in a terminal behaves is still to be checked.
- **Not tried:** other coding agents, larger repositories, and other tasks.

## Changes needed in other specs

| Spec | Change | State |
| --- | --- | --- |
| docs/concept.md | C-22, L-03, the section "The User's Own Agent" and the table of components name this spec | applied in the same pull request |
| [014](../014-catalog-import/spec.md) | open question 3 points here: the import copies no skill | applied in the same pull request |
| [012](../012-documentation-site/spec.md) | the reference page of `gwr guide`, a guide "Work with a coding agent" that shows `AGENTS.md`, and a line on the page Project status | with the implementation |

## Acceptance criteria

1. `gwr guide` prints the embedded text byte for byte, ends with a line feed and exits with code 0, also in an empty directory.
2. `gwr guide x` and `gwr guide --format json` exit with code 2, print one line on standard error and nothing on standard output.
3. `gwr --help` lists `guide`. `gwr guide --help` prints the lines for `AGENTS.md`.
4. Every `gwr` command in a code block of the guide exits with code 0 on the sample configuration, after the test has put in its group, API and paths. Every other `gwr` command that the text names exists and takes the arguments shown.
5. The API of the guide, added to a group of the sample configuration with the definitions of the catalog, passes `gwr validate --strict`, and `gwr explain` lists `gwr-contract-rate-limit` for it. Without the binding `client-contract`, the API has no finding once `gwr-client-contract` is added to it.
6. Every policy that the guide names is in the catalog.
7. The guide has at most 4,096 bytes.

## Alternatives considered

| Alternative | Why not |
| --- | --- |
| A skill, `SKILL.md`, that a command copies into the repository (the first plan of L-03) | the tools read it from different directories: Claude Code from `.claude/skills/`, Codex from `.agents/skills/`, GitHub Copilot from both (documented, [Claude Code](https://code.claude.com/docs/en/skills), [Codex](https://learn.chatgpt.com/docs/build-skills), [GitHub](https://docs.github.com/en/copilot/concepts/agents/about-agent-skills)). Each copy grows old with a new `gwr` and needs an update like that of the catalog. The trial needed none |
| The whole text in `AGENTS.md` | worked as well (tested), but is a copy too |
| A command that writes `AGENTS.md` | three lines need no command, and a repository may have the file already |
| Only a page on the documentation site | a coding agent without a network cannot read it, and it describes one version of `gwr` |
| `gwr mcp` | a second interface to the same commands, for programs without a shell (L-08) |

## Open questions

1. **The name.** `gwr guide` is short, but the documentation site calls its instructions guides too. Proposal: `guide`.
2. **A plan without effect.** Decided (Andreas, 2026-12-31): `gwr validate` warns with `RESOLVE_PLANS_UNENFORCED` if a policy identifies the client but none applies the limit of its plan (spec 002). Before that, it said nothing, and 36 of the 39 sample configurations of the site that hold a contract were in this state (tested). The samples now limit their clients.
3. **A schema on standard output.** 13 of the 36 runs without the guide exported all schemas into a directory to read a few of them. Eight of these read the schema of an adapter. Proposal: `gwr schema show <name>` in spec 001. It prints the schema of one kind or adapter with the parts of others that it refers to.
4. **`-o` for `gwr schema export`.** Five runs passed the directory with `-o`, as `gwr render` and `gwr bundle` take it. Proposal: `-o <dir>` instead of the argument, before the first release.
5. **A better usage error.** `gwr: --platform is required` names no way out, while other messages do, such as `--env is required: name the environment to render`. Proposal: `--platform is required: name the files or directories of the platform`, and an example in the help of `validate` and `explain`.
6. **More tasks.** The guide has steps for a new API, a finding and an explanation. Proposal: try adding a contract and attaching a policy next, then bindings, exemptions and gateways, and add steps where a coding agent fails.
