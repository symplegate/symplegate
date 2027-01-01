package main

// Golden tests. Each directory below testdata/validate is one case:
//
//	repo/          the working directory of the run, holding the inputs;
//	               without it, the run happens in the case directory, and
//	               args name inputs elsewhere, e.g. of another case
//	expected.json  the JSON report (required)
//	expected.txt   the text report (optional)
//	expected.xml   the JUnit report (optional)
//	args           extra arguments, one per line (optional)
//	stdin          standard input (optional)
//	exit           the exit code, 0 or 1; default 1 if expected.json has an
//	               error, else 0. Cases with exit code 2 belong in the table
//	               test of validate_test.go.
//
// Any other file in a case directory fails the test, so that a misspelled
// name cannot drop a check.
//
// The test runs, inside repo/ (or the case directory),
//
//	gwr validate <inputs> --format <format> --now 2027-06-01 <args>
//
// so a later --now in args wins. <inputs> are those of the example
// arrangement of spec 001: --platform platform/ and --source groups/, and
// none if args names --platform or --source itself. Git keeps no empty
// directory, so a case without platform/ gets an empty temporary one, and
// --source groups/ is left out if groups/ does not exist. A case without
// repo/ runs in its own directory. Paths in args and findings are relative
// to the working directory of the run.
// GWR_UPDATE_GOLDEN=1 rewrites the expected files instead of comparing them.

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/finding"
)

const (
	goldenRoot = "../../testdata/validate"
	goldenNow  = "2027-06-01"
)

var updateGolden = os.Getenv("GWR_UPDATE_GOLDEN") == "1"

type goldenCase struct {
	name string
	dir  string
}

func goldenCases(t *testing.T) []goldenCase {
	t.Helper()
	root, err := filepath.Abs(goldenRoot)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var cases []goldenCase
	for _, e := range entries {
		if e.IsDir() {
			cases = append(cases, goldenCase{name: e.Name(), dir: filepath.Join(root, e.Name())})
		}
	}
	if len(cases) == 0 {
		t.Fatalf("no cases in %s", root)
	}
	return cases
}

var caseFiles = map[string]bool{
	"repo": true, "expected.json": true, "expected.txt": true, "expected.xml": true,
	"args": true, "stdin": true, "exit": true,
}

// checkFiles fails on any entry of the case directory that the harness does
// not know.
func (c goldenCase) checkFiles(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !caseFiles[e.Name()] {
			t.Errorf("unknown file %s in the case", e.Name())
		}
	}
}

// optional reads a file of the case; a missing file is empty.
func (c goldenCase) optional(t *testing.T, name string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(c.dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b), true
}

func (c goldenCase) args(t *testing.T) []string {
	text, _ := c.optional(t, "args")
	var args []string
	for _, line := range strings.Split(text, "\n") {
		if line != "" {
			args = append(args, line)
		}
	}
	return args
}

// defaultInputs are the inputs of a case whose args name none, read from
// the case's repo/ directory.
func defaultInputs(t *testing.T, repo string, args []string) []string {
	t.Helper()
	for _, a := range args {
		for _, opt := range []string{"--platform", "--source"} {
			if a == opt || strings.HasPrefix(a, opt+"=") {
				return nil
			}
		}
	}
	isDir := func(name string) bool {
		info, err := os.Stat(filepath.Join(repo, name))
		return err == nil && info.IsDir()
	}
	inputs := []string{"--platform", "platform/"}
	if !isDir("platform") {
		inputs = []string{"--platform", t.TempDir()}
	}
	if isDir("groups") {
		inputs = append(inputs, "--source", "groups/")
	}
	return inputs
}

// workDir is where the case runs: its repo/, or the case directory.
func (c goldenCase) workDir() string {
	repo := filepath.Join(c.dir, "repo")
	if info, err := os.Stat(repo); err == nil && info.IsDir() {
		return repo
	}
	return c.dir
}

// run runs the case in the given format, inside its working directory, and
// returns stdout and the exit code.
func (c goldenCase) run(t *testing.T, format string) (string, int) {
	t.Helper()
	stdin, _ := c.optional(t, "stdin")
	extra := c.args(t)
	args := append([]string{"validate"}, defaultInputs(t, c.workDir(), extra)...)
	args = append(args, "--format", format, "--now", goldenNow)
	args = append(args, extra...)
	var stdout, stderr bytes.Buffer
	exit := run(args, strings.NewReader(stdin), &stdout, &stderr)
	if stderr.Len() > 0 {
		t.Errorf("%s: stderr %q, want nothing", format, stderr.String())
	}
	return stdout.String(), exit
}

