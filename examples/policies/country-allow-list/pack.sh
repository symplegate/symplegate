#!/bin/sh
# Pushes policy.wasm to a registry and prints the digest for the definition:
#
#   sh pack.sh registry.example.com/gateway/policies/country-allow-list:1.0.0
#
# The date is that of the commit, so the same commit gives the same digest.
set -eu

echo '{}' >config.json
oras push "$@" \
	--config config.json:application/vnd.wasm.config.v0+json \
	--annotation "org.opencontainers.image.created=$(git log -1 --format=%cI)" \
	policy.wasm:application/wasm
