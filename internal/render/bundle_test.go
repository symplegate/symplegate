package render

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// slicesOf returns models of one gateway, a month apart.
func slicesOf(apis ...[]*resolve.API) []Model {
	g := &model.Gateway{Envoy: value(&model.Envoy{Image: value("envoyproxy/envoy:v1.40.2")}), Listener: value(&model.Listener{})}
	e := &model.Environment{}
	g.ID.Name, e.ID.Name = "main", "prod"
	var out []Model
	for i, a := range apis {
		out = append(out, Model{Gateway: g, Environment: e, APIs: a, From: time.Date(2027, time.Month(6+i), 1, 0, 0, 0, 0, time.UTC)})
	}
	return out
}

func inGroup(path string) *resolve.API {
	return api(func(a *resolve.API) { a.Group.Path = path })
}

func TestAssemble(t *testing.T) {
	a, b, c := inGroup("a"), inGroup("b"), inGroup("c")
	var seen []int
	got, err := Assemble(slicesOf([]*resolve.API{a, b}, []*resolve.API{a, b}, []*resolve.API{a, c}, []*resolve.API{a}), Target{Bundle: "finance", Partial: true, Version: "1.4.0-rc.1"}, func(n int, s *State) error {
		seen = append(seen, n, len(s.Files))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// lds, cds and three route files, and those of b until they are drained,
	// although the last slice needs fewer.
	if got.Watched != 6 || !slices.Equal(seen, []int{0, 5, 1, 5, 2, 5, 3, 4}) {
		t.Errorf("%d files watched, slices %v", got.Watched, seen)
	}
	m := got.Manifest
	if m.Bundle != "finance" || !m.Partial || m.Generator != (bundle.Generator{Name: "gwr", Version: "1.4.0-rc.1"}) || m.ReferenceTime != "2027-06-01T00:00:00Z" || len(m.Files) != 5 {
		t.Errorf("%s", m.Encode())
	}
	if len(m.Schedule) != 3 || len(m.Schedule[0].Files) != 0 || m.Schedule[1].At != "2027-08-01T00:00:00Z" || !slices.Equal(m.Schedule[1].Remove, []string{"envoy/rds/b.yaml"}) {
		t.Errorf("schedule %+v", m.Schedule)
	}
}

func TestAssembleErrors(t *testing.T) {
	pinned := func(version int64) *resolve.API {
		return api(func(a *resolve.API) {
			a.API.Upstream = value("https://api.internal")
			a.API.UpstreamTLS = value(&model.UpstreamTLS{ClientCertificate: value(&model.ClientCertificate{Credential: value("tls/a"), Version: value(version)})})
		})
	}
	wrong := inGroup("b")
	wrong.Plans = []*resolve.Plan{{Name: "gold"}}
	latest := slicesOf([]*resolve.API{inGroup("a")})
	latest[0].Gateway.Envoy.V.Image = value("envoyproxy/envoy:latest")
	for want, models := range map[string][]Model{
		"": slicesOf([]*resolve.API{pinned(1)}, []*resolve.API{pinned(1)}),
		"internal error: two credentials have the id upstream/g/a/certificate":         slicesOf([]*resolve.API{pinned(1)}, []*resolve.API{pinned(2)}),
		"internal error: api b:a cannot be rendered: the plan gold has an error":       slicesOf([]*resolve.API{inGroup("a")}, []*resolve.API{inGroup("a"), wrong}),
		"internal error: the bundle is not valid: envoy.version is missing or invalid": latest,
	} {
		if got, err := Assemble(models, Target{}, nil); errorText(err) != want || (got == nil) != (want != "") {
			t.Errorf("got  %q\nwant %q", errorText(err), want)
		}
	}
	stop := errors.New("no space")
	if _, err := Assemble(slicesOf(nil), Target{}, func(int, *State) error { return stop }); err != stop {
		t.Errorf("each: %v", err)
	}
}

// A group is rendered again only if one of its APIs is another one.
func TestSlicerReuses(t *testing.T) {
	a, b := inGroup("a"), inGroup("b")
	s := &slicer{}
	var states []*State
	for _, m := range slicesOf([]*resolve.API{a, b}, []*resolve.API{a, inGroup("b")}, []*resolve.API{b}, []*resolve.API{a, b}) {
		state, err := s.slice(m)
		if err != nil {
			t.Fatal(err)
		}
		states = append(states, state)
	}
	routes := func(n int, group string) Resource { return states[n].Files[routesFile(group)][0] }
	if routes(0, "a") != routes(1, "a") || routes(0, "b") == routes(1, "b") || routes(1, "b") == routes(2, "b") || routes(2, "b") != routes(3, "b") || routes(1, "a") == routes(3, "a") {
		t.Error("a part is used again that has changed, or not used again")
	}
}

func TestTrustOf(t *testing.T) {
	key := func(name string) *model.Signer {
		return &model.Signer{SignerName: value(name), PublicKey: value("key of " + name)}
	}
	signers := value([]*model.Signer{key("one"), {SignerName: value("ci"), Keyless: value(&model.Keyless{})}, key("two")})
	class := func(mode string, names ...string) *model.VerifyClass {
		c := &model.VerifyClass{}
		if mode != "" {
			c.Mode = value(mode)
		}
		for _, n := range names {
			c.Signers.V = append(c.Signers.V, value(n))
		}
		return c
	}
	for _, test := range []struct {
		name   string
		verify map[string]*model.VerifyClass
		signed bool
		status *bundle.Status
	}{
		{"no class", nil, false, nil},
		{"bundle", map[string]*model.VerifyClass{"bundle": class("", "one")}, true, nil},
		{"bundle: enforce", map[string]*model.VerifyClass{"bundle": class("enforce", "one")}, true, nil},
		{"bundle: warn", map[string]*model.VerifyClass{"bundle": class("warn", "one")}, false, nil},
		{"bundle: off", map[string]*model.VerifyClass{"bundle": class("off")}, false, nil},
		{"wasm", map[string]*model.VerifyClass{"wasm": class("", "one")}, false, nil},
		{"status", map[string]*model.VerifyClass{"status": class("", "two", "ci", "one", "two")}, false,
			&bundle.Status{Mode: "enforce", Signers: []bundle.Signer{{Name: "two", PublicKey: "key of two"}, {Name: "one", PublicKey: "key of one"}}}},
		{"status: warn, keyless only", map[string]*model.VerifyClass{"status": class("warn", "ci")}, false, &bundle.Status{Mode: "warn"}},
		{"status: off", map[string]*model.VerifyClass{"status": class("off", "one"), "bundle": class("")}, true, nil},
	} {
		e := &model.Environment{Trust: value(&model.Trust{Signers: signers, Verify: value(test.verify)})}
		if signed, status := trustOf(e); signed != test.signed || !reflect.DeepEqual(status, test.status) {
			t.Errorf("%s: %v, %+v", test.name, signed, status)
		}
	}
	if signed, status := trustOf(&model.Environment{}); signed || status != nil {
		t.Errorf("without trust: %v, %v", signed, status)
	}
}