func (c goldenCase) compare(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join(c.dir, name)
	if updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs\ngot:\n%s\nwant:\n%s", name, got, want)
	}
}

type goldenReport struct {
	Findings []struct {
		Code     string `json:"code"`
		Severity string `json:"severity"`
	} `json:"findings"`
	Summary struct {
		Errors int `json:"errors"`
	} `json:"summary"`
}

func parseReport(t *testing.T, text string) goldenReport {
	t.Helper()
	var r goldenReport
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		t.Fatalf("expected.json: %v", err)
	}
	return r
}

func TestGolden(t *testing.T) {
	for _, c := range goldenCases(t) {
		t.Run(c.name, func(t *testing.T) {
			c.checkFiles(t)
			t.Chdir(c.workDir())
			got, exit := c.run(t, "json")
			c.compare(t, "expected.json", got)

			wantExit := 0
			if parseReport(t, got).Summary.Errors > 0 {
				wantExit = 1
			}
			if text, ok := c.optional(t, "exit"); ok {
				n, err := strconv.Atoi(strings.TrimSpace(text))
				if err != nil {
					t.Fatalf("exit: %v", err)
				}
				wantExit = n
			}
			if exit != wantExit {
				t.Errorf("json: exit code %d, want %d", exit, wantExit)
			}

			for format, file := range map[string]string{"text": "expected.txt", "junit": "expected.xml"} {
				if _, ok := c.optional(t, file); ok {
					got, exit := c.run(t, format)
					c.compare(t, file, got)
					if exit != wantExit {
						t.Errorf("%s: exit code %d, want %d", format, exit, wantExit)
					}
				}
			}
		})
	}
}

// withoutCase are the codes of gwr render that no case can hold: a test
// binary has no version, and the smallest bundle that is too large has 64 MiB.
// TestLimits and TestRenderSize cover them.
var withoutCase = []finding.Code{"BUNDLE_AGENT_BEHIND", "BUNDLE_SIZE"}

