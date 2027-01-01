package oas

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"errors"
	"hash/maphash"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/symplegate/symplegate/internal/oasload"
)

// MaxDepth is the deepest nesting of arrays and objects in a body (spec 010,
// Memory).
const MaxDepth = 100

// The rules of a body that is no strict JSON. A violation names no place:
// the place could hold a name that the document does not declare.
const (
	RuleSyntax        = "syntax"
	RuleDuplicateName = "duplicateName"
	RuleUTF8          = "utf8"
	RuleByteOrderMark = "byteOrderMark"
	RuleTrailingData  = "trailingData"
	RuleDepth         = "depth"
	RuleNumber        = "number"
)

var byteOrderMark = []byte("\xef\xbb\xbf")

// ScanJSON checks that body holds exactly one JSON value and counts its
// values: names, scalars and brackets (spec 010, Memory). It refuses what
// RFC 8259 does not allow, and also duplicate names, also two names of one
// object that are the same under Unicode case folding, invalid UTF-8,
// unpaired surrogates, a byte order mark and data after the value, because
// parsers treat these differently and the backend could read something else
// than what was checked. A number outside the range of float64 is refused too:
// the check reads numbers as float64, and an exact large number could cost
// it seconds (spec 010, JSON numbers). Nesting deeper than MaxDepth is
// request_too_complex. ScanJSON reads body in place and holds 12 bytes for
// each name of the objects it is in; names that repeat end it before these
// are twice those of distinct names (names).
func ScanJSON(body []byte) (values int64, v *Violation) {
	invalid := func(rule string) (int64, *Violation) {
		return 0, &Violation{Code: CodeInvalid, Status: 400, In: InBody, Rule: rule}
	}
	switch {
	case bytes.HasPrefix(body, byteOrderMark):
		return invalid(RuleByteOrderMark)
	case !utf8.Valid(body):
		return invalid(RuleUTF8)
	}
	// The names are checked by names, which finds the exact duplicates
	// as well. The decoder reads a bytes.Buffer in place; from any other
	// reader it would copy a long string into a buffer of its own, which
	// took 29 MB for a string of 8 MB.
	d := jsontext.NewDecoder(bytes.NewBuffer(body), jsontext.AllowDuplicateNames(true))
	ns := names{body: body, next: firstChunk}
	// For each open array -1, for each open object the number of its names
	// and values so far: a string at an even number is a name.
	var levels []int32
	for {
		start := d.InputOffset()
		t, err := d.ReadToken()
		if err != nil { // io.EOF before a value, too
			return invalid(RuleSyntax)
		}
		values++
		k := t.Kind()
		name := false
		if l := len(levels) - 1; l >= 0 && levels[l] >= 0 && k != '}' {
			name = levels[l]%2 == 0
			levels[l]++
		}
		switch k {
		case '{', '[':
			if len(levels) == MaxDepth {
				return 0, &Violation{Code: CodeTooComplex, Status: 400, In: InBody, Rule: RuleDepth}
			}
			if k == '[' {
				levels = append(levels, -1)
				break
			}
			levels = append(levels, 0)
			ns.open()
		case '}', ']':
			levels = levels[:len(levels)-1]
			if k == '}' && !ns.close() {
				return invalid(RuleDuplicateName)
			}
		case '"':
			if name {
				ns.add(int(start), int(d.InputOffset()))
				if !ns.grown() {
					return invalid(RuleDuplicateName)
				}
			}
		case '0':
			if _, err := strconv.ParseFloat(t.String(), 64); err != nil {
				return invalid(RuleNumber)
			}
		}
		if len(levels) == 0 {
			break
		}
	}
	// The decoder reads a stream of values: anything but white space after
	// the first one is trailing data.
	if _, err := d.ReadToken(); err != io.EOF {
		return invalid(RuleTrailingData)
	}
	return values, nil
}

