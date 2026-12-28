#!/bin/sh
# Signs bundles with cosign and verifies them with gwr and the agent (spec 007,
# acceptance criteria 1 and 9), with the binary in $COSIGN, or without it with the pinned
# release, which it downloads for Linux on amd64.
set -eu

if [ -z "${COSIGN:-}" ]; then
	[ "$(uname -sm)" = "Linux x86_64" ] || { echo "cosign: the pinned release is for Linux on amd64, so set COSIGN to a binary for this system"; exit 1; }
	read -r version sum <scripts/cosign-release.txt
	dir=$(mktemp -d)
	trap 'rm -rf "$dir"' EXIT
	trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
	COSIGN=$dir/cosign
	curl -fsSL --retry 3 -o "$COSIGN" "https://github.com/sigstore/cosign/releases/download/$version/cosign-linux-amd64"
	echo "$sum  $COSIGN" | sha256sum -c -
	chmod +x "$COSIGN"
fi
case $COSIGN in
/*) ;;
*/*) COSIGN=$PWD/$COSIGN ;; # go test runs the tests in their own directory
esac
export COSIGN
"$COSIGN" version 2>/dev/null | grep GitVersion
go test -count=1 -v -run '^TestCosign' ./cmd/gwr ./internal/agent/source
