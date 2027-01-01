#!/bin/sh
# Builds the module that Envoy loads, policy.wasm.
set -eu

GOOS=wasip1 GOARCH=wasm go build -trimpath -buildmode=c-shared -o policy.wasm .
