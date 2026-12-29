package wsdl

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

// cut is a removal edit, put an edit that inserts the base64 text of part.
func cut(start, end int) edit { return edit{start: start, end: end} }

func put(start, end int, part string) edit {
	return edit{start: start, end: end, part: []byte(part), insert: true}
}

func TestNewStream(t *testing.T) {
	env := []byte("0123456789")
	cases := []struct {
		edits []edit
		want  string
	}{
		{nil, "0123456789"},
		{[]edit{cut(0, 0)}, "0123456789"},
		{[]edit{cut(0, 10)}, ""},
		{[]edit{cut(0, 1), cut(9, 10)}, "12345678"},
		{[]edit{cut(2, 4), cut(4, 6)}, "016789"},
		{[]edit{cut(2, 3), cut(5, 7)}, "0134789"},
		{[]edit{put(2, 4, "abc")}, "01YWJj456789"},
		{[]edit{put(0, 0, "a"), put(10, 10, "ab")}, "YQ==0123456789YWI="},
		{[]edit{cut(1, 2), put(2, 9, ""), put(9, 10, "abcd")}, "0YWJjZA=="},
		{[]edit{put(0, 10, string([]byte{0xfb, 0xff}))}, "+/8="},
	}
	for _, c := range cases {
		r, err := newStream(env, c.edits)
		if err != nil {
			t.Fatalf("%v: %v", c.edits, err)
		}
		if err := iotest.TestReader(r, []byte(c.want)); err != nil {
			t.Errorf("%v: %v", c.edits, err)
		}
	}
	for _, bad := range [][]edit{{cut(3, 2)}, {cut(2, 5), cut(4, 6)}, {cut(5, 6), cut(1, 2)}, {cut(8, 11)}, {cut(-1, 2)}, {put(2, 5, "a"), put(4, 6, "b")}} {
		if _, err := newStream(env, bad); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
	// The stream ends with io.EOF itself, not a wrapped one.
	r, _ := newStream(env, []edit{cut(1, 2), put(3, 4, "abcde")})
	_, err := r.Read(make([]byte, 100))
	for err == nil {
		_, err = r.Read(make([]byte, 100))
	}
	if err != io.EOF {
		t.Errorf("the stream ends with %v", err)
	}
}

func TestCtxReader(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := ctxReader{ctx, bytes.NewReader([]byte("ab"))}
	if n, err := r.Read(make([]byte, 1)); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	cancel()
	if _, err := r.Read(make([]byte, 1)); !errors.Is(err, context.Canceled) {
		t.Errorf("after cancel: %v", err)
	}
}

// TestB64Reader reads the base64 text of 0 to 49 bytes in reads of every
// size: iotest.TestReader reads it whole, in one byte and in halves.
func TestB64Reader(t *testing.T) {
	src := make([]byte, 49)
	for i := range src {
		src[i] = byte(i * 37)
	}
	for n := 0; n <= len(src); n++ {
		part := bytes.Clone(src[:n])
		want := []byte(base64.StdEncoding.EncodeToString(part))
		if err := iotest.TestReader(&b64Reader{src: part}, want); err != nil {
			t.Errorf("%d bytes: %v", n, err)
		}
		for size := 1; size <= 9; size++ {
			got, err := io.ReadAll(io.LimitReader(readerOf(&b64Reader{src: part}, size), 1<<20))
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("%d bytes in reads of %d: %q %v", n, size, got, err)
			}
		}
		if !bytes.Equal(part, src[:n]) {
			t.Errorf("%d bytes: the part changed", n)
		}
	}
}

// readerOf reads r in reads of at most size bytes.
func readerOf(r io.Reader, size int) io.Reader { return &sized{r, size} }

type sized struct {
	r    io.Reader
	size int
}

func (s *sized) Read(p []byte) (int, error) { return s.r.Read(p[:min(len(p), s.size)]) }

// FuzzStream checks the edit stream (design 7.3): without edits it yields
// the envelope; with sorted, disjoint edits that remove bytes or insert the
// base64 text of a part it yields the envelope built in memory with them,
// and neither the envelope nor a part changes.
func FuzzStream(f *testing.F) {
	f.Add([]byte("<a b='1'>text</a>"), []byte{}, []byte{})
	f.Add([]byte("<a b='1'>text</a>"), []byte{2, 6, 1, 3}, []byte{})
	f.Add([]byte("0123456789"), []byte{0, 10}, []byte{})
	f.Add([]byte("<a><x:Include/></a>"), []byte{3, 12}, []byte{0, 1, 2, 3, 4})
	f.Add([]byte("<a><x:Include/></a><b><x:Include/></b>"), []byte{3, 12, 10, 12}, []byte{0xff, 0xfe, 0xfd})
	f.Fuzz(func(t *testing.T, env, cuts, part []byte) {
		before, partBefore := bytes.Clone(env), bytes.Clone(part)
		var edits []edit
		at := 0
		for i := 0; i+1 < len(cuts); i += 2 {
			start := at + int(cuts[i]>>1)
			end := start + int(cuts[i+1])
			if end > len(env) {
				break
			}
			e := edit{start: start, end: end}
			if cuts[i]&1 == 1 {
				// The insert takes a piece of the part, so that edits
				// insert different lengths.
				e.part, e.insert = part[:min(len(part), int(cuts[i+1])%(len(part)+1))], true
			}
			edits = append(edits, e)
			at = end
		}
		var want []byte
		at = 0
		for _, e := range edits {
			want = append(want, env[at:e.start]...)
			if e.insert {
				want = append(want, base64.StdEncoding.EncodeToString(e.part)...)
			}
			at = e.end
		}
		want = append(want, env[at:]...)
		r, err := newStream(env, edits)
		if err != nil {
			t.Fatal(err)
		}
		if err := iotest.TestReader(r, want); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(env, before) || !bytes.Equal(part, partBefore) {
			t.Fatal("the stream wrote its input")
		}
		if len(edits) == 0 {
			r, _ := newStream(env, nil)
			got, _ := io.ReadAll(r)
			if !bytes.Equal(got, env) {
				t.Fatal("without edits the stream differs from the envelope")
			}
		}
	})
}
