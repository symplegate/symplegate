#!/bin/sh
# Builds and tests the examples outside the clone against a version of the SDK, as an
# author does (spec 019, The consumer check):
#
#   consumer.sh [<tag>]
#
# Without a tag it takes the SDK of the working tree. scripts/author.sh says how.
set -eu

tag=${1:-}
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
fail() {
	echo "$policy: $*" >&2
	exit 1
}

clone=$PWD
. scripts/author.sh

# The policies that prove that the SDK is optional (spec 019, criterion 15).
alone='response-stamp request-tag'
count=0
cd "$dir/policies"
for mod in */go.mod; do
	policy=${mod%/go.mod} count=$((count + 1))
	cd "$dir/policies/$policy"
	line=$(grep '^go ' go.mod)
	sh build.sh
	sh test.sh
	grep -q -x "$line" go.mod || fail "the SDK has changed the line $line of go.mod"

	if [ -e Dockerfile ]; then
		other='^github\.com/(proxy-wasm|tetratelabs)/'
		go build -o "$dir/service" . # for this machine; build.sh builds for Linux
		code=0
		SPG_PROC_LISTEN=127.0.0.1:1 "$dir/service" --probe 2>"$dir/reason" || code=$?
		[ "$code" = 1 ] || fail "--probe ends with $code while nothing listens: $(cat "$dir/reason")"
	else
		other='^google\.golang\.org/grpc '
	fi
	! grep -E "$other" go.sum || fail "go.sum names a module that this policy does not need"
	# Without the checksum database, the hashes that lie in this repository count.
	cat "$clone/sdk/go.sum" "$clone/examples/policies/$policy/go.sum" >"$dir/hashes"
	! grep -v "^$own/sdk " go.sum | grep -v -x -F -f "$dir/hashes" || fail "neither sdk/go.sum nor its own go.sum holds these hashes"

	go mod graph >"$dir/graph"
	! grep -E "(^| )$own(/wasm)?(@| |\$)" "$dir/graph" || fail "it requires another module of Symplegate"
	case " $alone " in
	*" $policy "*) ! grep -F "$own" "$dir/graph" || fail "it requires the SDK, which it has to do without" ;;
	*) grep -q -F " $own/sdk@$version" "$dir/graph" || fail "it does not require the SDK $version" ;;
	esac
done
[ "$count" = 5 ] || { echo "$count examples, not 5" >&2; exit 1; }
echo "five policies outside the clone build and pass their tests, three of them with ${tag:-the SDK}"
