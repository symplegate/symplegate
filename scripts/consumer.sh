#!/bin/sh
# Builds two policies outside the clone against a version of the SDK, as an author
# does (spec 019, The consumer check):
#
#   consumer.sh [<tag>]
#
# Without a tag, the version is made from the working tree and lies in a directory in
# the form of a module proxy. With one, such as sdk/v0.1.0, go fetches the version by
# the tag, and this repository stands in for the one on GitHub. scripts/consumer
# checks sdk/go.mod and the exported names first.
#
# Every run starts with an empty module cache, because an earlier run has packed the
# same version from another tree. The other modules come from the download cache of
# this machine, and from the proxies of Go only if it lacks one. There is no go mod
# tidy: it fetches the modules of the tests of every library, which no other check
# needs, so only a machine with a network could run this one.
set -eu

tag=${1:-}
own=github.com/symplegate/symplegate
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
fail() {
	echo "$policy: $*" >&2
	exit 1
}

# A version manager chooses Go by the directory, and there is none outside the clone.
PATH=$(go env GOROOT)/bin:$PATH
if [ -n "$tag" ]; then
	version=${tag#sdk/} direct=$own
	go run ./scripts/consumer
	export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0="url.file://$(git rev-parse --show-toplevel).insteadOf" GIT_CONFIG_VALUE_0="https://$own"
else
	version=v0.1.0-consumer direct=none
	go run ./scripts/consumer "$dir/proxy" "$version"
fi
cp -R test/consumer "$dir/policies"
hashes=$PWD/sdk/go.sum

GOPROXY="file://$dir/proxy,file://$(go env GOMODCACHE)/cache/download,$(go env GOPROXY)"
export GOPROXY GOMODCACHE="$dir/cache" GOFLAGS="-mod=mod -modcacherw -trimpath" GOPRIVATE= GONOPROXY=$direct GOSUMDB=off GOWORK=off

# The directory of a policy, the module that only the other kind of policy needs, and
# the command that builds the policy. Its tests can use what this command builds.
author() {
	policy=$1 other=$2
	shift 2
	cd "$dir/policies/$policy"
	line=$(grep '^go ' go.mod)
	go mod edit -require "$own/sdk@$version"
	go vet ./...
	"$@"
	go test ./...
	grep -q -x "$line" go.mod || fail "the SDK has changed the line $line of go.mod"
	! grep -E "$other" go.sum || fail "go.sum names a module that this policy does not need"
	# Without the checksum database, the hashes of the libraries count.
	! grep -v "^$own/sdk " go.sum | grep -v -x -F -f "$hashes" || fail "sdk/go.sum does not hold these hashes"
	go mod graph >"$dir/graph"
	! grep -E "(^| )$own(/wasm)?(@| |\$)" "$dir/graph" || fail "it requires another module of Symplegate"
}

author country-check '^google\.golang\.org/grpc ' env GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o policy.wasm .

author word-check '^github\.com/(proxy-wasm|tetratelabs)/' go build -o service .
code=0
SPG_PROC_LISTEN=127.0.0.1:1 ./service --probe 2>"$dir/reason" || code=$?
[ "$code" = 1 ] || fail "--probe ends with $code while nothing listens: $(cat "$dir/reason")"
echo "two policies outside the clone build and pass their tests against ${tag:-the SDK}"
