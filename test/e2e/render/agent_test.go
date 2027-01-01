package render_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/andreaseri/gatewright/internal/agent/apply"
	"github.com/andreaseri/gatewright/internal/agent/config"
	"github.com/andreaseri/gatewright/internal/agent/credentials"
	admin "github.com/andreaseri/gatewright/internal/agent/envoy"
	"github.com/andreaseri/gatewright/internal/agent/source"
	"github.com/andreaseri/gatewright/internal/agent/state"
	"github.com/andreaseri/gatewright/internal/agent/status"
	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/bundle/ocilayout"
	"github.com/andreaseri/gatewright/internal/imageref"
	"github.com/andreaseri/gatewright/internal/secrets"
)

// agent is the code of gwr-agent that brings a bundle to Envoy (spec 004), with
// the test in the place of its loop.
type agent struct {
	engine *apply.Engine
	blobs  *state.Blobs
	log    bytes.Buffer
	// bundle is the last one that the test has rendered, and applied is what
	// Envoy runs.
	bundle  *source.Bundle
	applied *apply.Target
}

// newAgent stands for a start of the agent: it forgets everything.
func (g *gateway) newAgent() {
	g.agent = &agent{blobs: state.NewBlobs(g.dir + state.Dir)}
	g.agent.engine = apply.New(g.root, admin.New(g.sockets+"/admin.sock"), g.agent.blobs, g.reporter(), 20*time.Second)
}

func (g *gateway) reporter() *status.Reporter {
	return status.NewReporter(&g.agent.log, time.Now, status.NewMetrics("", "", ""))
}

// load puts a bundle with contents for this machine into a layout, and lets the
// agent read it from there.
func (g *gateway) load(m *bundle.Manifest, contents map[string][]byte) {
	g.t.Helper()
	layout := g.t.TempDir()
	write := func(path string, data []byte) error {
		path = filepath.Join(layout, filepath.FromSlash(path))
		return errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, data, 0o644))
	}
	var errs []error
	sources := []string{"none.test"}
	for i, a := range m.Artifacts {
		module, ok := modules[a.Name]
		if !ok {
			g.t.Fatalf("no module for %s", a.Name)
		}
		manifest := fmt.Appendf(nil, `{"schemaVersion":2,"layers":[{"mediaType":"application/wasm","digest":"sha256:%s","size":%d}]}`, bundle.Digest(module), len(module))
		digest := "sha256:" + bundle.Digest(manifest)
		errs = append(errs, write("blobs/sha256/"+bundle.Digest(module), module), write("blobs/sha256/"+bundle.Digest(manifest), manifest))
		m.Artifacts[i].Digest, m.Artifacts[i].Path = digest, bundle.ModulePath(a.Name, digest)
		for path, data := range contents {
			contents[path] = bytes.ReplaceAll(data, []byte(a.Path), []byte(m.Artifacts[i].Path))
		}
		sources = append(sources, imageref.Repository(a.Image))
	}
	list := func(files []bundle.File) {
		for i, f := range files {
			files[i].SHA256 = bundle.Digest(contents[f.Path])
		}
	}
	list(m.Files)
	for _, e := range m.Schedule {
		list(e.Files)
	}
	packed, err := ocilayout.Pack(m, contents)
	if err != nil {
		g.t.Fatal(err)
	}
	if err := errors.Join(append(errs, packed.Write(m.Environment, write))...); err != nil {
		g.t.Fatal(err)
	}
	text, err := json.Marshal(map[string]any{
		"gateway": m.Gateway, "environment": m.Environment, "envoy": map[string]any{"version": m.Envoy.Version},
		"bundle": map[string]any{"layout": layout}, "registry": map[string]any{"allowedSources": sources}, "secretStore": map[string]any{"type": "env"},
	})
	if err != nil {
		g.t.Fatal(err)
	}
	c, err := config.Read(string(text))
	if err != nil {
		g.t.Fatal(err)
	}
	loader := source.NewLoader(c, "", g.agent.blobs, g.reporter())
	digest, refusal := loader.Resolve(g.t.Context())
	if refusal != nil {
		g.t.Fatal(refusal)
	}
	var parts []string
	if g.agent.applied != nil {
		parts = g.agent.applied.Bundle.Parts()
	}
	if g.agent.bundle, refusal = loader.Load(g.t.Context(), digest, parts); refusal != nil {
		g.t.Fatalf("%v in %s", refusal, refusal.File)
	}
}

