#!/bin/sh
# Prints the path of the binary of oras: $ORAS, or without it the pinned
# release, which it downloads into a directory:
#
#   oras.sh <directory>
set -eu

if [ -n "${ORAS:-}" ]; then
	case $ORAS in
	/*) echo "$ORAS" ;;
	*/*) echo "$PWD/$ORAS" ;; # the caller changes its directory
	*) command -v "$ORAS" || { echo "oras: there is no program $ORAS" >&2; exit 1; } ;;
	esac
	exit
fi
system=$(go env GOHOSTOS)_$(go env GOHOSTARCH)
release=$(awk -v s="$system" '$2 == s { print $1, $3 }' scripts/oras-release.txt)
[ -n "$release" ] || { echo "oras: no release is pinned for $system, so set ORAS to a binary" >&2; exit 1; }
version=${release% *} sum=${release#* }
curl -fsSL --retry 3 -o "$1/oras.tar.gz" "https://github.com/oras-project/oras/releases/download/$version/oras_${version#v}_$system.tar.gz"
echo "$sum  $1/oras.tar.gz" | sha256sum -c - >&2
tar -xzf "$1/oras.tar.gz" -C "$1" oras
rm "$1/oras.tar.gz"
echo "$1/oras"
