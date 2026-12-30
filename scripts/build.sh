#!/bin/sh
# Builds one command as a release is built (spec 015, Builds):
#
#   build.sh <file> <package> [<flag of go build>...]
#
# The package is written from the root of the repository, such as ./cmd/gwr. One
# below ./wasm becomes a module for Envoy. GOOS and GOARCH name another system.
set -eu

file=$1 package=$2
shift 2
case $file in
/*) ;;
*) file=$PWD/$file ;;
esac
case $package in
./wasm/*)
	cd wasm
	package=./${package#./wasm/}
	export GOOS=wasip1 GOARCH=wasm
	set -- -buildmode=c-shared "$@"
	;;
esac
CGO_ENABLED=0 go build -trimpath "$@" -o "$file" "$package"
