#!/bin/sh
# Checks, for linux, darwin and windows on amd64 and arm64, and for the
# binary that make build builds on this machine, that gwr validate can
# neither open a socket nor start a program (spec 001, criteria 9 and 19):
# - the packages behind gwr import no package that does either: net/http,
#   crypto/tls, os/exec, plugin, golang.org/x/sys or golang.org/x/net;
# - no package outside the standard library holds cgo, assembly, .syso or
#   SWIG files, code that could call the system unseen, or Go files that
#   only a build with cgo compiles, which the binaries built without cgo
#   leave out;
# - only internal/load, which reads stored names, cmd/gwr, which names the
#   signal of a pipe without a reader, and mousetrap, which comes with
#   cobra, import syscall or unsafe, and the one raw system call in the
#   non-test Go files below cmd and internal is getattrlist on macOS;
#   the generated types of Envoy and the Protobuf library may import unsafe,
#   which they need for their descriptors, but not syscall;
# - no binary links a function that starts a program or opens a socket.
# It also checks that internal/bundle, which the agent links as well, depends
# on nothing but the standard library, internal/canonical and the comparison
# of versions (spec 005, plan).
set -eu

forbidden='net/http|crypto/tls|os/exec|plugin|golang\.org/x/(sys|net)(/.*)?'
symbols='(os\.[Ss]tartProcess|syscall\.([Ff]orkExec|[Ee]xec|[Ss]tartProcess|[Cc]reateProcess|[Cc]reateProcessAsUser|[Ss]ocket|[Cc]onnect|[Cc]onnectEx)|syscall\.\(\*(Lazy)?Proc\)\.Call|net\.\(\*Dialer\)\.DialContext)(\.abi0)?'
generated='google\.golang\.org/protobuf|google\.golang\.org/genproto/googleapis/api|github\.com/envoyproxy/go-control-plane/envoy|github\.com/cncf/xds/go|cel\.dev/expr'
direct="github\.com/andreaseri/gatewright/internal/load (syscall|unsafe)|github\.com/andreaseri/gatewright/cmd/gwr syscall|github\.com/inconshreveable/mousetrap (syscall|unsafe)|($generated)(/.*)? unsafe"

fail=0
links() {
	bad="$(go tool nm "$2" | awk '{print $NF}' | grep -x -E "$symbols" || true)"
	if [ -n "$bad" ]; then echo "gwr for $1 can start a program or open a socket:"; echo "$bad"; fail=1; fi
}
mkdir -p bin/guard
for os in linux darwin windows; do
	for arch in amd64 arm64; do
		t="$os/$arch"
		bad="$(GOOS=$os GOARCH=$arch go list -deps ./cmd/gwr | grep -x -E "$forbidden" || true)"
		if [ -n "$bad" ]; then echo "gwr for $t depends on:"; echo "$bad"; fail=1; fi
		bad="$(GOOS=$os GOARCH=$arch CGO_ENABLED=1 go list -deps -f '{{if and (not .Standard) (or .CgoFiles .SFiles .SysoFiles .SwigFiles .SwigCXXFiles)}}{{.ImportPath}}{{end}}' ./cmd/gwr | grep -v '^$' || true)"
		if [ -n "$bad" ]; then echo "gwr for $t holds cgo or code that is not Go in:"; echo "$bad"; fail=1; fi
		files='{{if not .Standard}}{{.ImportPath}} {{join .GoFiles " "}}{{end}}'
		if [ "$(GOOS=$os GOARCH=$arch CGO_ENABLED=0 go list -deps -f "$files" ./cmd/gwr)" != "$(GOOS=$os GOARCH=$arch CGO_ENABLED=1 go list -deps -f "$files" ./cmd/gwr)" ]; then
			echo "gwr for $t holds Go files that only a build with cgo compiles"; fail=1
		fi
		bad="$(GOOS=$os GOARCH=$arch CGO_ENABLED=1 go list -deps -f '{{if not .Standard}}{{$p := .ImportPath}}{{range .Imports}}{{if or (eq . "syscall") (eq . "unsafe")}}{{$p}} {{.}}{{"\n"}}{{end}}{{end}}{{end}}' ./cmd/gwr | grep -v '^$' | grep -v -x -E "$direct" || true)"
		if [ -n "$bad" ]; then echo "gwr for $t calls the system directly in:"; echo "$bad"; fail=1; fi
		GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -o "bin/guard/gwr-$os-$arch" ./cmd/gwr
		links "$t" "bin/guard/gwr-$os-$arch"
	done
done
go build -o bin/guard/gwr-native ./cmd/gwr
links "this machine, as make build builds it" bin/guard/gwr-native
bad="$(grep -rn --include='*.go' -E 'Syscall' cmd internal | grep -v '_test\.go:' | grep -v 'syscall\.Syscall6(syscall\.SYS_GETATTRLIST, ' || true)"
if [ -n "$bad" ]; then echo "gwr makes a raw system call:"; echo "$bad"; fail=1; fi
bad="$(go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./internal/bundle | grep -v -x -E 'github\.com/andreaseri/gatewright/internal/(bundle|canonical)|golang\.org/x/mod/semver' || true)"
if [ -n "$bad" ]; then echo "internal/bundle depends on:"; echo "$bad"; fail=1; fi
exit "$fail"
