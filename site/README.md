# Documentation site

The website for users of Symplegate, built with [Hugo](https://gohugo.io/) and the theme [Hextra](https://imfing.github.io/hextra/). [Spec 012](../specs/012-documentation-site/spec.md) defines its pages and rules; [the plan](../specs/012-documentation-site/plan.md) says how it is built.

```sh
make site          # builds the site into site/public
make site-serve    # shows it with the drafts at http://localhost:1313/
make site-data     # writes the generated data below site/data again
make site-check    # builds the site and checks drafts, links, hosts and schemas
```

Hugo must have the version in `.tool-versions`. Take it from the [releases of Hugo](https://github.com/gohugoio/hugo/releases), or with asdf: `asdf plugin add hugo`, then `asdf install`.

- `content/` holds the pages. A page whose feature does not exist yet is an outline with `draft: true`.
- `examples/` holds the sample configurations that pages show. `go test ./cmd/spg` runs their commands and compares the output.
- `data/` is generated from the commands of `spg`, the JSON Schemas, the registry of finding codes and the policy catalog. Do not edit it by hand.
- `_vendor/` holds the theme, written by `hugo mod vendor`. Hugo and Hextra are updated together, in one pull request.
- `licenses/` holds the licenses of the theme, of the scripts in `assets/js/vendor/` and of the font in `assets/fonts/`.
