# 008 Plan

How rulesets, the comparison with a base and `gwr report` are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Libraries

| Purpose | Library | Notes |
| --- | --- | --- |
| Expressions | `cel.dev/cel-go` v0.33 | Apache-2.0, Go 1.23 or later; until v0.31 the module path was `github.com/google/cel-go` |
| OpenAPI rules in Spectral format | `github.com/daveshanley/vacuum` v0.43 | MIT, usable as a library; needs Go 1.26 |
| Incompatible OpenAPI changes | `github.com/oasdiff/oasdiff` v1.46 | Apache-2.0, usable as a library; needs Go 1.26; one identifier per kind of change, supports `x-sunset` |

- `vacuum` and `oasdiff` need Go 1.26, which `go.mod` states already. They are used only by `gwr`, not by the agent.
- `vacuum` describes itself as inspired by Spectral. The example ruleset of the spec works with v0.43.2 and reports the right lines (tested); how completely it covers the rulesets an organization uses is to be tested with those rulesets.
- The `vacuum` command line tool is a binary of about 130 MB. How much its library adds to `gwr` is to be measured before the decision.
- `vacuum` can load rulesets from URLs and run JavaScript. `gwr` checks the Spectral file before passing it on: only allowed `extends`, no `functions`, no remote references.
- Alternative to `oasdiff`: the package `what-changed` of `github.com/pb33f/libopenapi`, which `vacuum` uses anyway. It no longer saves a parser: the validators load documents with `github.com/getkin/kin-openapi` (spec 010), `gwr validate` uses the same loader for `API_DOCUMENT_INVALID`, and `oasdiff` builds on it. To be compared with real documents before the implementation.

## Module layout

```text
internal/ruleset/
  load.go                # rulesets of platform and groups, selector match per API
  input.go               # builds api, route, plan, contract from the merged and resolved model
  types.go               # CEL type provider for these variables
  expr.go                # compile and evaluate check expressions
  openapi.go             # check Spectral files, run vacuum, map findings
  breaking.go            # openapi-breaking via oasdiff
  enforce.go             # severity from enforce, base and exemptions
internal/base/           # read the inputs below the base directory, compare targets by identity
internal/validate/lifecycle.go  # findings of the lifecycle
internal/resolve/slices.go      # the sunset as a boundary
internal/render/lifecycle.go    # headers and 410
internal/governance/     # report model, text, JSON and Markdown output
cmd/gwr/report.go        # cobra command
schemas/v1alpha1/ruleset.json
catalog/rulesets/<name>.yaml
testdata/ruleset/        # one directory per test case
```

## Flow

`validate` runs rulesets after resolution (spec 002), because rules can read resolved policies:

1. **Compile:** load every ruleset and compile every expression once. Which variables an expression reads is taken from the checked syntax tree; reading `old` or `today` makes it a change rule.
2. **Base:** with `--base`, read the inputs below the base directory, take `Group`, `GroupOverride` and `Contract` from them, and merge and resolve them with the current platform like the current state. Findings of this step are discarded.
3. **Evaluate:** for every environment, API and matching ruleset, evaluate the rules for every target. Change rules only for targets that are new or whose input differs from the base.
4. **Compare:** for violations with `enforce: new`, evaluate the same rule for the same target in the base. This is needed only for violations, not for every rule.
5. **Exemptions:** match active and expired exemptions, then determine the severity with the table of the spec.
6. **Report:** `validate` outputs the violations. `gwr report` outputs all results, including the rules that are met.

- **OpenAPI documents** do not depend on the environment and are checked once per document and Spectral file, in parallel. Only documents of APIs in scope are checked.
- **Types:** own type provider for CEL instead of the `NativeTypes` extension, because dates must be nullable and `rateLimit` and `config` are maps with free content.
- **Limits:** a cost limit per evaluation in CEL and a time limit per document, so a bad rule cannot hang the pipeline. Exceeding either is `RULE_FAILED`.

## Testing

- **Golden tests** per case as in spec 001, with an optional `base/` directory next to `repo/`.
- **Table test for severities:** every combination of `enforce`, base present or missing, violation new or existing, target changed or not, exemption missing, active or expired.
- **Expressions:** all examples of the spec and of the standard rulesets compile and are evaluated against one matching and one violating API.
- **No network:** a Spectral file with a remote `extends` and a document with a remote `$ref` are rejected with networking disabled.
- **Lifecycle:** table test for the header values and the sunset boundary, incl. the change of year.
- **Benchmarks** of acceptance criterion 16.
