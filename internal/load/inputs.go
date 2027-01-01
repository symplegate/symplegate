// Package load reads the inputs of a configuration (spec 001, Inputs): the
// files and directories that --platform and --source name.
package load

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/model"
)

// Input is one --platform or --source option: a file, or a directory with
// everything below it.
type Input struct {
	// Value is the value of the option as written on the command line.
	Value string
	// Path is the path the option names, relative to the working directory
	// or absolute.
	Path string
	// Platform is true for --platform: the input may define resources of
	// every kind. A source may define only groups, overrides and contracts.
	Platform bool
	// Group binds a source to a group: it may define only that group and
	// the groups below it. Empty means unbound.
	Group string
}

// Option is the option as written on the command line.
func (in Input) Option() string {
	if in.Platform {
		return "--platform " + in.Value
	}
	return "--source " + in.Value
}

// ParsePlatform reads the value of --platform.
func ParsePlatform(value string) (Input, error) {
	if value == "" {
		return Input{}, errors.New(`invalid value "" for --platform: want a path`)
	}
	return Input{Value: value, Path: value, Platform: true}, nil
}

// ParseSource reads the value of --source: [<group-path>=]<path>. A value
// with "=" is always bound, so a path that holds "=" needs a binding.
func ParseSource(value string) (Input, error) {
	in := Input{Value: value, Path: value}
	if group, path, bound := strings.Cut(value, "="); bound {
		g, ok := model.ParseGroupPath(group)
		if !ok {
			return Input{}, fmt.Errorf("invalid value %q for --source: %q is not a group path", value, group)
		}
		in.Group, in.Path = g, path
	}
	if in.Path == "" {
		return Input{}, fmt.Errorf("invalid value %q for --source: want a path", value)
	}
	return in, nil
}

// Check reports the problems of the inputs that are exit code 2: no
// platform input, then for each input in the order given, the --platform
// inputs first, one that cannot be read or that names the same file or
// directory as an earlier one, also through a symbolic link or a different
// letter case (spec 001, Exit codes).
func Check(inputs []Input) error {
	if !slices.ContainsFunc(inputs, func(in Input) bool { return in.Platform }) {
		return errors.New("--platform is required")
	}
	infos := make([]os.FileInfo, len(inputs))
	for i, in := range inputs {
		info, err := readable(in.Path)
		if err != nil {
			return fmt.Errorf("cannot read %s: %w", in.Option(), reason(err))
		}
		for j := range i {
			if os.SameFile(infos[j], info) {
				return fmt.Errorf("%s and %s name the same path", inputs[j].Option(), in.Option())
			}
		}
		infos[i] = info
	}
	return nil
}

// CheckBase checks the --base directory, which must be a directory that can
// be read (spec 001, Command). It is not opened if it is no directory, so a
// FIFO cannot block the run.
func CheckBase(path string) error {
	info, err := os.Stat(path)
	if err == nil && !info.IsDir() {
		return fmt.Errorf("--base %s is not a directory", path)
	}
	if err == nil {
		_, err = readable(path)
	}
	if err != nil {
		return fmt.Errorf("cannot read --base %s: %w", path, reason(err))
	}
	return nil
}

// readable opens a file, or lists a directory, and returns its information.
func readable(path string) (os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		if _, err := f.ReadDir(1); err != nil && !errors.Is(err, io.EOF) { // io.EOF: empty
			return nil, err
		}
	}
	return info, nil
}

// reason is the reason the operating system gives, without the path that
// the message names already.
func reason(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
