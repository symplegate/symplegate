//go:build unix

package state

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/andreaseri/gatewright/internal/agent/files"
)

func TestBlobs(t *testing.T) {
	dir := t.TempDir()
	b := NewBlobs(dir)
	put := func(content string) string {
		t.Helper()
		digest := "sha256:" + sum(content)
		if err := b.Put(digest, files.Bytes([]byte(content))); err != nil {
			t.Fatal(err)
		}
		return digest
	}
	one, two := put("one"), put("three")
	for digest, want := range map[string]string{one: "one", two: "three"} {
		if size, ok := b.Size(digest); !ok || size != int64(len(want)) {
			t.Errorf("%s: %d, %t", want, size, ok)
		}
		if data, err := b.Read(digest, 5); err != nil || string(data) != want {
			t.Errorf("%s: %q, %v", want, data, err)
		}
		f, err := b.Open(digest)
		if err != nil {
			t.Fatal(err)
		}
		if data, err := io.ReadAll(f); err != nil || string(data) != want {
			t.Errorf("%s: %q, %v", want, data, err)
		}
		f.Close()
	}
	if info, err := os.Stat(b.path(one)); err != nil || info.Mode() != 0o600 {
		t.Errorf("%v, %v", info.Mode(), err)
	}
	if _, err := b.Read(two, 4); err == nil {
		t.Error("read more than allowed")
	}

	// A part that does not arrive leaves nothing.
	stop := errors.New("stop")
	missing := "sha256:" + sum("missing")
	if err := b.Put(missing, func(io.Writer) error { return stop }); err != stop {
		t.Errorf("got %v", err)
	}
	if _, ok := b.Size(missing); ok {
		t.Error("a part that did not arrive is there")
	}

	// Another process compares what it finds, once.
	if err := os.WriteFile(b.path(two), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	b = NewBlobs(dir)
	if _, ok := b.Size(two); ok {
		t.Error("a damaged part counts")
	}
	if _, ok := b.Size(one); !ok {
		t.Error("a part from before is gone")
	}
	if two != put("three") {
		t.Fatal()
	}

	// Keep leaves nothing else, also not what a crash left behind.
	if err := os.WriteFile(filepath.Join(dir, ".tmp"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.Keep(one, missing); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.Size(two); ok {
		t.Error("a part that nobody needs is still there")
	}
	if _, ok := b.Size(one); !ok {
		t.Error("a part that somebody needs is gone")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("files %v", entries)
	}
	if err := NewBlobs(t.TempDir()).Keep(); err != nil {
		t.Errorf("an empty volume: %v", err)
	}
}

func sum(content string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(content))) }
