#!/bin/sh
# Packages the reference Helm chart of the commit that is checked out and writes it
# as an OCI artifact into an image layout, under its version as the tag (spec 016,
# Version and release):
#
#   release-chart.sh <version> <layout>
#
# It needs Helm 4 (scripts/helm.sh), which takes the dates in the archive from the
# files. Helm 3 writes the time of the run, and with it another archive every time.
# oras (scripts/oras.sh) writes the config and the layer that "helm push" would
# write. helm push knows no layout, and it would move a tag that exists.
set -eu

version=$1 layout=$2
case $layout in
/*) ;;
*) layout=$PWD/$layout ;;
esac
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
ORAS=$(sh scripts/oras.sh "$dir")
HELM4=$(sh scripts/helm.sh 4 "$dir")
# Without the settings and plugins of the user.
export HELM_CACHE_HOME="$dir/home" HELM_CONFIG_HOME="$dir/home" HELM_DATA_HOME="$dir/home"
said=$("$HELM4" version --short)
case $said in
v4.*) ;;
*)
	echo "the chart needs Helm 4, and $HELM4 is $said" >&2
	exit 1
	;;
esac
source=https://$(go list -m)
revision=$(git rev-parse HEAD)
created=$(TZ=UTC git log -1 --no-show-signature --date=format-local:%Y-%m-%dT%H:%M:%SZ --format=%cd)

# git archive gives every file the date of the commit.
git archive -o "$dir/chart.tar" HEAD deploy/helm/symplegate
tar -xf "$dir/chart.tar" -C "$dir"
"$HELM4" package "$dir/deploy/helm/symplegate" --version "$version" --destination "$dir" >&2
"$HELM4" show chart "$dir/symplegate-$version.tgz" >"$dir/Chart.yaml"
go run ./scripts/release json "$dir/Chart.yaml" >"$dir/config.json"
cd "$dir"
"$ORAS" push --oci-layout "$layout:$version" --no-tty \
	--config config.json:application/vnd.cncf.helm.config.v1+json \
	--annotation "org.opencontainers.image.created=$created" \
	--annotation "org.opencontainers.image.source=$source" \
	--annotation "org.opencontainers.image.version=$version" \
	--annotation "org.opencontainers.image.revision=$revision" \
	"symplegate-$version.tgz:application/vnd.cncf.helm.chart.content.v1.tar+gzip" >&2
