#!/bin/sh
# Signs bundles with cosign and verifies them with spg and the agent (spec 007,
# acceptance criteria 1 and 9), with the binary of scripts/cosign-binary.sh.
set -eu

dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
COSIGN=$(sh scripts/cosign-binary.sh "$dir")
export COSIGN
"$COSIGN" version 2>/dev/null | grep GitVersion
go test -count=1 -v -run '^TestCosign' ./cmd/spg ./internal/agent/source
