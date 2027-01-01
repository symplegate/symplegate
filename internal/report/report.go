// Package report writes findings in the output formats of spec 001: text,
// JSON and JUnit. It receives findings that are already sorted.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/symplegate/symplegate/internal/finding"
)

// Summary is the last part of a report.
type Summary struct {
	Errors   int
	Warnings int
	// Files are the paths of the resource files and -f inputs in scope,
	// sorted; summary.files counts them.
	Files []string
	// Scope is the parenthesis of the text summary, nil when neither
	// --group, -f, --changed-files nor --env is given.
	Scope *Scope
	// Rendered takes the place of Scope for spg render and spg bundle.
	Rendered *Rendered
	// Pushed takes the place of both for spg push.
	Pushed *Pushed
}

// Pushed says what spg push set or found in the registry (spec 005, Command:
// spg push, Output).
type Pushed struct {
	Digest string // of the bundle
	Tags   []string
}

// Rendered says what spg render rendered (spec 003, Command, Output) or spg
// bundle packed (spec 005, Command: spg bundle, Output).
type Rendered struct {
	Gateway     string
	Bundle      string // "" for a gateway without bundles
	Environment string
	Partial     bool // a preview
	// Revision and Digest are "" for spg render.
	Revision string
	Digest   string // of the bundle as an OCI artifact
	// Overrides are the files of the GatewayOverrides that spg workload
	// render merged, in the order of merging.
	Overrides []string
}

// text is the parenthesis of the summary line.
func (r *Rendered) text() string {
	parts := []string{"gateway: " + r.Gateway}
	if r.Bundle != "" {
		parts = append(parts, "bundle: "+r.Bundle)
	}
	parts = append(parts, "environment: "+r.Environment)
	if r.Partial {
		parts = append(parts, "partial")
	}
	if r.Digest != "" {
		parts = append(parts, "revision: "+r.Revision, "digest: "+r.Digest)
	}
	if len(r.Overrides) > 0 {
		parts = append(parts, "overrides: "+strings.Join(r.Overrides, ", "))
	}
	return "(" + strings.Join(parts, "; ") + ")"
}

// Scope describes what a run checked (spec 001, Output).
type Scope struct {
	// Groups are the --group values without a leading "/", Files the -f
	// inputs as findings write them, in the order given; Changed is true
	// with --changed-files.
	Groups  []string
	Files   []string
	Changed bool
	// Environments are the environments checked for at least one unit in
	// scope, sorted; AllEnvironments is true if that is every Environment.
	Environments    []string
	AllEnvironments bool
}

// NewSummary counts the findings; info findings are not counted.
func NewSummary(fs []finding.Finding, files []string, scope *Scope) Summary {
	c := finding.Count(fs)
	return Summary{Errors: c.Errors, Warnings: c.Warnings, Files: files, Scope: scope}
}

// WriteText writes one line per finding and the summary line.
func WriteText(w io.Writer, fs []finding.Finding, s Summary) error {
	for _, f := range fs {
		if _, err := fmt.Fprintln(w, Line(f)); err != nil {
			return err
		}
	}
	line := fmt.Sprintf("%s, %s in %s",
		Count(s.Errors, "error"), Count(s.Warnings, "warning"), Count(len(s.Files), "file"))
	switch {
	case s.Pushed != nil:
		line += " (digest: " + s.Pushed.Digest + "; tags: " + strings.Join(s.Pushed.Tags, ", ") + ")"
	case s.Rendered != nil:
		line += " " + s.Rendered.text()
	case s.Scope != nil:
		line += " " + s.Scope.text()
	}
	_, err := fmt.Fprintln(w, OneLine(line))
	return err
}

// Line writes a finding as a line of the text output.
func Line(f finding.Finding) string {
	return OneLine(fmt.Sprintf("%s:%d:%d: %s %s %s", f.File, f.Line, f.Column, f.Severity, f.Code, f.Message))
}

// OneLine writes control characters and line separators as escapes, so that
// a name with a line break in it stays on its line.
func OneLine(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s) // a byte that is no UTF-8 stays as it is
		if unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp) {
			b.WriteString(strings.Trim(strconv.QuoteRuneToASCII(r), "'"))
		} else {
			b.WriteString(s[:n])
		}
		s = s[n:]
	}
	return b.String()
}

// text is the parenthesis of the summary line: (scope: <scope>;
// environments: <environments>).
func (s *Scope) text() string {
	var parts []string
	if len(s.Groups) > 0 {
		groups := slices.Clone(s.Groups)
		slices.Sort(groups)
		parts = append(parts, "groups "+strings.Join(slices.Compact(groups), ", "))
	}
	if len(s.Files) > 0 {
		var files []string
		for _, f := range s.Files {
			if !slices.Contains(files, f) {
				files = append(files, f)
			}
		}
		parts = append(parts, "files "+strings.Join(files, ", "))
	}
	if s.Changed {
		parts = append(parts, "changed files")
	}
	scope := "all"
	if len(parts) > 0 {
		scope = strings.Join(parts, ", ")
	}
	envs := "none"
	switch {
	case s.AllEnvironments:
		envs = "all"
	case len(s.Environments) > 0:
		envs = strings.Join(s.Environments, ", ")
	}
	return "(scope: " + scope + "; environments: " + envs + ")"
}

// Count writes a number with its noun, in the plural unless it is 1.
func Count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// JSONFinding is a finding in the JSON output.
type JSONFinding struct {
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
	Findings  []JSONFinding `json:"findings"`
	Summary   jsonSummary   `json:"summary"`
	Digest    string        `json:"digest,omitempty"`
	Tags      []string      `json:"tags,omitempty"`
	Overrides []string      `json:"overrides,omitempty"`
}

// WriteJSON writes the report as JSON: indented by two spaces, keys in the
// order of the spec, findings as [] when there are none, and <, > and & not
// escaped.
func WriteJSON(w io.Writer, fs []finding.Finding, s Summary) error {
	out := jsonReport{
		Findings: JSONFindings(fs),
		Summary:  jsonSummary{Errors: s.Errors, Warnings: s.Warnings, Files: len(s.Files)},
	}
	if s.Rendered != nil {
		out.Digest, out.Overrides = s.Rendered.Digest, s.Rendered.Overrides
	}
	if s.Pushed != nil {
		out.Digest, out.Tags = s.Pushed.Digest, s.Pushed.Tags
	}
	return EncodeJSON(w, out)
}

// JSONFindings returns findings in the form in which the JSON output holds
// them, for EncodeJSON.
func JSONFindings(fs []finding.Finding) []JSONFinding {
	out := make([]JSONFinding, 0, len(fs))
	for _, f := range fs {
		out = append(out, JSONFinding{
			Code:     string(f.Code),
			Severity: f.Severity.String(),
			File:     f.File,
			Line:     f.Line,
			Column:   f.Column,
			Message:  f.Message,
		})
	}
	return out
}

// EncodeJSON writes a value in the layout of every JSON output: indented by
// two spaces, <, > and & not escaped, with a line feed at the end.
func EncodeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
