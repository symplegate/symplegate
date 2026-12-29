#!/bin/sh
# Builds the Wasm module of a standard policy from this tree and writes it as an
# OCI artifact into an image layout, under its version as the tag (spec 015, Wasm
# modules):
#
#   release-module.sh <policy> <version> <layout>
#
# The agent takes only an artifact with one layer (spec 004), so the licenses lie in
# the module, as custom sections, which Envoy skips.
#
# It needs oras (scripts/oras.sh). The date is that of the commit, because oras
# writes the time of the run otherwise, and with it another manifest every time.
set -eu

policy=$1 version=$2 layout=$3
case $layout in
/*) ;;
*) layout=$PWD/$layout ;;
esac
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
ORAS=$(sh scripts/oras.sh "$dir")
source=https://$(go list -m)
revision=$(git rev-parse HEAD)
created=$(TZ=UTC git log -1 --no-show-signature --date=format-local:%Y-%m-%dT%H:%M:%SZ --format=%cd)

sh scripts/build.sh "$dir/$policy.wasm" "./wasm/policies/$policy"
go build -o "$dir/release" ./scripts/release
"$dir/release" notices "./wasm/policies/$policy" >"$dir/THIRD_PARTY_NOTICES"
cp LICENSE NOTICE "$dir"
cd "$dir"
for file in LICENSE NOTICE THIRD_PARTY_NOTICES; do
	./release section "$policy.wasm" $file $file
done
echo '{}' >config.json
"$ORAS" push --oci-layout "$layout:$version" --no-tty \
	--artifact-type application/vnd.wasm.config.v0+json \
	--config config.json:application/vnd.wasm.config.v0+json \
	--annotation "org.opencontainers.image.created=$created" \
	--annotation "org.opencontainers.image.source=$source" \
	--annotation "org.opencontainers.image.version=$version" \
	--annotation "org.opencontainers.image.revision=$revision" \
	"$policy.wasm:application/wasm" >&2
