package oas

import (
	"context"
	"strings"
	"unicode/utf8"
)

// paramsRule gives the rule of the first fault of the parameters of the
// Content-Type of a JSON, a form, a multipart or a text body (spec 010,
// Media types, Charsets by one list), "" for none: each must read as
// eachParam reads it, and none may be encoded. Go's mime package reads
// charset* as charset, Spring and Express as a parameter of its own name,
// so the two would judge other charsets. RuleSyntax stands for a fault
// without a rule of its own.
func paramsRule(contentType string) string {
	i := strings.IndexByte(contentType, ';')
	if i < 0 {
		return ""
	}
	var names [][]byte
	return eachParam([]byte(contentType[i:]), &names, false, encoded, func(_, _ []byte) string { return "" })
}

// contentTypeViolation is the 415 of a fault of the parameters of
// Content-Type: with the detail of its rule, or without one for a fault
// of the form that has no rule of its own (spec 010, rules, Without a
// switch).
func contentTypeViolation(rule string) *Violation {
	if rule == RuleSyntax {
		return unsupportedMediaType
	}
	return &Violation{Code: CodeMediaType, Status: 415, In: InHeader, At: "Content-Type", Rule: rule}
}

// RuleCharsetMissing is a text/plain body beyond ASCII that names no
// charset (spec 010, Text).
const RuleCharsetMissing = "charsetMissing"

// readText reads a text/plain body (spec 010, Text). With beyond, its
// charset, or the lack of one, lets it hold ASCII alone, and a byte of
// 0x80 or more is that 415; any other body must be valid UTF-8, or it
// breaks utf8.
func readText(body []byte, beyond *Violation) *Violation {
	switch {
	case beyond != nil && !asciiBytes(body):
		return beyond
	case !utf8.Valid(body):
		return invalidBody(CodeInvalid, RuleUTF8)
	}
	return nil
}

// checkText checks a text/plain body that meets a key of the text type
// (spec 010, Text): the reading, then the body as one string against the
// compiled schema, with the work bound of one value and its bytes. A key
// without a schema gets the reading alone.
func (c *Checker) checkText(ctx context.Context, f found, body []byte) (*Violation, error) {
	if v := readText(body, f.beyond); v != nil {
		return v, nil
	}
	sch := c.bodies.texts[f.mt]
	if sch == nil {
		return nil, nil
	}
	work := workBound(1, len(body))
	return c.bodies.validate(ctx, sch, nil, string(body), &work)
}