// names finds two names of one object that are the same under Unicode case
// folding (spec 010, JSON syntax; decided, Andreas, 2026-12-28). For each
// name of the objects that the scan is in, it keeps a 64-bit hash of the
// folded name and the offset of the name in the body, 12 bytes whatever the
// length of the name. Two names with the same hash are compared by their
// folded forms, read again from the body. The seed of the hash is random,
// so a request cannot choose names whose hashes collide. The entries lie in
// chunks, each twice the size of the one before up to a limit, which are
// kept from object to object and never copied: a body of many small objects
// costs no allocation per name, and one large object no copy of its
// entries. A name is folded rune by rune as it is read from the body, so no
// name is ever copied, however long.
type names struct {
	body   []byte
	chunks [][]nameEntry
	bases  []int         // the index of the first entry of each chunk
	n      int           // the entries in use
	starts []int         // for each open object, its first entry
	parts  [][]nameEntry // the parts of the object being closed
	run    []nameEntry   // distinct names with the same hash
	next   int           // the entries in use at which grown compares
}

// nameEntry is a name: the hash of its folded form and the offset of its
// opening quote. A body has far fewer than 4 GiB: it is collected in
// memory, within the size limit that the platform caps (spec 003).
type nameEntry struct{ hi, lo, at uint32 }

func (e nameEntry) hash() uint64 { return uint64(e.hi)<<32 | uint64(e.lo) }

func compareHash(a, b nameEntry) int { return cmp.Compare(a.hash(), b.hash()) }

// The first chunk holds 1024 names, the largest 65,536: one object of 8 MB
// has at most a few dozen chunks to merge.
const (
	firstChunk = 1 << 10
	lastChunk  = 1 << 16
)

var nameSeed = maphash.MakeSeed()

// nameHashMask lets a test make the hashes of all names collide.
var nameHashMask = ^uint64(0)

func (ns *names) open() { ns.starts = append(ns.starts, ns.n) }

// add adds the name that body[start:end] holds: the bytes since the
// previous token, which may start with white space and a comma.
func (ns *names) add(start, end int) {
	at := start + bytes.IndexByte(ns.body[start:end], '"')
	raw := ns.body[at:end]
	var h maphash.Hash
	h.SetSeed(nameSeed)
	var buf [128]byte
	b := buf[:0]
	if plain := raw[1 : len(raw)-1]; asciiWithoutEscapes(plain) {
		for _, c := range plain {
			if len(b) == cap(b) {
				h.Write(b)
				b = b[:0]
			}
			b = append(b, byte(oasload.FoldRune(rune(c))))
		}
	} else {
		for r := (runeReader{raw: raw, i: 1}); ; {
			c, ok := r.next()
			if !ok {
				break
			}
			if len(b) > cap(b)-utf8.UTFMax {
				h.Write(b)
				b = b[:0]
			}
			b = utf8.AppendRune(b, oasload.FoldRune(c))
		}
	}
	h.Write(b)
	sum := h.Sum64() & nameHashMask
	last := len(ns.chunks) - 1
	if last < 0 || ns.n == ns.bases[last]+len(ns.chunks[last]) {
		size := firstChunk
		if last >= 0 {
			size = min(2*len(ns.chunks[last]), lastChunk)
		}
		ns.chunks, ns.bases = append(ns.chunks, make([]nameEntry, size)), append(ns.bases, ns.n)
		last++
	}
	// The chunk of the next entry: the last one, or one before it that an
	// object closed has emptied.
	c := last
	for ns.bases[c] > ns.n {
		c--
	}
	ns.chunks[c][ns.n-ns.bases[c]] = nameEntry{uint32(sum >> 32), uint32(sum), uint32(at)}
	ns.n++
}

