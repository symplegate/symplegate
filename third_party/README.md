# Third-party code

## jsonschema

`jsonschema/` is a copy of [github.com/santhosh-tekuri/jsonschema/v6](https://github.com/santhosh-tekuri/jsonschema) v6.0.3 (commit `b0fc661f4939578bc429f408c18202573dbafcc4`), under the Apache License 2.0 in `jsonschema/LICENSE`. `go.mod` replaces the module with it. It holds the files of the module that are not tests: the Go sources, `kind/`, `metaschemas/`, `go.mod`, `go.sum`, `LICENSE` and `README.md`.

One change, in `validator.go`: the location of a `propertyNames` error, and of a `contentSchema` error, is a copy of the validator's location, as for every other error. In the release it is the validator's own slice, so validating later properties overwrites its tokens and the error can name the wrong map. Each changed place carries a comment.

To update: copy the same files of the new release, apply the change again, and run `make check`. `TestJSONSchemaPropertyNamesLocationIsCopied` in `internal/schema` fails if the change is missing.
