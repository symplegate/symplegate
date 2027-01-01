package push

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"

	"github.com/symplegate/symplegate/internal/report"
)

// Receipt says which bundle an environment got (spec 005, Receipt and
// promotion).
type Receipt struct {
	Repository  string   `json:"repository"`
	Digest      string   `json:"digest"`
	Tags        []string `json:"tags"`
	Gateway     string   `json:"gateway"`
	Bundle      string   `json:"bundle,omitempty"`
	Environment string   `json:"environment"`
	Revision    string   `json:"revision"`
	PushedAt    string   `json:"pushedAt"`
}

const receiptFile = "push-receipt.json"

// ReceiptFile is the place of a receipt.
type ReceiptFile struct{ dir string }

// NewReceiptFile makes sure that a receipt can be written into a directory. It
// leaves nothing there.
func NewReceiptFile(dir string) (*ReceiptFile, error) {
	f := &ReceiptFile{dir}
	if info, err := os.Lstat(f.path()); err == nil && info.IsDir() {
		return nil, fmt.Errorf("cannot write %s: it is a directory", f)
	}
	name, err := f.beside(nil)
	if err == nil {
		err = os.Remove(name)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot write %s: %w", f, reason(err))
	}
	return f, nil
}

func (f *ReceiptFile) path() string { return filepath.Join(f.dir, receiptFile) }

// String returns the path as messages write it.
func (f *ReceiptFile) String() string { return filepath.ToSlash(f.path()) }

// Write replaces the receipt as a whole.
func (f *ReceiptFile) Write(r *Receipt) error {
	var b bytes.Buffer
	if err := report.EncodeJSON(&b, r); err != nil {
		return err
	}
	name, err := f.beside(b.Bytes())
	if err != nil {
		return reason(err)
	}
	if err := os.Rename(name, f.path()); err != nil {
		os.Remove(name)
		return reason(err)
	}
	return nil
}

// beside writes a new file next to the receipt and returns its name.
func (f *ReceiptFile) beside(data []byte) (string, error) {
	name := filepath.Join(f.dir, fmt.Sprintf(".%s.%d", receiptFile, rand.Uint64()))
	file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if err = errors.Join(err, file.Close()); err != nil {
		os.Remove(name)
	}
	return name, err
}

// reason leaves out the path of an error of the file system.
func reason(err error) error {
	var p *fs.PathError
	var l *os.LinkError
	switch {
	case errors.As(err, &p):
		return p.Err
	case errors.As(err, &l):
		return l.Err
	}
	return err
}
