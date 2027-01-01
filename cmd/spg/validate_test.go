package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/validate"
)

// emptyConfiguration returns a directory with an empty platform/ and groups/
// in the example arrangement of spec 001, valid under the whole spec.
func emptyConfiguration(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, sub := range []string{"platform", "groups"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestValidateEmptyConfiguration(t *testing.T) {
	dir := emptyConfiguration(t)
	for _, tt := range []struct {
		format, want string
	}{
		{format: "text", want: "0 errors, 0 warnings in 0 files\n"},
		{format: "json", want: "{\n  \"findings\": [],\n  \"summary\": {\n    \"errors\": 0,\n    \"warnings\": 0,\n    \"files\": 0\n  }\n}\n"},
	} {
		var stdout, stderr bytes.Buffer
		args := []string{"validate", "--platform", filepath.Join(dir, "platform"), "--source", filepath.Join(dir, "groups"), "--format", tt.format}
		exit := run(args, strings.NewReader(""), &stdout, &stderr)
		if exit != exitOK || stdout.String() != tt.want || stderr.Len() > 0 {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want 0, %q, nothing", tt.format, exit, stdout.String(), stderr.String(), tt.want)
		}
	}
}

// Inputs may be files or directories, relative to the working directory or
// absolute, and a source may be bound to a group.
func TestValidateInputs(t *testing.T) {
	dir := emptyConfiguration(t)
	billing := "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: billing\nspec:\n  owner: team-billing@example.com\n"
	if err := os.WriteFile(filepath.Join(dir, "groups", "billing.yaml"), []byte(billing), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, args := range [][]string{
		{"--platform", "platform/"},
		{"--platform", "platform", "--source", "groups"},
		{"--platform", "./platform", "--source", "billing=groups/billing.yaml"},
		{"--platform", filepath.Join(dir, "platform"), "--source", "/sales/orders=groups", "--source=billing=groups/billing.yaml"},
	} {
		var stdout, stderr bytes.Buffer
		if exit := run(append([]string{"validate"}, args...), strings.NewReader(""), &stdout, &stderr); exit != exitOK || stderr.Len() > 0 {
			t.Errorf("%q: exit %d, stderr %q; want 0 and nothing", args, exit, stderr.String())
		}
	}
}

// Every case of exit code 2 prints nothing on stdout and one line on stderr.
func TestValidateExitCode2(t *testing.T) {
	dir := emptyConfiguration(t)
	platform := filepath.Join(dir, "platform")
	unreadable := filepath.Join(dir, "unreadable")
	if err := os.Mkdir(unreadable, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(unreadable, 0o700) })

	type row struct {
		name   string
		args   []string
		stderr string
	}
	tests := []row{
		{name: "no input", args: []string{"validate"}, stderr: "spg: --platform is required"},
		{name: "no platform", args: []string{"validate", "--source", dir}, stderr: "spg: --platform is required"},
		{name: "positional argument", args: []string{"validate", dir}, stderr: `spg: unexpected argument "` + dir + `"`},
		{name: "empty platform", args: []string{"validate", "--platform", ""}, stderr: `spg: invalid value "" for --platform`},
		{name: "missing platform", args: []string{"validate", "--platform", filepath.Join(dir, "missing")}, stderr: "spg: cannot read --platform " + dir + "/missing: "},
		{name: "missing source", args: []string{"validate", "--platform", platform, "--source", "sales=" + filepath.Join(dir, "missing")}, stderr: "spg: cannot read --source sales=" + dir + "/missing: "},
		{name: "source without group path", args: []string{"validate", "--platform", platform, "--source", "=groups"}, stderr: `spg: invalid value "=groups" for --source`},
		{name: "source with a bad group path", args: []string{"validate", "--platform", platform, "--source", "Sales=groups"}, stderr: `spg: invalid value "Sales=groups" for --source`},
		{name: "source without path", args: []string{"validate", "--platform", platform, "--source", "sales="}, stderr: `spg: invalid value "sales=" for --source`},
		{name: "same path twice", args: []string{"validate", "--platform", platform, "--source", platform + "/"}, stderr: "spg: --platform " + platform + " and --source " + platform + "/ name the same path"},
		{name: "date that does not exist", args: []string{"validate", "--platform", platform, "--now", "2027-02-30"}, stderr: `spg: invalid value "2027-02-30" for --now`},
		{name: "date without leading zeros", args: []string{"validate", "--platform", platform, "--now", "2027-1-5"}, stderr: `spg: invalid value "2027-1-5" for --now`},
		{name: "not a date", args: []string{"validate", "--platform", platform, "--now", "tomorrow"}, stderr: `spg: invalid value "tomorrow" for --now`},
		{name: "empty date", args: []string{"validate", "--platform", platform, "--now", ""}, stderr: `spg: invalid value "" for --now`},
		{name: "empty date with =", args: []string{"validate", "--platform", platform, "--now="}, stderr: `spg: invalid value "" for --now`},
		{name: "unknown format", args: []string{"validate", "--platform", platform, "--format", "xml"}, stderr: `spg: invalid value "xml" for --format`},
		{name: "strict with a value", args: []string{"validate", "--platform", platform, "--strict=maybe"}, stderr: "spg: invalid argument"},
	}
	if os.Geteuid() != 0 { // root reads any file
		lockedFile := filepath.Join(dir, "locked-file")
		lockedDir := filepath.Join(dir, "locked-dir")
		for _, d := range []string{lockedFile, filepath.Join(lockedDir, "sub")} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(lockedFile, "locked.yaml"), nil, 0o000); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(lockedDir, "sub"), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(filepath.Join(lockedDir, "sub"), 0o700) })
		tests = append(tests,
			row{name: "unreadable platform", args: []string{"validate", "--platform", unreadable}, stderr: "spg: cannot read --platform " + unreadable + ": "},
			row{name: "unreadable YAML file below an input", args: []string{"validate", "--platform", lockedFile}, stderr: "spg: cannot read " + lockedFile + "/locked.yaml: "},
			row{name: "unreadable directory below an input", args: []string{"validate", "--platform", lockedDir}, stderr: "spg: cannot read " + lockedDir + "/sub: "},
		)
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
		return validate.Result{Findings: fs, Files: []string{"x.yaml"}}, nil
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
		{name: "info", findings: []finding.Finding{info}, exit: exitOK},
		{name: "info with --strict", findings: []finding.Finding{info}, strict: true, exit: exitOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeRun(t, returning(tt.findings...))
			args := []string{"validate", "--platform", "platform/"}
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
	exit := run([]string{"validate", "--platform", "platform/"}, strings.NewReader(""), &stdout, &stderr)
	if exit != exitUsage || stdout.Len() > 0 || stderr.String() != "spg: internal error\n" {
		t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, one line without the panic value", exit, stdout.String(), stderr.String())
	}
}
