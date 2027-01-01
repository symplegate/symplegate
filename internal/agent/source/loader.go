package source

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/symplegate/symplegate/internal/agent/config"
	"github.com/symplegate/symplegate/internal/agent/files"
	"github.com/symplegate/symplegate/internal/agent/state"
	"github.com/symplegate/symplegate/internal/agent/status"
	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/bundle/ocilayout"
	"github.com/symplegate/symplegate/internal/bundle/sign"
	"github.com/symplegate/symplegate/internal/imageref"
	"github.com/symplegate/symplegate/internal/registry"
)

// Again says when it makes sense to try a refused bundle again.
type Again int

const (
	// Never: only another bundle helps.
	Never Again = iota
	// Later: something outside the pod is missing. Each try costs requests.
	Later
	// Soon: something in the pod is missing.
	Soon
)

// Refusal says why the tag or a bundle cannot be used.
type Refusal struct {
	*status.Problem
	Again Again
	// Until is when a host allows the next request, zero if none asked to wait.
	Until time.Time
}

func refusal(again Again, code status.Code, format string, args ...any) *Refusal {
	return &Refusal{Problem: &status.Problem{Code: code, Warning: code == status.Registry, Text: fmt.Sprintf(format, args...)}, Again: again}
}

// Bundle is a bundle that passed the checks and lies in the state.
type Bundle struct {
	// Digest is that of its OCI manifest.
	Digest   string
	Manifest *bundle.Manifest
	// Signature is the digest of the manifest of its valid signature, "" if
	// none was asked for or, under warn, none was found.
	Signature string
	// Modules are the digests of the modules by their path in the bundle.
	Modules map[string]string
	// Warnings are to be reported when the bundle is applied.
	Warnings []*status.Problem

	layer string
	parts []string
	blobs *state.Blobs
	c     *config.Config
}

// Parts returns the digests of everything that belongs to the bundle.
func (b *Bundle) Parts() []string { return b.parts }

// Files returns the contents of the bundle by their path, as they were checked.
func (b *Bundle) Files() (map[string][]byte, error) {
	f, err := b.blobs.Open(b.layer)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ocilayout.Unpack(f, b.c.Limits.BundleBytes, b.c.Limits.Files)
}

// Loader gets bundles. It is not for several goroutines at the same time.
type Loader struct {
	c *config.Config
	// version is the release of the agent, "" if it is none.
	version string
	blobs   *state.Blobs
	report  *status.Reporter
	class   sign.Class
	hosts   *hosts

	// login is the content of registry.authFile that the remotes know.
	login   []byte
	remotes map[string]remote
	// loading is the last bundle that was asked for, and signed are the digests
	// of the manifest and of the content of its valid signature, if one was
	// found.
	loading string
	signed  []string
	// skipped is the warning of a try under warn that a registry asked to wait
	// when it was asked for the signatures. The try after the wait does not ask
	// for them, so that a registry that refuses only this blocks nothing.
	skipped *status.Problem
}

// NewLoader returns a loader that keeps the parts of the bundles in blobs.
func NewLoader(c *config.Config, version string, blobs *state.Blobs, report *status.Reporter) *Loader {
	return &Loader{c: c, version: version, blobs: blobs, report: report, class: c.Trust.Bundles(), hosts: &hosts{map[string]time.Time{}, report}, remotes: map[string]remote{}}
}

// The limits of a poll and of the loading of a bundle. Without them a host that
// sends a byte now and then would hold up the agent for good.
const (
	pollLimit = 2 * time.Minute // a request has 1 minute, and its error names the host
	loadLimit = 10 * time.Minute
)

// Resolve returns the digest of the bundle that the tag names.
func (l *Loader) Resolve(ctx context.Context) (string, *Refusal) {
	ctx, cancel := context.WithTimeout(ctx, pollLimit)
	defer cancel()
	if dir := l.c.Bundle.Layout; dir != "" {
		s, r := l.layout()
		if r != nil {
			return "", r
		}
		digest, err := s.Layout.Resolve(l.c.Bundle.Tag)
		if err != nil {
			return "", refusal(Later, status.Registry, "bundle.layout, the tag %s: %v", l.c.Bundle.Tag, err)
		}
		return digest, nil
	}
	name := l.c.Bundle.Repository
	if !l.c.Allowed(name) {
		return "", refusal(Never, status.Source, "registry.allowedSources does not cover the repository of the bundle")
	}
	if r := l.readLogin(); r != nil {
		return "", r
	}
	s, r := l.remote(name)
	if r != nil {
		return "", r
	}
	digest, err := s.Resolve(ctx, l.c.Bundle.Tag)
	switch {
	case err == errMissing:
		return "", refusal(Later, status.Registry, "%s has no tag %s", name, l.c.Bundle.Tag)
	case err != nil:
		return "", unanswered(s, err, name+", the tag "+l.c.Bundle.Tag)
	}
	return digest, nil
}

