#!/bin/sh
# Builds the archives of spg for a tag and their checksums, and writes them into a
# directory (spec 015, The release of spg):
#
#   release-spg.sh <tag> <directory>
#
# The tag has the form v1.0.0.
set -eu

tag=$1
mkdir -p "$2"
out=$(cd "$2" && pwd)
. scripts/release-source.sh
version=${tag#v}
module=$(go list -m)
seconds=$(git log -1 --format=%ct)
go build -o "$dir/release" ./scripts/release

archives=
for system in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do
	at=$dir/$system
	mkdir "$at"
	(
		export GOOS="${system%_*}" GOARCH="${system#*_}"
		sh scripts/build.sh "$at/spg" ./cmd/spg
		"$dir/release" notices ./cmd/spg >"$at/THIRD_PARTY_NOTICES"
	)
	# Go takes the version from the tag, but only from one that fits the module: v2.0.0
	# needs a module path that ends in /v2.
	stamped=$(go version -m "$at/spg" | awk -v m="$module" '$1 == "mod" && $2 == m { print $3 }')
	[ "$stamped" = "$tag" ] || { echo "the spg built at $tag calls itself $stamped" >&2; exit 1; }
	archive=spg_${version}_$system.tar.gz
	"$dir/release" archive "$out/$archive" "$seconds" "spg=$at/spg" LICENSE=LICENSE NOTICE=NOTICE "THIRD_PARTY_NOTICES=$at/THIRD_PARTY_NOTICES"
	archives="$archives $archive"
done
cd "$out"
sha256sum $archives >checksums.txt
