// Package mimeparts splits a MIME multipart body by one strict grammar
// (spec 010, MTOM and Multipart), so that no backend can read other parts
// from the same bytes. Both validators import it: the WSDL validator for the
// multipart/related package of MTOM, the OpenAPI validator for a
// multipart/form-data body. mime/multipart accepts more (FuzzSplit compares
// the two). The splitter decodes no part and copies nothing: it gives each
// part as offsets into the body.
package mimeparts

import (
	"bytes"
	"strings"
)

// The fixed limits of a body (spec 010, Memory): 100 parts, and 16 KiB of
// headers per part. A boundary has at most 70 characters (RFC 2046, 5.1.1).
const (
	MaxParts       = 100
	MaxHeaderBytes = 16 << 10
	MaxBoundary    = 70
)

var (
	crlf  = []byte("\r\n")
	dash2 = []byte("--")
)

// Part is one part of a body, as offsets into the body: its header block,
// with the empty line that ends it, runs from Start to Data, its data from
// Data to End. The CRLF after the data belongs to the next delimiter.
type Part struct {
	Start, Data, End int
}

// Headers returns the header block of a part, with the empty line that ends
// it. The capacity ends with it, so that no append can write the body.
func (p Part) Headers(body []byte) []byte { return body[p.Start:p.Data:p.Data] }

// Bytes returns the data of a part. The capacity ends with it, so that no
// append can write the body.
func (p Part) Bytes(body []byte) []byte { return body[p.Data:p.End:p.End] }

// Outside says what a body may hold before its first delimiter and after its
// closing one.
type Outside uint8

const (
	// OnlyCRLF allows empty lines alone, as MTOM does (spec 010, MTOM).
	OnlyCRLF Outside = iota
	// WhiteSpace allows lines of spaces and tabs before the first delimiter,
	// and spaces, tabs and line ends after the closing one, as a
	// multipart/form-data body does (spec 010, Multipart). The first
	// delimiter still starts a line: mime/multipart skips a line of the
	// preamble that does not start with it, so it would read other parts
	// after " --b".
	WhiteSpace
)

// Rule is a rule of the splitter. Its String is the name that both
// validators give it (spec 010, Errors).
type Rule uint8

const (
	// Syntax is a fault of the grammar.
	Syntax Rule = iota + 1
	// Parts is a body of more than MaxParts parts.
	Parts
	// HeaderSize is a header block of more than MaxHeaderBytes.
	HeaderSize
)

func (r Rule) String() string {
	switch r {
	case Syntax:
		return "syntax"
	case Parts:
		return "parts"
	case HeaderSize:
		return "headerSize"
	}
	return ""
}

// A Fault is a body that Split refuses: the rule it breaks and the number of
// the part it breaks it in, counted from 1. Part is 0 for the body outside
// its parts, and for Parts, a fault of the whole body.
type Fault struct {
	Rule Rule
	Part int
}

