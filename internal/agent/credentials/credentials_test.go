package credentials

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/agent/status"
	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/secrets"
)

const (
	hash  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	other = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

var all = []bundle.Credential{
	{ID: "sales.app", Path: "app", Format: bundle.FormatHashes},
	{ID: "billing.app", Path: "billing", Format: bundle.FormatHashes},
	{ID: "path/1", Path: "key", Format: bundle.FormatString},
	{ID: "upstream/a/certificate", Path: "pair", Format: bundle.FormatCertificate},
	{ID: "upstream/a/private-key", Path: "pair", Format: bundle.FormatPrivateKey},
}

// values reads the credentials from variables. "" unsets one.
func values(t *testing.T, app, billing, key, pair string) secrets.Values {
	t.Helper()
	r, err := secrets.Open(secrets.Options{Type: "env"})
	if err != nil {
		t.Fatal(err)
	}
	var there []bundle.Credential
	for _, c := range all {
		text := map[string]string{"app": app, "billing": billing, "key": key, "pair": pair}[c.Path]
		if text != "" {
			t.Setenv(secrets.Variable(c.Path), text)
			there = append(there, c)
		}
	}
	v, failed := r.Read(t.Context(), there, nil, nil)
	if failed != nil {
		t.Fatal(failed)
	}
	return v
}

func hashes(h string) string { return `{"sha256": "` + h + `"}` }

func text(problems []*status.Problem) string {
	var out []string
	for _, p := range problems {
		out = append(out, fmt.Sprintf("%s %t %s", p.Code, p.Warning, p.Credential))
	}
	return strings.Join(out, ", ")
}

// Envoy has refused the certificate.
func TestKeep(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	before, _ := Load(all, values(t, hashes(hash), hashes(other), `{"value": "k"}`, pair(t, "2027-03-01T12:00:00Z")), now)
	after, _ := Load(all, values(t, hashes(other), hashes(hash), `{"value": "l"}`, pair(t, "2027-04-01T12:00:00Z")), now)
	const id, key = "upstream/a/certificate", "upstream/a/private-key"
	files := slices.Clone(all)
	for i := range files {
		files[i].Files = []string{"schedule/1/envoy/sds/x.yaml", "envoy/rds/x.yaml"}
		if files[i].ID == id {
			files[i].Files = []string{"envoy/sds/a.yaml", "schedule/1/envoy/sds/a.yaml"}
		}
	}
	for _, c := range []struct {
		file string
		old  []string // the ids with their old value
	}{
		{"envoy/sds/a.yaml", []string{id, key}},
		{"envoy/sds/x.yaml", []string{"path/1", id, key}},
		{"envoy/sds/b.yaml", nil},
		{"", nil},
	} {
		s := after.Keep(files, c.file, before)
		if c.old == nil {
			if s != nil {
				t.Errorf("%s: %+v", c.file, s)
			}
			continue
		}
		if s == nil {
			t.Fatal(c.file)
		}
		for _, f := range all {
			want := after
			if slices.Contains(c.old, f.ID) {
				want = before
			}
			if got := content(s, f.ID); got != content(want, f.ID) {
				t.Errorf("%s: %s is %q", c.file, f.ID, got)
			}
		}
		if !slices.Equal(s.Unusable, c.old) || !s.Ends[id].Equal(before.Ends[id]) || len(after.Unusable) != 0 {
			t.Errorf("%s: %+v", c.file, s)
		}
		if s.Keep(files, c.file, before) != nil {
			t.Error("the same again")
		}
	}
	// After a restart the agent does not know the old value.
	s := after.Keep(files, "envoy/sds/a.yaml", &Set{})
	if _, ok := s.Content(id); ok || !s.Ends[id].IsZero() || content(s, "path/1") != content(after, "path/1") {
		t.Errorf("%+v", s)
	}
}

func content(s *Set, id string) string {
	v, ok := s.Content(id)
	if !ok {
		return "unknown"
	}
	return fmt.Sprint(v)
}

func TestLoad(t *testing.T) {
	good := pair(t, "2027-03-01T12:00:00Z")
	now := time.Date(2027, 3, 1, 11, 59, 59, 0, time.UTC)
	s, problems := Load(all, values(t, hashes(hash), hashes(other), `{"value": "k"}`, good), now)
	if len(problems) != 0 || len(s.Unusable) != 0 {
		t.Errorf("problems %s, %v", text(problems), s.Unusable)
	}
	if a, b, c := content(s, "sales.app"), content(s, "billing.app"), content(s, "path/1"); a != "["+hash+"]" || b != "["+other+"]" || c != "k" {
		t.Error(a, b, c)
	}
	if a, b := content(s, "upstream/a/certificate"), content(s, "upstream/a/private-key"); !strings.HasPrefix(a, "-----BEGIN CERT") || !strings.HasPrefix(b, "-----BEGIN PRIV") {
		t.Error(a, b)
	}
	if len(s.Ends) != 1 || !s.Ends["upstream/a/certificate"].Equal(now.Add(time.Second)) {
		t.Errorf("ends %v", s.Ends)
	}
	if got := content(s, "sales.other"); got != "unknown" {
		t.Error(got)
	}

	// The end has come: the certificate is used all the same.
	s, problems = Load(all, values(t, hashes(hash), hashes(other), `{"value": "k"}`, good), now.Add(time.Second))
	if s == nil || text(problems) != "AGENT_CERTIFICATE_EXPIRED true upstream/a/certificate" || problems[0].Text != "the certificate ended at 2027-03-01T12:00:00Z" {
		t.Errorf("got %v, %s", s, text(problems))
	}

	// A client without a hash is denied, and the bundle is applied.
	s, problems = Load(all, values(t, "x", "", `{"value": "k"}`, good), now)
	if s == nil || text(problems) != "AGENT_CREDENTIAL_MALFORMED true sales.app, AGENT_CREDENTIAL_MISSING true billing.app" {
		t.Fatalf("got %v, %s", s, text(problems))
	}
	if a, b := content(s, "sales.app"), content(s, "billing.app"); a != "[]" || b != "[]" || !slices.Equal(s.Unusable, []string{"billing.app", "sales.app"}) {
		t.Error(a, b, s.Unusable)
	}

	// Anything else refuses the bundle.
	for want, v := range map[string]secrets.Values{
		"AGENT_CREDENTIAL_MISSING false path/1":                                                                            values(t, hashes(hash), hashes(other), "", good),
		"AGENT_CREDENTIAL_MALFORMED false path/1":                                                                          values(t, hashes(hash), hashes(other), "x", good),
		"AGENT_CREDENTIAL_MISSING true sales.app, AGENT_CREDENTIAL_MALFORMED false path/1":                                 values(t, "", hashes(other), "x", good),
		"AGENT_CREDENTIAL_MISSING false upstream/a/certificate, AGENT_CREDENTIAL_MISSING false upstream/a/private-key":     values(t, hashes(hash), hashes(other), `{"value": "k"}`, ""),
		"AGENT_CREDENTIAL_MALFORMED false upstream/a/certificate, AGENT_CREDENTIAL_MALFORMED false upstream/a/private-key": values(t, hashes(hash), hashes(other), `{"value": "k"}`, "{}"),
	} {
		if s, problems := Load(all, v, now); s != nil || text(problems) != want {
			t.Errorf("got %v, %s, want %s", s, text(problems), want)
		}
	}
}

func TestRefresh(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	first, _ := Load(all, values(t, hashes(hash), hashes(hash), `{"value": "k"}`, pair(t, "2027-03-01T12:00:00Z")), now)
	chain := content(first, "upstream/a/certificate")

	s, problems := first.Refresh(all, values(t, hashes(other), "", "x", ""), now)
	if text(problems) != "AGENT_CREDENTIAL_MISSING true billing.app, AGENT_CREDENTIAL_MALFORMED false path/1, AGENT_CREDENTIAL_MISSING false upstream/a/certificate, AGENT_CREDENTIAL_MISSING false upstream/a/private-key" {
		t.Error(text(problems))
	}
	if a, b, c := content(s, "sales.app"), content(s, "billing.app"), content(s, "path/1"); a != "["+other+"]" || b != "[]" || c != "k" {
		t.Error(a, b, c)
	}
	if content(s, "upstream/a/certificate") != chain || !s.Ends["upstream/a/certificate"].Equal(first.Ends["upstream/a/certificate"]) || len(s.Unusable) != 4 {
		t.Errorf("the old pair is gone: %+v", s)
	}
	// An old pair that ends is reported as well.
	if _, problems := s.Refresh(all, values(t, hashes(other), hashes(hash), `{"value": "k"}`, ""), now.AddDate(1, 0, 0)); !strings.Contains(text(problems), "AGENT_CERTIFICATE_EXPIRED true upstream/a/certificate") {
		t.Error(text(problems))
	}
	// It is replaced once the store has another.
	if s, _ := s.Refresh(all, values(t, hashes(other), hashes(hash), `{"value": "l"}`, pair(t, "2028-01-01T00:00:00Z")), now); content(s, "upstream/a/certificate") == chain || content(s, "path/1") != "l" || len(s.Unusable) != 0 {
		t.Errorf("got %+v", s)
	}

	// After a restart the agent does not know what stands in the files.
	s, problems = new(Set).Refresh(all, values(t, "", hashes(hash), "", ""), now)
	if a, b, c := content(s, "sales.app"), content(s, "path/1"), content(s, "upstream/a/private-key"); a != "[]" || b != "unknown" || c != "unknown" || len(problems) != 4 {
		t.Error(a, b, c, text(problems))
	}
}
