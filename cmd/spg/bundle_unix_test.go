//go:build unix

package main

import (
	"syscall"
	"testing"
)

// A pipe is reported and not opened, which would block.
func TestBundlePipe(t *testing.T) {
	billingBundle(t)
	if err := syscall.Mkfifo("d/envoy/f", 0o644); err != nil {
		t.Fatal(err)
	}
	want := "d/envoy/f:1:1: error BUNDLE_PATH \"envoy/f\" is no regular file\n1 error, 0 warnings in 13 files\n"
	if exit, got := spgBundle(t, "d", "--revision", testRevision, "-o", "out"); exit != exitFindings || got != want {
		t.Errorf("exit code %d, got\n%s\nwant\n%s", exit, got, want)
	}
}