func (l *Loader) layout() (layout, *Refusal) {
	at, err := ocilayout.Open(l.c.Bundle.Layout)
	if err != nil {
		return layout{}, refusal(Later, status.Registry, "bundle.layout: %v", err)
	}
	return layout{at}, nil
}

// readLogin forgets the connections to the registries if registry.authFile has
// changed, so that the next one logs in anew.
func (l *Loader) readLogin() *Refusal {
	if l.c.Registry.AuthFile == "" {
		return nil
	}
	data, err := registry.ReadFile(l.c.Registry.AuthFile)
	if err != nil {
		return refusal(Later, status.Registry, "registry.authFile cannot be read: %v", err)
	}
	if !bytes.Equal(data, l.login) {
		l.login = data
		clear(l.remotes)
	}
	return nil
}

// remote returns a repository of a registry.
func (l *Loader) remote(name string) (remote, *Refusal) {
	if r, ok := l.remotes[name]; ok {
		return r, nil
	}
	host, _, _ := strings.Cut(name, "/")
	cred := registry.NoCredentials("the configuration of the agent has no registry.authFile")
	if file := l.c.Registry.AuthFile; file != "" {
		var err error
		if cred, err = registry.ParseCredentials(l.login, file, host); err != nil {
			return remote{}, refusal(Later, status.Registry, "registry.authFile cannot be read: %v", err)
		}
	}
	r, err := registry.Open(name, cred, registry.Options{CAs: []byte(l.c.CABundle), Pull: true, Once: true})
	if err != nil {
		return remote{}, refusal(Later, status.Registry, "%s: %v", name, err)
	}
	l.remotes[name] = remote{r, l.hosts, strings.ToLower(host)}
	return l.remotes[name], nil
}

// cause leaves out the path of an error of the file system.
func cause(err error) error {
	if p := (*os.PathError)(nil); errors.As(err, &p) {
		return p.Err
	}
	return err
}

// unanswered is the refusal for a request without a usable answer. what says
// what was asked for.
func unanswered(s source, err error, what string) *Refusal {
	w := waiting{}
	errors.As(err, &w)
	r := refusal(Later, status.Registry, "%s: %s", what, s.reason(err))
	r.Until = w.until
	return r
}

// Load gets the bundle with a digest, checks it and keeps its parts. What an
// earlier try has got is not asked for again. Before it asks for another bundle
// than the last time, it removes every part that is not in applied.
func (l *Loader) Load(ctx context.Context, digest string, applied []string) (*Bundle, *Refusal) {
	ctx, cancel := context.WithTimeout(ctx, loadLimit)
	defer cancel()
	if l.loading != digest {
		if err := l.blobs.Keep(applied...); err != nil {
			return nil, stored(err)
		}
		l.loading, l.signed, l.skipped = digest, nil, nil
	}
	l.blobs.Recheck()
	var s source
	var r *Refusal
	if l.c.Bundle.Layout != "" {
		s, r = l.layout()
	} else if r = l.readLogin(); r == nil {
		s, r = l.remote(l.c.Bundle.Repository)
	}
	if r != nil {
		return nil, r
	}
	b, r := l.from(ctx, s, digest)
	if r == nil || r.Until.IsZero() {
		l.skipped = nil
	}
	return b, r
}

// Stored returns the bundle that the volume of the agent holds after a restart.
// It passes the same checks as one that has just come. signature is the digest
// of the manifest of its signature, "" if it had none.
func (l *Loader) Stored(ctx context.Context, digest, signature string) (*Bundle, *Refusal) {
	defer func() { l.signed = nil }()
	return l.from(ctx, kept{l.blobs, signature}, digest)
}

