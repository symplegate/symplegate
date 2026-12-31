# 017 Tasks

Put off (spec, Status). When `gwr ai` is taken up again, start with the open tasks of the trial.

Work through in order, after the tasks of specs 001 and 002. Tick off each task when its tests pass.

## Trial

Before any code.

- [x] Build by hand the first request of the three examples of the spec: the API from a sentence, the contract with the wrong plan, the policy chain
- [x] Send each to one model on a laptop with Ollama, with and without a raised context length
- [x] Note for each answer of the laptop: whether it has the JSON form, whether the file is unchanged outside the change, whether the result passes `gwr validate`, and the tokens
- [ ] Send each to one hosted model, and note the same as for the laptop
- [x] Bring what the laptop shows into `spec.md`
- [ ] Bring what the hosted model shows into `spec.md`
- [ ] Settle open question 10 with the maintainer: plain HTTP or the official library

## Specs first

- [ ] Spec 001, `plan.md`, CI: the second build of `make guard-imports` leaves out `ai`; the packages that may import `net/http`
- [ ] Spec 005, `plan.md`, Network: the shared package for the rules of a connection

## Request

- [ ] `internal/ai/prompt`: the instructions and the schema of an answer, embedded
- [ ] The files of the task for `new --group`, `new -o`, `fix` and `fix -f`, with the rule for a base and its overrides
- [ ] Parts 2 to 4: the schemas of the task, and of every other schema only what a `$ref` reaches; policy definitions of the platform inputs; names
- [ ] Parts 5 and 6, `--from`, the path of the document, the reference date
- [ ] The same input gives the same bytes
- [ ] A literal secret in a file of the task, `--max-request`
- [ ] `--print`: the request as Markdown

## Check

- [ ] The overlay in the load stage, and the test that the check equals `validate` after writing
- [ ] Before, new findings, findings left, passes, with and without `--strict`
- [ ] Reading an answer: the JSON form, text around it, every reason for an unusable answer
- [ ] Line ends and the last line feed
- [ ] The rounds: the best answer, what ends a run, a failure after a usable answer

## Providers

- [ ] The model choice from `--model`, `GWR_AI_MODEL`, `--url` and `GWR_AI_URL`; the table of providers
- [ ] The key rule
- [ ] The shared rules of a connection, no redirect, the repeats, `--timeout`
- [ ] The adapter for the Claude API
- [ ] The adapter for OpenAI-compatible endpoints
- [ ] Find out which name of the output limit `gemini` takes, and correct the table of `plan.md` if needed
- [ ] `providertest`: fixed answers in both interfaces, reached through `net.Pipe`

## Command

- [ ] `internal/ai/diff.go`
- [ ] Text output for `new` and `fix`, the lines on standard error, JSON
- [ ] `--write`: targets, drafts, a draft that `-f` did not name, a target that changed, removing a draft
- [ ] `gwr ai explain` for a policy chain and for findings
- [ ] Command `gwr ai`: options, order of the cases of exit code 2, exit codes
- [ ] `scripts/guard-imports.sh`: the second build without `ai`, the new packages

## Acceptance

- [ ] Golden cases for acceptance criteria 1 to 29
- [ ] Criterion 30: `make guard-imports`
- [ ] Criterion 31: the harness of the task set against the endpoint of the tests

## Task set

- [ ] `test/ai/`: the harness and the thirteen tasks of the spec, three of them with a fact that the request does not hold
- [ ] `make ai-eval MODEL=<provider>/<model>`
- [ ] A first run against one hosted and one local model
- [ ] Read every failed run and mark whether the model lacked context; the table and this count go to the maintainer, with open questions 5, 6, 13 and 14

## Documentation

- [ ] Spec 012: the guide, the reference page of `gwr ai`, `*.invalid` in the `.gitignore` of the examples
- [ ] Set the status of `spec.md` to implemented
