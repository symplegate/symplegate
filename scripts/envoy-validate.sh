#!/bin/sh
# Lets Envoy check every golden bootstrap of the renderer (spec 003,
# Validation with Envoy), with the binary in $ENVOY, or without it in the
# pinned official image, which needs Docker. One bootstrap with a wrong
# cluster name has to fail: otherwise the check proves nothing.
set -eu

image='envoyproxy/envoy:v1.40.2@sha256:8de97e654644827d62afdbf7e1d3dc9fee01a8690d410dd1c63a30dc6b6cecbb'

if [ -z "${ENVOY:-}" ]; then
	exec docker run --rm --network none --volume "$PWD:/repo:ro" --workdir /repo \
		--env ENVOY=envoy --entrypoint sh "$image" scripts/envoy-validate.sh
fi

# The certificates of the public CAs in the image. Another system keeps them
# elsewhere; there the check reads a copy that names its file.
bundle=/etc/ssl/certs/ca-certificates.crt
local=$bundle
[ -e "$local" ] || local=/etc/ssl/cert.pem

dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT

# The official image runs Wasm with V8. Builds for other systems have another
# engine, which Envoy takes if the file names none.
runtime='"runtime": "envoy.wasm.runtime.v8"'
[ "$(uname)" != Linux ] || runtime='nothing to leave out'

validate() {
	sed -e "s#\"$bundle\"#\"$local\"#" -e "/$runtime/d" "$1" >"$dir/bootstrap.yaml"
	"$ENVOY" --mode validate --log-level error -c "$dir/bootstrap.yaml" >"$dir/log" 2>&1
}

"$ENVOY" --version
fail=0
count=0
for f in testdata/render/*/*.check.yaml; do
	count=$((count + 1))
	if ! validate "$f"; then
		echo "envoy-validate: Envoy rejects $f:"
		cat "$dir/log"
		fail=1
	fi
done

sed 's/"cluster": "upstream---billing---payments"/"cluster": "missing"/' testdata/render/core/prod.check.yaml >"$dir/wrong.yaml"
if cmp -s "$dir/wrong.yaml" testdata/render/core/prod.check.yaml; then
	echo "envoy-validate: testdata/render/core has no route to upstream---billing---payments"
	fail=1
elif validate "$dir/wrong.yaml"; then
	echo "envoy-validate: Envoy accepts a route to a cluster that does not exist"
	fail=1
elif ! grep -q "missing" "$dir/log"; then
	echo "envoy-validate: Envoy rejects the wrong cluster name for another reason:"
	cat "$dir/log"
	fail=1
fi
[ "$fail" = 0 ] && echo "envoy-validate: Envoy accepts $count bootstraps"
exit "$fail"
