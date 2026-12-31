# 017 Plan

How `gwr ai` is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Packages

```text
internal/ai/
  task.go              # the files and the findings of a task, for new, fix and explain
  request.go           # the six parts as a value; rendered for an interface, and as Markdown for --print
  names.go             # part 4, from the loaded model
  answer.go            # reads an answer, and says why one cannot be used
  check.go             # validate with files in place; before, new, left, passes
  run.go               # the rounds: ask, check, keep the best answer
  diff.go              # unified diff of two texts
  draft.go             # <file>.invalid: find, read, write, remove; writes the targets
internal/ai/prompt/
  instructions.md      # the text of part 1, embedded
  answer.schema.json   # the JSON Schema of an answer, embedded
internal/ai/provider/
  provider.go          # the model choice, the key rule, repeats and timeout
  claude.go            # Claude API
  openai.go            # OpenAI-compatible
  providertest/        # an endpoint for tests that returns fixed answers, in both interfaces
cmd/gwr/ai.go          # cobra command "ai" with "new", "fix" and "explain"
test/ai/               # the task set and its harness
testdata/ai/<case>/    # repo/, the answers of the endpoint, and per run its arguments, requests, output and files
```

## Notes

- **Try it by hand first.** No model was called for the spec. Before a package is written, the first request of the three examples of the spec is built by hand and sent to one hosted model and to one model on a laptop. The trial shows whether the six parts tell a model enough, whether a model returns a file unchanged outside its change, and what a runtime with a short context does with the request. What it shows goes into the spec first.
- **The check reads through an overlay.** The load stage reads with `os`. It gets one seam: a view of the files in which the content of an answer stands at its path, also for a file that does not exist yet. Everything behind it runs unchanged: the walk, the inputs, `SOURCE_KIND`, the files a resource names. A test proves the claim of the spec for every golden case: the check in memory gives the findings that `validate` gives after the files are written.
- **Not `-f`.** The check does not reuse the code of `-f`. `-f` replaces by identity and skips the rules of a source (spec 001), and the spec names the two cases in which that shows less.
- **One message per round.** A request holds a system text and one user message. No answer of the model is ever sent back as its turn, so no rule of an interface about earlier turns applies, and both adapters build the same conversation.
- **The request is a value.** `request.go` builds the six parts once. An adapter turns them into its JSON, `--print` into Markdown. The golden files hold the bytes of each.
- **The diff is our own.** `diff.go` compares lines and writes hunks with three lines of context. `gwr` starts no program (spec 001, plan, CI), so it cannot call `diff`.
- **Writing** uses a temporary file next to the target and a rename. The name of the temporary file starts with `.`, so no input reads it if the run dies in between.
- **Tokens** are read from the answer and never estimated. `gwr` holds no tokenizer; the limit of a request is in bytes for that reason.

### The two interfaces

Both adapters send one `POST` with a JSON body and read one JSON answer. Neither streams.

| | Claude API | OpenAI-compatible |
| --- | --- | --- |
| Request | `<address>/v1/messages`, header `anthropic-version: 2026-10-21` | `<address>/chat/completions` |
| Key | `Authorization: Bearer <key>` | `Authorization: Bearer <key>`, only where the spec sends one |
| Part 1 | `system` | a message with the role `system` |
| Parts 2 to 6 | one message with the role `user`, in three text blocks: parts 2 to 4, parts 5 and 6, and from the second round the best answer with its findings | one message with the role `user` |
| Form of the answer | `output_config.format` with `type: json_schema` and the schema | `response_format` with `type: json_schema` and `json_schema: { name, strict: true, schema }` |
| Output limit | `max_tokens: 16000`, which the interface requires | none sent; the endpoint decides |
| The answer | the text blocks of `content` | `choices[0].message.content` |
| A refusal | `stop_reason: refusal` | a `message.refusal` that is not empty |
| Cut off | `stop_reason: max_tokens` | a `finish_reason` other than `stop` |
| Unusable, next round | `stop_reason: schema_enforcement_failed`, and any other value but `end_turn` | none |
| Tokens in | `usage.input_tokens + cache_creation_input_tokens + cache_read_input_tokens` | `usage.prompt_tokens` |
| Tokens out | `usage.output_tokens` | `usage.completion_tokens` |

