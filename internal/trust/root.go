package trust

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// RootProblem is why a file is not a Sigstore trusted root, RootOK if it
// is one.
type RootProblem int

const (
	// RootOK means the file has the structure of a trusted root.
	RootOK RootProblem = iota
	// RootBOM is a file that starts with a byte-order mark.
	RootBOM
	// RootJSON is a file that is not valid JSON, such as YAML or an empty
	// file.
	RootJSON
	// RootDuplicateKey is an object, at any depth, with a key twice.
	RootDuplicateKey
	// RootTrailing is a file with a value after the first.
	RootTrailing
	// RootNotObject is a JSON value that is not an object.
	RootNotObject
	// RootMediaType is a mediaType that is missing, not a string, or does
	// not start with the media type of a trusted root, in that letter case.
	RootMediaType
	// RootAuthorities is a certificateAuthorities that is missing or not a
	// non-empty list.
	RootAuthorities
)

// rootMediaType is the start of the media type of a Sigstore trusted root.
const rootMediaType = "application/vnd.dev.sigstore.trustedroot"

// CheckTrustedRoot checks the structure of a Sigstore trusted root (spec
// 001, Trust): one JSON object, read strictly, whose mediaType starts with
// the trusted root's media type and whose certificateAuthorities is a
// non-empty list. The items of the list are not checked.
func CheckTrustedRoot(data []byte) RootProblem {
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		return RootBOM
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if p := strictValue(dec); p != RootOK {
		return p
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			return RootTrailing
		}
		return RootJSON
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return RootJSON
	}
	m, ok := v.(map[string]any)
	if !ok {
		return RootNotObject
	}
	if mt, ok := m["mediaType"].(string); !ok || !strings.HasPrefix(mt, rootMediaType) {
		return RootMediaType
	}
	if cas, ok := m["certificateAuthorities"].([]any); !ok || len(cas) == 0 {
		return RootAuthorities
	}
	return RootOK
}

// strictValue reads one JSON value token by token and reports a syntax
// error or a key that an object holds twice, compared after its escapes
// are decoded.
func strictValue(dec *json.Decoder) RootProblem {
	tok, err := dec.Token()
	if err != nil {
		return RootJSON
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return RootOK
	}
	switch d {
	case '{':
		keys := map[string]bool{}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return RootJSON
			}
			key, _ := k.(string)
			if keys[key] {
				return RootDuplicateKey
			}
			keys[key] = true
			if p := strictValue(dec); p != RootOK {
				return p
			}
		}
	case '[':
		for dec.More() {
			if p := strictValue(dec); p != RootOK {
				return p
			}
		}
	default:
		return RootJSON
	}
	if _, err := dec.Token(); err != nil { // the closing delimiter
		return RootJSON
	}
	return RootOK
}
