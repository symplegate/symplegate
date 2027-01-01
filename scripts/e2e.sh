#!/bin/sh
# Runs the tests that send requests through a running Envoy (spec 003,
# Acceptance criteria), with the binary in $ENVOY, or without it with that of
# the pinned official image, which needs Docker and Linux.
set -eu

if [ -z "${ENVOY:-}" ]; then
	[ "$(uname)" = Linux ] || { echo "e2e: the image holds a binary for Linux, so set ENVOY to one for this system"; exit 1; }
	dir=$(mktemp -d)
	container=$(docker create "$(cat scripts/envoy-image.txt)")
	trap 'rm -rf "$dir"; docker rm "$container" >/dev/null' EXIT
	trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
	docker cp "$container:/usr/local/bin/envoy" "$dir/envoy"
	ENVOY=$dir/envoy
fi
case $ENVOY in
/*) ;;
*/*) ENVOY=$PWD/$ENVOY ;; # go test runs the tests in their own directory
esac
export ENVOY
# Without cgo, as make e2e-validators builds, so that both share what Go has
# compiled.
export CGO_ENABLED=0
"$ENVOY" --version
go test -count=1 -timeout 10m "$@" ./test/e2e/...
