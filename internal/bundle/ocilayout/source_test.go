package ocilayout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/bundle/sign"
	"github.com/andreaseri/gatewright/internal/bundle/sign/signtest"
)

func TestParts(t *testing.T) {
	p := packed(t, "billing")
	config, layer, err := Parts(p.Manifest)
	if want := (Part{digest(p.Config), int64(len(p.Config))}); err != nil || config != want {
		t.Errorf("got %v, %v, want %v", config, err, want)
	}
	if want := (Part{digest(p.Layer), int64(len(p.Layer))}); layer != want {
		t.Errorf("got %v, want %v", layer, want)
	}
	for _, text := range []string{"", "{}", strings.Replace(string(p.Manifest), BundleType, "x", 1), strings.Replace(string(p.Manifest), LayerType, "x", 1)} {
		if _, _, err := Parts([]byte(text)); err != ErrNoBundle {
			t.Errorf("%.40q: got %v", text, err)
		}
	}
	// Spaces at the end make a manifest as long as wanted.
	module := `{"layers":[{"mediaType":"` + wasmLayer + `","digest":"x"}]}`
	for _, length := range []int{64 << 10, 64<<10 + 1} {
		pad := func(text string) []byte { return []byte(text + strings.Repeat(" ", length-len(text))) }
		_, _, err := Parts(pad(string(p.Manifest)))
		_, err2 := ModuleDigest(pad(module))
		if long := length > 64<<10; long != (err == ErrNoBundle) || long != (err2 == ErrNoModule) || !long && (err != nil || err2 != nil) {
			t.Errorf("%d bytes: got %v, %v", length, err, err2)
		}
	}
}

// full is a writer that takes nothing.
type full struct{}

var errFull = errors.New("full")

func (full) Write([]byte) (int, error) { return 0, errFull }

// grows counts what it gets, and makes the file longer with it.
type grows struct {
	file string
	n    int
}

