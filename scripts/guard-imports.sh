#!/bin/sh
# Checks, for linux, darwin and windows on amd64 and arm64, that no command of
# spg starts a program and that only push opens a socket (spec 001, criteria 9
# and 19; spec 005, criterion 9 and plan, Network). It builds spg twice: as it
# is, and with a cmd/spg/push.go that does nothing. What only this file reaches
# belongs to push; every other command consists of the second build. It looks at
# the packages of spg and at the registry client, and with rules of its own at
# the agent. spg links the loaders of the validators of spec 010, internal/wsdl
# and internal/oasload, on the copy of kin-openapi in third_party/kin-openapi,
# which has no HTTP reader. Of the validators' own binaries only the last rule
# reads something.
# - No package depends on one that starts a program, os/exec, plugin,
#   golang.org/x/sys and golang.org/x/net, and spg without push also not on one
#   that opens a socket, net/http and crypto/tls;
# - no package outside the standard library holds cgo, assembly, .syso or
#   SWIG files, code that could call the system unseen, or Go files that
#   only a build with cgo compiles, which the binaries built without cgo
#   leave out;
# - only internal/load, which reads stored names, cmd/spg, which names the
#   signal of a pipe without a reader, and mousetrap, which comes with
#   cobra, import syscall or unsafe; the registry client names the errors of
#   a connection from syscall; the generated types of Envoy and the Protobuf
#   library may import unsafe, which they need for their descriptors, but not
#   syscall; internal/value of the XSD library may import unsafe for
#   unsafe.Sizeof alone, under that name and without go:linkname;
# - the one raw system call in the non-test Go files below cmd, internal and sdk
#   is getattrlist on macOS;
# - no non-test Go file below cmd, internal and sdk imports os/exec or names
#   another function that starts a program;
# - no binary links a function that starts a program, and the one without push
#   none that opens a socket, also not as go install builds them on this
#   machine;
# - internal/bundle, which the agent links as well, depends on nothing but the
#   standard library, internal/canonical and the comparison of versions (spec
#   005, plan);
# - internal/bundle/sign depends on nothing but the standard library (spec 007,
#   plan);
# - only internal/registry and its registry for tests import net/http or
#   oras-go, and spg does not depend on the latter (spec 005, plan);
# - the agent starts no program, needs no cgo in its image, and depends on nothing that reads
#   resources or renders: it holds the tokens and the secrets of a pod (spec 004,
#   plan). Its metrics library needs assembly and golang.org/x/sys;
# - go.mod, go.sum and the binaries of the root module name no module of the
#   proxy-wasm SDK, which the SDK of Symplegate brings for Wasm policies, and no
#   file of the SDK imports a package of another module of this repository (spec
#   019, The SDK).
set -eu

packages='./cmd/spg ./internal/registry/...'
own='github\.com/symplegate/symplegate'
programs='os/exec|plugin|golang\.org/x/(sys|net)(/.*)?'
network='net/http|crypto/tls'
starts='os\.[Ss]tartProcess|syscall\.([Ff]orkExec|[Ee]xec|[Ss]tartProcess|[Cc]reateProcess|[Cc]reateProcessAsUser)|syscall\.\(\*(Lazy)?Proc\)\.Call'
opens='syscall\.([Ss]ocket|[Cc]onnect|[Cc]onnectEx)|net\.\(\*Dialer\)\.DialContext'
generated='google\.golang\.org/protobuf|google\.golang\.org/genproto/googleapis/api|github\.com/envoyproxy/go-control-plane/envoy|github\.com/cncf/xds/go|cel\.dev/expr'
direct="$own/internal/load (syscall|unsafe)|$own/cmd/spg syscall|github\.com/inconshreveable/mousetrap (syscall|unsafe)|($generated)(/.*)? unsafe"
direct="$direct|($own/internal/registry(/registrytest)?|oras\.land/oras-go/v2/registry/remote/retry) syscall"
direct="$direct|github\.com/jacoelho/xsd/internal/value unsafe"

fail=0
report() {
	if [ -n "$2" ]; then echo "$1"; echo "$2"; fail=1; fi
}
# links <binary> <functions>
links() { go tool nm "$1" | awk '{print $NF}' | grep -x -E "($2)(\.abi0)?" || true; }
# sizeofonly <files> prints each line of the files, as gofmt prints them,
# that names unsafe other than in unsafe.Sizeof( or in an import under that
# name, and each go:linkname, which reaches any function through the import
# of unsafe. gofmt writes each import on one line and its path without
# escapes, so neither a line break nor an escape hides one. A file that
# gofmt cannot read is reported too.
sizeofonly() {
	for f in "$@"; do
		src=$(gofmt "$f") || { echo "$f: gofmt cannot read it"; continue; }
		printf '%s\n' "$src" | awk -v f="$f" '{ s = $0; gsub(/unsafe\.Sizeof\(/, "", s) }
			s ~ /^[ \t]*(import[ \t]+)?"unsafe"[ \t]*$/ { next }
			s ~ /(^|[^A-Za-z0-9_])unsafe([^A-Za-z0-9_]|$)/ || /go:linkname/ { print f ":" FNR ":" $0 }'
	done
}

mkdir -p bin/guard
cat >bin/guard/push.go.txt <<'EOF'
package main

import "github.com/spf13/cobra"

