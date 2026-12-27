//go:build unix

package main

import (
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

// If nobody reads the report, the run ends with a line and not by the signal.
func TestPushBrokenPipe(t *testing.T) {
	p := newPusher(t)
	p.bundle(t, "bundle", "scope/preview-json", nil)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
	var stderr strings.Builder
	cmd := exec.Command(binary)
	cmd.Env = append(os.Environ(), "GWR_TEST_ARGS=push\nbundle\n--to\n"+pushTo)
	cmd.Stdout, cmd.Stderr = writer, &stderr
	err = cmd.Run()
	writer.Close()
	if cmd.ProcessState.ExitCode() != exitUsage || !strings.HasPrefix(stderr.String(), "gwr: write ") {
		t.Errorf("%v, stderr %q", err, stderr.String())
	}
}

// The receipt has the mode of every file that a user writes.
func TestPushReceiptMode(t *testing.T) {
	p := newPusher(t)
	p.bundle(t, "bundle", "core/prod", nil)
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	for mask, want := range map[int]fs.FileMode{0o022: 0o644, 0o077: 0o600} {
		syscall.Umask(mask)
		if exit, got := gwrPush(t, "bundle", "--to", pushTo); exit != exitOK {
			t.Fatal(exit, got)
		}
		if info, err := os.Lstat("push-receipt.json"); err != nil || info.Mode() != want {
			t.Errorf("umask %o: %v, %v", mask, info, err)
		}
	}
}
