package apply

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/andreaseri/gatewright/internal/agent/files"
	"github.com/andreaseri/gatewright/internal/bundle"
)

// other is what stands in the place of a hash for something that is not a file
// as the agent writes it.
const other = "-"

// scan returns the hash of every file in a volume by its path, or other if it is
// no regular file, has another mode or cannot be read. Directories count only if
// they are empty: their hash is "".
func scan(v files.Volume) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(v.Dir, func(path string, e fs.DirEntry, err error) error {
		name, _ := filepath.Rel(v.Dir, path)
		switch {
		case errors.Is(err, fs.ErrNotExist) && name == ".":
			return fs.SkipAll
		case err != nil && e != nil && e.IsDir():
			out[name] = other
			return fs.SkipDir
		case err != nil:
			return err
		case name == ".":
			return nil
		case e.IsDir():
			out[name] = ""
			delete(out, filepath.Dir(name))
			return nil
		}
		delete(out, filepath.Dir(name))
		out[name] = hash(path, v.Mode)
		return nil
	})
	return out, err
}

// hash returns the hash of a regular file with a mode, or other.
func hash(path string, mode fs.FileMode) string {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != mode {
		return other
	}
	f, err := os.Open(path)
	if err != nil {
		return other
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return other
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Bootstrap writes the file with which Envoy starts, unless it lies there as it
// should. It reports whether it had to.
func (e *Engine) Bootstrap(text string) (wrote bool, err error) {
	if hash(filepath.Join(e.generated.Dir, bootstrapFile), e.generated.Mode) == bundle.Digest([]byte(text)) {
		return false, nil
	}
	free(e.generated, bootstrapFile)
	return true, e.generated.Write(bootstrapFile, files.Bytes([]byte(text)))
}

// inGenerated scans the volume of Envoy, without what no change touches.
func (e *Engine) inGenerated() (map[string]string, error) {
	disk, err := scan(e.generated)
	for path, sum := range disk {
		// Envoy watches the directories, so an empty one stays.
		if path == bootstrapFile || path == files.Temporary || sum == "" {
			delete(disk, path)
		}
	}
	return disk, err
}

func (e *Engine) inData() (map[string]string, error) {
	disk, err := scan(e.data)
	delete(disk, files.Temporary)
	return disk, err
}

// read returns what is on the disk, nil if that is no file.
func read(v files.Volume, path string) []byte {
	name := filepath.Join(v.Dir, path)
	if info, err := os.Lstat(name); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	data, _ := os.ReadFile(name)
	return data
}

// parents removes the directories above a path that are empty.
func parents(v files.Volume, path string) {
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		if os.Remove(filepath.Join(v.Dir, dir)) != nil {
			return
		}
	}
}

// isXDS reports whether a path below Generated is that of a file for a
// subscription, and not of a module.
func isXDS(path string) bool { return !strings.HasPrefix(path, "wasm/") }

// free removes what stands in the way of a file: a directory in its place, or
// something else in the place of a directory above it. Only a change by hand
// leaves that.
func free(v files.Volume, path string) {
	name := v.Dir
	parts := strings.Split(path, "/")
	for i, part := range parts {
		name = filepath.Join(name, part)
		info, err := os.Lstat(name)
		if err != nil {
			return
		}
		if info.IsDir() == (i == len(parts)-1) {
			_ = os.RemoveAll(name)
		}
	}
}
