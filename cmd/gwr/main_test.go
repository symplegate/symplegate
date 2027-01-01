package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		exit   int
		stdout string // substring of stdout; empty means stdout must be empty
		stderr string // prefix of the one line on stderr; empty means stderr must be empty
	}{
		{name: "help flag", args: []string{"--help"}, exit: exitOK, stdout: "validate"},
		{name: "no arguments", args: []string{}, exit: exitOK, stdout: "validate"},
		{name: "version", args: []string{"--version"}, exit: exitOK, stdout: "gwr (no release)\n"},
		{name: "version with a command", args: []string{"--version", "validate"}, exit: exitUsage, stderr: "gwr: unknown flag: --version"},
		{name: "version of a command", args: []string{"validate", "--version"}, exit: exitUsage, stderr: "gwr: unknown flag: --version"},
		{name: "version with an argument", args: []string{"--version", "x"}, exit: exitUsage, stderr: `gwr: unknown command "x"`},
		{name: "version with an argument after --", args: []string{"--version", "--", "x"}, exit: exitUsage, stderr: `gwr: unknown command "x"`},
		{name: "an argument after --", args: []string{"--", "x"}, exit: exitUsage, stderr: `gwr: unknown command "x"`},
		{name: "no short form of version", args: []string{"-v"}, exit: exitUsage, stderr: "gwr: unknown shorthand flag: 'v'"},
		{name: "help command", args: []string{"help", "schema"}, exit: exitOK, stdout: "export"},
		{name: "schema without subcommand", args: []string{"schema"}, exit: exitOK, stdout: "export"},
		{name: "gateway without subcommand", args: []string{"gateway"}, exit: exitOK, stdout: "list"},
		{name: "unknown gateway subcommand", args: []string{"gateway", "show"}, exit: exitUsage, stderr: `gwr: unknown command "show"`},
		{name: "unknown gateway subcommand with an option", args: []string{"gateway", "show", "--platform", "x"}, exit: exitUsage, stderr: `gwr: unknown command "show"`},
		{name: "unknown schema subcommand with an option", args: []string{"schema", "show", "--format=json"}, exit: exitUsage, stderr: `gwr: unknown command "show"`},
		{name: "unknown option of a gateway subcommand", args: []string{"gateway", "list", "--group", "x"}, exit: exitUsage, stderr: `gwr: unknown flag: --group`},
		{name: "unknown option behind an argument of a gateway subcommand", args: []string{"gateway", "list", "x", "--group"}, exit: exitUsage, stderr: `gwr: unknown flag: --group`},
		{name: "unknown option of gateway", args: []string{"gateway", "--group"}, exit: exitUsage, stderr: `gwr: unknown flag: --group`},
		{name: "catalog without subcommand", args: []string{"catalog"}, exit: exitOK, stdout: "import"},
		{name: "unknown catalog subcommand", args: []string{"catalog", "list"}, exit: exitUsage, stderr: `gwr: unknown command "list"`},
		{name: "schema export without -o", args: []string{"schema", "export"}, exit: exitUsage, stderr: "gwr: -o is required: name the directory to write to"},
		{name: "schema export with an empty -o", args: []string{"schema", "export", "-o", ""}, exit: exitUsage, stderr: `gwr: invalid value "" for -o: want a directory`},
		{name: "schema export with the directory as an argument", args: []string{"schema", "export", "schemas/"}, exit: exitUsage, stderr: `gwr: unexpected argument "schemas/": name the directory with -o`},
		{name: "schema export with -o and an argument", args: []string{"schema", "export", "--output", "a", "b"}, exit: exitUsage, stderr: `gwr: unexpected argument "b": name the directory with -o`},
		{name: "unknown flag", args: []string{"validate", "--groups", "billing"}, exit: exitUsage, stderr: "gwr: unknown flag: --groups"},
		{name: "unknown command", args: []string{"deploy"}, exit: exitUsage, stderr: `gwr: unknown command "deploy"`},
		{name: "a login in place of a command", args: []string{"-to", "https://ci:s3cret@registry.internal/a", "push", "b"}, exit: exitUsage, stderr: `gwr: unknown command "***@registry.internal/a"`},
		{name: "misspelled command", args: []string{"valdate"}, exit: exitUsage, stderr: `gwr: unknown command "valdate"`},
		{name: "unknown subcommand", args: []string{"schema", "bogus"}, exit: exitUsage, stderr: `gwr: unknown command "bogus"`},
		{name: "unknown help topic", args: []string{"help", "bogus"}, exit: exitUsage, stderr: `gwr: unknown help topic "bogus"`},
		{name: "no completion command", args: []string{"completion"}, exit: exitUsage, stderr: `gwr: unknown command "completion"`},
		{name: "no hidden completion", args: []string{"__complete", "validate", ""}, exit: exitUsage, stderr: `gwr: unknown command "__complete"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exit := run(tt.args, strings.NewReader(""), &stdout, &stderr)
			if exit != tt.exit {
				t.Errorf("exit code %d, want %d", exit, tt.exit)
			}
			if tt.stdout == "" && stdout.Len() > 0 {
				t.Errorf("stdout %q, want empty", stdout.String())
			}
			if tt.stdout != "" && !strings.Contains(stdout.String(), tt.stdout) {
				t.Errorf("stdout %q, want it to contain %q", stdout.String(), tt.stdout)
			}
			if tt.stderr == "" && stderr.Len() > 0 {
				t.Errorf("stderr %q, want empty", stderr.String())
			}
			if tt.stderr != "" {
				got := stderr.String()
				if !strings.HasPrefix(got, tt.stderr) || strings.Count(got, "\n") != 1 || !strings.HasSuffix(got, "\n") {
					t.Errorf("stderr %q, want one line starting with %q", got, tt.stderr)
				}
			}
		})
	}
}
