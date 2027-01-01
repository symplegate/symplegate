#!/bin/sh
# Lets Envoy check every golden bootstrap of the renderer (spec 003,
# Validation with Envoy) and of the workload (spec 011, plan), with the binary
# in $ENVOY, or without it in the pinned official image, which needs Docker.
# Bootstraps with the wrong name of a cluster or of a secret have to fail:
# otherwise the check proves nothing.
set -eu

if [ -z "${ENVOY:-}" ]; then
	exec docker run --rm --network none --volume "$PWD:/repo:ro" --workdir /repo \
		--env ENVOY=envoy --entrypoint sh "$(cat scripts/envoy-image.txt)" scripts/envoy-validate.sh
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
for f in testdata/render/*/*.check/slice-*.yaml; do
	count=$((count + 1))
	if ! validate "$f"; then
		echo "envoy-validate: Envoy rejects $f:"
		cat "$dir/log"
		fail=1
	fi
done

# The bootstrap of a workload names the xDS files in /etc/envoy/generated.
# Envoy reads them when it checks it, so empty ones lie in another directory,
# and the bootstrap names that one. The directory of the admin socket need not
# exist.
mkdir "$dir/generated"
printf 'resources: []\n' >"$dir/generated/lds.yaml"
printf 'resources: []\n' >"$dir/generated/cds.yaml"
for f in testdata/workload/*/*.containers.yaml; do
	count=$((count + 1))
	sed -n "/- name: SPG_ENVOY_BOOTSTRAP/{n;s/^ *value: '\(.*\)'\$/\1/p;}" "$f" |
		sed -e 's/\$\$/$/g' -e "s#/etc/envoy/generated/#$dir/generated/#g" >"$dir/workload.yaml"
	if [ ! -s "$dir/workload.yaml" ]; then
		echo "envoy-validate: no bootstrap in $f"
		fail=1
	elif ! "$ENVOY" --mode validate --log-level error -c "$dir/workload.yaml" >"$dir/log" 2>&1; then
		echo "envoy-validate: Envoy rejects the bootstrap of $f:"
		cat "$dir/log"
		fail=1
	fi
done

# refuses makes a change to a bootstrap that Envoy has to reject with a text.
refuses() {
	sed "$2" "testdata/render/$1/prod.check/slice-0.yaml" >"$dir/wrong.yaml"
	if cmp -s "$dir/wrong.yaml" "testdata/render/$1/prod.check/slice-0.yaml"; then
		echo "envoy-validate: $2 changes nothing in testdata/render/$1"
		fail=1
	elif validate "$dir/wrong.yaml"; then
		echo "envoy-validate: Envoy accepts testdata/render/$1 with $2"
		fail=1
	elif ! grep -q "$3" "$dir/log"; then
		echo "envoy-validate: Envoy rejects testdata/render/$1 with $2 for another reason:"
		cat "$dir/log"
		fail=1
	fi
}

refuses core 's/"cluster": "upstream---billing---payments"/"cluster": "missing"/' missing
refuses upstream-tls '/^  "secrets":/,$s/"name": "upstream---billing---invoices"/"name": "missing"/' 'Unknown static secret: upstream---billing---invoices'
[ "$fail" = 0 ] && echo "envoy-validate: Envoy accepts $count bootstraps"
exit "$fail"
