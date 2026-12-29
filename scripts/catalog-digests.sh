#!/bin/sh
# Fails unless the registry has every module and image that the catalog of this
# tree names, under the digest that the definition states, and the image of every
# local service for amd64 and arm64 (spec 014, The first release):
#
#   catalog-digests.sh [<registry>]
#
# The registry is a host that takes the place of the one in the definitions, for
# tests. It needs oras (scripts/oras.sh).
set -eu

registry=${1:-}
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
ORAS=$(sh scripts/oras.sh "$dir")
go run ./scripts/release images >"$dir/images"

wrong=
problem() {
	echo "$policy: $image $1" >&2
	wrong=1
}
while read -r policy kind image digest; do
	[ -z "$registry" ] || image=$registry/${image#*/}
	if ! found=$("$ORAS" resolve "$image" 2>"$dir/reason"); then
		problem "cannot be read: $(cat "$dir/reason")"
	elif [ "$found" != "$digest" ]; then
		problem "has the digest $found, and the definition states $digest"
	elif [ "$kind" = service ]; then
		systems=$("$ORAS" manifest fetch --format go-template --template '{{range .content.manifests}}{{.platform.os}}/{{.platform.architecture}} {{end}}' "$image")
		for system in linux/amd64 linux/arm64; do
			case " $systems" in *" $system "*) ;; *) problem "lacks $system" ;; esac
		done
	fi
done <"$dir/images"
[ -z "$wrong" ] || exit 1
echo "the registry has the $(wc -l <"$dir/images" | tr -d ' ') modules and images of the catalog"
