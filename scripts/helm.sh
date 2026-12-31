#!/bin/sh
# Prints the path of the binary of Helm 3 or Helm 4: $HELM3 or $HELM4, or without
# it the pinned release, which it downloads into a directory:
#
#   helm.sh <3 or 4> <directory>
set -eu

major=$1
eval "helm=\${HELM$major:-}"
if [ -n "$helm" ]; then
	case $helm in
	/*) echo "$helm" ;;
	*/*) echo "$PWD/$helm" ;; # the caller changes its directory
	*) command -v "$helm" || { echo "helm: there is no program $helm" >&2; exit 1; } ;;
	esac
	exit
fi
system=$(go env GOHOSTOS)-$(go env GOHOSTARCH)
release=$(awk -v m="v$major." -v s="$system" 'index($1, m) == 1 && $2 == s { print $1, $3 }' scripts/helm-release.txt)
[ -n "$release" ] || { echo "helm: no release $major is pinned for $system, so set HELM$major to a binary" >&2; exit 1; }
version=${release% *} sum=${release#* }
curl -fsSL --retry 3 -o "$2/helm.tar.gz" "https://get.helm.sh/helm-$version-$system.tar.gz"
echo "$sum  $2/helm.tar.gz" | sha256sum -c - >&2
tar -xzf "$2/helm.tar.gz" -C "$2" "$system/helm"
mv "$2/$system/helm" "$2/helm$major"
rm -r "$2/helm.tar.gz" "$2/$system"
echo "$2/helm$major"
