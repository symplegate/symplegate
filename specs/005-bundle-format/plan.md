# 005 Plan

How bundles are written, packed and pushed. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Packages

```text
internal/bundle/          # manifest types, canonical JSON, file list and digests, path rules, schedule and effective state
internal/bundle/pack      # reads and checks a rendered directory, findings BUNDLE_*
internal/bundle/ocilayout # layer, OCI manifest and layout: Pack, Write, Bundle, Unpack
internal/bundle/push      # checks before the upload, order of the requests, receipt; promotion check in V1
internal/bundle/sign      # verification of signatures; gwr never signs (spec 007)
internal/registry/        # client for one repository of a registry, credentials
internal/registry/registrytest # registry and network in the process, for tests
internal/render/          # builds the files of the bundle and its manifest (spec 003)
cmd/gwr/                  # bundle and push commands
```

`internal/registry` is the client that `push`, the verification of signatures and the agent share. Every request goes through it, also those for signatures. Of the packages of `gwr`, only this one imports `net/http` or oras-go; `make guard-imports` holds this. Its transport notes what happens to each request, because the errors of `net/http` and oras-go do not tell the hosts apart. Its messages name the host that failed. They quote neither an address nor a text of a server, and a host name or an error code only if it looks like one (decided, Andreas, 2026-12-27).

The agent (spec 004) uses `internal/bundle` and `internal/bundle/ocilayout` to read and verify bundles and to compute the effective state at an instant, so producer and consumer share one implementation of the format.

`internal/bundle` depends on nothing but the standard library, `internal/canonical` and the comparison of versions in `golang.org/x/mod/semver`; `make guard-imports` holds this. It finds placeholders without a YAML library: every string of canonical YAML stands on one line in double quotes, and `canonical.Strings` accepts nothing but what the writer writes. A test compares what it finds in changed texts with a YAML library.

## Network

`push` is the only command that can open a socket. What needs the network is reached only from `cmd/gwr/push.go`. `make guard-imports` builds `gwr` a second time, with a `push.go` that does nothing in its place. This `gwr` holds the code of every other command. It must not import `net/http` or `crypto/tls`, and it must not link a function that opens a socket. If another file needs something from `push.go` besides `newPushCommand`, the build fails. The guard does not see what `push.go` and its packages do when `gwr` starts; the trace of the tests does (spec 001, plan, CI) (decided, Andreas, 2026-12-27).

No command of `gwr` starts a program, not even `push`. The guard therefore keeps `os/exec`, `plugin`, `golang.org/x/sys`, `golang.org/x/net`, cgo and assembly out of the whole binary, and no binary links a function that starts a program (decided, Andreas, 2026-12-27).

## Schedule

The renderer gets the resolved slices from spec 002 and renders them one after the other (plan of spec 003, Output). `internal/bundle` compares each slice with the previous one file by file: new or changed files go to `schedule/<n>/`, missing ones to `remove`. Only the effective-state function is needed on both sides; it takes the manifest and an instant and returns the number of the slice and, for every target, the path of its file in the bundle.

## Libraries

| Purpose | Library |
| --- | --- |
| Registry access | `oras.land/oras-go/v2` v2.7.1, only the client in `registry/remote` with `auth` and the types of its errors (decided, Andreas, 2026-12-27) |
| OCI layout | none: `internal/bundle/ocilayout` with the standard library (decided, Andreas, 2026-12-27) |
| Signature verification | none: `internal/bundle/sign` with the standard library (plan of spec 007) (decided, Andreas, 2026-12-27) |
| Registry for tests | none: `internal/registry/registrytest` (see Testing) (decided, Andreas, 2026-12-27) |

`gwr bundle` writes the layout itself: four small JSON objects with `internal/canonical`, the tar and gzip with the standard library. The same package reads it. A library is needed only for the registry (decided, Andreas, 2026-12-27).

**What `gwr` does not take from oras-go** (decided, Andreas, 2026-12-27):

- Its package `credentials` starts programs, so `gwr` reads the file with the credentials itself.
- Its package `retry` repeats an upload to a session that is already over and cuts `Retry-After` to 3 seconds. `gwr` repeats whole steps instead.
- It resolves the name of a token service before it asks for a token. The client switches this off with an empty `BlockedRealmPrefixes`. TLS already decides who gets the credentials, the lookup fails behind a proxy, and it would be the only use of the network in the tests.
- Its errors hold addresses, and an address can hold the token of an upload session. No text of an error goes to the user.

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
- **Registry tests** use a small registry of our own, `internal/registry/registrytest`, which `push`, the registry client and the signatures share. Faults, and what real registries do differently, are handlers around it. The client reaches it through a connection in the process (`net.Pipe`), also with TLS and HTTP/2. The tests thus use the real transport and open no socket (decided, Andreas, 2026-12-27).
- **Findings of `gwr push`** stand in `testdata/push/findings.txt`, in the form of those of `gwr bundle`. Every case that `push` refuses before the first request also checks that the registry got none (decided, Andreas, 2026-12-27).
- **Promotion tests** (V1) with receipts written by the test itself.
- **No network:** `render` and `bundle` tests run with networking disabled, and CI runs both commands on the example that way. The step of CI that traces the sockets of `cmd/gwr` (spec 001, plan) also traces the tests of `internal/registry`. It allows no internet socket, also none on the loopback interface and no lookup of a name (decided, Andreas, 2026-12-27).
