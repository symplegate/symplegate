package oas

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"strconv"
	"unicode/utf8"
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
// RFC 8259 does not allow, and also duplicate names, invalid UTF-8, unpaired
// surrogates, a byte order mark and data after the value, because parsers
// treat these differently and the backend could read something else than
// what was checked. A number outside the range of float64 is refused too:
// the check reads numbers as float64, and an exact large number could cost
// it seconds (spec 010, JSON numbers). Nesting deeper than MaxDepth is
// request_too_complex. ScanJSON builds nothing.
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
	d := jsontext.NewDecoder(bytes.NewReader(body))
	for {
		t, err := d.ReadToken()
		switch {
		case errors.Is(err, jsontext.ErrDuplicateName):
			return invalid(RuleDuplicateName)
		case err != nil: // io.EOF before a value, too
			return invalid(RuleSyntax)
		}
		values++
		switch k := t.Kind(); {
		case (k == '{' || k == '[') && d.StackDepth() > MaxDepth:
			return 0, &Violation{Code: CodeTooComplex, Status: 400, In: InBody, Rule: RuleDepth}
		case k == '0':
			if _, err := strconv.ParseFloat(t.String(), 64); err != nil {
				return invalid(RuleNumber)
			}
		}
		if d.StackDepth() == 0 {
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