func newPushCommand() *cobra.Command { return &cobra.Command{Use: "push"} }
EOF
echo '{"Replace": {"cmd/spg/push.go": "bin/guard/push.go.txt"}}' >bin/guard/overlay.json
without='-overlay=bin/guard/overlay.json'
# binaries <system> builds spg with and without push, for GOOS and GOARCH, and
# looks at both.
binaries() {
	go build -o bin/guard/spg ./cmd/spg
	go build "$without" -o bin/guard/spg-without-push ./cmd/spg
	unset GOOS GOARCH CGO_ENABLED
	report "spg for $1 can start a program:" "$(links bin/guard/spg "$starts")"
	report "spg without push for $1 can start a program or open a socket:" "$(links bin/guard/spg-without-push "$starts|$opens")"
}
for os in linux darwin windows; do
	for arch in amd64 arm64; do
		export GOOS=$os GOARCH=$arch
		t="$os/$arch"
		report "for $t a package depends on:" "$(go list -deps $packages | grep -x -E "$programs" || true)"
		report "spg without push for $t depends on:" "$(go list -deps "$without" ./cmd/spg | grep -x -E "$network" || true)"
		report "for $t there is cgo or code that is not Go in:" "$(CGO_ENABLED=1 go list -deps -f '{{if and (not .Standard) (or .CgoFiles .SFiles .SysoFiles .SwigFiles .SwigCXXFiles)}}{{.ImportPath}}{{end}}' $packages | grep -v '^$' || true)"
		files='{{if not .Standard}}{{.ImportPath}} {{join .GoFiles " "}}{{end}}'
		if [ "$(CGO_ENABLED=0 go list -deps -f "$files" $packages)" != "$(CGO_ENABLED=1 go list -deps -f "$files" $packages)" ]; then
			report "there are Go files that only a build with cgo compiles, for:" "$t"
		fi
		imports='{{if not .Standard}}{{$p := .ImportPath}}{{range .Imports}}{{$p}} {{.}}{{"\n"}}{{end}}{{end}}'
		report "for $t the system is called directly in:" "$(CGO_ENABLED=1 go list -deps -f "$imports" $packages | grep -E ' (syscall|unsafe)$' | grep -v -x -E "$direct" || true)"
		report "only internal/registry may import net/http or oras-go, but for $t so does:" "$(go list -deps -f "$imports" $packages | grep -E "^$own/.* (net/http(/.*)?|oras\.land/.*)$" | grep -v -E "^$own/internal/registry(/registrytest)? " || true)"
		export CGO_ENABLED=0
		binaries "$t"
	done
done
binaries "this machine, as go install builds it,"
report "spg makes a raw system call:" "$(grep -rn --include='*.go' -E 'Syscall' cmd internal sdk | grep -v '_test\.go:' | grep -v 'syscall\.Syscall6(syscall\.SYS_GETATTRLIST, ' || true)"
report "a program is started in:" "$(grep -rn --include='*.go' -E 'StartProcess|ForkExec|syscall\.Exec|"os/exec"' cmd internal sdk | grep -v '_test\.go:' || true)"
# The non-test files of the package, also those that the build constraints of
# this machine leave out.
xsdvalue=$(go list -f '{{range .GoFiles}}{{$.Dir}}/{{.}}{{"\n"}}{{end}}{{range .IgnoredGoFiles}}{{$.Dir}}/{{.}}{{"\n"}}{{end}}' github.com/jacoelho/xsd/internal/value | grep -v '_test\.go$')
report "the XSD library uses unsafe for more than unsafe.Sizeof:" "$(sizeofonly $xsdvalue)"
report "internal/bundle depends on:" "$(go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./internal/bundle | grep -v -x -E "$own/internal/(bundle|canonical)|golang\.org/x/mod/semver" || true)"
report "internal/bundle/sign depends on:" "$(go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./internal/bundle/sign | grep -v -x "$own/internal/bundle/sign" || true)"
agent="$own/(cmd/spg-agent|internal/(agent|secrets|registry|bundle|canonical|imageref|probe|trust|version)(/.*)?)"
for t in linux/amd64 linux/arm64 darwin/arm64; do
	export GOOS=${t%/*} GOARCH=${t#*/} CGO_ENABLED=0
	report "for $t the agent depends on a package that starts programs:" "$(go list -deps ./cmd/spg-agent ./internal/agent/... | grep -x -E 'os/exec|plugin' || true)"
	report "for $t the agent depends on:" "$(go list -deps ./cmd/spg-agent ./internal/agent/... | grep -E "^$own/|/go-control-plane|google\.golang\.org/grpc" | grep -v -x -E "$agent" || true)"
	go build -o bin/guard/spg-agent ./cmd/spg-agent
	unset GOOS GOARCH CGO_ENABLED
	report "the agent for $t can start a program:" "$(links bin/guard/spg-agent "$starts")"
done
report "for Linux only a build with cgo compiles, for the agent, files of:" "$(GOOS=linux CGO_ENABLED=1 go list -deps -f '{{if and (not .Standard) .CgoFiles}}{{.ImportPath}}{{end}}' ./cmd/spg-agent | grep -v '^$' || true)"
report "the agent depends on a package for tests:" "$(go list -deps ./cmd/spg-agent | grep -E "^$own/.*test$" || true)"
report "spg depends on a package for tests:" "$(go list -deps ./cmd/spg | grep -E "^$own/internal/(registry/registrytest|bundle/sign/signtest)$" || true)"
# go mod graph is no measure: it lists the requirements of every module.
proxywasm='github\.com/(proxy-wasm|tetratelabs)/'
report "the root module names the proxy-wasm SDK in:" "$(grep -n -E "$proxywasm" go.mod go.sum || true)"
mkdir -p bin/guard/all
go build -o bin/guard/all/ ./cmd/...
report "a binary of the root module links the proxy-wasm SDK:" "$(go version -m bin/guard/all/* | grep -E "^bin/|$proxywasm" | grep -B 1 -E "$proxywasm" || true)"
report "the SDK imports a package of another module of this repository in:" "$(grep -rn --include='*.go' "\"$own[/\"]" sdk | grep -v "\"$own/sdk[/\"]" || true)"
exit "$fail"
