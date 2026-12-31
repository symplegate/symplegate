#!/bin/sh
# Builds what a tag publishes in the registry, pushes it, and prints its image and
# its digest as a definition of the catalog names them (spec 015, Order of a
# release):
#
#   release-artifact.sh <tag> [<registry>]
#
# The tag is wasm/<policy>/v1.0.0 for a module, validators/<name>/v1.0.0 for the
# image of a validator, chart/v1.0.0 for the Helm chart (spec 016), or v1.0.0 for the
# image of the agent. The registry is a host that takes the place of the one in
# catalog/catalog.go, for tests.
#
# A tag in the registry never moves. If it is there with the digest of this build,
# nothing is left to do, so a run can be repeated. With another digest, or if the
# registry does not say whether it is there, the script fails and pushes nothing.
set -eu

tag=$1 registry=${2:-}
# Paths from here, not from the clone.
[ -z "${ORAS:-}" ] || ORAS=$(sh scripts/oras.sh .)
[ -z "${HELM4:-}" ] || HELM4=$(sh scripts/helm.sh 4 .)
. scripts/release-source.sh
ORAS=$(sh scripts/oras.sh "$dir")
export ORAS

prefix=$(sed -n 's/^const ImagePrefix = "\(.*\)"$/\1/p' catalog/catalog.go)
[ -n "$prefix" ] || { echo "catalog/catalog.go states no ImagePrefix" >&2; exit 1; }
[ -z "$registry" ] || prefix=$registry/${prefix#*/}
version=${tag##*/v}
case $tag in
wasm/*/v*)
	name=${tag#wasm/}
	name=${name%/*}
	image=$prefix/policies/$name:$version
	sh scripts/release-module.sh "$name" "$version" "$dir/layout"
	;;
validators/*/v*)
	name=${tag#validators/}
	name=${name%/*}
	image=$prefix/validators/$name:$version
	sh scripts/release-image.sh "./cmd/$name" "$version" "$dir/layout"
	;;
chart/v*)
	image=$prefix/charts/gatewright:$version
	sh scripts/release-chart.sh "$version" "$dir/layout"
	;;
v[0-9]*)
	version=${tag#v}
	image=$prefix/gwr-agent:$version
	sh scripts/release-image.sh ./cmd/gwr-agent "$version" "$dir/layout"
	;;
*)
	echo "the tag $tag names no artifact" >&2
	exit 1
	;;
esac

digest=$("$ORAS" resolve --oci-layout "$dir/layout:$version")
if found=$("$ORAS" resolve "$image" 2>"$dir/reason"); then
	[ "$found" = "$digest" ] || { echo "$image exists with the digest $found, and this build has $digest" >&2; exit 1; }
	echo "$image exists already with this digest" >&2
elif grep -q ': not found$' "$dir/reason"; then
	# ghcr.io can deny a manifest of a package that is only just being created
	# (spec 015, The workflow). A copy skips what is there already.
	for wait in 5 10 15 0; do
		if "$ORAS" cp --no-tty --from-oci-layout "$dir/layout:$version" "$image" >&2; then
			break
		fi
		[ "$wait" != 0 ] || { echo "$image is not published" >&2; exit 1; }
		echo "copying again in $wait seconds" >&2
		sleep "$wait"
	done
else
	cat "$dir/reason" >&2
	echo "the registry does not say whether $image exists" >&2
	exit 1
fi
echo "image: $image"
echo "digest: $digest"
