# 014 Tasks

Work through in order, after the tasks of specs 001 to 003. Tick off each task when its tests pass.

## Catalog

- [x] `catalog/catalog.go`: embed `policy-definitions/`, state the release prefix
- [x] Test for rules 1 to 6 of The catalog; it replaces the comparison planned in spec 002
- [x] The definitions of the adapter policies of spec 003, from its test data, with a `description` for every property
- [x] `scripts/catalog-unchanged.sh`, its test and its step in CI
- [ ] The definition of `gwr-client-contract`, once its module is published (The first release; the module is published by the workflow of spec 015)

The definitions of the two validators are tasks of spec 010.

## Import

- [x] Selection: update per major, new major, `--policy`
- [x] `--to`: platform input, dot names and links, creation, no overwrite, undo after a failed write
- [x] `--mirror`
- [x] `CATALOG_MODIFIED`, with its entry in the registry of codes (spec 001)
- [x] Command `gwr catalog import`: options, order of usage errors, text and JSON output, exit codes

## Acceptance

- [x] Golden cases for acceptance criteria 1 to 13
- [x] Test with the embedded catalog (criterion 14)
- [ ] Check of the digests in the release workflow (The first release; `scripts/catalog-digests.sh` of spec 015)
- [ ] Set status in `spec.md` to "implemented", once the two open tasks above are done

## Documentation

- [x] Its pages on the documentation site (spec 012): gwr catalog import, Import and adapt the policy catalog
