# 014 Plan

How the catalog and `spg catalog import` are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Packages

```text
catalog/
  catalog.go                 # package catalog: embeds policy-definitions/ as an fs.FS, states the release prefix
  policy-definitions/        # the definitions, <name>/<version>.yaml
internal/catalog/            # names of the standard policies (spec 002), unchanged
internal/catalogimport/
  catalog.go                 # reads a catalog from an fs.FS
  import.go                  # one run: read, compare, select, check every path, write
  select.go                  # the versions to add, from a catalog and the definitions the platform holds
  compare.go                 # same content without comments, order of keys and image
  mirror.go                  # replaces the release prefix in the text of an image value
internal/load/place.go       # which directory --to names, and whether a platform input reads its files
internal/outdir/             # writes and undoes, as for spg render (spec 003)
cmd/spg/catalog.go           # cobra command "catalog" with the subcommand "import"
scripts/catalog-unchanged.sh # compares catalog/ with the newest release tag
testdata/catalog/<case>/     # catalog/, repo/, and per run its arguments, output and added files
```

## Notes

- **The catalog is an `fs.FS`.** The command passes the embedded one, a test its own. Only so can a test hold several versions of a policy while the real catalog holds one.
- **`catalog/` is a package of its own,** like `schemas/`, because `go:embed` cannot reach a parent directory. `internal/catalog` keeps the list of names, so that `spg validate` links no definition.
- **Reading the platform** uses the load stage of spec 001. It already reports `LOAD_YAML` and gives the identity of a definition that it leaves out. `load.LoadPlatform` reads only the files that belong to a platform input: a directory that a `--source` names is not even listed.
- **`--to` in the load stage.** `load.Place` finds the input that a path belongs to with the code that looks up a path of `--changed-files`. Links, letter case and overlapping inputs then mean the same for both. The import asks it for `<dir>` before it reads a file, and for each `<dir>/<name>` before it writes one.
- **Two phases:** first select, compare and check every path, then write. A failed write removes the files and directories of this run, through `internal/outdir`. The same happens if the report cannot be written.
- **Mirror in the text.** `mirror.go` replaces the prefix in the bytes of the value, found through its position in the YAML node. Comments and formatting of the catalog file stay.
- **Comparison.** Both documents are decoded to values, the two `image` values are blanked, and the rest is compared with `source.Equal`, by which `1` and `1.0` are the same number. That a definition has an `image` still counts.

## CI

- A change below `catalog/` counts as code: `scripts/code-changed.sh` lists only documents. Every check then runs.
- `scripts/catalog-unchanged.sh` finds the newest tag of the form `v1.2.3` and fails if a file below `catalog/policy-definitions/` has changed since. The tag that a release workflow is about to publish does not count. Added and removed files pass, and a renamed file counts as both. Without such a tag it passes, except in a shallow clone, which does not know the tags. It runs in the job `check`, which fetches the tags of the repository. The script has a test in `test/ci/`, like `code-changed.sh`.
- `spg` itself still starts no program and opens no socket for this command (`make guard-imports`).

## Testing

- **Rules of the catalog:** one Go test in `catalog/` walks the files and checks rules 1 to 6. It replaces the comparison that the plan of spec 002 announced for `catalog/policy-definitions/`.
- **Golden cases** in `testdata/catalog/`: a test catalog, a repository before the run, the arguments, the expected output in text and JSON, and the files that the run adds. One case per row of the table in "What the import copies" and per acceptance criterion.
- **Table tests in Go** for what a repository cannot hold: a symbolic link in the path of `--to`, a directory that cannot be written, a file that appears between check and write.
- **The adapters take the definitions:** a test imports the real catalog into the case `all-adapters` of `testdata/render/` in place of its own definitions, and the rendered files are the same.
- **Embedded catalog:** a test runs the command with the real catalog into an empty directory and compares the written files with `catalog/policy-definitions/`.
- **No network, no Git:** the tests of spec 001 that run without both cover this command too.
