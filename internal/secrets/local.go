package secrets

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"
)

// environment is the store for local runs.
type environment struct{}

func (environment) begin()          {}
func (environment) warning() *Error { return nil }

func (environment) get(_ context.Context, k key) (value, *Error) {
	text, ok := os.LookupEnv(Variable(k.path))
	if !ok {
		return value{missing: true}, nil
	}
	return object([]byte(text)), nil
}

// Variable returns the name of the environment variable for a path.
func Variable(path string) string {
	return "GWR_CREDENTIAL_" + strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case r >= 'A' && r <= 'Z' || r >= '0' && r <= '9':
			return r
		}
		return '_'
	}, path)
}

// directory is the store of files below a directory, such as a mounted Secret.
type directory string

func (directory) begin()          {}
func (directory) warning() *Error { return nil }

func (d directory) get(_ context.Context, k key) (value, *Error) {
	if err := readable(string(d)); err != nil {
		return value{}, failure("secretStore.pathPrefix is no directory that can be read: %v", err)
	}
	path := filepath.Join(string(d), k.path)
	info, err := os.Stat(path)
	if err != nil {
		return absent(err, k)
	}
	if !info.IsDir() {
		data, v, err := content(path, k)
		if data == nil {
			return v, err
		}
		return object(data), nil
	}
	for range 3 {
		now, err := state(path)
		if err != nil {
			return absent(err, k)
		}
		v, failed := fields(now, k)
		if after, err := state(path); err == nil && after == now {
			return v, failed
		}
	}
	return value{missing: true}, nil // the second look finds it
}

// state returns the directory that a directory stands for now. The kubelet
// replaces a mounted Secret by moving the link ..data, which lies in the
// directory or above it, and then removes the old state. So what lies in one
// state belongs together, and nothing of it was lost while the link stays.
func state(path string) (string, error) {
	if now, err := filepath.EvalSymlinks(filepath.Join(path, "..data")); err == nil {
		return now, nil
	}
	return filepath.EvalSymlinks(path)
}

// fields reads a directory with a file for each field.
func fields(path string, k key) (value, *Error) {
	fields := map[string]jsontext.Value{}
	for _, name := range [][2]string{{"sha256"}, {"sha256Previous"}, {"value"}, {"certificate", "tls.crt"}, {"privateKey", "tls.key"}} {
		for _, file := range name {
			if file == "" {
				continue
			}
			data, v, err := content(filepath.Join(path, file), k)
			if data == nil && (err != nil || !v.missing) {
				return v, err
			}
			if data == nil {
				continue
			}
			text := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
			if !utf8.ValidString(text) {
				return malformed("the file " + file + " is not in UTF-8"), nil
			}
			fields[name[0]], _ = json.Marshal(text) // valid UTF-8 has no error
			break
		}
	}
	if len(fields) == 0 {
		return value{missing: true}, nil
	}
	return value{fields: fields, known: true}, nil
}

func readable(dir string) error {
	f, err := openFile(dir)
	if err != nil {
		return cause(err)
	}
	defer f.Close()
	if _, err := f.Readdirnames(1); err != nil && err != io.EOF {
		return cause(err)
	}
	return nil
}

// content returns what is in a file, or without that the answer for the path.
func content(path string, k key) ([]byte, value, *Error) {
	fails := func(err error) ([]byte, value, *Error) {
		v, failed := absent(err, k)
		return nil, v, failed
	}
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return fails(err)
	case !info.Mode().IsRegular():
		return nil, malformed("it is no regular file"), nil
	}
	f, err := openFile(path)
	if err != nil {
		return fails(err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxValue+1))
	switch {
	case err != nil:
		return fails(err)
	case len(data) > maxValue:
		return nil, malformed(tooLong), nil
	}
	return data, value{}, nil
}

// openFile opens a file for reading. It does not wait for the other end of a pipe.
func openFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

// absent is the answer for a path that gives an error.
func absent(err error, k key) (value, *Error) {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ENAMETOOLONG) {
		return value{missing: true}, nil
	}
	return value{}, failure("%q cannot be read: %v", k.path, cause(err))
}

// cause leaves out the path of an error of the file system.
func cause(err error) error {
	if p := (*fs.PathError)(nil); errors.As(err, &p) {
		return p.Err
	}
	return err
}