func (l *Loader) from(ctx context.Context, s source, digest string) (*Bundle, *Refusal) {
	b := &Bundle{Digest: digest, Modules: map[string]string{}, blobs: l.blobs, c: l.c}
	r := l.load(ctx, s, b)
	revision := ""
	if b.Manifest != nil && bundle.ValidRevision(b.Manifest.Revision) {
		revision = b.Manifest.Revision
	}
	problems := b.Warnings
	if r != nil {
		problems = append(problems, r.Problem)
	}
	for _, p := range problems {
		p.Digest, p.Revision = digest, revision
	}
	if r != nil {
		return nil, r
	}
	return b, nil
}

func (l *Loader) load(ctx context.Context, s source, b *Bundle) *Refusal {
	manifest, r := l.manifest(ctx, s, b.Digest, "the bundle", status.Content, status.Registry)
	if r != nil {
		return r
	}
	config, layer, err := ocilayout.Parts(manifest)
	if err != nil || !validDigest.MatchString(config.Digest) || !validDigest.MatchString(layer.Digest) {
		return refusal(Never, status.Format, "the tag names no bundle")
	}
	if r := l.signature(ctx, s, b); r != nil {
		return r
	}
	if r := l.part(ctx, s, b, config, bundle.MaxManifest, "bundle.json"); r != nil {
		return r
	}
	data, err := l.blobs.Read(config.Digest, bundle.MaxManifest)
	if err != nil {
		return stored(err)
	}
	if r := l.accepts(b, data); r != nil {
		return r
	}
	if r := l.part(ctx, s, b, layer, ocilayout.MaxLayer(l.c.Limits.BundleBytes, l.c.Limits.Files), "the layer"); r != nil {
		return r
	}
	b.layer = layer.Digest
	if r := l.contents(b); r != nil {
		return r
	}
	return l.modules(ctx, s, b)
}

var validDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// maxManifest is the most that is read of a manifest. ocilayout takes much less,
// but only the digest tells whether it is the manifest or the page of a proxy.
const maxManifest = 4 << 20

// manifest returns the manifest of an artifact and keeps it. damaged and missing
// are the codes if it is so.
func (l *Loader) manifest(ctx context.Context, s source, digest, what string, damaged, missing status.Code) ([]byte, *Refusal) {
	if _, ok := l.blobs.Size(digest); ok {
		data, err := l.blobs.Read(digest, maxManifest)
		if err != nil {
			return nil, stored(err)
		}
		return data, nil
	}
	data, err := s.Manifest(ctx, digest, maxManifest)
	if err == nil {
		err = l.blobs.Put(digest, files.Bytes(data))
	}
	return data, l.failed(s, err, "the manifest of "+what, damaged, missing)
}

// failed returns the refusal for a content that did not arrive, nil without an
// error.
func (l *Loader) failed(s source, err error, what string, damaged, missing status.Code) *Refusal {
	disk := (*files.Error)(nil)
	switch {
	case err == nil:
		return nil
	case errors.As(err, &disk):
		return stored(disk)
	case err == errMissing:
		return refusal(Later, missing, "%s is missing", what)
	case err == errDigest:
		return refusal(Later, damaged, "%s arrived with another digest", what)
	case err == errLong:
		return refusal(Later, damaged, "%s is too long", what)
	}
	return unanswered(s, err, what)
}

// stored is the refusal for a volume that does not take or give back a part.
func stored(err error) *Refusal {
	return refusal(Later, status.Storage, "%s does not keep the parts of the bundle: %v", state.Dir, cause(err))
}

// part gets a blob of the bundle, unless it is there.
func (l *Loader) part(ctx context.Context, s source, b *Bundle, p ocilayout.Part, limit int64, what string) *Refusal {
	if p.Size > limit {
		return refusal(Never, status.Content, "%s has %d bytes, and %d are allowed", what, p.Size, limit)
	}
	size, ok := l.blobs.Size(p.Digest)
	if !ok {
		err := l.blobs.Put(p.Digest, func(w io.Writer) error { return s.Download(ctx, p.Digest, limit, w) })
		if r := l.failed(s, err, what, status.Content, status.Registry); r != nil {
			return r
		}
		size, _ = l.blobs.Size(p.Digest)
	}
	if size != p.Size {
		return refusal(Never, status.Content, "%s has another size than the manifest says", what)
	}
	b.parts = append(b.parts, p.Digest)
	return nil
}

