# 012 Plan

How the documentation site is built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Files

```text
site/hugo.yaml               # menus, search, Mermaid and edit links; baseURL
site/go.mod, site/go.sum     # github.com/imfing/hextra, pinned
site/_vendor/                # the theme, written by `hugo mod vendor`
site/content/                # pages; outlines carry draft: true
site/examples/<name>/        # sample configurations and the expected output of their commands
site/data/cli/<command>.yaml # generated
site/data/kinds/<kind>.yaml  # generated
site/data/findings.yaml      # generated
site/data/policies/<name>.yaml   # generated
site/layouts/_shortcodes/    # options, fields, findings, policy-config, example, children
site/assets/css/custom.css   # the home page below the cards
site/assets/js/vendor/       # flexsearch.bundle.min.js, mermaid.min.js, with their versions in a README
internal/sitedata/           # writes site/data from the commands, schemas, codes and definitions
cmd/gwr-sitedata/            # runs internal/sitedata; not part of a release
test/site/                   # the checks of the spec as Go tests
.github/workflows/site.yml   # build and checks on pull requests; deploy on main, behind a switch
```

## Configuration

Tried in the preview and to be taken over:

- `module.imports: [{ path: github.com/imfing/hextra }]`, Hextra 0.13.0, Hugo 0.156.0.
- `menu.main`: Docs (`/docs`), Policies (`/policies`), Reference (`/reference`), search, the repository.
- `cascade: { type: docs }` in `content/policies/_index.md` and `content/reference/_index.md`.
- `params.search.flexsearch: { index: content, js: js/vendor/flexsearch.bundle.min.js }`, FlexSearch 0.8.143.
- `params.mermaid.js: js/vendor/mermaid.min.js`.
- `params.editURL: { enable: true, base: https://github.com/andreaseri/gatewright/edit/main/site/content }`.
- `outputs.home: [html, llms]`.
- `markup.goldmark.renderer.unsafe: true`, because the home page places two columns with HTML.
- The order in the sidebar comes from `weight` in the front matter.

## Generated data

`internal/sitedata` reads:

- the cobra command tree of `cmd/gwr`: use line, short text, flags with type, default and usage;
- `schemas/v1alpha1/*.json`: properties with type, `required`, `default`, `description`, following `$ref` and `$defs`;
- the registry of `internal/finding`;
- `catalog/policy-definitions/`: `interface` and `configSchema` of the latest version of every name, and the list of versions.

It writes YAML sorted by key, so a run without changes gives the same bytes.

## Examples

A page shows a file with `{{< example "billing/group.yaml" >}}` and the output of a command with `{{< output "first-configuration/validate.txt" >}}`. `test/site` runs each command listed in `site/examples/<name>/commands.yaml` in that directory and compares its output and exit code with the file. `GWR_UPDATE_GOLDEN=1` writes the files, as for the golden tests.

## Checks

`test/site` builds the site once into a temporary directory, with `HUGO_MODULE_PROXY=off`, and then checks links, hosts, drafts and completeness on the result. Hugo is found in `PATH`; the test fails with a clear message if its version differs from `.tool-versions`.

## Workflow

`site.yml` has two jobs. `build` runs on pull requests and on `main`: it installs the pinned Hugo, verifies the download against the checksum in the workflow, and runs `make site` and the tests. `deploy` runs on `main` only and only if the repository variable `PAGES_DEPLOY` is `true`; it needs `pages: write` and `id-token: write`, and no other job has them.

## Order

1. Scaffold, configuration and the eight pages of the preview.
2. Outlines for all other pages.
3. Checks for build, links, hosts and drafts.
4. Generated data and the shortcodes, command pages first.
5. Examples and their test.
6. Workflow without deploy.
7. Pages with each feature.
8. Deploy, when the repository is public.