func asciiWithoutEscapes(b []byte) bool {
	for _, c := range b {
		if c == '\\' || c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// close ends the innermost object and reports whether its names are
// distinct once folded.
func (ns *names) close() bool {
	first := ns.starts[len(ns.starts)-1]
	ns.starts = ns.starts[:len(ns.starts)-1]
	ok := ns.distinct(first, ns.n)
	ns.n = first
	return ok
}

// grown reports whether the names of each open object are distinct once
// folded, so far. It compares them each time the entries in use reach twice
// their number at the last comparison, from firstChunk on: names that repeat
// end the scan before the entries grow beyond twice those of distinct names,
// also in objects that have not closed yet. The comparisons cost at most
// twice those of the closes.
func (ns *names) grown() bool {
	if ns.n < ns.next {
		return true
	}
	ns.next = 2 * ns.n
	for i, first := range ns.starts {
		end := ns.n
		if i+1 < len(ns.starts) {
			end = ns.starts[i+1]
		}
		if !ns.distinct(first, end) {
			return false
		}
	}
	return true
}

// distinct reports whether the names of the entries from first to end are
// distinct once folded. It sorts the entries in place.
func (ns *names) distinct(first, end int) bool {
	ns.parts = ns.parts[:0]
	for c := len(ns.chunks) - 1; c >= 0 && ns.bases[c]+len(ns.chunks[c]) > first; c-- {
		if lo, hi := max(first-ns.bases[c], 0), min(end-ns.bases[c], len(ns.chunks[c])); lo < hi {
			ns.parts = append(ns.parts, ns.chunks[c][lo:hi])
		}
	}
	count := end - first
	if count <= 8 {
		// A small object compares each pair, which is faster than sorting.
		var small [8]nameEntry
		list := small[:0]
		for _, part := range ns.parts {
			list = append(list, part...)
		}
		for i := 1; i < len(list); i++ {
			for j := range i {
				if list[i].hash() == list[j].hash() && ns.same(list[i], list[j]) {
					return false
				}
			}
		}
		return true
	}
	// Each part is sorted by hash, and the parts are merged, so that equal
	// hashes meet.
	h := ns.parts
	for _, part := range h {
		slices.SortFunc(part, compareHash)
	}
	down := func(i int) {
		for {
			least, l, r := i, 2*i+1, 2*i+2
			if l < len(h) && h[l][0].hash() < h[least][0].hash() {
				least = l
			}
			if r < len(h) && h[r][0].hash() < h[least][0].hash() {
				least = r
			}
			if least == i {
				return
			}
			h[i], h[least] = h[least], h[i]
			i = least
		}
	}
	for i := len(h)/2 - 1; i >= 0; i-- {
		down(i)
	}
	// Each entry is compared with the entries before it that have its hash
	// as it joins them, so a name that repeats ends the scan at its second
	// entry; the run holds only distinct names whose hashes collide.
	ns.run = ns.run[:0]
	for len(h) > 0 {
		e := h[0][0]
		if h[0] = h[0][1:]; len(h[0]) == 0 {
			h[0] = h[len(h)-1]
			h = h[:len(h)-1]
		}
		down(0)
		if len(ns.run) > 0 && ns.run[0].hash() != e.hash() {
			ns.run = ns.run[:0]
		}
		for _, r := range ns.run {
			if ns.same(r, e) {
				return false
			}
		}
		ns.run = append(ns.run, e)
	}
	return true
}

// same reports whether two names are the same once folded. It reads them
// again from the body, rune by rune; their hashes are equal, which is rare
// unless they are the same.
func (ns *names) same(a, b nameEntry) bool {
	ra, rb := runeReader{raw: ns.body[a.at:], i: 1}, runeReader{raw: ns.body[b.at:], i: 1}
	for {
		x, okA := ra.next()
		y, okB := rb.next()
		if okA != okB || okA && oasload.FoldRune(x) != oasload.FoldRune(y) {
			return false
		}
		if !okA {
			return true
		}
	}
}

// decodeJSON decodes a body that ScanJSON has accepted as json.Unmarshal
// does into an any: an object as a map[string]any, an array as an []any, a
// number as a float64. Unlike json.Unmarshal, it builds a string or a name
// with an escape in one allocation. Go unquotes such a string into a buffer
// and copies the buffer into the string: a string of 8 MB with an escape
// needed 16.8 MB, and 32,768 objects next to it up to 98.6 % of their
// reserve on the CI runner (spec 010, Memory). The decoder reads body in
// place, and the depth that ScanJSON allows bounds the recursion.
func decodeJSON(body []byte) (any, error) {
	d := jsontext.NewDecoder(bytes.NewBuffer(body), jsontext.AllowDuplicateNames(true))
	v, err := decodeValue(d)
	if err != nil {
		return nil, err
	}
	if _, err := d.ReadToken(); err != io.EOF {
		return nil, errTrailingData
	}
	return v, nil
}

var errTrailingData = errors.New("oas: data after the JSON value")

// decodeValue decodes the next value of d.
func decodeValue(d *jsontext.Decoder) (any, error) {
	switch d.PeekKind() {
	case '{':
		if _, err := d.ReadToken(); err != nil {
			return nil, err
		}
		m := map[string]any{}
		for d.PeekKind() == '"' {
			name, err := d.ReadValue()
			if err != nil {
				return nil, err
			}
			v, err := decodeValue(d)
			if err != nil {
				return nil, err
			}
			m[unquote(name)] = v
		}
		_, err := d.ReadToken()
		return m, err
	case '[':
		if _, err := d.ReadToken(); err != nil {
			return nil, err
		}
		a := []any{}
		for k := d.PeekKind(); k != ']' && k != 0; k = d.PeekKind() {
			v, err := decodeValue(d)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		_, err := d.ReadToken()
		return a, err
	}
	raw, err := d.ReadValue()
	if err != nil {
		return nil, err
	}
	switch raw[0] {
	case '"':
		return unquote(raw), nil
	case 'n':
		return nil, nil
	case 't':
		return true, nil
	case 'f':
		return false, nil
	}
	return strconv.ParseFloat(string(raw), 64)
}

// unquote gives the string of a JSON string that the decoder has accepted,
// in one allocation.
func unquote(raw []byte) string {
	in := raw[1 : len(raw)-1]
	i := bytes.IndexByte(in, '\\')
	if i < 0 {
		return string(in)
	}
	var sb strings.Builder
	sb.Grow(len(in))
	for i >= 0 {
		sb.Write(in[:i])
		r := runeReader{raw: in, i: i}
		c, _ := r.next()
		sb.WriteRune(c)
		in = in[r.i:]
		i = bytes.IndexByte(in, '\\')
	}
	sb.Write(in)
	return sb.String()
}

// runeReader reads the runes of a JSON string that the decoder has
// accepted, from raw[i], which follows the opening quote, to the closing
// quote: an escape gives the rune it stands for, a pair of escaped
// surrogates one rune.
type runeReader struct {
	raw []byte
	i   int
}

// next gives the next rune, or false at the closing quote.
func (r *runeReader) next() (rune, bool) {
	switch c := r.raw[r.i]; {
	case c == '"':
		return 0, false
	case c == '\\':
		e := r.raw[r.i+1]
		if e != 'u' {
			r.i += 2
			return unescaped[e], true
		}
		c1 := hex4(r.raw[r.i+2:])
		r.i += 6
		if utf16.IsSurrogate(c1) {
			// The decoder refuses an unpaired surrogate.
			c2 := hex4(r.raw[r.i+2:])
			r.i += 6
			return utf16.DecodeRune(c1, c2), true
		}
		return c1, true
	case c < utf8.RuneSelf:
		r.i++
		return rune(c), true
	}
	c, size := utf8.DecodeRune(r.raw[r.i:])
	r.i += size
	return c, true
}

// unescaped gives the rune of each escape of JSON but \u.
var unescaped = [256]rune{'"': '"', '\\': '\\', '/': '/', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t'}

// hex4 reads the four hexadecimal digits of a \u escape.
func hex4(b []byte) rune {
	var r rune
	for _, c := range b[:4] {
		switch {
		case '0' <= c && c <= '9':
			c -= '0'
		case 'a' <= c && c <= 'f':
			c -= 'a' - 10
		default:
			c -= 'A' - 10
		}
		r = r<<4 | rune(c)
	}
	return r
}