// signature looks for the signature that the environment demands, before
// anything else of the bundle is read.
func (l *Loader) signature(ctx context.Context, s source, b *Bundle) *Refusal {
	b.parts = append(b.parts, b.Digest)
	class := "bundle"
	if _, ok := s.(kept); ok {
		class = "state"
	}
	if l.skipped != nil {
		b.Warnings = append(b.Warnings, l.skipped)
		return nil
	}
	if l.signed == nil {
		notes := &notes{Source: s.Signatures()}
		p, err := l.class.Check(ctx, notes, "the bundle", b.Digest)
		switch {
		case err != nil:
			return unanswered(s, err, "the signatures of the bundle cannot be read")
		case p == nil && l.class.Mode == "off":
			return nil
		case p == nil:
			l.report.Signature(class, status.Valid)
			// The volume has a kept signature already, and may be full. It
			// stays a part of the bundle, so the next start finds it again.
			if class != "state" {
				for _, n := range []note{notes.manifest, notes.data} {
					if err := l.blobs.Put(n.digest, files.Bytes(n.content)); err != nil {
						return l.failed(s, err, "", "", "")
					}
				}
			}
			l.signed = []string{notes.manifest.digest, notes.data.digest}
		case p.Err != nil: // only under warn
			w := &status.Problem{Code: status.Signature, Warning: true, Text: p.Text + ": " + s.reason(p.Err)}
			if asked := (waiting{}); errors.As(p.Err, &asked) && asked.answer != nil {
				l.skipped = w
			}
			b.Warnings = append(b.Warnings, w)
			return nil
		default:
			result := status.Invalid
			if p.Checked == 0 {
				result = status.Missing
			}
			l.report.Signature(class, result)
			if p.Refused {
				return refusal(Later, status.Signature, "%s", p.Text)
			}
			// The next try looks again, until the bundle is applied.
			b.Warnings = append(b.Warnings, &status.Problem{Code: status.Signature, Warning: true, Text: p.Text})
			return nil
		}
	}
	b.Signature = l.signed[0]
	b.parts = append(b.parts, l.signed...)
	return nil
}

// notes takes down the last signature that somebody read: sign.Class.Check stops
// at the first valid one.
type notes struct {
	sign.Source
	manifest, data note
}

type note struct {
	digest  string
	content []byte
}

func (n *notes) Manifest(ctx context.Context, digest string, limit int64) ([]byte, error) {
	data, err := n.Source.Manifest(ctx, digest, limit)
	n.manifest = note{digest, data}
	return data, err
}

func (n *notes) Blob(ctx context.Context, digest string, limit int64) ([]byte, error) {
	data, err := n.Source.Blob(ctx, digest, limit)
	n.data = note{digest, data}
	return data, err
}

// accepts reads bundle.json and checks that the bundle is one for this agent.
func (l *Loader) accepts(b *Bundle, data []byte) *Refusal {
	m, unknown, err := bundle.Decode(data)
	if err != nil {
		return refusal(Never, status.Format, "bundle.json: %v", err)
	}
	b.Manifest = m
	c := l.c
	switch {
	case l.version != "" && !bundle.Understands(l.version, m.Agent.MinVersion):
		return refusal(Never, status.Version, "the bundle needs the agent %q or a newer one, and this is %s", bundle.Short(m.Agent.MinVersion), l.version)
	case m.Gateway != c.Gateway || m.Bundle != c.Bundle.Name || m.Environment != c.Environment:
		return refusal(Never, status.Target, "the bundle is for %s, and the agent is for %s",
			target(m.Gateway, m.Bundle, m.Environment), target(c.Gateway, c.Bundle.Name, c.Environment))
	case m.Partial:
		return refusal(Never, status.Partial, "the bundle holds only a part of the gateway")
	case semver.Compare(semver.MajorMinor("v"+m.Envoy.Version), semver.MajorMinor("v"+c.Envoy.Version)) > 0:
		return refusal(Never, status.EnvoyVersion, "the bundle was rendered for Envoy %q, and envoy.version is %s", bundle.Short(m.Envoy.Version), c.Envoy.Version)
	}
	if n := len(unknown); n > 0 {
		text := fmt.Sprintf("bundle.json has fields that this version of the agent does not know: %q", unknown[:min(n, 10)])
		if n > 10 {
			text += fmt.Sprintf(" and %d more", n-10)
		}
		b.Warnings = append(b.Warnings, &status.Problem{Code: status.UnknownField, Warning: true, Text: text})
	}
	return nil
}

