#!/bin/sh
# Makes the golden bundle of a release: scripts/golden-bundle.sh 0.2.0. It renders
# and packs testdata/bundles/source with the gwr of this tree, adds the modules,
# and lets the agent of this tree write the files of every time slice. Run it before
# the release, and never again for the same one: later agents have to write the same
# files for this bundle (spec 004, Upgrades and versions). The key in credentials is
# made for these tests and protects nothing.
set -eu

root=$PWD
out=$root/testdata/bundles/$1
[ ! -e "$out" ] || { echo "golden-bundle: $out exists, and the bundle of a release never changes"; exit 1; }
dir=$(mktemp -d)
unfinished=
trap 'rm -rf "$dir" $unfinished' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
go build -o "$dir/gwr" ./cmd/gwr
cd testdata/bundles/source
"$dir/gwr" render --platform platform --source groups --env prod --now 2027-06-01 -o "$dir/bundle"
"$dir/gwr" bundle "$dir/bundle" --revision 0123456789abcdef0123456789abcdef01234567 -o "$dir/layout"

# Both policies use the same module, the empty one. The definitions in source name
# the digest of its manifest.
blob() { mv "$1" "$dir/layout/blobs/sha256/$(openssl dgst -sha256 -r "$1" | cut -c1-64)"; }
printf '\0asm\1\0\0\0' >"$dir/module"
digest=$(openssl dgst -sha256 -r "$dir/module" | cut -c1-64)
printf '{"schemaVersion":2,"layers":[{"mediaType":"application/wasm","digest":"sha256:%s","size":8}]}' "$digest" >"$dir/manifest"
blob "$dir/module"
blob "$dir/manifest"

unfinished=$out
mkdir "$out"
cp -R "$dir/layout" credentials "$out/"
cd "$root"
GWR_NEW_GOLDEN=$1 go test -count=1 -run '^TestGoldenBundles$' ./internal/agent
unfinished=