// ValidBoundary reports whether a boundary has 1 to 70 characters of RFC
// 2046 and does not end with a space.
func ValidBoundary(b string) bool {
	if len(b) == 0 || len(b) > MaxBoundary || b[len(b)-1] == ' ' {
		return false
	}
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case strings.IndexByte("'()+_,-./:=? ", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// Split splits a body with a boundary that ValidBoundary accepts. The
// grammar is RFC 2046's with every option closed:
//
//	body      = preamble "--" boundary *( CRLF part CRLF "--" boundary ) "--" epilogue
//	part      = *( name ":" value CRLF ) CRLF data
//	preamble  = *CRLF              ; OnlyCRLF
//	          / *( *WSP CRLF )     ; WhiteSpace
//	epilogue  = *CRLF              ; OnlyCRLF
//	          / *( WSP / CRLF )    ; WhiteSpace
//
// WSP is a space or a tab. Only CRLF ends a line, so a bare LF or CR is a
// syntax error. A header line starts with neither a space nor a tab (no
// folding); its name has token characters only and its value no control
// character but the tab. The delimiter "--" boundary occurs nowhere else in
// the body: not in the data, not in a header, not after padding. A part's
// header block holds at most 16 KiB, and the body at most 100 parts, both
// checked before the part is read further. each gets every part in order,
// before Split reads the next; Split reads no header value and allocates
// nothing but its Fault.
func Split(body []byte, boundary string, outside Outside, each func(Part)) *Fault {
	var buf [2 + MaxBoundary]byte
	dash := append(append(buf[:0], dash2...), boundary...)
	i := preamble(body, outside)
	if !bytes.HasPrefix(body[i:], dash) {
		return &Fault{Rule: Syntax} // content in the preamble
	}
	for n := 1; ; n++ {
		i += len(dash)
		if bytes.HasPrefix(body[i:], dash2) {
			if epilogue(body, i+2, outside) != len(body) {
				return &Fault{Rule: Syntax} // content in the epilogue
			}
			return nil
		}
		if !bytes.HasPrefix(body[i:], crlf) {
			return &Fault{Rule: Syntax, Part: n} // padding, or another character after the delimiter
		}
		if n > MaxParts {
			return &Fault{Rule: Parts}
		}
		i += 2
		data, f := headerBlock(body, i, n)
		if f != nil {
			return f
		}
		if bytes.Contains(body[i:data], dash) {
			return &Fault{Rule: Syntax, Part: n}
		}
		j := bytes.Index(body[data:], dash)
		if j < 2 || body[data+j-2] != '\r' || body[data+j-1] != '\n' {
			return &Fault{Rule: Syntax, Part: n} // no closing delimiter, or the delimiter inside the data
		}
		each(Part{Start: i, Data: data, End: data + j - 2})
		i = data + j
	}
}

// preamble returns the offset after the lines that may stand before the
// first delimiter.
func preamble(body []byte, outside Outside) int {
	for i := 0; ; {
		j := i
		if outside == WhiteSpace {
			for j < len(body) && wsp(body[j]) {
				j++
			}
		}
		if !bytes.HasPrefix(body[j:], crlf) {
			return i
		}
		i = j + 2
	}
}

// epilogue returns the offset after what may follow the closing delimiter
// from body[i] on.
func epilogue(body []byte, i int, outside Outside) int {
	for i < len(body) {
		switch {
		case bytes.HasPrefix(body[i:], crlf):
			i += 2
		case outside == WhiteSpace && wsp(body[i]):
			i++
		default:
			return i
		}
	}
	return i
}

func wsp(c byte) bool { return c == ' ' || c == '\t' }

// headerBlock checks the header block of part n that starts at body[start]
// and returns the offset after the empty line that ends it.
func headerBlock(body []byte, start, n int) (int, *Fault) {
	limit := min(len(body), start+MaxHeaderBytes)
	for i := start; ; {
		j := bytes.IndexByte(body[i:limit], '\n')
		if j < 0 {
			if limit < len(body) {
				return 0, &Fault{Rule: HeaderSize, Part: n}
			}
			return 0, &Fault{Rule: Syntax, Part: n}
		}
		if j == 0 || body[i+j-1] != '\r' {
			return 0, &Fault{Rule: Syntax, Part: n} // a bare LF
		}
		line := body[i : i+j-1]
		i += j + 1
		if len(line) == 0 {
			return i, nil
		}
		if !headerLine(line) {
			return 0, &Fault{Rule: Syntax, Part: n}
		}
	}
}

// headerLine reports whether a line without its CRLF is a header field
// that every parser reads alike: a name of token characters, a colon and
// a value of visible characters, spaces, tabs and bytes above ASCII, the
// first character no space or tab.
func headerLine(line []byte) bool {
	c := bytes.IndexByte(line, ':')
	if c <= 0 {
		return false
	}
	for _, b := range line[:c] {
		if !tchar(b) {
			return false
		}
	}
	for _, b := range line[c+1:] {
		if b < ' ' && b != '\t' || b == 0x7f {
			return false
		}
	}
	return true
}

// tchar reports whether c may stand in a token (RFC 9110, 5.6.2).
func tchar(c byte) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		return true
	}
	return strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
}

// EachHeader calls f with the name and the value of every line of a header
// block that Split accepted, the value without the spaces and tabs around
// it, as net/textproto reads it. It stops at the empty line that ends the
// block.
func EachHeader(block []byte, f func(name, value []byte)) {
	for {
		j := bytes.Index(block, crlf)
		if j <= 0 {
			return
		}
		line := block[:j]
		block = block[j+2:]
		if c := bytes.IndexByte(line, ':'); c > 0 {
			f(line[:c], bytes.Trim(line[c+1:], " \t"))
		}
	}
}
