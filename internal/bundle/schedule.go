package bundle

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Instant writes the instant of a boundary.
func Instant(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// midnight reads an instant and reports whether it is a midnight UTC in the
// form that Instant writes.
func midnight(s string) (time.Time, bool) {
	if len(s) != len("2006-01-02T00:00:00Z") {
		return time.Time{}, false // an error of Parse for each of many entries needs memory
	}
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil && Instant(t) == s && t.Truncate(24*time.Hour).Equal(t)
}

// Prefix returns the directory of the files of a slice, "" for slice 0.
func Prefix(slice int) string {
	if slice == 0 {
		return ""
	}
	return "schedule/" + strconv.Itoa(slice) + "/"
}

// Diff returns the paths whose content is new or another one in next, and
// those that only previous has, both sorted and never nil.
func Diff(previous, next map[string][]byte) (changed, removed []string) {
	changed, removed = []string{}, []string{}
	for _, name := range slices.Sorted(maps.Keys(next)) {
		if old, ok := previous[name]; !ok || !bytes.Equal(old, next[name]) {
			changed = append(changed, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(previous)) {
		if _, ok := next[name]; !ok {
			removed = append(removed, name)
		}
	}
	return changed, removed
}

// Slices returns the instants at which the slices begin, by their number. Slice 0
// has none, so its instant is zero.
func (m *Manifest) Slices() []time.Time {
	out := []time.Time{{}}
	for _, e := range m.Schedule {
		from, _ := midnight(e.At)
		out = append(out, from)
	}
	return out
}

// Effective returns the slice that holds at an instant, and for every file
// below envoy/ in it the path in the bundle that has its content.
func (m *Manifest) Effective(at time.Time) (slice int, files map[string]string, err error) {
	files = map[string]string{}
	for _, f := range m.Files {
		if f.Type != TypeData {
			files[f.Path] = f.Path
		}
	}
	for _, e := range m.Schedule {
		from, ok := midnight(e.At)
		if !ok {
			return 0, nil, fmt.Errorf("schedule: slice %d has no valid instant", e.Slice)
		}
		if from.After(at) {
			break
		}
		for _, target := range e.Remove {
			delete(files, target)
		}
		for _, f := range e.Files {
			files[strings.TrimPrefix(f.Path, Prefix(e.Slice))] = f.Path
		}
		slice = e.Slice
	}
	return slice, files, nil
}
