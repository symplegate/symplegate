#!/bin/sh
# Checks a version of the SDK (spec 015, The SDK):
#
#   release-sdk.sh sdk/v0.1.0
#
# For a Go module the tag is the release, and nothing takes it back. So a maintainer
# runs this in the clone with the new tag, before the push. The workflow runs it
# again and publishes nothing.
set -eu

tag=$1
case $tag in
sdk/*) ;;
*)
	echo "$tag is no tag of the SDK" >&2
	exit 1
	;;
esac
sh scripts/release-check.sh "$tag"
if [ "$(git cat-file -t "refs/tags/$tag")" != tag ]; then
	echo "$tag has no message, which holds the notes of the version: use git tag -a" >&2
	exit 1
fi
. scripts/release-source.sh
sh scripts/consumer.sh "$tag"