func (g *grows) Write(p []byte) (int, error) {
	g.n += len(p)
	f, err := os.OpenFile(g.file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	_, err = f.Write(make([]byte, 1<<20))
	return len(p), err
}

func TestDownload(t *testing.T) {
	dir := t.TempDir() // it need not be a layout
	l, ctx := At(dir), context.Background()
	good := put(t, dir, "blob")
	bad := put(t, dir, "blub")
	write(t, filepath.Join(dir, "blobs", "sha256", bad[7:]), "blob")
	for _, c := range []struct {
		name, digest string
		limit        int64
		want         error
	}{
		{"a blob", good, 4, nil},
		{"longer than allowed", good, 3, ErrLong},
		{"another content", bad, 4, ErrDigest},
		{"missing", digest([]byte("x")), 4, ErrMissing},
		{"no digest", "sha256:../../x", 4, errForm},
	} {
		var out bytes.Buffer
		if err := l.Download(ctx, c.digest, c.limit, &out); err != c.want || err == nil && out.String() != "blob" {
			t.Errorf("%s: got %q, %v", c.name, &out, err)
		}
		if data, err := l.Manifest(ctx, c.digest, c.limit); err != c.want || err == nil && string(data) != "blob" {
			t.Errorf("%s: Manifest: got %q, %v", c.name, data, err)
		}
	}
	if err := l.Download(ctx, good, 4, full{}); err != errFull {
		t.Errorf("got %v", err)
	}
	// A file that becomes longer is not read further than allowed.
	g := &grows{file: filepath.Join(dir, "blobs", "sha256", good[7:])}
	if err := l.Download(ctx, good, 4, g); err != ErrLong || g.n != 5 {
		t.Errorf("got %d bytes, %v", g.n, err)
	}
}

func TestSignatures(t *testing.T) {
	key, ctx := signtest.NewKey(t), context.Background()
	signer, err := sign.NewSigner("pipeline", key.Public(t))
	if err != nil {
		t.Fatal(err)
	}
	p := packed(t, "billing")
	// attach puts a signature into a layout and returns its entry, without the
	// artifactType that other programs leave out.
	attach := func(t *testing.T, dir, subject, bundle, created string) string {
		put(t, dir, bundle)
		m := signtest.Manifest(subject, bundle, created)
		return entry(put(t, dir, m), len(m), "")
	}
	gone := func(t *testing.T, dir, content string) {
		t.Helper()
		if err := os.Remove(filepath.Join(dir, "blobs", "sha256", digest([]byte(content))[7:])); err != nil {
			t.Fatal(err)
		}
	}
	const old, late = "2027-06-01T00:00:00Z", "2027-06-02T00:00:00Z"
	for _, c := range []struct {
		name    string
		entries func(t *testing.T, dir string) []string
		signer  string
		checked int
		err     error
	}{
		{"none", func(*testing.T, string) []string { return nil }, "", 0, nil},
		{"one", func(t *testing.T, dir string) []string {
			return []string{attach(t, dir, p.Digest(), key.Sign(t, p.Digest()), old)}
		}, "pipeline", 1, nil},
		{"one with its type in the index", func(t *testing.T, dir string) []string {
			e := attach(t, dir, p.Digest(), key.Sign(t, p.Digest()), old)
			return []string{strings.Replace(e, "{", fmt.Sprintf(`{"artifactType":%q,`, sign.BundleType), 1)}
		}, "pipeline", 1, nil},
		{"another type in the index", func(t *testing.T, dir string) []string {
			e := attach(t, dir, p.Digest(), key.Sign(t, p.Digest()), old)
			return []string{strings.Replace(e, "{", `{"artifactType":"text/plain",`, 1)}
		}, "", 0, nil},
		{"an index in place of a manifest", func(t *testing.T, dir string) []string {
			e := attach(t, dir, p.Digest(), key.Sign(t, p.Digest()), old)
			return []string{strings.Replace(e, ManifestType, indexType, 1)}
		}, "", 0, nil},
		{"one of another artifact", func(t *testing.T, dir string) []string {
			other := digest([]byte("x"))
			return []string{attach(t, dir, other, key.Sign(t, other), old)}
		}, "", 0, nil},
		{"a wrong one, the newest first", func(t *testing.T, dir string) []string {
			return []string{attach(t, dir, p.Digest(), key.Sign(t, p.Digest()), old), attach(t, dir, p.Digest(), signtest.NewKey(t).Sign(t, p.Digest()), late)}
		}, "pipeline", 2, nil},
		{"twice in the index", func(t *testing.T, dir string) []string {
			e := attach(t, dir, p.Digest(), signtest.NewKey(t).Sign(t, p.Digest()), old)
			return []string{e, e}
		}, "", 1, sign.ErrKey},
		{"a manifest that is missing", func(t *testing.T, dir string) []string {
			s := key.Sign(t, p.Digest())
			e := attach(t, dir, p.Digest(), s, old)
			gone(t, dir, signtest.Manifest(p.Digest(), s, old))
			return []string{e}
		}, "", 0, nil},
		{"a bundle that is missing", func(t *testing.T, dir string) []string {
			s := key.Sign(t, p.Digest())
			e := attach(t, dir, p.Digest(), s, old)
			gone(t, dir, s)
			return []string{e}
		}, "", 1, sign.ErrContent},
		{"manifests that are damaged or have no digest", func(t *testing.T, dir string) []string {
			s := key.Sign(t, p.Digest())
			e := attach(t, dir, p.Digest(), s, late)
			write(t, filepath.Join(dir, "blobs", "sha256", digest([]byte(signtest.Manifest(p.Digest(), s, late)))[7:]), "{}")
			return []string{e, entry("sha256:x", 1, ""), attach(t, dir, p.Digest(), key.Sign(t, p.Digest()), old)}
		}, "pipeline", 1, nil},
		{"an attestation", func(t *testing.T, dir string) []string {
			s := key.Sign(t, p.Digest())
			put(t, dir, s)
			m := strings.Replace(signtest.Manifest(p.Digest(), s, late), "https://sigstore.dev/cosign/sign/v1", "https://slsa.dev/provenance/v1", 1)
			return []string{entry(put(t, dir, m), len(m), "")}
		}, "", 0, nil},
		{"a manifest that is too long", func(t *testing.T, dir string) []string {
			m := signtest.Manifest(p.Digest(), key.Sign(t, p.Digest()), old) + strings.Repeat(" ", maxReferrer)
			return []string{entry(put(t, dir, m), len(m), "")}
		}, "", 0, nil},
	} {
		dir := newLayout(t)
		entries := append(c.entries(t, dir), save(t, dir, p))
		write(t, filepath.Join(dir, "index.json"), `{"manifests":[`+strings.Join(entries, ",")+`]}`)
		l, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		got, err := sign.Find(ctx, l.Signatures(), p.Digest(), []sign.Signer{signer})
		if err != nil || got.Signer != c.signer || got.Checked != c.checked || got.Err != c.err {
			t.Errorf("%s: got %+v, %v", c.name, got, err)
		}
	}
}

// What cannot be read at all is an error, not a layout without signatures.
func TestSignaturesUnreadable(t *testing.T) {
	dir := newLayout(t)
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, subject := context.Background(), digest([]byte("x"))
	if _, err := l.Signatures().Referrers(ctx, subject, sign.BundleType, 9); err == nil {
		t.Error("a layout without index.json has no signatures")
	}
	m := digest([]byte("a directory"))
	if err := os.MkdirAll(filepath.Join(dir, "blobs", "sha256", m[7:]), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "index.json"), `{"manifests":[`+entry(m, 1, "")+`]}`)
	if _, err := l.Signatures().Referrers(ctx, subject, sign.BundleType, 9); err != errNoRegular {
		t.Errorf("got %v", err)
	}
	var entries []string
	for i := range 4 {
		text := signtest.Manifest(subject, fmt.Sprint(i), "")
		entries = append(entries, entry(put(t, dir, text), len(text), ""))
	}
	for _, text := range []string{signtest.Manifest(digest([]byte("y")), "", ""), strings.Replace(signtest.Manifest(subject, "", ""), sign.BundleType, "text/plain", 1)} {
		entries = append(entries, entry(put(t, dir, text), len(text), "")) // they do not count
	}
	write(t, filepath.Join(dir, "index.json"), `{"manifests":[`+strings.Join(entries, ",")+`]}`)
	for limit, want := range map[int]error{4: nil, 3: errList} {
		if found, err := l.Signatures().Referrers(ctx, subject, sign.BundleType, limit); err != want || err == nil && len(found) != 4 {
			t.Errorf("limit %d: got %d, %v", limit, len(found), err)
		}
	}
}
