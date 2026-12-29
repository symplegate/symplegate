package wsdl

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
)

// ctxReader returns the error of ctx before each Read once ctx is done. Both
// XML passes read through it, so a check ends at its time limit between two
// reads. The XSD library reads in windows of at most 64 KiB; the work on one
// value runs without a read and is bounded instead by the pattern limits and
// by the value work outside patterns.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// newStream returns the envelope as pass 2 reads it: the bytes of env with
// every edit cut out, and the base64 text of a part where an edit inserts
// one. The request itself stays unchanged: the parts are read, never
// copied. The edits must be sorted and disjoint; otherwise the stream would
// repeat or skip bytes, so newStream returns an error. The stream ends with
// io.EOF itself: a wrapped one would make the XSD library refuse a valid
// message (validation.read).
func newStream(env []byte, edits []edit) (io.Reader, error) {
	if len(edits) == 0 {
		return bytes.NewReader(env), nil
	}
	segments := make([]io.Reader, 0, len(edits)+1)
	at := 0
	for _, e := range edits {
		if e.start < at || e.end < e.start || e.end > len(env) {
			return nil, errors.New("the edits of pass 1 overlap or are out of order")
		}
		if e.start > at {
			segments = append(segments, bytes.NewReader(env[at:e.start]))
		}
		if e.insert {
			segments = append(segments, &b64Reader{src: e.part})
		}
		at = e.end
	}
	if at < len(env) {
		segments = append(segments, bytes.NewReader(env[at:]))
	}
	return io.MultiReader(segments...), nil
}

// b64Reader reads the standard base64 text of src, with padding and without
// line breaks, as XOP rebuilds the content of an element whose xop:Include
// names src (XOP 1.0, 3.2). It encodes into the buffer of each Read, so the
// text is never held whole.
type b64Reader struct {
	src  []byte
	buf  [4]byte
	pend []byte // encoded bytes of buf that a short Read left over
}

func (r *b64Reader) Read(p []byte) (int, error) {
	n := 0
	if len(r.pend) > 0 {
		c := copy(p, r.pend)
		r.pend = r.pend[c:]
		n += c
		p = p[c:]
	}
	if len(r.src) > 0 && len(p) >= 4 {
		in := min(len(p)/4*3, len(r.src))
		base64.StdEncoding.Encode(p, r.src[:in])
		c := base64.StdEncoding.EncodedLen(in)
		r.src = r.src[in:]
		n += c
		p = p[c:]
	}
	if n == 0 && len(r.src) > 0 && len(p) > 0 {
		// A Read of 1 to 3 bytes: encode one group and keep the rest.
		in := min(3, len(r.src))
		base64.StdEncoding.Encode(r.buf[:], r.src[:in])
		r.src = r.src[in:]
		c := copy(p, r.buf[:])
		r.pend = r.buf[c:]
		n += c
	}
	if n == 0 && len(p) > 0 {
		return 0, io.EOF
	}
	return n, nil
}
