#!/bin/sh
# Uses a published release of gwr as a platform would (spec 015, criterion 9): it
# downloads the archives, pulls every artifact that the notes name by its digest,
# and imports the catalog into an empty platform.
#
#   release-verify.sh <tag>
#
# It needs gh and oras (scripts/oras.sh), both with the right to read.
set -eu

tag=$1
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
ORAS=$(sh scripts/oras.sh "$dir")

gh release download "$tag" --dir "$dir/files"
(cd "$dir/files" && sha256sum -c checksums.txt)
tar -xzf "$dir/files/gwr_${tag#v}_$(go env GOHOSTOS)_$(go env GOHOSTARCH).tar.gz" -C "$dir" gwr
said=$("$dir/gwr" --version)
[ "$said" = "gwr $tag" ] || { echo "gwr --version prints $said" >&2; exit 1; }

gh release view "$tag" --json body --jq .body >"$dir/notes.md"
grep -o -E '[^` ]+@sha256:[0-9a-f]{64}' "$dir/notes.md" >"$dir/artifacts"
while read -r artifact; do
	"$ORAS" cp --no-tty "$artifact" --to-oci-layout "$dir/pulled"
done <"$dir/artifacts"

mkdir "$dir/platform"
"$dir/gwr" catalog import --platform "$dir/platform" --to "$dir/platform/policy-definitions"
"$dir/gwr" validate --platform "$dir/platform"
