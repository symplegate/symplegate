#!/bin/sh
# Fails if a binary or a Wasm module of a release links a module of others under a
# license that is not allowed (spec 013, Third-party code). The systems are those of
# the releases (spec 015).
#
# It also fails if sdk/NOTICE is no copy of NOTICE: Go puts only the LICENSE of the
# repository into the archive of the SDK (spec 019, The SDK).
set -eu

cmp NOTICE sdk/NOTICE || { echo "sdk/NOTICE must be a copy of NOTICE" >&2; exit 1; }

dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
go build -o "$dir/release" ./scripts/release
for system in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
	GOOS=${system%/*} GOARCH=${system#*/} "$dir/release" licenses ./cmd/...
done
"$dir/release" licenses ./wasm/policies/...
echo "every linked module has an allowed license"
