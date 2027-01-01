//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestLinkAndPipe checks a symbolic link and a named pipe that an xs:include
// reaches in the directory of the files, through the file system that the
// library gives the loader (criterion 23). Each fails the load at its
// include with a line document_failed, and the request gets
// policy_unavailable; the load does not wait for a writer of the pipe.
func TestLinkAndPipe(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.xsd")
	if err := os.WriteFile(outside, []byte(pingSchema), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, location string
		make           func(dir string) error
		want           string
	}{
		{"a link inside", "types.xsd", func(dir string) error { return os.Symlink("real.xsd", filepath.Join(dir, "types.xsd")) }, `"types.xsd" names a symbolic link`},
		{"a link outside", "types.xsd", func(dir string) error { return os.Symlink(outside, filepath.Join(dir, "types.xsd")) }, `"types.xsd" names a symbolic link`},
		{"a linked directory", "xsd/real.xsd", func(dir string) error { return os.Symlink(".", filepath.Join(dir, "xsd")) }, `"xsd/real.xsd" names a symbolic link`},
		{"a named pipe", "types.xsd", func(dir string) error { return syscall.Mkfifo(filepath.Join(dir, "types.xsd"), 0o600) }, `"types.xsd" names a named pipe`},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := t.TempDir()
			for name, data := range map[string]string{"svc.wsdl": including(c.location), "real.xsd": pingSchema} {
				if err := writeFile(files, name, []byte(data)); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.make(filepath.Join(files, "billing", digest)); err != nil {
				t.Fatal(err)
			}
			failedLoad(t, files, c.want)
		})
	}
}