- Documented: the fields of the Claude API ([API keys](https://platform.claude.com/docs/en/manage-claude/api-keys), [structured outputs](https://platform.claude.com/docs/en/build-with-claude/structured-outputs), [prompt caching](https://platform.claude.com/docs/en/build-with-claude/prompt-caching)) and `response_format` with `message.refusal` ([OpenAI](https://developers.openai.com/api/docs/guides/structured-outputs)). Assessed: that every OpenAI-compatible endpoint names a cut-off answer with a `finish_reason` other than `stop`.
- **No sampling parameter and no thinking parameter.** Current Claude models refuse `temperature`, `top_p` and `top_k` (documented), and some OpenAI-compatible models refuse values other than the default (assessed). `gwr` sends none.
- **Cache marks on the Claude API.** The blocks that end part 4 and part 6 carry `cache_control: { type: ephemeral }`. The first prefix is the same for every call in a repository, the second for every round of a run. The cache lives five minutes and holds a prefix only above a size that depends on the model (documented). The schema of the answer never changes, because a change of `output_config.format` empties the cache (documented).
- **The schema of the answer** uses only what both interfaces accept: objects with `additionalProperties: false`, every property required, strings and one array. The path is a plain string and no `enum` of the files of the task, so the schema is the same for every call.
- **For `explain`** the adapters send no form of the answer.
- **16,000 tokens of output** hold a file of about 40 KiB less what the model spends on thinking (assessed). A larger file needs streaming or answers as edits; see the open questions of the spec.

### Plain HTTP or the official library

Proposal: both adapters use `net/http` and no library of a provider. Open question 10 of the spec asks the maintainer.

For plain HTTP:

- One request shape per interface, about 150 lines each (assessed). The OpenAI-compatible adapter needs plain HTTP in any case, because it serves five kinds of endpoint.
- `gwr` applies its own rules to the connection: TLS, no redirect, its repeats, its words for a failure. A library would have to be told to do none of that itself.
- No new module in a binary that every pipeline runs, for a command that only runs at a desk.

For the official Go library of Anthropic (tested 2026-12-30, `github.com/anthropics/anthropic-sdk-go/v2` v2.27.0, in a module of its own):

- It needs 18 modules besides itself. `gwr` has three of them already; 15 are new, among them four of OpenTelemetry.
- It links no `os/exec`, no `plugin` and no `golang.org/x/sys` or `x/net` on linux, darwin and windows, and holds no cgo and no assembly. So `make guard-imports` could pass.
- Eight of its packages import `unsafe` or `syscall` directly. Each needs an entry in the list of the guard, with a reason.
- A person has to read the licenses of the library and of the 15 new modules for `third_party/licenses.txt` (spec 013). Those that the probe found are Apache 2.0, MIT and BSD; it found no license file for one module.
- Anthropic maintains it with the API: new fields, new stop reasons and the version header come with an update. With plain HTTP, `gwr` pins `anthropic-version` and follows changes itself.

### The connection

- **Shared with the registry client.** The rules are those of `push`: the dialer that refuses a host without TLS, the proxy, the CA certificates, and the words for a failed connection (`internal/registry/reason.go`). The part that both need moves into a package of its own that `internal/registry` and `internal/ai/provider` import. It is not copied.
- **Redirects:** the client returns the answer with the status instead of following it (`http.ErrUseLastResponse`).
- **The key rule** is decided before a connection opens: the adapter gets a key or none. A test covers every row of the table of providers in both states.
- **`ollama` and `lmstudio`** get no `Authorization` header. Ollama ignores a key (documented); that it answers a request without the header is assessed, and the trial shows it.

## CI

- **`make guard-imports`** builds `gwr` a second time with a `cmd/gwr/push.go` that does nothing (spec 001, plan, CI). That build replaces `cmd/gwr/ai.go` as well. What only these two files reach belongs to `push` and `ai`; every other command consists of the second build and opens no socket. `internal/ai/provider` and its endpoint for tests join the packages that may import `net/http`. `internal/ai` itself imports neither `net/http` nor `crypto/tls`.
- **The traced tests.** The step that traces the sockets of the tests of `cmd/gwr` and `internal/registry` also traces `internal/ai/...`. The tests reach the endpoint through a connection in the process (`net.Pipe`), as the registry tests do.
- **`make ai-eval`** is no part of `make check` and of no job. It needs a key and costs money.
- **No new module** with the proposal above, so `make licenses` stays as it is.

## Testing

- **Golden cases** in `testdata/ai/<case>/`: a configuration, the answers that the endpoint returns in order, and per run the arguments, every request as sent, standard output, standard error, the exit code and the files afterwards. `make golden-update` rewrites them. A case per acceptance criterion 1 to 29.
- **The request as sent** is part of the golden files. A change of the instructions or of a part shows up in review as a diff of text.
- **Nothing leaves that should not.** Every case places marker strings in the key, in a data file and in a resource file outside the task. One test searches every recorded request for them (criterion 14).
- **Check equals validate.** For every case with an answer, the test writes the answer into a copy of the configuration, runs `validate` there and compares the findings with those of the check in memory.
- **Adapters:** table tests per interface for the body of the request, the tokens, every stop reason, every status, a redirect, the repeats with a clock of the test, and the timeout.
- **The diff:** table tests for a new file, an empty file, a change in the first and in the last line, two hunks that touch, and a file with carriage returns.
- **Drafts:** a draft that `-f` did not name, a draft that passes, a draft of a new file, a target that changes during the run, a directory that cannot be written.
- **The harness** of the task set runs against the endpoint of the tests (criterion 31).
- **No test calls a real model.** A run of `make ai-eval` by hand does, and its table goes to the maintainer.
