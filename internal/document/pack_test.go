package document

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestPack(t *testing.T) {
	files := func(names ...string) map[string][]byte {
		out := map[string][]byte{}
		for _, n := range names {
			out[n] = []byte("content of " + n[strings.LastIndex(n, "/"):])
		}
		return out
	}
	digests := map[string]string{}
	for _, test := range []struct {
		root  string
		files map[string][]byte
		at    string
		paths []string // one per file, in their order
	}{
		{"/r/api/openapi.yaml", files("/r/api/openapi.yaml"), "openapi.yaml", []string{"openapi.yaml"}},
		{"/r/api/openapi.yaml", files("/r/api/openapi.yaml", "/r/api/parts/x.yaml"), "openapi.yaml", []string{"openapi.yaml", "parts/x.yaml"}},
		{"/r/api/openapi.yaml", files("/r/api/openapi.yaml", "/r/common/x.yaml"), "api/openapi.yaml", []string{"api/openapi.yaml", "common/x.yaml"}},
		{"/r/api/openapi.yaml", files("/r/api/openapi.yaml", "/r/api-v2/x.yaml"), "api/openapi.yaml", []string{"api-v2/x.yaml", "api/openapi.yaml"}},
		{"/a/openapi.yaml", files("/a/openapi.yaml", "/x.yaml"), "a/openapi.yaml", []string{"a/openapi.yaml", "x.yaml"}},
		{"C:/a/openapi.yaml", files("C:/a/openapi.yaml", "C:/b/x.yaml"), "a/openapi.yaml", []string{"a/openapi.yaml", "b/x.yaml"}},
	} {
		at, packed := Pack(test.root, test.files)
		digest, name, _ := strings.Cut(at, "/")
		want := map[string][]byte{}
		for i, original := range slices.Sorted(maps.Keys(test.files)) {
			want[digest+"/"+test.paths[i]] = test.files[original]
		}
		if name != test.at || len(digest) != 13 || digest[0] != '@' || !maps.EqualFunc(packed, want, bytes.Equal) {
			t.Errorf("%s: got %s and %q, want %s and %q", test.root, at, packed, test.at, want)
		}
		if other := digests[digest]; other != "" {
			t.Errorf("%v has the digest of %s", test.paths, other)
		}
		digests[digest] = test.root
	}
	at, _ := Pack("/r/a.yaml", map[string][]byte{"/r/a.yaml": []byte("a"), "/r/b/c.yaml": []byte("c")})
	moved, _ := Pack("/elsewhere/a.yaml", map[string][]byte{"/elsewhere/a.yaml": []byte("a"), "/elsewhere/b/c.yaml": []byte("c")})
	changed, _ := Pack("/r/a.yaml", map[string][]byte{"/r/a.yaml": []byte("a"), "/r/b/c.yaml": []byte("d")})
	// sha256 of "a.yaml\0<sha256 of a>\nb/c.yaml\0<sha256 of c>\n"
	if at != "@36e251fef3d4/a.yaml" || moved != at || changed == at {
		t.Errorf("got %s, moved %s, changed %s", at, moved, changed)
	}
}
