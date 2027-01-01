package oas

import (
	"fmt"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/oasload"
)

// textDoc is the document of the text tests, for both versions.
const textDoc = `openapi: "%s.0"
info: { title: t, version: "1" }
paths:
  /text:
    post:
      requestBody:
        content:
          text/plain: { schema: { type: string, maxLength: 5 } }
      responses: { "204": { description: done } }
  /kinds:
    post:
      requestBody:
        content:
          text/plain; v=1: { schema: { type: string, format: date } }
          text/plain; v=2: { schema: { enum: [yes, no] } }
          text/plain; v=3: { schema: { type: string, pattern: "^[a-z]+$" } }
      responses: { "204": { description: done } }
  /raw:
    post:
      requestBody:
        content:
          text/plain: {}
      responses: { "204": { description: done } }
  /mixed:
    post:
      requestBody:
        content:
          "application/json, text/plain": { schema: { type: string, maxLength: 3 } }
      responses: { "204": { description: done } }
  /wild:
    post:
      requestBody:
        content:
          text/*: { schema: { type: string, maxLength: 1 } }
      responses: { "204": { description: done } }
`

// textCheckers loads the text document in both versions.
func textCheckers(t *testing.T) map[string]*Checker {
	t.Helper()
	out := map[string]*Checker{}
	for _, version := range []string{"3.0", "3.1"} {
		out[version] = checkerOf(t, fmt.Sprintf(textDoc, version), "")
	}
	return out
}

// text is a POST of a text/plain body, with the parameters of its
// Content-Type.
func text(target, body string, params ...string) Request {
	return send("POST", target, strings.Join(append([]string{oasload.TextType}, params...), "; "), body)
}

// A text/plain body is one string against its schema (spec 010, Text). Its
// charset follows the list: beyond ASCII it needs utf-8 or utf8, and
// any other name is 415, before the body is read.
func TestCheckText(t *testing.T) {
	run(t, textCheckers(t), []checkCase{
		{"a text", text("/text", "short"), "pass", "POST /text"},
		{"a text against its schema", text("/text", "far too long"), "request_invalid body: maxLength", ""},
		{"maxLength counts characters", text("/text", "\u00e9\u00e9\u00e9\u00e9\u00e9", "charset=utf-8"), "pass", ""},
		{"six characters", text("/text", "\u00e9\u00e9\u00e9\u00e9\u00e9\u00e9", "charset=utf-8"), "request_invalid body: maxLength", ""},
		{"a format", text("/kinds", "2024-02-29", "v=1"), "pass", ""},
		{"no date", text("/kinds", "2024-02-30", "v=1"), "request_invalid body: format", ""},
		{"an enum", text("/kinds", "yes", "v=2"), "pass", ""},
		{"no member of the enum", text("/kinds", "maybe", "v=2"), "request_invalid body: enum", ""},
		{"a pattern", text("/kinds", "abc", "v=3"), "pass", ""},
		{"no match", text("/kinds", "abc1", "v=3"), "request_invalid body: pattern", ""},
		// The charset list.
		{"utf-8", text("/text", "\u20ac", "charset=utf-8"), "pass", ""},
		{"UTF-8", text("/text", "\u20ac", "charset=UTF-8"), "pass", ""},
		{"utf8", text("/text", "\u20ac", "charset=Utf8"), "pass", ""},
		{"a quoted charset", text("/text", "\u20ac", `charset="utf-8"`), "pass", ""},
		{"beyond ASCII without a charset", text("/text", "\u20ac"), charsetMissing415, ""},
		{"ASCII without a charset", text("/text", "abc"), "pass", ""},
		{"us-ascii", text("/text", "abc", "charset=us-ascii"), "pass", ""},
		{"beyond ASCII under us-ascii", text("/text", "\u20ac", "charset=US-ASCII"), charset415, ""},
		{"iso-8859-1", text("/text", "abc", "charset=iso-8859-1"), "pass", ""},
		{"beyond ASCII under iso-8859-1", text("/text", "caf\xe9", "charset=ISO-8859-1"), charset415, ""},
		{"windows-1252", text("/text", "abc", "charset=windows-1252"), "pass", ""},
		{"beyond ASCII under windows-1252", text("/text", "\x80", "charset=windows-1252"), charset415, ""},
		{"another charset", text("/text", "abc", "charset=utf-16"), charset415, ""},
		{"utf-7", text("/text", "+ACI-", "charset=utf-7"), charset415, ""},
		{"a letter that folds to s", text("/text", "abc", "charset=u\u017f-ascii"), CodeMediaType, ""},
		{"an empty charset", text("/text", "abc", "charset="+`""`), charset415, ""},
		// The charset that a backend reads is the one judged: Go reads
		// charset* as charset, Spring and Express as a name of its own.
		{"an encoded charset", text("/text", "abc", "charset*=utf-8''utf-8"), "media_type_unsupported header Content-Type: encodedParameter", ""},
		{"an encoded charset next to one", text("/text", "\u20ac", "charset=utf-16", "charset*=utf-8''utf-8"), "media_type_unsupported header Content-Type: encodedParameter", ""},
		{"another encoded parameter", text("/text", "abc", "x*=y"), "media_type_unsupported header Content-Type: encodedParameter", ""},
		{"a charset twice", text("/text", "abc", "charset=utf-8", "charset=utf-8"), "media_type_unsupported header Content-Type: repeatedParameter", ""},
		{"an escape in a quoted charset", text("/text", "abc", `charset="utf\-8"`), "media_type_unsupported header Content-Type: quotedPair", ""},
		{"another parameter", text("/text", "abc", "format=flowed"), "pass", ""},
		// Only valid UTF-8, and a 415 before every fault of the body.
		{"no UTF-8", text("/text", "\xff", "charset=utf-8"), "request_invalid body: utf8", ""},
		{"no UTF-8 without a charset", text("/text", "\xff"), charsetMissing415, ""},
		{"no UTF-8 under another charset", text("/text", "\xff", "charset=utf-16"), charset415, ""},
		{"a 415 before the schema", text("/text", "far too long", "charset=utf-16"), charset415, ""},
		// A key without a schema reads the body and its charset.
		{"no schema", text("/raw", "far too long"), "pass", "POST /raw"},
		{"no schema, beyond ASCII", text("/raw", "\u20ac"), charsetMissing415, ""},
		{"no schema, another charset", text("/raw", "abc", "charset=utf-16"), charset415, ""},
		{"no schema, no UTF-8", text("/raw", "\xff", "charset=utf-8"), "request_invalid body: utf8", ""},
		// A key of JSON and text checks either with its one schema.
		{"text of a mixed key", text("/mixed", "abcd"), "request_invalid body: maxLength", "POST /mixed"},
		{"a short text of a mixed key", text("/mixed", "abc"), "pass", ""},
		{"JSON of a mixed key", post("/mixed", `"abcd"`), "request_invalid body: maxLength", ""},
		{"text that is no JSON", post("/mixed", `abc`), "request_invalid body: syntax", ""},
		// A wildcard key checks only JSON.
		{"text of a wildcard key", text("/wild", "far too long", "charset=utf-16"), "pass", "POST /wild"},
		{"JSON of a wildcard key", send("POST", "/wild", "text/json", `"ab"`), "request_invalid body: maxLength", ""},
	})
}

