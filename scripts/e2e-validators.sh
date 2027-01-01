#!/bin/sh
# Runs both validators behind Envoy at the paths of a pod (spec 010, plan,
# Testing, End to end), and the five examples of spec 019 (The trial): the tests
# TestValidator* and TestExternalPolicies of test/e2e/render, or those that RUN
# names, in a privileged container of the pinned Envoy image without a network. It
# needs Docker. The container gets its files by docker cp, as a bind mount of a
# temporary directory does not work everywhere. The trial compares the answers and
# lines that the pages show with site/examples/external-policies/trial/; with
# SPG_UPDATE_GOLDEN=1 it writes them, and they are copied back into the clone.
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
GOOS=linux GOARCH=$arch sh scripts/build.sh "$work/tools/spg" ./cmd/spg
for command in spg-oas-validation spg-wsdl-validation; do
	GOOS=linux GOARCH=$arch sh scripts/build.sh "$work/tools/$command" "./cmd/$command" -ldflags "-X main.version=e2e"
done
sh scripts/build.sh "$work/tools/spg-client-contract.wasm" ./wasm/policies/spg-client-contract
sh scripts/build.sh "$work/tools/acme-probe.wasm" ./wasm/probe
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go test -c -o "$work/tools/render.test" ./test/e2e/render
# The examples as their author builds and packs them: both modules into one layout, and
# their digests into a copy of the definitions.
(
	out=$work/examples/policies tools=$work/tools tag=
	oras=$(sh scripts/oras.sh "$dir")
	mkdir -p "$dir/author" "$dir/bin" "$out" "$work/examples/committed"
	ln -s "$oras" "$dir/bin/oras"
	path=$dir/bin dir=$dir/author
	. scripts/author.sh
	PATH=$path:$PATH
	cd "$dir/policies"
	cp -R configuration "$out/"
	for policy in country-allow-list response-stamp json-depth-limit request-tag word-filter; do
		cd "$dir/policies/$policy"
		GOARCH=$arch sh build.sh
		mkdir "$out/$policy" "$work/examples/committed/$policy"
		cp -R definition "$out/$policy/"
		cp -R definition "$work/examples/committed/$policy/" # for the digests of the recorded lines
		if [ -e Dockerfile ]; then
			cp "$policy" "$tools/"
			continue
		fi
		digest=$(sh pack.sh --oci-layout "$tools/modules:$policy" | sed -n 's/^Digest: //p')
		file=definition/$policy/1.0.0.yaml
		sed "s/^\( *digest:\) .*/\1 $digest/" "$file" >"$out/$policy/$file"
	done
)
# What the tests read below the root of the repository.
tar -cf - test/e2e/render/testdata catalog/policy-definitions testdata/oas testdata/render/example \
	internal/oas/testdata/check internal/wsdl/testdata/check | tar -xf - -C "$work"
records=site/examples/external-policies/trial
mkdir -p "$work/$records"
[ ! -d "$records" ] || cp -R "$records/." "$work/$records/"
chmod -R a+rX "$work"

# As root in group 101, the group of the pod, so that everything the agent of
# the tests writes belongs to it (spec 011).
container=$(docker create --privileged --network none --user 0:101 --label org.symplegate.test=e2e-validators \
	-w /work/test/e2e/render -e ENVOY=/usr/local/bin/envoy -e SPG_VALIDATORS=/work/tools -e SPG_UPDATE_GOLDEN="${SPG_UPDATE_GOLDEN:-}" \
	--entrypoint /work/tools/render.test "$image" -test.run "${RUN:-^(TestValidator|TestExternalPolicies\$)}" -test.count 1 -test.timeout 10m -test.v)
docker cp -q "$work/." "$container:/work"
docker start -a "$container"
if [ "${SPG_UPDATE_GOLDEN:-}" = 1 ]; then
	rm -rf "$records"
	mkdir -p "$records"
	docker cp -q "$container:/work/$records/." "$records/"
fi
