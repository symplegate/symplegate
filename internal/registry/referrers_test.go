package registry_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/bundle/sign"
	"github.com/andreaseri/gatewright/internal/bundle/sign/signtest"
	"github.com/andreaseri/gatewright/internal/registry"
	"github.com/andreaseri/gatewright/internal/registry/registrytest"
)

const (
	indexType = "application/vnd.oci.image.index.v1+json"
	signs     = "https://sigstore.dev/cosign/sign/v1"
)

// listed answers a request for referrers with a page, in place of the registry.
func listed(contentType, link, body string) fault {
	return func(w http.ResponseWriter, q *http.Request, _ int) bool {
		if !strings.Contains(q.URL.Path, "/referrers/") {
			return false
		}
		w.Header().Set("Content-Type", contentType)
		if link != "" {
			w.Header().Set("Link", link)
		}
		fmt.Fprint(w, body)
		return true
	}
}

// only limits a fault to the requests for referrers.
func only(f fault) fault {
	n := 0
	return func(w http.ResponseWriter, q *http.Request, _ int) bool {
		if !strings.Contains(q.URL.Path, "/referrers/") {
			return false
		}
		n++
		return f(w, q, n)
	}
}

func TestReferrers(t *testing.T) {
	artifact := registry.Digest(theOther)
	key, other := signtest.NewKey(t), signtest.NewKey(t)
	signer, err := sign.NewSigner("ci", key.Public(t))
	if err != nil {
		t.Fatal(err)
	}
	var (
		path = "/v2/x/main/referrers/" + artifact
		tag  = strings.Replace(artifact, ":", "-", 1)
		good = key.Sign(t, artifact)
		next = func(to string) string { return "<" + to + `>; rel="next"` }
	)
	signed := func(reg *registrytest.Registry) string {
		m := []byte(signtest.Manifest(artifact, good, "2027-06-01T00:00:00Z"))
		reg.PutBlob("x/main", []byte(good))
		reg.Put("x/main", "", mediaType, m)
		return registry.Digest(m)
	}
	// index is the list that cosign keeps under the tag.
	index := func(digest string) string {
		return fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"manifests":[{"mediaType":%q,"digest":%q,"size":1,"artifactType":%q}]}`, indexType, mediaType, digest, sign.BundleType)
	}
	full := index(registry.Digest([]byte(signtest.Manifest(artifact, good, "2027-06-01T00:00:00Z"))))
	full += strings.Repeat(" ", 4<<20-len(full))
	tagged := func(reg *registrytest.Registry) { reg.Put("x/main", tag, indexType, []byte(index(signed(reg)))) }
	oldTag := func(reg *registrytest.Registry) { signed(reg); reg.Put("x/main", tag+".sig", mediaType, theOther) }
	pages := func(size, others int) func(*registrytest.Registry) {
		return func(reg *registrytest.Registry) {
			for i := range others { // newer, and with another key
				b := other.Sign(t, artifact)
				reg.PutBlob("x/main", []byte(b))
				reg.Put("x/main", "", mediaType, []byte(signtest.Manifest(artifact, b, fmt.Sprintf("2027-06-01T00:00:%02dZ", i+1))))
			}
			signed(reg)
			reg.Page = size
		}
	}
	// long attaches a newer signature with spaces behind the manifest and behind
	// the Sigstore bundle, to these lengths.
	long := func(manifest, bundle int) func(*registrytest.Registry) {
		pad := func(s string, n int) string { return s + strings.Repeat(" ", max(0, n-len(s))) }
		return func(reg *registrytest.Registry) {
			b := pad(good, bundle)
			reg.PutBlob("x/main", []byte(b))
			reg.Put("x/main", "", mediaType, []byte(pad(signtest.Manifest(artifact, b, "2028-06-01T00:00:00Z"), manifest)))
			signed(reg)
		}
	}
	// behind answers with a list of older entries, which do not exist, and then
	// the signature.
	behind := func(n int, artifactType, predicate string) (func(*registrytest.Registry), fault) {
		var list []string
		add := func(digest, artifactType, predicate, created string) {
			list = append(list, fmt.Sprintf(`{"digest":%q,"artifactType":%q,"annotations":{"org.opencontainers.image.created":%q,"dev.sigstore.bundle.predicateType":%q}}`, digest, artifactType, created, predicate))
		}
		for i := range n {
			add(fmt.Sprintf("sha256:%064x", i), artifactType, predicate, "2020-06-01T00:00:00Z")
		}
		return func(reg *registrytest.Registry) {
				add(signed(reg), sign.BundleType, signs, "2027-06-01T00:00:00Z")
			}, func(w http.ResponseWriter, q *http.Request, n int) bool {
				return listed(indexType, "", `{"manifests":[`+strings.Join(list, ",")+`]}`)(w, q, n)
			}
	}
	const none = "no signature after 0"
	const tooLong = "the list of the registry is too long"
	t.Run("long values", func(t *testing.T) {
		n, reg := registrytest.NewNet(t), registrytest.New()
		x := strings.Repeat("x", 1000)
		n.Serve("registry.test:443", n.Trusted, counted(listed(indexType, "", fmt.Sprintf(`{"manifests":[{"digest":%[1]q,"artifactType":%[2]q,"annotations":{"org.opencontainers.image.created":%[1]q,"dev.sigstore.bundle.predicateType":%[1]q}}]}`, x, sign.BundleType)), reg))
		got, err := open(t, "registry.test/x/main").Signatures().Referrers(t.Context(), artifact, sign.BundleType, 1)
		if short := x[:100]; err != nil || len(got) != 1 || got[0] != (sign.Referrer{Digest: short, Created: short, Predicate: short}) {
			t.Errorf("got %q, %v", got, err)
		}
	})
	type test struct {
		name string
		fill func(*registrytest.Registry)
		f    fault
		want string
		reqs int
	}
	tests := []test{
		{"signed", func(reg *registrytest.Registry) { signed(reg) }, nil, "ci after 1", 3},
		{"not signed", func(*registrytest.Registry) {}, nil, none, 1},
		{"pages of 2", pages(2, 5), nil, "ci after 6", 3 + 12},
		{"100 pages", pages(1, 5), listed(indexType, next(path+"?n=1"), `{"manifests":[]}`), tooLong, 100},
		{"a filter that is ignored", func(reg *registrytest.Registry) { signed(reg) }, func(_ http.ResponseWriter, q *http.Request, _ int) bool {
			q.URL.RawQuery = ""
			return false
		}, "ci after 1", 3},
		{"a list with another type", func(*registrytest.Registry) {}, listed(indexType, "", strings.Replace(index("sha256:"+strings.Repeat("0", 64)), sign.BundleType, "text/plain", 1)), none, 1},
		{"a digest that is a tag", func(reg *registrytest.Registry) { reg.Put("x/main", "prod", mediaType, theOther) }, listed(indexType, "", index("prod")), "no signature after 1: it is missing, too long or has another digest", 1},
		{"a manifest that is missing", func(*registrytest.Registry) {}, listed(indexType, "", index("sha256:"+strings.Repeat("0", 64))), "no signature after 1: it is missing, too long or has another digest", 2},

		{"a manifest of 64 KiB", long(64<<10, 0), nil, "ci after 1", 3},
		{"a longer manifest", long(64<<10+1, 0), nil, "ci after 2", 4},
		{"a Sigstore bundle of 64 KiB", long(0, 64<<10), nil, "ci after 1", 3},
		{"a longer Sigstore bundle", long(0, 64<<10+1), nil, "ci after 2", 5},
		{"a manifest with another digest", func(reg *registrytest.Registry) { long(0, 0)(reg); signed(reg) }, func(w http.ResponseWriter, _ *http.Request, n int) bool {
			if n == 2 {
				w.Header().Set("Content-Type", mediaType)
				fmt.Fprint(w, "{}")
			}
			return n == 2
		}, "ci after 2", 4},
		{"a manifest of another type", func(reg *registrytest.Registry) {
			b := other.Sign(t, artifact)
			reg.PutBlob("x/main", []byte(b))
			reg.Put("x/main", "", "text/plain", []byte(signtest.Manifest(artifact, b, "2028-06-01T00:00:00Z")))
			signed(reg)
		}, nil, "ci after 2", 5},
		{"a longer manifest of another type", func(reg *registrytest.Registry) {
			b := other.Sign(t, artifact)
			reg.PutBlob("x/main", []byte(b))
			reg.Put("x/main", "", "text/plain", []byte(signtest.Manifest(artifact, b, "2028-06-01T00:00:00Z")+strings.Repeat(" ", 64<<10)))
			signed(reg)
		}, nil, "ci after 2", 4},
		{"a manifest of another type that is cut", func(reg *registrytest.Registry) {
			b := other.Sign(t, artifact)
			reg.PutBlob("x/main", []byte(b))
			reg.Put("x/main", "", "text/plain", []byte(signtest.Manifest(artifact, b, "2028-06-01T00:00:00Z")))
			signed(reg)
		}, func(w http.ResponseWriter, _ *http.Request, n int) bool {
			if n == 2 {
				w.Header().Set("Content-Type", "text/plain")
				w.Header().Set("Content-Length", "500")
				fmt.Fprint(w, "{")
			}
			return n == 2
		}, "ci after 2", 6},
		{"a page for people in place of a manifest", func(reg *registrytest.Registry) { signed(reg) }, func(w http.ResponseWriter, _ *http.Request, n int) bool {
			if n == 2 {
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprint(w, "<html>")
			}
			return n == 2
		}, "the registry sent an answer that is not valid", 2},

		{"404 and a tag", tagged, only(status(404, 99)), "ci after 1", 4},
		{"400 and a tag", tagged, only(status(400, 99)), "ci after 1", 4},
		{"406 and a tag", tagged, only(status(406, 99)), "ci after 1", 4},
		{"a page for people and a tag", tagged, listed("text/html", "", "<html>"), "ci after 1", 4},
		{"404 and no tag", func(reg *registrytest.Registry) { signed(reg) }, only(status(404, 99)), none, 2},
		{"404 and the old tag of cosign", oldTag, only(status(404, 99)), none, 2},
		{"404 on the second page", pages(1, 1), only(func(w http.ResponseWriter, q *http.Request, n int) bool { return n == 2 && status(404, 9)(w, q, n) }), "the registry has no list of referrers", 2},

		{"405", tagged, only(status(405, 99)), "the registry answered 405 SOME_CODE", 1},
		{"403", tagged, only(status(403, 99)), "the registry answered 403 SOME_CODE; <file> has no credentials for registry.test", 1},
		{"500 once, on the second page", pages(1, 1), only(func(w http.ResponseWriter, q *http.Request, n int) bool { return n == 2 && status(500, 9)(w, q, n) }), "ci after 2", 7},
		{"no answer", tagged, only(hangUp), "the registry closed the connection", 6},
		{"500", tagged, only(status(500, 99)), "the registry answered 500 SOME_CODE", 6},
		{"no JSON", tagged, listed(indexType, "", "x"), "the registry sent an answer that is not valid", 1},
		{"too long", tagged, listed(indexType, "", strings.Repeat(" ", 4<<20+1)), tooLong, 1},
		{"4 MiB", func(reg *registrytest.Registry) { signed(reg) }, listed(indexType, "", full), "ci after 1", 3},
		{"4 MiB under the tag", func(reg *registrytest.Registry) { signed(reg); reg.Put("x/main", tag, indexType, []byte(full)) }, only(status(404, 99)), "ci after 1", 4},
		{"no JSON under the tag", func(reg *registrytest.Registry) { reg.Put("x/main", tag, indexType, []byte("x")) }, only(status(404, 99)), none, 2},
		{"another type under the tag", func(reg *registrytest.Registry) { reg.Put("x/main", tag, "text/plain", []byte("x")) }, only(status(404, 99)), none, 2},
		{"a page for people under the tag", tagged, func(w http.ResponseWriter, _ *http.Request, n int) bool {
			if n == 1 {
				w.WriteHeader(http.StatusNotFound)
				return true
			}
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html>")
			return true
		}, "the registry sent an answer that is not valid", 2},
		{"another manifest under the tag", func(reg *registrytest.Registry) {
			reg.Put("x/main", tag, "application/vnd.docker.distribution.manifest.v2+json", []byte(`{"manifests":"x"}`))
		}, only(status(404, 99)), none, 2},
		{"too long under the tag", func(reg *registrytest.Registry) {
			reg.Put("x/main", tag, indexType, []byte(strings.Repeat(" ", 4<<20+1)))
		}, only(status(404, 99)), tooLong, 2},

		{"the next page of another repository", tagged, listed(indexType, next("/v2/x/other/referrers/"+artifact+"?n=1"), index("x")), "the registry sent an answer that is not valid", 1},
		{"the next page is no address", tagged, listed(indexType, next("https://%zz/"), index("x")), "the registry sent an answer that is not valid", 1},
		{"the next page is this one", tagged, listed(indexType, next(path), index("x")), "the registry sent an answer that is not valid", 1},
		{"a link to something else", func(reg *registrytest.Registry) { signed(reg) }, listed(indexType, "<"+path+`?n=1>; rel="help"`, `{}`), none, 1},
	}
	for _, x := range []struct {
		name, artifactType, predicate string
		n                             int
		want                          string
		reqs                          int
	}{
		{"999 older ones", sign.BundleType, signs, 999, "ci after 1", 3},
		{"1000 older ones", sign.BundleType, signs, 1000, tooLong, 1},
		{"999 attestations", sign.BundleType, "https://slsa.dev/provenance/v1", 999, "ci after 1", 3},
		{"1000 attestations", sign.BundleType, "https://slsa.dev/provenance/v1", 1000, tooLong, 1},
		{"3000 entries of another type", "text/plain", signs, 3000, "ci after 1", 3},
	} {
		fill, f := behind(x.n, x.artifactType, x.predicate)
		tests = append(tests, test{x.name, fill, f, x.want, x.reqs})
	}
	// The next page has the signature, and the header names it as RFC 8288
	// allows, or names something else.
	second := "<" + path + "?p=2>"
	for _, x := range []struct {
		links []string
		next  bool
	}{
		{[]string{second + `; rel="next"`}, true},
		{[]string{second + `;rel=next`}, true},
		{[]string{"<" + path + `?p=1>; rel="first", ` + second + `; rel="next"`}, true},
		{[]string{"<" + path + `?p=1>; rel="first"`, second + `; rel="next"`}, true},
		{[]string{second + `; rel="next last"`}, true},
		{[]string{second + `; REL="Next"`}, true},
		{[]string{second + `; rel = "next"`}, true},
		{[]string{second + `; title="a, \"b; <c>"; rel="next"`}, true},
		{[]string{`<?p=2>; rel="next"`}, true},
		{[]string{"<https://registry.test:443" + path + `?p=2>; rel="next"`}, true},
		{[]string{"<http://internal.test:5000" + path + `?p=2>; rel="next"`}, true},
		{[]string{second + `; rel="prev"`}, false},
		{[]string{second + `; rel="prev"; rel="next"`}, false},
		{[]string{second + `; title="a; rel=next"; rel="prev"`}, false},
		{[]string{second}, false},
	} {
		c := test{"Link: " + strings.Join(x.links, " and "), func(reg *registrytest.Registry) { signed(reg) }, func(w http.ResponseWriter, q *http.Request, _ int) bool {
			if !strings.Contains(q.URL.Path, "/referrers/") || q.URL.Query().Get("p") == "2" {
				return false
			}
			w.Header()["Link"] = x.links
			return listed(indexType, "", `{"manifests":[]}`)(w, q, 1)
		}, none, 1}
		if x.next {
			c.want, c.reqs = "ci after 1", 4
		}
		tests = append(tests, c)
	}
	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			n, reg := registrytest.NewNet(t), registrytest.New()
			c.fill(reg)
			f := c.f
			if f == nil {
				f = func(http.ResponseWriter, *http.Request, int) bool { return false }
			}
			requests := 0
			n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				requests++
				if !f(w, q, requests) {
					reg.ServeHTTP(w, q)
				}
			}))
			r, file := withEntry(t, "registry.test/x/main", `"x":"y"`)
			found, err := sign.Find(context.Background(), r.Signatures(), artifact, []sign.Signer{signer})
			got := fmt.Sprintf("%s after %d", found.Signer, found.Checked)
			switch {
			case err != nil:
				got = strings.ReplaceAll(r.Reason(err), file, "<file>")
			case found.Signer == "":
				got = "no signature" + got
				if found.Err != nil {
					got += ": " + found.Err.Error()
				}
			}
			if got != c.want || requests != c.reqs {
				t.Errorf("got %q after %d requests, want %q after %d", got, requests, c.want, c.reqs)
			}
		})
	}
}
