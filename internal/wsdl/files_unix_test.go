//go:build unix

package wsdl

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestLinkAndPipe checks a symbolic link and a named pipe reached through
// xs:include in the file system of spg validate (acceptance criterion 23,
// design 3.1 step 1). Each is refused at its include before it is opened:
// opening the pipe would wait for a writer.
func TestLinkAndPipe(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.xsd")
	if err := os.WriteFile(outside, []byte(xsdFile("urn:t", "")), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, location string
		make           func(dir string) error
		what           string
	}{
		{"a link inside", "link.xsd", func(dir string) error { return os.Symlink("a.xsd", filepath.Join(dir, "link.xsd")) }, "a symbolic link"},
		{"a link outside", "out.xsd", func(dir string) error { return os.Symlink(outside, filepath.Join(dir, "out.xsd")) }, "a symbolic link"},
		{"a linked directory", "linked/a.xsd", func(dir string) error { return os.Symlink("xsd", filepath.Join(dir, "linked")) }, "a symbolic link"},
		{"a named pipe", "pipe.xsd", func(dir string) error { return syscall.Mkfifo(filepath.Join(dir, "pipe.xsd"), 0o600) }, "a named pipe"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"svc.wsdl": including(tt.location), "a.xsd": xsdFile("urn:t", ""), "xsd/a.xsd": xsdFile("urn:t", "")}
			dir := t.TempDir()
			for name, data := range files {
				p := filepath.Join(dir, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := tt.make(dir); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			type loaded struct {
				d   *Document
				err error
			}
			done := make(chan loaded, 1)
			go func() {
				d, err := Load(root.FS(), "svc.wsdl")
				done <- loaded{d, err}
			}()
			select {
			case l := <-done:
				match(t, files, findingsFrom(t, l.d, l.err), []at{{invalid, "svc.wsdl", "<xs:include", 0,
					fmt.Sprintf("the xs:include location %q names %s, which is not a regular file", tt.location, tt.what)}})
			case <-time.After(5 * time.Second):
				t.Fatal("the load waits for the pipe")
			}
		})
	}
}
