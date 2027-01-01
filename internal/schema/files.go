package schema

import (
	"errors"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/symplegate/symplegate/internal/source"
)

// Files returns the locations in the instance v of the strings that are
// paths (spec 001, Files): where a subschema marked x-type: file applies to
// them as draft 2020-12 applies subschemas. That is through properties,
// patternProperties, additionalProperties, prefixItems, items, $ref,
// $dynamicRef and allOf, the dependentSchemas of a present key, then or
// else as the if decides, and the branches of anyOf and oneOf that the
// value matches. A branch matches if the value has no error against it once
// the errors at or below a credential are dropped and, unless required,
// those of required and dependentRequired, as a config is judged. Only a
// string is a path; nothing at or below a credential is one. An error
// means a subschema cannot be compiled after all.
func (cs *ConfigSchema) Files(v any, required bool) ([][]string, error) {
	return cs.FilesAt([]string{}, v, required)
}

// FilesAt returns the paths in v as Files does, with v a value of the
// subschema at at, such as its default.
func (cs *ConfigSchema) FilesAt(at []string, v any, required bool) ([][]string, error) {
	x := cs.marks()
	w := fileWalk{cs: cs, x: x, creds: x.find(at, v, "credential"), required: required, seen: map[string]bool{}}
	w.walk(at, v, nil)
	if w.err != nil {
		return nil, w.err
	}
	slices.SortFunc(w.out, slices.Compare)
	return slices.CompactFunc(w.out, slices.Equal), nil
}

type fileWalk struct {
	cs       *ConfigSchema
	x        *markIndex
	creds    [][]string
	required bool
	seen     map[string]bool
	out      [][]string
	err      error
}

func (w *fileWalk) walk(at []string, v any, loc []string) {
	if w.err != nil || atOrBelow(loc, w.creds) {
		return
	}
	s, ok := valueAt(w.cs.raw, at).(map[string]any)
	if !ok {
		return
	}
	key := locKey(at) + "\x00" + locKey(loc)
	if w.seen[key] {
		return
	}
	w.seen[key] = true
	switch s["x-type"] {
	case "file":
		if _, ok := v.(string); ok {
			w.out = append(w.out, slices.Clone(loc))
		}
		return
	case "credential":
		return
	}
	for _, k := range refKeywords {
		if text, ok := s[k].(string); ok {
			for _, target := range w.x.targets(text) {
				w.walk(target, v, loc)
			}
		}
	}
	if l, ok := s["allOf"].([]any); ok {
		for i := range l {
			w.walk(child(child(at, "allOf"), strconv.Itoa(i)), v, loc)
		}
	}
	for _, k := range []string{"anyOf", "oneOf"} {
		l, ok := s[k].([]any)
		if !ok {
			continue
		}
		for i := range l {
			branch := child(child(at, k), strconv.Itoa(i))
			if w.matches(branch, v, loc) {
				w.walk(branch, v, loc)
			}
		}
	}
	if _, ok := s["if"]; ok {
		next := "else"
		if w.valid(child(at, "if"), v) {
			next = "then"
		}
		if _, ok := s[next]; ok {
			w.walk(child(at, next), v, loc)
		}
	}
	if deps, ok := s["dependentSchemas"].(map[string]any); ok {
		if inst, ok := v.(map[string]any); ok {
			for _, d := range slices.Sorted(maps.Keys(deps)) {
				if _, present := inst[d]; present {
					w.walk(child(child(at, "dependentSchemas"), d), v, loc)
				}
			}
		}
	}
	switch inst := v.(type) {
	case map[string]any:
		if _, bad := inst[source.BadKey]; bad && len(inst) == 1 {
			return // a value that JSON cannot represent
		}
		props, _ := s["properties"].(map[string]any)
		pattern, _ := s["patternProperties"].(map[string]any)
		for _, k := range slices.Sorted(maps.Keys(inst)) {
			matched := false
			if _, ok := props[k]; ok {
				w.walk(child(child(at, "properties"), k), inst[k], child(loc, k))
				matched = true
			}
			for _, p := range slices.Sorted(maps.Keys(pattern)) {
				if w.match(p, k) {
					w.walk(child(child(at, "patternProperties"), p), inst[k], child(loc, k))
					matched = true
				}
			}
			if !matched {
				w.walk(child(at, "additionalProperties"), inst[k], child(loc, k))
			}
		}
	case []any:
		prefix, _ := s["prefixItems"].([]any)
		for i, item := range inst {
			if i < len(prefix) {
				w.walk(child(child(at, "prefixItems"), strconv.Itoa(i)), item, child(loc, strconv.Itoa(i)))
			} else {
				w.walk(child(at, "items"), item, child(loc, strconv.Itoa(i)))
			}
		}
	}
}

