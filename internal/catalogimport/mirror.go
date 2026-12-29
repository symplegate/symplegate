package catalogimport

import (
	"bytes"
	"fmt"
	"slices"
	"unicode/utf8"
)

// mirrored returns the file of the definition with to in place of from at the
// start of its image, and every other byte as it is (spec 014, Mirror). A
// Wasm policy has its image in implementation, a local service in local.
func (d Definition) mirrored(from, to string) ([]byte, error) {
	implementation := d.root.Get("spec").Get("implementation")
	image := implementation.Get("image")
	if image == nil {
		image = implementation.Get("local").Get("image")
	}
	if image == nil {
		return d.Data, nil
	}
	at := offset(d.Data, image.Line, image.Column)
	if c := d.Data[at]; c == '"' || c == '\'' {
		at++
	}
	if !bytes.HasPrefix(d.Data[at:], []byte(from+"/")) {
		return nil, fmt.Errorf("internal error: the image of %s@%s does not begin with %s", d.Name, d.Version, from)
	}
	return slices.Concat(d.Data[:at], []byte(to), d.Data[at+len(from):]), nil
}

// offset returns the place of a position in a text. Lines and columns begin
// at 1, and a column counts characters.
func offset(data []byte, line, column int) int {
	at := 0
	for ; line > 1; line-- {
		at += bytes.IndexByte(data[at:], '\n') + 1
	}
	for ; column > 1; column-- {
		_, n := utf8.DecodeRune(data[at:])
		at += n
	}
	return at
}
