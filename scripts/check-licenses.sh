#!/bin/sh
# Fails if a binary or a Wasm module of a release links a module of others under a
# license that is not allowed (spec 013, Third-party code). The systems are those of
# the releases (spec 015).
set -eu

dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
go build -o "$dir/release" ./scripts/release
for system in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
	GOOS=${system%/*} GOARCH=${system#*/} "$dir/release" licenses ./cmd/...
done
"$dir/release" licenses ./wasm/policies/...
echo "every linked module has an allowed license"
