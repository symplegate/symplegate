package bundle

import (
	"fmt"
	"maps"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/symplegate/symplegate/internal/canonical"
)

// TypeData is the type of a file that a policy reads, not Envoy.
const TypeData = "data"

// The kinds of problems of a bundle, each a code of spg bundle (spec 005,
// Findings).
const (
	KindPath     = "path"
	KindName     = "name"
	KindUnlisted = "unlisted file"
	KindDigest   = "digest"
	KindSchedule = "schedule"
	KindFormat   = "format"
)

// Problem is something that is wrong with a bundle: with the file at Path, or
// with the manifest if that is empty.
type Problem struct{ Kind, Path, Text string }

var (
	resourceFile = regexp.MustCompile(`^envoy/(?:(lds|cds)|(rds|ecds|sds)/[a-z0-9-]+)\.yaml$`)
	scheduled    = regexp.MustCompile(`^schedule/[1-9][0-9]*/(envoy/.*)$`)
	dataFile     = regexp.MustCompile(`^(files/(?:[a-z0-9-]+/)+@[0-9a-f]{12})/(.+)$`)

	validName = regexp.MustCompile(`^[a-z0-9-]+$`)
	// resourceName is the form of the names in spec 001.
	resourceName = regexp.MustCompile(`^[a-z0-9](?:[-a-z0-9]{0,61}[a-z0-9])?$`)
	immutable    = regexp.MustCompile(`-[0-9a-f]{12}$`)

	validDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

	validRevision = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
)

// LikeTag reports whether a name ends like every immutable tag. No environment
// has such a name: its tag could be the immutable tag of another one.
func LikeTag(name string) bool { return immutable.MatchString(name) }

// always are the files that every slice has: the bootstrap of Envoy names them.
var always = []string{"envoy/cds.yaml", "envoy/lds.yaml"}

// TypeOf returns the type of a file by its path in the bundle, "" for a path
// that no bundle has.
func TypeOf(path string) string {
	t, _ := typeOf(path)
	return t
}

// typeOf also returns the kind of problem that a path without a type has.
func typeOf(path string) (t, kind string) {
	if !local(path) {
		return "", KindPath
	}
	if m := scheduled.FindStringSubmatch(path); m != nil {
		path = m[1]
	}
	if m := resourceFile.FindStringSubmatch(path); m != nil {
		return m[1] + m[2], ""
	}
	if dataFile.MatchString(path) {
		return TypeData, ""
	}
	switch {
	case strings.HasPrefix(path, "envoy/"):
		return "", KindName
	case strings.HasPrefix(path, "schedule/"):
		return "", KindSchedule // its target lies outside envoy/
	}
	return "", KindPath
}

