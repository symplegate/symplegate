package report

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/finding"
)

// WriteJUnit writes the report of a command, e.g. spg validate, as JUnit XML
// (spec 001, Output): one testsuite, one testcase per counted file and per
// other file a finding points to, in path order, a failure per error, and
// warnings and info in system-out, one line each. There is no time, so the
// same run writes the same bytes.
func WriteJUnit(w io.Writer, command string, fs []finding.Finding, s Summary) error {
	byFile := map[string][]finding.Finding{}
	names := slices.Clone(s.Files)
	for _, f := range fs {
		if _, seen := byFile[f.File]; !seen && !slices.Contains(names, f.File) {
			names = append(names, f.File)
		}
		byFile[f.File] = append(byFile[f.File], f)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	failed := 0
	for _, n := range names {
		if slices.ContainsFunc(byFile[n], func(f finding.Finding) bool { return f.Severity == finding.Error }) {
			failed++
		}
	}
	var b bytes.Buffer
	b.WriteString(xml.Header)
	fmt.Fprintf(&b, "<testsuite name=\"%s\" tests=\"%d\" failures=\"%d\"", command, len(names), failed)
	if len(names) == 0 {
		b.WriteString("/>\n")
		_, err := w.Write(b.Bytes())
		return err
	}
	b.WriteString(">\n")
	for _, n := range names {
		fmt.Fprintf(&b, "  <testcase name=\"%s\" classname=\"%s\"", escape(n), command)
		var failures, out []string
		for _, f := range byFile[n] {
			if f.Severity == finding.Error {
				failures = append(failures, fmt.Sprintf("    <failure type=\"%s\" message=\"%s\"/>\n", escape(string(f.Code)), escape(fmt.Sprintf("%d:%d: %s", f.Line, f.Column, f.Message))))
			} else {
				out = append(out, escape(fmt.Sprintf("%d:%d: %s %s %s", f.Line, f.Column, f.Severity, f.Code, f.Message)))
			}
		}
		if len(failures) == 0 && len(out) == 0 {
			b.WriteString("/>\n")
			continue
		}
		b.WriteString(">\n")
		for _, f := range failures {
			b.WriteString(f)
		}
		if len(out) > 0 {
			b.WriteString("    <system-out>" + strings.Join(out, "\n") + "</system-out>\n")
		}
		b.WriteString("  </testcase>\n")
	}
	b.WriteString("</testsuite>\n")
	_, err := w.Write(b.Bytes())
	return err
}

// escape escapes a value for XML text and attributes: the markup
// characters, and tab, line feed and carriage return as character
// references, so that a value stays on its line; a character that XML 1.0
// cannot hold, or a byte that is not UTF-8, becomes U+FFFD.
func escape(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s)) // writes to a strings.Builder, which does not fail
	return b.String()
}
