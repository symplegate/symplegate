// Package report writes findings in the output formats of spec 001: text and
// JSON. It receives findings that are already sorted.
package report

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/andreaseri/gatewright/internal/finding"
)

// Summary is the last part of a report.
type Summary struct {
	Errors   int
	Warnings int
	// Files counts the resource files and -f inputs in scope.
	Files int
}

// NewSummary counts the findings; info findings are not counted.
func NewSummary(fs []finding.Finding, files int) Summary {
	c := finding.Count(fs)
	return Summary{Errors: c.Errors, Warnings: c.Warnings, Files: files}
}

// WriteText writes one line per finding and the summary line.
func WriteText(w io.Writer, fs []finding.Finding, s Summary) error {
	for _, f := range fs {
		if _, err := fmt.Fprintf(w, "%s:%d:%d: %s %s %s\n", f.File, f.Line, f.Column, f.Severity, f.Code, f.Message); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "%s, %s in %s\n",
		count(s.Errors, "error"), count(s.Warnings, "warning"), count(s.Files, "file"))
	return err
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

type jsonFinding struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Message  string `json:"message"`
}

type jsonSummary struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
	Files    int `json:"files"`
}

type jsonReport struct {
	Findings []jsonFinding `json:"findings"`
	Summary  jsonSummary   `json:"summary"`
}

// WriteJSON writes the report as JSON: indented by two spaces, keys in the
// order of the spec, findings as [] when there are none, and <, > and & not
// escaped.
func WriteJSON(w io.Writer, fs []finding.Finding, s Summary) error {
	r := jsonReport{
		Findings: make([]jsonFinding, 0, len(fs)),
		Summary:  jsonSummary(s),
	}
	for _, f := range fs {
		r.Findings = append(r.Findings, jsonFinding{
			Code:     string(f.Code),
			Severity: f.Severity.String(),
			File:     f.File,
			Line:     f.Line,
			Column:   f.Column,
			Message:  f.Message,
		})
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}