// match reports whether a key matches a pattern of patternProperties; the
// configSchema compiled, so the pattern is valid RE2.
func (w *fileWalk) match(pattern, key string) bool {
	re := w.x.pattern(pattern)
	return re != nil && re.MatchString(key)
}

// matches reports whether v, the instance at loc, matches the branch at
// at: no error is left once the errors at or below a credential and, unless
// required, those of required and dependentRequired are dropped.
func (w *fileWalk) matches(at []string, v any, loc []string) bool {
	var creds [][]string
	for _, c := range w.creds {
		if hasPrefix(c, loc) {
			creds = append(creds, c[len(loc):])
		}
	}
	ve, ok := w.validate(at, v)
	return ok && prune(ve, creds, ConfigCheck{Required: w.required}) == nil
}

// valid reports whether v is valid against the subschema at at, as an if
// decides: with every error, required too.
func (w *fileWalk) valid(at []string, v any) bool {
	ve, ok := w.validate(at, v)
	return ok && ve == nil
}

// validate validates v against the subschema at at and returns its error
// tree, nil if v is valid; false if the subschema cannot be compiled or
// validation fails for another reason, which ends the walk with an error.
func (w *fileWalk) validate(at []string, v any) (*jsonschema.ValidationError, bool) {
	s, err := w.cs.sub(at)
	if err != nil {
		w.err = err
		return nil, false
	}
	var ve *jsonschema.ValidationError
	if err := s.Validate(v); err != nil && !errors.As(err, &ve) {
		w.err = err
		return nil, false
	}
	return ve, true
}

// sub returns the compiled subschema at at, each compiled once.
func (cs *ConfigSchema) sub(at []string) (*jsonschema.Schema, error) {
	if len(at) == 0 {
		return cs.s, nil
	}
	k := locKey(at)
	if s, ok := cs.subs[k]; ok {
		return s, nil
	}
	var ptr strings.Builder
	for _, token := range at {
		ptr.WriteString("/")
		ptr.WriteString(url.PathEscape(strings.ReplaceAll(strings.ReplaceAll(token, "~", "~0"), "/", "~1")))
	}
	s, err := cs.comp.Compile(configURL + "#" + ptr.String())
	if err != nil {
		return nil, err
	}
	if cs.subs == nil {
		cs.subs = map[string]*jsonschema.Schema{}
	}
	cs.subs[k] = s
	return s, nil
}

// DefaultFiles returns the locations, in the configSchema, of the paths in
// the default of each subschema, found as FilesAt finds them in a value of
// that subschema (spec 001, Files). The default of a subschema that marks a
// credential, or a part of one, holds no path (see CredentialValues).
func (cs *ConfigSchema) DefaultFiles() ([][]string, error) {
	secrets := cs.marks().secrets()
	var out [][]string
	var err error
	walkSchema(cs.raw, []string{}, "", func(v any, loc []string, _ string) {
		s, ok := v.(map[string]any)
		d, has := s["default"]
		at := child(loc, "default")
		if !ok || !has || secrets.covers(at) || err != nil {
			return
		}
		var paths [][]string
		if paths, err = cs.FilesAt(loc, d, false); err == nil {
			for _, p := range paths {
				if p = slices.Concat(at, p); !secrets.covers(p) {
					out = append(out, p)
				}
			}
		}
	})
	return out, err
}

// DefaultFileMarks returns the locations in a configSchema as written,
// valid or not, of the values in the default of each subschema, also in a
// value of the wrong form or of a key that is not allowed, that a file mark
// may name, without those at or below a credential. The mark may stand in
// any subschema that can apply to the same value, as for the credential
// values, because the merged config decides which one does (spec 002, Files).
func DefaultFileMarks(schema any) [][]string {
	x := indexMarks(schema)
	secrets, files := x.secrets(), x.search("file")
	var out [][]string
	var walk func(v any, loc []string)
	walk = func(v any, loc []string) {
		if (files.tooMany || files.marked[locKey(loc)]) && !secrets.covers(loc) {
			out = append(out, loc)
		}
		switch v := v.(type) {
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(v)) {
				walk(v[k], child(loc, k))
			}
		case []any:
			for i, item := range v {
				walk(item, child(loc, strconv.Itoa(i)))
			}
		}
	}
	for _, n := range x.nodes(true, "file") {
		if d, ok := n.m["default"]; ok {
			walk(d, child(n.loc, "default"))
		}
	}
	return out
}
