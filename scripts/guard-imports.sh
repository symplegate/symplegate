#!/bin/sh
# Checks, for every system gwr is built for, that gwr validate can neither
# open a socket nor start a program (spec 001, criteria 9 and 19). Imports
# alone miss a call through os or syscall, so the symbols each binary links
# are checked as well, the packages outside the standard library that may
# call the system directly are listed, and the one raw system call in the
# repository is getattrlist on macOS.
set -eu

forbidden='net/http|crypto/tls|os/exec|plugin|golang\.org/x/(sys|net)(/.*)?'
symbols='(os\.StartProcess|syscall\.(forkExec|Exec|StartProcess|CreateProcess|CreateProcessAsUser|[Ss]ocket|[Cc]onnect|ConnectEx)|syscall\.\(\*(Lazy)?Proc\)\.Call|net\.\(\*Dialer\)\.DialContext)(\.abi0)?'
# The packages outside the standard library that may import syscall or
# unsafe: internal/load reads stored names, mousetrap comes with cobra.
direct='github\.com/andreaseri/gatewright/internal/load (syscall|unsafe)|github\.com/inconshreveable/mousetrap (syscall|unsafe)'

fail=0
mkdir -p bin/guard
for os in linux darwin windows; do
	bad="$(GOOS=$os go list -deps ./... | grep -x -E "$forbidden" || true)"
	if [ -n "$bad" ]; then echo "gwr for $os depends on:"; echo "$bad"; fail=1; fi
	bad="$(GOOS=$os CGO_ENABLED=1 go list -deps -f '{{if and (not .Standard) .CgoFiles}}{{.ImportPath}}{{end}}' ./... | grep -v '^$' || true)"
	if [ -n "$bad" ]; then echo "gwr for $os uses cgo in:"; echo "$bad"; fail=1; fi
	bad="$(GOOS=$os go list -deps -f '{{if not .Standard}}{{$p := .ImportPath}}{{range .Imports}}{{if or (eq . "syscall") (eq . "unsafe")}}{{$p}} {{.}}{{"\n"}}{{end}}{{end}}{{end}}' ./... | grep -v '^$' | grep -v -x -E "$direct" || true)"
	if [ -n "$bad" ]; then echo "gwr for $os calls the system directly in:"; echo "$bad"; fail=1; fi
	GOOS=$os GOARCH=amd64 CGO_ENABLED=0 go build -o "bin/guard/gwr-$os" ./cmd/gwr
	bad="$(go tool nm "bin/guard/gwr-$os" | awk '{print $NF}' | grep -x -E "$symbols" || true)"
	if [ -n "$bad" ]; then echo "gwr for $os can start a program or open a socket:"; echo "$bad"; fail=1; fi
done
bad="$(grep -rn --include='*.go' -E 'Syscall' cmd internal | grep -v '_test\.go:' | grep -v 'syscall\.Syscall6(syscall\.SYS_GETATTRLIST, ' || true)"
if [ -n "$bad" ]; then echo "gwr makes a raw system call:"; echo "$bad"; fail=1; fi
exit "$fail"