// target returns the files of the last bundle that are in force on a date, with
// the credentials of the test.
func (g *gateway) target(date string) *apply.Target {
	g.t.Helper()
	at, err := time.Parse(time.DateOnly, date)
	if err != nil {
		g.t.Fatal(err)
	}
	m := g.agent.bundle.Manifest
	store := g.t.TempDir()
	unusable := 0
	for _, c := range m.Credentials {
		fields := map[string]string{}
		if pair, ok := g.pairs[c.Path]; ok {
			fields["certificate"], fields["privateKey"] = pair[0], pair[1]
		}
		values, known := g.credentials[c.ID]
		switch {
		case len(fields) > 0:
		case !known:
			g.t.Fatalf("the test has no credential %s", c.ID)
		case len(values) == 0:
			unusable++
			continue
		case c.Format == bundle.FormatHashes:
			for i, v := range values {
				fields[[]string{"sha256", "sha256Previous"}[i]] = bundle.Digest([]byte(v))
			}
		default:
			fields["value"] = values[0]
		}
		data, _ := json.Marshal(fields)
		path := filepath.Join(store, c.Path)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, data, 0o600)); err != nil {
			g.t.Fatal(err)
		}
	}
	reader, err := secrets.Open(secrets.Options{Type: "file", PathPrefix: store})
	if err != nil {
		g.t.Fatal(err)
	}
	values, failed := reader.Read(g.t.Context(), m.Credentials, nil, nil)
	if failed != nil {
		g.t.Fatal(failed)
	}
	set, problems := credentials.Load(m.Credentials, values, time.Now())
	if len(problems) != unusable {
		g.t.Fatal(problems[0])
	}
	target, err := apply.NewTarget(g.agent.bundle, set, at, nil)
	if err != nil {
		g.t.Fatal(err)
	}
	return target
}

// write applies the files that are in force on a date. A running Envoy confirms
// them. What is no longer in force stays.
func (g *gateway) write(date string) {
	g.t.Helper()
	next := g.target(date)
	settled, err := g.agent.engine.Apply(g.t.Context(), next, g.agent.applied)
	if err != nil || settled != (g.process != nil) || g.agent.log.Len() > 0 {
		g.t.Fatalf("settled %v, %v\n%s", settled, err, &g.agent.log)
	}
	g.agent.applied = next
}

// settle asks Envoy once for the files that lie there. Like the loop of the agent,
// a test asks again if Envoy does not answer: it compiles the modules first, and
// that takes a slow machine more than 5 seconds.
func (g *gateway) settle(next *apply.Target) (settled bool, err error) {
	settled, err = g.agent.engine.Settle(g.t.Context(), next, nil)
	if refusal := (*source.Refusal)(nil); errors.As(err, &refusal) && refusal.Again == source.Soon {
		return false, nil
	}
	return settled, err
}

// clean removes what is no longer in force. The drain time is over.
func (g *gateway) clean() {
	g.t.Helper()
	if done, err := g.agent.engine.Clean(g.t.Context(), g.agent.applied); !done || err != nil {
		g.t.Fatalf("done %v, %v\n%s", done, err, &g.agent.log)
	}
}

// version returns the version of a file that Envoy runs, by its path in the
// bundle.
func (g *gateway) version(path string) string { return g.versions()[path] }

func (g *gateway) versions() map[string]string {
	out := map[string]string{}
	for path, f := range g.agent.applied.Files {
		out["envoy/"+path] = f.Version
	}
	return out
}
