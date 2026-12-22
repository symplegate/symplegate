package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/validate"
)

// emptyRepository returns a repository with an empty platform and no group,
// valid under the whole spec.
func emptyRepository(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, sub := range []string{"platform", "groups"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestValidateEmptyRepository(t *testing.T) {
	for _, tt := range []struct {
		format, want string
	}{
		{format: "text", want: "0 errors, 0 warnings in 0 files\n"},
		{format: "json", want: "{\n  \"findings\": [],\n  \"summary\": {\n    \"errors\": 0,\n    \"warnings\": 0,\n    \"files\": 0\n  }\n}\n"},
	} {
		var stdout, stderr bytes.Buffer
		exit := run([]string{"validate", emptyRepository(t), "--format", tt.format}, strings.NewReader(""), &stdout, &stderr)
		if exit != exitOK || stdout.String() != tt.want || stderr.Len() > 0 {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want 0, %q, nothing", tt.format, exit, stdout.String(), stderr.String(), tt.want)
		}
	}
}

func TestValidateWithoutPathUsesTheCurrentDirectory(t *testing.T) {
	t.Chdir(emptyRepository(t))
	var stdout, stderr bytes.Buffer
	if exit := run([]string{"validate"}, strings.NewReader(""), &stdout, &stderr); exit != exitOK || stderr.Len() > 0 {
		t.Errorf("exit %d, stderr %q; want 0 and nothing", exit, stderr.String())
	}
}

// Every case of exit code 2 prints nothing on stdout and one line on stderr.
func TestValidateExitCode2(t *testing.T) {
	dir := emptyRepository(t)
	file := filepath.Join(dir, "file.yaml")
	if err := os.WriteFile(file, []byte("a: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	unreadable := filepath.Join(dir, "unreadable")
	if err := os.Mkdir(unreadable, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(unreadable, 0o700) })

	tests := []struct {
		name   string
		args   []string
		stderr string
	}{
		{name: "missing path", args: []string{"validate", filepath.Join(dir, "missing")}, stderr: "gwr: cannot read the repository: "},
		{name: "path is a file", args: []string{"validate", file}, stderr: "gwr: cannot read the repository: "},
		{name: "two paths", args: []string{"validate", dir, dir}, stderr: "gwr: accepts at most 1 arg(s), received 2"},
		{name: "date that does not exist", args: []string{"validate", dir, "--now", "2027-02-30"}, stderr: `gwr: invalid value "2027-02-30" for --now`},
		{name: "date without leading zeros", args: []string{"validate", dir, "--now", "2027-1-5"}, stderr: `gwr: invalid value "2027-1-5" for --now`},
		{name: "not a date", args: []string{"validate", dir, "--now", "tomorrow"}, stderr: `gwr: invalid value "tomorrow" for --now`},
		{name: "unknown format", args: []string{"validate", dir, "--format", "xml"}, stderr: `gwr: invalid value "xml" for --format`},
		{name: "empty date", args: []string{"validate", dir, "--now", ""}, stderr: `gwr: invalid value "" for --now`},
		{name: "empty date with =", args: []string{"validate", dir, "--now="}, stderr: `gwr: invalid value "" for --now`},
		{name: "strict with a value", args: []string{"validate", dir, "--strict=maybe"}, stderr: "gwr: invalid argument"},
	}
	if os.Geteuid() != 0 { // root reads any directory
		tests = append(tests, struct {
			name   string
			args   []string
			stderr string
		}{name: "unreadable path", args: []string{"validate", unreadable}, stderr: "gwr: cannot read the repository: "})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exit := run(tt.args, strings.NewReader(""), &stdout, &stderr)
			got := stderr.String()
			if exit != exitUsage || stdout.Len() > 0 || !strings.HasPrefix(got, tt.stderr) || strings.Count(got, "\n") != 1 {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, one line starting with %q", exit, stdout.String(), got, tt.stderr)
			}
		})
	}
}

func TestFails(t *testing.T) {
	tests := []struct {
		counts finding.Counts
		strict bool
		want   bool
	}{
		{counts: finding.Counts{}, want: false},
		{counts: finding.Counts{Errors: 1}, want: true},
		{counts: finding.Counts{Warnings: 1}, want: false},
		{counts: finding.Counts{Warnings: 1}, strict: true, want: true},
		{counts: finding.Counts{Infos: 3}, strict: true, want: false},
	}
	for _, tt := range tests {
		if got := fails(tt.counts, tt.strict); got != tt.want {
			t.Errorf("fails(%+v, %v) = %v, want %v", tt.counts, tt.strict, got, tt.want)
		}
	}
}

func TestValidationDate(t *testing.T) {
	clock := time.Date(2027, 6, 1, 23, 30, 0, 0, time.FixedZone("UTC-2", -2*3600)) // 2027-06-02 01:30 UTC
	got, err := validationDate("", false, clock)
	if err != nil || !got.Equal(time.Date(2027, 6, 2, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("default: %v, %v; want 2027-06-02 in UTC", got, err)
	}
	got, err = validationDate("2027-05-31", true, clock)
	if err != nil || !got.Equal(time.Date(2027, 5, 31, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("--now 2027-05-31: %v, %v", got, err)
	}
}

// fakeRun replaces the pipeline for one test.
func fakeRun(t *testing.T, f func(validate.Options) (validate.Result, error)) {
	t.Helper()
	saved := runValidation
	runValidation = f
	t.Cleanup(func() { runValidation = saved })
}

func returning(fs ...finding.Finding) func(validate.Options) (validate.Result, error) {
	return func(validate.Options) (validate.Result, error) {
		return validate.Result{Findings: fs, Files: 1}, nil
	}
}

func TestValidateExitCodesWithFindings(t *testing.T) {
	at := finding.Position{File: "groups/billing/group.yaml", Line: 3, Column: 5}
	errorFinding := finding.Finding{Code: "TEST_ERROR", Severity: finding.Error, Position: at, Message: "an error"}
	warning := finding.Finding{Code: "TEST_WARNING", Severity: finding.Warning, Position: at, Message: "a warning"}
	info := finding.Finding{Code: "TEST_INFO", Severity: finding.Info, Position: at, Message: "a note"}
	tests := []struct {
		name     string
		findings []finding.Finding
		strict   bool
		exit     int
	}{
		{name: "error", findings: []finding.Finding{errorFinding}, exit: exitFindings},
		{name: "warning", findings: []finding.Finding{warning}, exit: exitOK},
		{name: "warning with --strict", findings: []finding.Finding{warning}, strict: true, exit: exitFindings},
		{name: "info with --strict", findings: []finding.Finding{info}, strict: true, exit: exitOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeRun(t, returning(tt.findings...))
			args := []string{"validate", "repo"}
			if tt.strict {
				args = append(args, "--strict")
			}
			var stdout, stderr bytes.Buffer
			exit := run(args, strings.NewReader(""), &stdout, &stderr)
			if exit != tt.exit || stderr.Len() > 0 || !strings.Contains(stdout.String(), tt.findings[0].Message) {
				t.Errorf("exit %d, stdout %q, stderr %q; want %d, the report, nothing", exit, stdout.String(), stderr.String(), tt.exit)
			}
		})
	}
}

func TestValidatePanicIsAnInternalError(t *testing.T) {
	fakeRun(t, func(validate.Options) (validate.Result, error) { panic("marker-value") })
	var stdout, stderr bytes.Buffer
	exit := run([]string{"validate", "repo"}, strings.NewReader(""), &stdout, &stderr)
	if exit != exitUsage || stdout.Len() > 0 || stderr.String() != "gwr: internal error\n" {
		t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, one line without the panic value", exit, stdout.String(), stderr.String())
	}
}
