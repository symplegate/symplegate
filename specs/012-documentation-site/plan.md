# 012 Plan

How the documentation site is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Files

```text
site/hugo.yaml                 # menus, search, Mermaid, edit links, mounts; baseURL
site/go.mod, site/go.sum       # github.com/imfing/hextra, pinned
site/_vendor/                  # the theme, written by `hugo mod vendor`
site/content/                  # pages; outlines carry draft: true
site/examples/<name>/          # one sample configuration each, its commands.yaml and the output of its commands
site/data/cli/<command>.yaml   # generated, e.g. spg-validate.yaml
site/data/kinds/<kind>.yaml    # generated, e.g. group.yaml
site/data/policies/<name>.yaml # generated, e.g. spg-cors.yaml
site/layouts/_shortcodes/      # children, synopsis, options, fields, findings, policy-badges, policy-summary, settings, versions, example, output, written, change, next-steps, site-url, provider
site/layouts/_partials/        # spg-levels.html: the tables of fields and settings; favicons.html: the logo as the only icon; custom/head-end.html: the font of the headings; components/pager.html and area-pages.html: previous and next page in the order of the sidebar; custom/footer.html: the links to Impressum and Privacy
site/assets/css/custom.css     # the font of the headings, the home page below the cards, the shortcodes
site/assets/js/vendor/         # flexsearch.bundle.min.js, mermaid.min.js, with their versions in a README
site/assets/fonts/             # ComumSans-Bold.woff2, with its source and checksum in a README
site/licenses/                 # the licenses of the theme, the scripts and the font
site/static/images/            # the logo: logo.svg in black, logo-dark.svg in white
internal/sitedata/             # turns the command tree, the schemas and the catalog into the data files
cmd/spg/sitedata_test.go       # writes or compares site/data/cli
cmd/spg/examples_test.go       # runs the commands of site/examples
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
- `params.editURL: { enable: true, base: https://github.com/symplegate/symplegate/edit/main/site/content }`.
- `outputs.home: [html, llms]`.
- `markup.goldmark.renderer.unsafe: true`, because the home page places two columns with HTML.
- The order in the sidebar comes from `weight` in the front matter.
- `module.mounts` adds `../schemas/v1alpha1` at `static/schemas/v1alpha1` and `../schemas/adapters` below it at `adapters`. These are the files that `spg schema export` writes, byte for byte, so the build needs no `spg`; `test/site` compares them with a real export.
- `module.mounts` adds `examples` at `assets/examples`. The shortcodes `example`, `output`, `written` and `change` read them with `resources.Get`, so `hugo server` rebuilds a page when its example changes. Hugo publishes an asset only if a template asks for its address. Hextra's hook for links does, so a Markdown link to `/examples/...` would publish the file; `test/site` forbids it.
- Hextra is imported without its `static` directory, whose icons and manifest carry its own logo and name. `site/static` holds the logo, the icon and the manifest. The logo carries the name, so `navbar.displayTitle` is off. Its paths are the outlines of the designer's EPS file, operator for operator. The icon `favicon.svg` is the mark without the name, from its own EPS file, white on a black tile with round corners. It asks for no colour scheme. A black mark that turns white under `prefers-color-scheme: dark` stays black in WebKit, on a dark tab bar too: documented for Safari 26 (WebKit bug 309949), seen in the DuckDuckGo browser on macOS.
- Headings take Comum Sans, the typeface of the logo, from `assets/fonts/`. `custom/head-end.html` declares the font face and preloads the file. It asks Hugo for the address, so the build publishes the file and the address follows `baseURL`. The site ships the bold face alone, because the theme sets headings at the weights 600 and 700. The typeface has no ß; that letter comes from the font of the reader's system.
- Hextra's pager links only pages of one section. `components/pager.html` takes its place and follows the sidebar of the area, sections included, so the last page of a section leads to the next section. A page that the sidebar leaves out gets its neighbours in its section.

## Generated data

The data is written by tests, as golden files are: `go test` compares, `SPG_UPDATE_GOLDEN=1` writes, and `make site-data` runs exactly these tests with it. A stale file therefore fails `make test` in every pull request.

- `TestSiteDataCommands` in `cmd/spg` gives the command tree of `newRootCommand` to `internal/sitedata`. The tree lives in package `main`, so no other package can build it. It writes one file per command that runs, not for `help` and the parent commands `gateway` and `schema`: name, use line, short text, and every option but `--help` with its type, default, usage and whether it repeats. An option of a list type repeats, unless spg marks it with the annotation `symplegate.org/once`: `--changed-files`, and `--env` of `spg render`, are lists only so that spg can refuse a second value.
- `TestSiteDataKinds` in `internal/sitedata` reads the schemas of `internal/schema`. Per kind it writes the levels of fields, from the top through `properties`, `items`, `additionalProperties`, `patternProperties`, `$ref`, also into other files, and `allOf`, whose schemas apply to the same value and merge into one level: Group, GroupOverride, Gateway and GatewayOverride hold their `spec` there. Conditions (`if`, `then`, `else`, `anyOf`, `oneOf`, `not`) only restrict and are not followed. A level reached a second time is named, not repeated. Each field has its name, type, whether it is required, its default and its description.

- `TestSiteDataPolicies` in `internal/sitedata` reads the definitions of `catalog`. Per policy it writes the interface of the highest version: category, directions with their default phases, capabilities, the facts it provides and requires, and, from `implementation`, what carries it out. The settings are the levels of its `configSchema`, walked as the schemas of the kinds, and each setting also says what a lower level may do with a value that a higher level wrote: `x-merge` read for the type of the setting, `min` on a duration as "can shorten it", on a boolean as "can change true to false". A setting inside a list or an override has no text, because a lower level replaces the whole value. The versions follow, the highest first. It fails for a setting without a description.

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

A page shows a file with `{{< example "first-configuration/groups/billing/group.yaml" >}}`: the path below `site/examples/`, the file name shown is the part after the example's name. It shows a command and its output with `{{< output "first-configuration/validate" >}}`: `spg` and the arguments in one block, then the content of `validate.txt` in a second. The prompt `$` before the command comes from CSS, so the copy button copies a command that runs. A command without output has no second block. `{{< written "spg-push/push/push-receipt.json" >}}` shows a file that the command `push` wrote, and `{{< change "rollback/render-8d41c07b/groups/billing/group.prod.yaml" >}}` the file that the command `render-8d41c07b` puts in place before it runs. Both show the path as the name of the file.

`TestSiteExamples` in `cmd/spg` runs every command of every example in-process with `run`, in a fresh copy of the example's directory, because `spg render` writes files, and compares standard output followed by standard error with `<name>.txt` and the exit code with `exit`. `SPG_UPDATE_GOLDEN=1` writes the files. Every example with a directory has at least one `validate` command that checks it: one that exits with 0 or 1, does not ask for `--help`, names no `--group`, `--env` or `--changed-files`, and has no `in` or `change`. Those check only part of the inputs, or other files in place of the example's, so a command with one of them counts for neither rule. A file at the top level that is neither `commands.yaml` nor the output, a file of `files`, the standard input or the file of a `change` of a command fails the test, and so does a file below that no such command reads: one outside its inputs, or below an input directory one that does not end in `.yaml` or `.yml` or has a name in its path that starts with `.`. An excerpt that passes no check belongs in the text of its page. A file or an output that holds `{{<` or `{{%` fails too, because Hugo would read a shortcode in it. The test has a subtest per example, so `-run 'TestSiteExamples/<name>'` checks one. `source` at the top of `commands.yaml` names a directory of the repository that the test copies into each fresh copy. `recorded` names directories whose files another test writes: this test neither refuses nor deletes them, and they count as read (spec 019).

A command with `in` starts in a fresh copy of the files that an earlier command left, so `spg bundle` packs what `spg render` wrote. The earlier command names `--now` if it accepts it. An example with `spg push` gets an empty registry at `registry.example.com:443` in the process, from `registrytest`, and an empty `DOCKER_CONFIG`. A command whose `in` or earlier push `-run` left out fails. `files` names files that a command leaves, and the test compares each one with `<name>.<base>`, a JSON file indented by two spaces and a time of the run as `2027-01-15T10:42:07Z`. Such a command names `--now` if it accepts it, and a file that is as it was before the run fails. `change` maps a path in the copy to a file at the top level of the example, which the test puts there before the command runs, new or in place of one. A change that puts a file where the validate commands read needs a validate command with the same change and without `in`, so the file that a page shows passes `spg validate`. `sign` names an OCI layout in the directory of an `spg push` command. Before the command runs, the test signs the bundle of the layout in the registry of `--to` with `signtest`, as `cosign sign` does, and with the key in `cmd/spg/testdata/examples-signing-key.pem`. The key exists only for the examples. `TestExampleSigningKey` checks that each example that signs names its public key in `prod`.

The date: a command whose arguments name no `--now` is run twice, with `--now 2027-01-01` and `--now 2030-12-31`, and both runs must give the same output. A page whose output depends on the date shows `--now` in its command. So a reader who runs the command gets the output that the page shows.

## Checks

`test/site` builds the site once into a temporary directory with the Hugo binary named by `HUGO`, without network (`HUGO_MODULE_PROXY=off`, `GOPROXY=off`) and with `--panicOnWarning`, then checks the result: no draft and no file of the examples, every internal link leads to a file, no id twice on a page, no script, style, font or image from another host, and the schemas equal the output of `spg schema export`. An address of the site in the text of a page, such as one that the shortcode `site-url` prints into a code block, counts as a link; one that ends in `/` and has no fragment may name a directory. It builds a second time with `--buildDrafts` and counts the 109 pages. A third build gets a made-up name and address, and the test finds them on Impressum and Privacy only. Without `HUGO` these tests are skipped, as `test/e2e` is without `ENVOY`; `make site-check` sets it, and the test fails if the version differs from `.tool-versions`. Hugo runs in the root of the repository, so that a version manager such as asdf finds `.tool-versions`.

The completeness test needs no Hugo and always runs: every kind of `internal/schema` has a page below `content/reference/resources/`, and every file below `site/data/cli/` a page below `content/reference/cli/`. A published resource page shows the fields of its own kind, and a published command page the synopsis and options of its own command, and no others. Every page calls `fields` with `{{% %}}`, because it returns Markdown, and `synopsis` and `options` with `{{< >}}`. Every policy of `site/data/policies/` has a page below `content/policies/`, and a published one shows `policy-badges`, `policy-summary`, `settings` and `versions` of its own policy. A published policy page without a policy in the catalog fails; an outline may wait for its definition. `settings` is called with `{{% %}}`, the other three with `{{< >}}`. `params.description` in `hugo.yaml` equals the description of the home page.

## Workflow

`site.yml` has two jobs. `build` runs on pull requests and on `main`: it installs the pinned Hugo, verifies the download against the checksum in the workflow, and runs `make site` and `make site-check`. If a deploy follows, `make site` gets the secret `SITE_PROVIDER` as `HUGO_PARAMS_PROVIDER`, and the job fails if the secret is missing. `deploy` runs on `main` only, for a push or a manual run, and only if the repository variable `PAGES_DEPLOY` is `true`; it needs `pages: write` and `id-token: write`, and no other job has them. The workflow runs once at a time per branch, so on `main` the newest run deploys last; a new push to a pull request cancels the run before.

## Order

1. Scaffold, configuration, outlines for every page.
2. Generated data and the shortcodes, command pages first.
3. Examples and their test.
4. Checks for build, links, hosts and drafts.
5. The pages that can be written now.
6. Workflow without deploy.
7. Pages with each feature.
8. Deploy, when the repository is public.
