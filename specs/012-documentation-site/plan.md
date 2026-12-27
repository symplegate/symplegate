# 012 Plan

How the documentation site is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Files

```text
site/hugo.yaml                 # menus, search, Mermaid, edit links, mounts; baseURL
site/go.mod, site/go.sum       # github.com/imfing/hextra, pinned
site/_vendor/                  # the theme, written by `hugo mod vendor`
site/content/                  # pages; outlines carry draft: true
site/examples/<name>/          # one sample configuration each, its commands.yaml and the output of its commands
site/data/cli/<command>.yaml   # generated, e.g. gwr-validate.yaml
site/data/kinds/<kind>.yaml    # generated, e.g. group.yaml
site/layouts/_shortcodes/      # children, options, fields, example, output
site/assets/css/custom.css     # the home page below the cards, the shortcodes
site/assets/js/vendor/         # flexsearch.bundle.min.js, mermaid.min.js, with their versions in a README
site/licenses/                 # the licenses of the theme and the scripts
site/static/images/            # the logo, a placeholder
internal/sitedata/             # turns the command tree and the schemas into the data files
cmd/gwr/sitedata_test.go       # writes or compares site/data/cli
cmd/gwr/examples_test.go       # runs the commands of site/examples
test/site/                     # builds the site with Hugo and checks the result
.github/workflows/site.yml     # build and checks on pull requests; deploy on main, behind a switch
```

## Configuration

Tried in the preview and taken over:

- `module.imports: [{ path: github.com/imfing/hextra }]`, Hextra 0.13.0, Hugo 0.156.0.
- Docs (`/docs`), Policies (`/policies`) and Reference (`/reference`) enter `menu.main` from the front matter of their `_index.md`, so an area whose index is a draft has no entry. Search and the repository are entries of `hugo.yaml`.
- `cascade: { type: docs }` in `content/policies/_index.md` and `content/reference/_index.md`.
- `params.search.flexsearch: { index: content, js: js/vendor/flexsearch.bundle.min.js }`, FlexSearch 0.8.143.
- `params.mermaid.js: js/vendor/mermaid.min.js`, Mermaid 13.0.0.
- `params.editURL: { enable: true, base: https://github.com/andreaseri/gatewright/edit/main/site/content }`.
- `outputs.home: [html, llms]`.
- `markup.goldmark.renderer.unsafe: true`, because the home page places two columns with HTML.
- The order in the sidebar comes from `weight` in the front matter.
- `module.mounts` adds `../schemas/v1alpha1` at `static/schemas/v1alpha1` and `../schemas/adapters` below it at `adapters`. These are the files that `gwr schema export` writes, byte for byte, so the build needs no `gwr`; `test/site` compares them with a real export.

## Generated data

The data is written by tests, as golden files are: `go test` compares, `GWR_UPDATE_GOLDEN=1` writes, and `make site-data` runs exactly these tests with it. A stale file therefore fails `make check` in every pull request.

- `TestSiteDataCommands` in `cmd/gwr` gives the command tree of `newRootCommand` to `internal/sitedata`. The tree lives in package `main`, so no other package can build it. It writes one file per command that runs, not for `help` and the parent commands `gateway` and `schema`: name, use line, short text, and every option but `--help` with its type, default, usage and whether it repeats.
- `TestSiteDataKinds` in `internal/sitedata` reads the schemas of `internal/schema`. Per kind it writes the levels of fields, from the top through `properties`, `items`, `additionalProperties`, `patternProperties`, `$ref`, also into other files, and `allOf`, whose schemas apply to the same value and merge into one level: Group, GroupOverride, Gateway and GatewayOverride hold their `spec` there. Conditions (`if`, `then`, `else`, `anyOf`, `oneOf`, `not`) only restrict and are not followed. A level reached a second time is named, not repeated. Each field has its name, type, whether it is required, its default and its description.

YAML is written with keys and lists in a fixed order, so a run without changes gives the same bytes.

Every field of the kinds' schemas has a `description` for users: what the field is for, in one or two sentences, by the writing rules of the spec. Notes for developers, such as the finding code that checks a field, go to `$comment`. `TestSiteDataKinds` fails for a field without a description, so the walk that finds the fields is the one that writes the pages.

## Examples

`site/examples/<name>/` holds one sample configuration in the example arrangement of spec 001 (`platform/`, `groups/`), and `commands.yaml`:

```yaml
commands:
  - name: validate            # the output is in validate.txt
    args: [validate, --platform, platform/, --source, groups/]
    exit: 0                   # optional, default 0
```

A page shows a file with `{{< example "first-configuration/groups/billing/group.yaml" >}}`: the path below `site/examples/`, the file name shown is the part after the example's name. It shows a command and its output with `{{< output "first-configuration/validate" >}}`: `$ gwr ` and the arguments, then the content of `validate.txt`.

`TestSiteExamples` in `cmd/gwr` runs every command of every example in-process with `run`, in a fresh copy of the example's directory, because `gwr render` writes files, and compares standard output followed by standard error with `<name>.txt` and the exit code with `exit`. `GWR_UPDATE_GOLDEN=1` writes the files. Every example has at least one `validate` command. A file at the top level that is neither `commands.yaml` nor the output or standard input of a command fails the test, and so does a file below that no `validate` command reads. An excerpt that passes no check belongs in the text of its page. The test has a subtest per example, so `-run 'TestSiteExamples/<name>'` checks one.

The date: a command whose arguments name no `--now` is run twice, with `--now 2027-01-01` and `--now 2030-12-31`, and both runs must give the same output. A page whose output depends on the date shows `--now` in its command. So a reader who runs the command gets the output that the page shows.

## Checks

`test/site` builds the site once into a temporary directory with the Hugo binary named by `HUGO`, without network (`HUGO_MODULE_PROXY=off`, `GOPROXY=off`) and with `--panicOnWarning`, then checks the result: no draft, every internal link leads to a file, no script, style, font or image from another host, and the schemas equal the output of `gwr schema export`. It builds a second time with `--buildDrafts` and counts the 98 pages. Without `HUGO` these tests are skipped, as `test/e2e` is without `ENVOY`; `make site-check` sets it, and the test fails if the version differs from `.tool-versions`.

The completeness test needs no Hugo and always runs: every kind of `internal/schema` has a page below `content/reference/resources/`, and every file below `site/data/cli/` a page below `content/reference/cli/`. Finding codes and policies follow with their pages.

## Workflow

`site.yml` has two jobs. `build` runs on pull requests and on `main`: it installs the pinned Hugo, verifies the download against the checksum in the workflow, and runs `make site` and `make site-check`. `deploy` runs on `main` only and only if the repository variable `PAGES_DEPLOY` is `true`; it needs `pages: write` and `id-token: write`, and no other job has them.

## Order

1. Scaffold, configuration, outlines for every page.
2. Generated data and the shortcodes, command pages first.
3. Examples and their test.
4. Checks for build, links, hosts and drafts.
5. The pages that can be written now.
6. Workflow without deploy.
7. Pages with each feature.
8. Deploy, when the repository is public.
