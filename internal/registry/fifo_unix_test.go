//go:build unix

package registry_test

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/registry"
)

// Reading a pipe would wait for somebody who writes.
func TestCredentialsPipe(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.json")
	if err := syscall.Mkfifo(file, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := registry.ReadCredentials(file, "registry.test")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || err.Error() != "not a regular file" {
			t.Errorf("got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("it waits")
	}
}