// Every code that gwr defines has a case whose report contains that code
// and no other (acceptance criterion 2 of specs 001 and 002).
func TestEveryDefinedCodeHasACase(t *testing.T) {
	covered := map[finding.Code]bool{}
	for _, c := range goldenCases(t) {
		text, ok := c.optional(t, "expected.json")
		if !ok {
			t.Errorf("%s: no expected.json", c.name)
			continue
		}
		r := parseReport(t, text)
		codes := map[string]bool{}
		for _, f := range r.Findings {
			codes[f.Code] = true
		}
		if len(codes) == 1 {
			for code := range codes {
				covered[finding.Code(code)] = true
			}
		}
	}
	line := regexp.MustCompile(`(?m)^\S+:\d+:\d+: (?:error|warning|info) ([A-Z0-9_]+) `)
	reports := partsOf(t, bundleRoot+"/findings.txt")
	for name, text := range partsOf(t, pushRoot+"/findings.txt") {
		reports["push "+name] = text
	}
	for name, text := range partsOf(t, pushRoot+"/existing.txt") {
		reports["push --existing "+name] = text
	}
	for _, r := range renderRuns(t) {
		text, err := os.ReadFile(r.stem + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		reports[r.stem] = string(text)
	}
	for _, r := range workloadRuns(t) {
		text, err := os.ReadFile(r.stem + ".err")
		if err != nil {
			t.Fatal(err)
		}
		reports["workload "+r.stem] = string(text)
	}
	for _, stem := range catalogRuns(t) {
		text, err := os.ReadFile(stem + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		reports[stem] = string(text)
	}
	for _, text := range reports {
		codes := map[string]bool{}
		for _, m := range line.FindAllStringSubmatch(text, -1) {
			codes[m[1]] = true
		}
		if len(codes) == 1 {
			for code := range codes {
				covered[finding.Code(code)] = true
			}
		}
	}
	for _, code := range finding.Defined() {
		if !covered[code] && !slices.Contains(withoutCase, code) {
			t.Errorf("%s has no case whose expected.json contains only that code", code)
		}
	}
}

// later are the codes in the tables of specs 005, 008 and 009 that a later
// command or a later part of the rulesets adds.
var later = []finding.Code{
	"PUSH_AGENT_VERSION", "PUSH_STATUS_SIGNATURE",
	"PROMOTION_REQUIRED", "PROMOTION_RECEIPT", "PROMOTION_ENVIRONMENT", "PROMOTION_REVISION",
	"API_VERSION_DUPLICATE", "RULESET_EXPRESSION", "RULESET_OPENAPI", "RULESET_NO_MATCH",
	"RULE_VIOLATED", "RULE_FAILED", "RULE_NEEDS_BASE", "EXEMPTION_FORM",
	"DOCUMENT_CHANGED",
}

// The codes in the tables of specs 001, 002, 003, 005, 008, 009, 010, 011
// and 014 are the codes gwr defines, except those that come later, so a code
// that a spec names but no rule reports, or one that gwr reports but no spec
// lists, fails (acceptance criterion 2 of specs 001 and 002). Each has the
// severity of its row in the registry, also where spec 007 repeats it, and
// "error or warning" is a code with a lower severity (spec 001, The
// registry of codes).
func TestSpecCodesAreDefined(t *testing.T) {
	row := regexp.MustCompile("(?m)^\\| `([A-Z][A-Z0-9_]+)` \\| (error|warning|info|error or warning) \\|")
	inSpec := map[finding.Code]string{}
	severity := map[finding.Code]string{}
	for _, spec := range []struct {
		dir   string
		codes int
	}{{"001-resource-model", 59}, {"002-policy-resolution", 33}, {"003-renderer", 14}, {"005-bundle-format", 20}, {"008-api-governance", 11}, {"009-api-documents", 2}, {"010-validators", 2}, {"011-workload", 14}, {"014-catalog-import", 1}} {
		data, err := os.ReadFile("../../specs/" + spec.dir + "/spec.md")
		if err != nil {
			t.Fatal(err)
		}
		rows := row.FindAllStringSubmatch(string(data), -1)
		if len(rows) != spec.codes {
			t.Errorf("%s lists %d codes, want %d", spec.dir, len(rows), spec.codes)
		}
		for _, m := range rows {
			code := finding.Code(m[1])
			if other, ok := inSpec[code]; ok {
				t.Errorf("%s is listed in %s and in %s", code, other, spec.dir)
			}
			inSpec[code] = spec.dir
			severity[code] = m[2]
		}
	}
	defined := map[finding.Code]bool{}
	for _, code := range finding.Defined() {
		defined[code] = true
		if inSpec[code] == "" {
			t.Errorf("%s is defined but listed in no spec", code)
			continue
		}
		want := code.Severity().String()
		if l, ok := code.Lower(); ok {
			want += " or " + l.Severity.String()
		}
		if severity[code] != want {
			t.Errorf("%s is %s in the registry, but %s in %s", code, want, severity[code], inSpec[code])
		}
	}
	for code, spec := range inSpec {
		if !defined[code] && !slices.Contains(later, code) {
			t.Errorf("%s of %s is not defined", code, spec)
		}
	}
	for _, code := range later {
		if defined[code] || inSpec[code] == "" {
			t.Errorf("%s is defined or in no table, so it does not come later", code)
		}
	}
	// Spec 007 repeats codes of specs 001 and 005 with the command and the
	// severity in one column, such as "`validate`, error". A code with a
	// lower severity states the lower one in its rule.
	data, err := os.ReadFile("../../specs/007-artifact-signing/spec.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := regexp.MustCompile("(?m)^\\| `([A-Z][A-Z0-9_]+)` \\| [^|]*, (error|warning|info) \\|").FindAllStringSubmatch(string(data), -1)
	checked := 0
	for _, m := range rows {
		if code := finding.Code(m[1]); defined[code] {
			checked++
			if got := code.Severity().String(); got != m[2] {
				t.Errorf("%s is %s in the registry, but %s in 007-artifact-signing", code, got, m[2])
			}
		}
	}
	if checked != 8 {
		t.Errorf("007-artifact-signing repeats %d defined codes with a severity, want 8", checked)
	}
}

func TestDefaultInputs(t *testing.T) {
	repo := t.TempDir()
	if got := defaultInputs(t, repo, nil); len(got) != 2 || got[0] != "--platform" || got[1] == "platform/" {
		t.Errorf("no platform/ and no groups/: got %q, want an empty temporary platform only", got)
	}
	for _, d := range []string{"platform", "groups"} {
		if err := os.Mkdir(filepath.Join(repo, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(defaultInputs(t, repo, nil), " "); got != "--platform platform/ --source groups/" {
		t.Errorf("both directories: got %q", got)
	}
	for _, args := range [][]string{{"--platform", "x"}, {"--platform=x"}, {"--source", "a=b"}, {"--now", "2027-01-01", "--source=b"}} {
		if got := defaultInputs(t, repo, args); got != nil {
			t.Errorf("args %q: got %q, want none", args, got)
		}
	}
}
