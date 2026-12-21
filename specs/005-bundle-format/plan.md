# 005 Plan

How bundles are written, packed and pushed. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Packages

```text
internal/bundle/          # manifest types, canonical JSON, file list and digests, path rules
internal/bundle/ocilayout # deterministic tar+gzip, OCI image layout writer and reader
internal/bundle/push      # registry client, tags, receipt, promotion check
internal/bundle/sign      # signing and verification
internal/render/          # writes the rendered directory and bundle.json (spec 003)
cmd/gwr/                  # bundle and push commands
```

The agent (spec 004) uses `internal/bundle` and `internal/bundle/ocilayout` to read and verify bundles, so producer and consumer share one implementation of the format.

## Libraries

Assessed, to be confirmed before implementation:

| Purpose | Candidate |
| --- | --- |
| OCI layout and registry access | `oras.land/oras-go/v2` |
| Signing and verification | `github.com/sigstore/sigstore-go` |
| In-memory registry for tests | `github.com/google/go-containerregistry/pkg/registry` |

## Canonical encoding

- Envoy resources: proto → `protojson` → generic value → YAML with sorted keys via `yaml.v3`. The detour removes the deliberate instability of `protojson` output.
- `bundle.json`: marshal the struct, decode into a generic map and marshal again; `encoding/json` writes map keys sorted. No indentation.
- Tar: entries sorted by path, `ModTime` zero, `Uid`/`Gid` 0, mode 0644/0755, a fixed tar format. Gzip with empty `Name` and zero `ModTime`.

## Testing

- **Golden tests** for the rendered directory and `bundle.json` of the spec 001 example repository.
- **Determinism test:** render and bundle twice, compare digests (acceptance criterion 1).
- **Registry tests** against the in-memory registry: tags, conflict, re-push, `--existing`, signature referrer.
- **Promotion tests** with receipts written by the test itself.
- **No network:** `render` and `bundle` tests run with networking disabled; `push` tests use only the in-memory registry.
