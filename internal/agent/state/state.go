package state

import (
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/symplegate/symplegate/internal/agent/files"
	"github.com/symplegate/symplegate/internal/agent/status"
)

// format is that of state.json. An agent reads no other one.
const format = 1

// State is what the agent knows after a restart.
type State struct {
	Format int `json:"format"`
	// Digest is that of the applied bundle, "" if there is none, and Signature
	// that of the manifest of its valid signature.
	Digest    string `json:"digest,omitempty"`
	Signature string `json:"signature,omitempty"`
	// Slice is the applied one, and At when the agent began to apply it.
	Slice int       `json:"slice"`
	At    time.Time `json:"at,omitzero"`
	// Files are the files for Envoy by their path below its volume.
	Files map[string]File `json:"files,omitempty"`
	// Refused are the files that Envoy did not take, for the applied bundle and
	// for the one that the tag names.
	Refused []Refused `json:"refused,omitempty"`
}

// File is a file that the agent wrote, with the version_info in it.
type File struct {
	SHA256  string `json:"sha256"`
	Version string `json:"version"`
}

// Refused is a set of files that Envoy did not take.
type Refused struct {
	Digest string `json:"digest"`
	// Code says why: AGENT_STORAGE if the volume of Envoy was full.
	Code status.Code `json:"code"`
	// File is the one that failed, "" if it was none.
	File string `json:"file,omitempty"`
	// Files is a hash over the files with their values.
	Files string `json:"files"`
}

// The names in the volume. A state is in the second one while the agent brings
// it to Envoy.
const (
	stateFile = "state.json"
	nextFile  = "next.json"
)

// Store keeps the state in the volume of the agent.
type Store struct{ volume files.Volume }

// NewStore returns the state in a volume.
func NewStore(dir string) *Store {
	return &Store{files.Volume{Dir: dir, Mode: 0o600, DirMode: 0o700}}
}

var digest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ErrDamaged is a state that nobody can use.
var ErrDamaged = errors.New("state.json is damaged")

// Read returns the state, an empty one if there is none. begun says that the
// agent ended before it had finished a change, and stays true until Forget. Read
// removes the temporary file that this agent left behind.
func (s *Store) Read() (out State, begun bool, err error) {
	_ = s.volume.Clean()
	if _, err := os.Stat(filepath.Join(s.volume.Dir, nextFile)); err == nil {
		begun = true
	}
	data, err := os.ReadFile(filepath.Join(s.volume.Dir, stateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return State{}, begun, nil
	}
	if err != nil {
		return State{}, begun, ErrDamaged
	}
	if json.Unmarshal(data, &out) != nil || out.Format != format ||
		out.Digest != "" && !digest.MatchString(out.Digest) || out.Signature != "" && !digest.MatchString(out.Signature) {
		return State{}, begun, ErrDamaged
	}
	return out, begun, nil
}

// Write replaces the state.
func (s *Store) Write(st State) error { return s.write(stateFile, st) }

func (s *Store) write(name string, st State) error {
	st.Format = format
	data, err := json.Marshal(st, json.Deterministic(true))
	if err != nil {
		return err
	}
	return s.volume.Write(name, files.Bytes(data))
}

// Begin writes the state that Commit makes the valid one. A full volume thus
// shows before the first file for Envoy changes.
func (s *Store) Begin(st State) error { return s.write(nextFile, st) }

// Commit makes the state of Begin the valid one. That needs no space.
func (s *Store) Commit() error {
	return os.Rename(filepath.Join(s.volume.Dir, nextFile), filepath.Join(s.volume.Dir, stateFile))
}

// Forget removes the state of Begin.
func (s *Store) Forget() { _ = os.Remove(filepath.Join(s.volume.Dir, nextFile)) }
