# 005 Plan

How bundles are written, packed and pushed. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Packages

```text
internal/bundle/          # manifest types, canonical JSON, file list and digests, path rules, schedule and effective state
internal/bundle/pack      # reads and checks a rendered directory, findings BUNDLE_*
internal/bundle/ocilayout # layer, OCI manifest and layout: Pack, Write, Bundle, Unpack
internal/bundle/push      # registry client, tags, receipt; promotion check in V1
internal/bundle/sign      # verification of signatures; gwr never signs (spec 007)
internal/render/          # builds the files of the bundle and its manifest (spec 003)
cmd/gwr/                  # bundle and push commands
```

The agent (spec 004) uses `internal/bundle` and `internal/bundle/ocilayout` to read and verify bundles and to compute the effective state at an instant, so producer and consumer share one implementation of the format.

`internal/bundle` depends on nothing but the standard library, `internal/canonical` and the comparison of versions in `golang.org/x/mod/semver`; `make guard-imports` holds this. It finds placeholders without a YAML library: every string of canonical YAML stands on one line in double quotes, and `canonical.Strings` accepts nothing but what the writer writes. A test compares what it finds in changed texts with a YAML library.

## Schedule

The renderer gets the resolved slices from spec 002 and renders them one after the other (plan of spec 003, Output). `internal/bundle` compares each slice with the previous one file by file: new or changed files go to `schedule/<n>/`, missing ones to `remove`. Only the effective-state function is needed on both sides; it takes the manifest and an instant and returns the number of the slice and, for every target, the path of its file in the bundle.

## Libraries

Assessed, to be confirmed before implementation:

| Purpose | Candidate |
| --- | --- |
| Registry access | `oras.land/oras-go/v2` |
| Signature verification | `github.com/sigstore/sigstore-go` |
| In-memory registry for tests | `github.com/google/go-containerregistry/pkg/registry` |

`gwr bundle` writes the layout itself: four small JSON objects with `internal/canonical`, the tar and gzip with the standard library. The same package reads it. A library is needed only for the registry (decided, Andreas, 2026-12-27).

## Canonical encoding

- Envoy resources: proto → `protojson` → generic value → canonical YAML with `internal/canonical` (plan of spec 003). The detour removes the deliberate instability of `protojson` output.
- `bundle.json`: the canonical JSON of `internal/canonical`, the same writer as for the document of a custom policy (spec 003, Form).
- Tar: one entry per file, sorted by path, `ModTime` zero, `Uid`/`Gid` 0, mode 0644, `Format: tar.FormatPAX`, which writes a PAX record only where USTAR does not suffice. Gzip with the default level, empty `Name` and zero `ModTime`. The default level packs 7 MB into 278 KB; level 9 saves another 8 percent.

## Testing

- **Golden tests** for the rendered directory and `bundle.json` of the spec 001 example repository.
- **Determinism test:** render and bundle twice with the same `--now`, compare digests (acceptance criterion 1).
- **Slice test:** for every boundary, the effective state equals a full render with `--now` at that date (acceptance criterion 11).
- **Bundle tests:** the test in `cmd/gwr` packs every directory `testdata/render/<case>/<run>.out` twice with the revision `3f2c1ab9e0d4`, compares the two layouts and unpacks the layer again. `testdata/bundle/digests.txt` has one line per run with its digest. A second reader in the test uses only the standard library and checks criterion 5. A digest changes with the Go release, because the compression does; a failing comparison therefore prints the Go version (decided, Andreas, 2026-12-27).
- **Findings of `gwr bundle`:** a table test changes a copy of `testdata/render/schedule/billing.out`. Its reports stand in `testdata/bundle/findings.txt`, one part per case, and every code of `gwr bundle` has a case with only that code. `make golden-update` rewrites both files (decided, Andreas, 2026-12-27).
- **Registry tests** against the in-memory registry: tags, conflict, re-push, `--existing`, signature referrer.
- **Promotion tests** (V1) with receipts written by the test itself.
- **No network:** `render` and `bundle` tests run with networking disabled, and CI runs both commands on the example that way; `push` tests use only the in-memory registry.