// Cost reads a text body and reserves 3 bytes for each byte, for one value;
// a key without a schema reserves nothing beyond the reading, and a fault
// of the reading gives no reserve.
func TestCheckTextCost(t *testing.T) {
	for version, c := range textCheckers(t) {
		for _, x := range []struct {
			r    Request
			cost Reserve
			want string
		}{
			{text("/text", "short"), Reserve{1, 15}, "pass"},
			{text("/text", "far too long"), Reserve{1, 36}, "pass"}, // the schema is Check's
			{text("/text", "\u20ac", "charset=utf-8"), Reserve{1, 9}, "pass"},
			{text("/raw", "far too long"), Reserve{}, "pass"},
			{text("/text", "\u20ac"), Reserve{}, charsetMissing415},
			{text("/text", "\xff", "charset=utf-8"), Reserve{}, "request_invalid body: utf8"},
			{text("/raw", "\xff", "charset=utf-8"), Reserve{}, "request_invalid body: utf8"},
			{text("/wild", "abc"), Reserve{}, "pass"},
		} {
			_, cost, v := c.Cost(&x.r)
			if got := describe(t, v); cost != x.cost || got != x.want {
				t.Errorf("%s: Cost(%s %q) = %+v, %s; want %+v, %s", version, x.r.Path, x.r.Body, cost, got, x.cost, x.want)
			}
		}
	}
}

// The check of a text spends the work bound of one value and its bytes,
// and its pattern counts the steps of its match on it (spec 010, Work per
// request).
func TestCheckTextWork(t *testing.T) {
	floor, perValue := bodyWorkFloor, bodyWorkPerValue
	t.Cleanup(func() { bodyWorkFloor, bodyWorkPerValue = floor, perValue })
	for version, c := range textCheckers(t) {
		long := text("/kinds", strings.Repeat("a", 1<<12), "v=3")
		bodyWorkFloor, bodyWorkPerValue = floor, perValue
		if _, got := outcome(t, c, long); got != "pass" {
			t.Errorf("%s: a long text: %s", version, got)
		}
		// One unit for the value and for each 16 bytes, 8 steps a unit:
		// the match takes a step for each byte at least.
		bodyWorkFloor, bodyWorkPerValue = 20, 1
		if _, got := outcome(t, c, long); got != "request_too_complex body: schemas" {
			t.Errorf("%s: a long text on a small bound: %s", version, got)
		}
		bodyWorkPerValue = 64
		if _, got := outcome(t, c, long); got != "pass" {
			t.Errorf("%s: a long text on a bound of its bytes: %s", version, got)
		}
		bodyWorkPerValue = 1
		if _, got := outcome(t, c, text("/kinds", "abc", "v=3")); got != "pass" {
			t.Errorf("%s: a short text on a small bound: %s", version, got)
		}
		// Without a floor, a text shorter than 16 bytes has the bound of
		// its one value.
		bodyWorkFloor, bodyWorkPerValue = 0, 64
		if _, got := outcome(t, c, text("/kinds", "abc", "v=3")); got != "pass" {
			t.Errorf("%s: a short text on the bound of one value: %s", version, got)
		}
	}
}
