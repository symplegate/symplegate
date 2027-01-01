#!/bin/sh
# Builds the image of one command from this tree, with one Linux image for each
# architecture, and writes it into an OCI image layout under its version as the
# tag (spec 015, Images):
#
#   release-image.sh <package> <version> <layout> [<architecture>...]
#
# The package is written as for scripts/build.sh, and its last part is the name
# of the binary. Without an architecture it builds amd64 and arm64. It needs oras
# (scripts/oras.sh) and no Docker: the image has no base, and Docker would write
# other bytes with each of its versions.
set -eu

package=$1 version=$2 layout=$3
shift 3
[ $# -gt 0 ] || set -- amd64 arm64
name=${package##*/}
case $layout in
/*) ;;
*) layout=$PWD/$layout ;;
esac
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
ORAS=$(sh scripts/oras.sh "$dir")
source=https://$(go list -m)
revision=$(git rev-parse HEAD)
seconds=$(git log -1 --no-show-signature --format=%ct)
created=$(TZ=UTC git log -1 --no-show-signature --date=format-local:%Y-%m-%dT%H:%M:%SZ --format=%cd)
go build -o "$dir/release" ./scripts/release

manifests=
for arch; do
	at=$dir/$arch
	mkdir "$at"
	(
		export GOOS=linux GOARCH="$arch"
		if [ "$package" = ./cmd/spg-agent ]; then
			sh scripts/build.sh "$at/$name" "$package"
		else
			# The tag of a validator is no version of the Go module, so Go does not
			# record it.
			sh scripts/build.sh "$at/$name" "$package" -ldflags "-X main.version=$version"
		fi
		"$dir/release" notices "$package" >"$at/THIRD_PARTY_NOTICES"
	)
	"$dir/release" archive "$at/layer.tar.gz" "$seconds" "$name=$at/$name" \
		licenses/LICENSE=LICENSE licenses/NOTICE=NOTICE "licenses/THIRD_PARTY_NOTICES=$at/THIRD_PARTY_NOTICES"
	gzip -dc "$at/layer.tar.gz" >"$at/layer.tar" # no pipe, which would hide a failure
	layer=$(sha256sum <"$at/layer.tar")
	cat >"$at/config.json" <<CONFIG
{
  "created": "$created",
  "architecture": "$arch",
  "os": "linux",
  "config": {
    "Entrypoint": ["/$name"],
    "Healthcheck": { "Test": ["CMD", "/$name", "--probe"] },
    "Labels": {
      "org.opencontainers.image.source": "$source",
      "org.opencontainers.image.version": "$version",
      "org.opencontainers.image.revision": "$revision"
    }
  },
  "rootfs": { "type": "layers", "diff_ids": ["sha256:${layer%% *}"] }
}
CONFIG
	manifest=$(
		cd "$at"
		"$ORAS" push --oci-layout "$layout" --format go-template='{{.digest}}' \
			--config config.json:application/vnd.oci.image.config.v1+json \
			--annotation "org.opencontainers.image.created=$created" \
			layer.tar.gz:application/vnd.oci.image.layer.v1.tar+gzip
	)
	manifests="$manifests $manifest"
done
# GitHub may connect the image to the repository by these annotations (spec 015,
# Images).
"$ORAS" manifest index create --oci-layout "$layout:$version" $manifests \
	--annotation "org.opencontainers.image.created=$created" \
	--annotation "org.opencontainers.image.source=$source" \
	--annotation "org.opencontainers.image.version=$version" \
	--annotation "org.opencontainers.image.revision=$revision" >&2
