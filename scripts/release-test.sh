#!/bin/sh
# Runs the scripts of a release on clones of the working tree, against a registry
# on this machine (spec 015, Acceptance criteria). It needs Docker, and oras, Helm 3
# and Helm 4 from $ORAS, $HELM3 and $HELM4 or from their pinned releases.
set -eu

dir=$(mktemp -d)
registry=
trap 'rm -rf "$dir"; [ -z "$registry" ] || docker rm -fv "$registry" >/dev/null' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
ORAS=$(sh scripts/oras.sh "$dir")
HELM3=$(sh scripts/helm.sh 3 "$dir")
HELM4=$(sh scripts/helm.sh 4 "$dir")
registry=$(docker run -d -p 127.0.0.1::5000 "$(awk '$2 == "/bin/registry" { print $1 }' scripts/pod-images.txt)")
GWR_RELEASE_REGISTRY=http://$(docker port "$registry" 5000/tcp)
curl -fsS --retry 20 --retry-all-errors --retry-delay 1 -o "$dir/answer" "$GWR_RELEASE_REGISTRY/v2/"
export ORAS HELM3 HELM4 GWR_RELEASE_REGISTRY
go test -count=1 -v -timeout 20m ./test/release
