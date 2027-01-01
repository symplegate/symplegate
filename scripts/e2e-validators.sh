#!/bin/sh
# Runs both validators behind Envoy at the paths of a pod (spec 010, plan,
# Testing, End to end): the tests TestValidator* of test/e2e/render, or those
# that RUN names, in a privileged container of the pinned Envoy image without
# a network. It needs Docker. The container gets its files by docker cp, as a
# bind mount of a temporary directory does not work everywhere.
set -eu

arch=$(docker version --format '{{.Server.Arch}}')
image=$(cat scripts/envoy-image.txt)
dir=$(mktemp -d)
container=
trap 'rm -rf "$dir"; [ -z "$container" ] || docker rm -f "$container" >/dev/null' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above

docker image inspect "$image" >/dev/null 2>&1 || docker pull -q "$image" >/dev/null
# Phase 1 of the memory test holds 16 bodies of 8 MB in the OpenAPI validator,
# and the tables send bodies of up to 32 MiB.
memory=$(docker info --format '{{.MemTotal}}')
[ "$memory" -ge 4294967296 ] || { echo "e2e-validators: Docker has $memory bytes of memory, the tests need 4 GiB"; exit 1; }

work=$dir/work
mkdir -p "$work/tools"
GOOS=linux GOARCH=$arch sh scripts/build.sh "$work/tools/gwr" ./cmd/gwr
for command in gwr-oas-validation gwr-wsdl-validation; do
	GOOS=linux GOARCH=$arch sh scripts/build.sh "$work/tools/$command" "./cmd/$command" -ldflags "-X main.version=e2e"
done
sh scripts/build.sh "$work/tools/gwr-client-contract.wasm" ./wasm/policies/gwr-client-contract
sh scripts/build.sh "$work/tools/acme-probe.wasm" ./wasm/probe
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go test -c -o "$work/tools/render.test" ./test/e2e/render
# What the tests read below the root of the repository.
tar -cf - test/e2e/render/testdata catalog/policy-definitions testdata/oas testdata/render/example \
	internal/oas/testdata/check internal/wsdl/testdata/check | tar -xf - -C "$work"
chmod -R a+rX "$work"

# As root in group 101, the group of the pod, so that everything the agent of
# the tests writes belongs to it (spec 011).
container=$(docker create --privileged --network none --user 0:101 --label org.gatewright.test=e2e-validators \
	-w /work/test/e2e/render -e ENVOY=/usr/local/bin/envoy -e GWR_VALIDATORS=/work/tools \
	--entrypoint /work/tools/render.test "$image" -test.run "${RUN:-^TestValidator}" -test.count 1 -test.timeout 10m -test.v)
docker cp -q "$work/." "$container:/work"
docker start -a "$container"