// local reports whether a path stays below its directory on every system, has
// only one form and can stand in the manifest.
func local(path string) bool {
	if !utf8.ValidString(path) || strings.Contains(path, `\`) || strings.ContainsFunc(path, unicode.IsControl) {
		return false
	}
	for segment := range strings.SplitSeq(path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// maxCredentialPath is the most characters that the path of a credential has.
const maxCredentialPath = 1024

// ValidCredentialPath reports whether a text has the form of a path in a secret
// store (spec 001, Environment): it stays below the prefix of the store, and no
// store refuses its characters.
func ValidCredentialPath(path string) bool {
	return len(path) <= maxCredentialPath && local(path) && !strings.ContainsFunc(path, func(r rune) bool { return r > unicode.MaxASCII })
}

// ValidRevision reports whether a text is the hash of a commit as Git writes
// it, whole or shortened to 12 characters or more.
func ValidRevision(s string) bool { return validRevision.MatchString(s) }

// Check returns what is wrong with a bundle, in a fixed order. files are the
// contents of the directory by their path, without the manifest; that of a
// file that the manifest does not list is not looked at. An agent
// first makes sure that it is as new as the manifest asks: what a newer spg
// writes can look wrong to it.
func Check(m *Manifest, files map[string][]byte) []Problem {
	c := &checker{m: m, files: files, most: math.MaxInt}
	c.check()
	return c.problems
}

// First returns the first problem that Check finds, and how many there are. It
// keeps no other: whoever pushes a bundle chooses how many it has.
func First(m *Manifest, files map[string][]byte) (Problem, int) {
	c := &checker{m: m, files: files, most: 1}
	if c.check(); c.found == 0 {
		return Problem{}, 0
	}
	return c.problems[0], c.found
}

func (c *checker) check() {
	c.listed = map[string]bool{}
	m, files := c.m, c.files
	c.fields()
	c.list("files", KindPath, m.Files, func(f File) bool { return !strings.HasPrefix(f.Path, "schedule/") })
	c.data()
	c.schedule()
	paths := slices.Sorted(maps.Keys(files))
	for _, path := range paths {
		if !c.listed[path] {
			c.at(KindUnlisted, path, "%q is not listed", path)
		}
		if i, _ := slices.BinarySearch(paths, path+"/"); i < len(paths) && strings.HasPrefix(paths[i], path+"/") {
			c.at(KindPath, path, "%q is a file and a directory", path)
		}
	}
	c.parts()
	// What a file holds counts only if it is the file of the manifest.
	if c.found == 0 {
		c.credentials()
	}
}

// CheckFields returns what is wrong with what stands once in a manifest, for
// spg push, which does not look at the files. The agent does not check the
// form of the revision, so Check does not either.
func CheckFields(m *Manifest) []Problem {
	c := &checker{m: m, most: math.MaxInt}
	c.fields()
	c.tags()
	return c.problems
}

// CheckNames returns what is wrong with the fields that say where a bundle
// belongs and which tags it has. spg push --existing checks no others, because
// an older or a newer spg may have written them by other rules.
func CheckNames(m *Manifest) []Problem {
	c := &checker{m: m, most: math.MaxInt}
	c.names()
	c.tags()
	return c.problems
}

// Short returns a text of a manifest for a message: only its start if it is long.
// Whoever pushes a bundle chooses its texts, and a quoted one can need four times
// its length.
func Short(text string) string {
	const most = 200
	if len(text) <= most {
		return text
	}
	return strings.ToValidUTF8(text[:most], "") + "..."
}

// some are texts for a message, which names the first ten.
type some struct {
	first []string
	n     int
}

func (s *some) add(text string) {
	if s.n++; s.n <= 10 {
		s.first = append(s.first, Short(text))
	}
}

func (s *some) String() string {
	if more := s.n - len(s.first); more > 0 {
		return fmt.Sprintf("%q and %d more", s.first, more)
	}
	return fmt.Sprintf("%q", s.first)
}

type checker struct {
	m      *Manifest
	files  map[string][]byte
	listed map[string]bool
	// problems are the first of those that were found, most at the most.
	problems    []Problem
	found, most int
}

// add reports a problem of the manifest.
func (c *checker) add(kind, format string, args ...any) { c.at(kind, "", format, args...) }

// at reports a problem of a file.
func (c *checker) at(kind, path, format string, args ...any) {
	if c.found >= c.most {
		c.found++ // the text costs more than the number
		return
	}
	for i := range args {
		if text, ok := args[i].(string); ok {
			args[i] = Short(text)
		}
	}
	c.keep(Problem{kind, path, fmt.Sprintf(format, args...)})
}

func (c *checker) keep(p Problem) {
	if c.found++; c.found <= c.most {
		c.problems = append(c.problems, p)
	}
}

// fields checks what stands once in the manifest.
func (c *checker) fields() {
	m := c.m
	_, instant := midnight(m.ReferenceTime)
	c.names()
	c.field("generator.name", m.Generator.Name != "")
	c.field("generator.version", m.Generator.Version == "" || validVersion(m.Generator.Version))
	c.field("agent.minVersion", validVersion(m.Agent.MinVersion))
	c.field("envoy.version", validVersion(m.Envoy.Version))
	c.field("status.mode", m.Status == nil || m.Status.Mode == "enforce" || m.Status.Mode == "warn")
	c.field("status.signers", m.Status == nil || validSigners(m.Status.Signers))
	c.field("referenceTime", instant)
}

func (c *checker) names() {
	m := c.m
	c.field("formatVersion", m.FormatVersion == FormatVersion)
	c.field("gateway", resourceName.MatchString(m.Gateway))
	c.field("bundle", m.Bundle == "" || resourceName.MatchString(m.Bundle))
	c.field("environment", resourceName.MatchString(m.Environment))
}

func (c *checker) field(name string, good bool) {
	if !good {
		c.add(KindFormat, "%s is missing or invalid", name)
	}
}

func (c *checker) tags() {
	if c.m.Revision != "" && !ValidRevision(c.m.Revision) {
		c.add(KindFormat, "revision is invalid")
	}
	if LikeTag(c.m.Environment) {
		c.add(KindFormat, `environment ends like an immutable tag, with "-" and 12 characters 0-9 and a-f`)
	}
}

// validSigners reports whether every signer has a name of its own and a key.
func validSigners(signers []Signer) bool {
	names := map[string]bool{}
	for _, s := range signers {
		if s.Name == "" || s.PublicKey == "" || names[s.Name] {
			return false
		}
		names[s.Name] = true
	}
	return true
}

// list checks files that the manifest lists. here reports whether a file
// belongs into this list; one that does not is of the given kind.
func (c *checker) list(where any, kind string, files []File, here func(File) bool) {
	for i, f := range files {
		c.listed[f.Path] = true
		if i > 0 && files[i-1].Path >= f.Path {
			c.add(KindFormat, "%s: %q is not in order", where, f.Path)
		}
		data, exists := c.files[f.Path]
		switch t, bad := typeOf(f.Path); {
		case t == "":
			c.add(bad, "%s: %q is no path of a bundle", where, f.Path)
		case !here(f):
			c.add(kind, "%s: %q does not belong there", where, f.Path)
		case t != f.Type:
			c.add(KindFormat, "%s: %q has another type than %q", where, f.Path, t)
		case !exists:
			c.add(KindDigest, "%s: %q does not exist", where, f.Path)
		case Digest(data) != f.SHA256:
			c.at(KindDigest, f.Path, "%s: %q has another content", where, f.Path)
		}
	}
}

// data checks the names of the directories with data: the agent never writes
// a path again that it already has.
func (c *checker) data() {
	dirs := map[string]map[string]string{}
	for _, f := range c.m.Files {
		m := dataFile.FindStringSubmatch(f.Path)
		if m == nil {
			continue
		}
		if dirs[m[1]] == nil {
			dirs[m[1]] = map[string]string{}
		}
		dirs[m[1]][m[2]] = f.SHA256
	}
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		if !strings.HasSuffix(dir, "/"+DataDir(dirs[dir])) {
			c.add(KindDigest, "files: %q has files of another digest", dir)
		}
	}
}

// slice is the number of a slice for a message. Its text is made only for a
// problem that is kept.
type slice int

func (s slice) String() string { return "schedule: slice " + strconv.Itoa(int(s)) }

// schedule checks that every entry follows from the slice before it.
func (c *checker) schedule() {
	have := map[string]bool{} // the files below envoy/ of the slice before
	for _, f := range c.m.Files {
		have[f.Path] = f.Type != TypeData
	}
	for _, path := range always {
		if !have[path] {
			c.add(KindFormat, "files: %q is missing", path)
		}
	}
	last, _ := midnight(c.m.ReferenceTime)
	for i, e := range c.m.Schedule {
		where := slice(e.Slice)
		at, ok := midnight(e.At)
		if !ok {
			c.add(KindFormat, "%s: at is missing or invalid", where)
		}
		if e.Slice != i+1 || ok && !at.After(last) {
			c.add(KindSchedule, "%s is not in order", where)
		}
		if ok {
			last = at
		}
		var written map[string]bool
		if len(e.Files) > 0 {
			prefix := Prefix(e.Slice)
			c.list(where, KindSchedule, e.Files, func(f File) bool { return strings.HasPrefix(f.Path, prefix+"envoy/") })
			written = map[string]bool{}
			for _, f := range e.Files {
				written[strings.TrimPrefix(f.Path, prefix)] = true
			}
		}
		for j, target := range e.Remove {
			switch {
			case j > 0 && e.Remove[j-1] >= target:
				c.add(KindFormat, "%s: remove: %q is not in order", where, target)
			case !have[target]:
				c.add(KindSchedule, "%s removes %q, which the slice before does not have", where, target)
			case written[target]:
				c.add(KindSchedule, "%s writes and removes %q", where, target)
			case slices.Contains(always, target):
				c.add(KindSchedule, "%s removes %q, which every slice has", where, target)
			}
			delete(have, target)
		}
		maps.Copy(have, written)
	}
}

// parts checks what the agent fetches and expects in the pod.
func (c *checker) parts() {
	for i, a := range c.m.Artifacts {
		if i > 0 && c.m.Artifacts[i-1].Path >= a.Path {
			c.add(KindFormat, "artifacts: %q is not in order", a.Path)
		}
		if a.Type != TypeWasm || !validName.MatchString(a.Name) || a.Image == "" || !validDigest.MatchString(a.Digest) || a.Path != ModulePath(a.Name, a.Digest) {
			c.add(KindFormat, "artifacts: %q has an invalid value", a.Path)
		}
	}
	for i, s := range c.m.Services {
		if i > 0 && c.m.Services[i-1].Name >= s.Name {
			c.add(KindFormat, "services: %q is not in order", s.Name)
		}
		if !validName.MatchString(s.Name) || s.Image == "" || !validDigest.MatchString(s.Digest) {
			c.add(KindFormat, "services: %q has an invalid value", s.Name)
		}
	}
	for i, s := range c.m.Credentials {
		if i > 0 && c.m.Credentials[i-1].ID >= s.ID {
			c.add(KindFormat, "credentials: %q is not in order", s.ID)
		}
		if !placeholderID.MatchString(s.ID) || !ValidCredentialPath(s.Path) || s.Version != nil && *s.Version < 1 || !knownFormat(s.Format) {
			c.add(KindFormat, "credentials: %q has an invalid value", s.ID)
		}
	}
}

// credentials checks that the manifest lists every placeholder with exactly
// the files that hold it, and what else the files of Envoy may not hold.
func (c *checker) credentials() {
	places, problems := find(c.files)
	for _, p := range problems {
		c.keep(p)
	}
	known := map[string]bool{}
	for _, s := range c.m.Credentials {
		known[s.ID] = true
		if len(s.Files) == 0 || !slices.Equal(s.Files, places[s.ID]) {
			c.add(KindFormat, "credentials: %q does not list the files that hold it", s.ID)
		}
	}
	// One problem for each file.
	missing := map[string]*some{}
	for _, id := range slices.Sorted(maps.Keys(places)) {
		if !known[id] {
			path := places[id][0]
			if missing[path] == nil {
				missing[path] = &some{}
			}
			missing[path].add(id)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(missing)) {
		c.add(KindFormat, "credentials: %s is missing, which %q holds", missing[path], path)
	}
}

// Places returns the paths of the files that hold each placeholder, by its id.
func Places(files map[string][]byte) map[string][]string {
	places, _ := find(files)
	return places
}

// find reads the files of Envoy. It leaves out the data: nobody replaces
// anything there.
func find(files map[string][]byte) (places map[string][]string, problems []Problem) {
	places = map[string][]string{}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		t := TypeOf(path)
		if t == "" || t == TypeData {
			continue
		}
		ids, more := scan(path, t, files[path])
		problems = append(problems, more...)
		for id := range ids {
			places[id] = append(places[id], path)
		}
	}
	return places, problems
}

// scan reads a file of Envoy, of type t, and returns the ids of its placeholders.
func scan(file, t string, data []byte) (ids map[string]bool, problems []Problem) {
	ids = map[string]bool{}
	add := func(kind, format string, args ...any) {
		problems = append(problems, Problem{kind, file, fmt.Sprintf("%q", Short(file)) + fmt.Sprintf(format, args...)})
	}
	var reserved, version bool
	var names, wrong some
	own := strings.TrimSuffix(path.Base(file), ".yaml")
	others := false // of the resources have another name
	err := canonical.Strings(data, func(at []string, text string, key bool) {
		// Envoy reads both names.
		version = version || key && len(at) == 0 && (text == "version_info" || text == "versionInfo")
		in, ok := Placeholders(text)
		reserved = reserved || !ok || key && Reserved(text)
		for _, id := range in {
			ids[id] = true
		}
		if key || len(at) == 0 {
			return
		}
		resource := slices.Equal(at, []string{"resources", "-", "name"})
		if resource {
			names.add(text)
			others = others || text != own
		}
		if (resource || at[len(at)-1] == "stat_prefix" || slices.Equal(at, []string{"resources", "-", "virtual_hosts", "-", "name"})) && !validName.MatchString(text) {
			wrong.add(text)
		}
	})
	if err != nil {
		add(KindFormat, ": %v", err)
	}
	if version {
		add(KindName, " has version_info, which only the agent sets")
	}
	if wrong.n > 0 {
		add(KindName, " has names with other characters than a-z, 0-9 and -: %s", &wrong)
	}
	if err == nil && t != "lds" && t != "cds" && (others || names.n != 1) {
		add(KindName, " holds the resources %s, not only %q", &names, Short(own))
	}
	if reserved {
		add(KindFormat, " has a placeholder that is no whole value")
	}
	return ids, problems
}

// knownFormat reports whether an agent can know a value format at all.
func knownFormat(format string) bool {
	return format != "" && slices.ContainsFunc(features, func(f Feature) bool { return f.format == format })
}