func target(gateway, name, environment string) string {
	return fmt.Sprintf("gateway %q, bundle %q, environment %q", bundle.Short(gateway), bundle.Short(cmp.Or(name, "-")), bundle.Short(environment))
}

// contents checks the files of the bundle.
func (l *Loader) contents(b *Bundle) *Refusal {
	unpacked, err := b.Files()
	switch err {
	case nil:
	case ocilayout.ErrLimit:
		return refusal(Never, status.Content, "the layer holds more than %d bytes or %d files", l.c.Limits.BundleBytes, l.c.Limits.Files)
	case ocilayout.ErrArchive:
		return refusal(Never, status.Content, "%v", err)
	default:
		return stored(err)
	}
	// The layer has all files or the bundle is refused, but the lists alone can need
	// more memory than the agent has.
	listed := len(b.Manifest.Files)
	for _, slice := range b.Manifest.Schedule {
		listed += len(slice.Files)
	}
	if listed > l.c.Limits.Files {
		return refusal(Never, status.Content, "bundle.json lists more than %d files", l.c.Limits.Files)
	}
	first, found := bundle.First(b.Manifest, unpacked)
	if found == 0 {
		return nil
	}
	code, text := status.Content, first.Text
	if first.Kind == bundle.KindFormat {
		code = status.Format
	}
	if found > 1 {
		text += fmt.Sprintf("; and %d more", found-1)
	}
	r := refusal(Never, code, "%s", text)
	r.File = first.Path
	return r
}

// maxName is how long the name of a repository may be, because it stands in every
// request. A registry takes 255 characters.
const maxName = 1024

// modules gets the modules that the bundle names.
func (l *Loader) modules(ctx context.Context, s source, b *Bundle) *Refusal {
	for _, a := range b.Manifest.Artifacts {
		if !l.c.Allowed(a.Image) {
			return refusal(Never, status.Source, "registry.allowedSources does not cover %q", bundle.Short(a.Image))
		}
	}
	for _, a := range b.Manifest.Artifacts {
		from, what := s, fmt.Sprintf("the module %s from %q", bundle.Short(a.Name), bundle.Short(a.Image))
		if _, ok := s.(remote); ok {
			name := imageref.Repository(a.Image)
			if len(name) > maxName {
				return refusal(Never, status.Artifact, "%s: its name has more than %d bytes", what, maxName)
			}
			if !imageref.Valid(name) {
				return refusal(Never, status.Artifact, "%s: its name is no repository with its host", what)
			}
			r, refused := l.remote(name)
			if refused != nil {
				return refused
			}
			from = r
		}
		manifest, r := l.manifest(ctx, from, a.Digest, what, status.Artifact, status.Artifact)
		if r != nil {
			return r
		}
		digest, err := ocilayout.ModuleDigest(manifest)
		if err != nil || !validDigest.MatchString(digest) {
			return refusal(Never, status.Artifact, "%s is not one layer of the type application/wasm", what)
		}
		size, ok := l.blobs.Size(digest)
		if !ok {
			err := l.blobs.Put(digest, func(w io.Writer) error { return from.Download(ctx, digest, l.c.Limits.WasmBytes, w) })
			if err == errLong {
				size = l.c.Limits.WasmBytes + 1
			} else if r := l.failed(from, err, what, status.Artifact, status.Artifact); r != nil {
				return r
			}
		}
		if size > l.c.Limits.WasmBytes {
			return refusal(Never, status.Content, "%s has more than %d bytes", what, l.c.Limits.WasmBytes)
		}
		b.Modules[a.Path] = digest
		b.parts = append(b.parts, a.Digest, digest)
	}
	return nil
}

// Sockets is where the services of a pod have their sockets.
const Sockets = "/var/run/spg/proc"

// Services checks that every service that the bundle needs has its socket in a
// directory (spec 005, Applying a bundle, step 5).
func Services(dir string, m *bundle.Manifest) *Refusal {
	missing := map[string]bool{}
	for _, s := range m.Services {
		info, err := os.Stat(filepath.Join(dir, s.Name+".sock"))
		if err != nil || info.Mode()&os.ModeSocket == 0 {
			missing[bundle.Short(s.Name)] = true
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return refusal(Soon, status.ServiceMissing, "there is no socket in %s for: %s", Sockets, strings.Join(slices.Sorted(maps.Keys(missing)), ", "))
}
