#!/bin/sh
# Prints the path of the binary of cosign: $COSIGN, or without it the pinned release,
# which it downloads into a directory, for Linux on amd64:
#
#   cosign-binary.sh <directory>
set -eu

if [ -n "${COSIGN:-}" ]; then
	case $COSIGN in
	/*) echo "$COSIGN" ;;
	*/*) echo "$PWD/$COSIGN" ;; # the caller changes its directory
	*) command -v "$COSIGN" || { echo "cosign: there is no program $COSIGN" >&2; exit 1; } ;;
	esac
	exit
fi
[ "$(uname -sm)" = "Linux x86_64" ] || { echo "cosign: the pinned release is for Linux on amd64, so set COSIGN to a binary for this system" >&2; exit 1; }
read -r version sum <scripts/cosign-release.txt
curl -fsSL --retry 3 -o "$1/cosign" "https://github.com/sigstore/cosign/releases/download/$version/cosign-linux-amd64"
echo "$sum  $1/cosign" | sha256sum -c - >&2
chmod +x "$1/cosign"
echo "$1/cosign"
