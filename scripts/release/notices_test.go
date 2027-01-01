package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestNoticesOf looks for the licenses that stand in another place than a license
// file, and for one of each binary that does. TestModule of test/release does so for
// a module.
func TestNoticesOf(t *testing.T) {
	t.Chdir("../..")
	// go test repeats a result until something changes that the test itself has read.
	// It does not see what go list reads.
	for _, name := range []string{"go.mod", "go.sum", "cmd", "internal", "sdk", "catalog", "schemas", "third_party"} {
		if err := filepath.WalkDir(name, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				_, err = os.Stat(path)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GOOS", "linux")
	const lucent, sun = "Lucent Technologies", "Developed at SunPro, a Sun Microsystems, Inc. business."
	const google, simonov = "Copyright 2008 Google Inc.", "Copyright (c) 2006-2010 Kirill Simonov"
	const mozilla, metaschemas, w3c = "certdata.txt of Mozilla NSS", "JSON Schema Specification Authors", "W3C® SOFTWARE NOTICE AND LICENSE"
	all := []string{lucent, sun, google, simonov, mozilla, metaschemas, w3c}
	for _, tt := range []struct {
		pkg, arch string
		want      []string
	}{
		{"./cmd/spg", "amd64", []string{"Go 1.", ", PATENTS\n---", "\ngithub.com/spf13/pflag v", lucent, sun, google, simonov, metaschemas, w3c, "\ninternal/wsdl/envelope11.xsd\n", "\ngithub.com/jacoelho/xsd v", "\ngithub.com/getkin/kin-openapi v"}},
		{"./cmd/spg-agent", "amd64", []string{"Go 1.", "\ngithub.com/prometheus/client_golang v", lucent, sun, google, simonov, mozilla}},
		{"./cmd/spg-agent", "arm64", []string{sun, google, simonov, mozilla}},
		{"./cmd/spg-oas-validation", "amd64", []string{"Go 1.", "\ngithub.com/getkin/kin-openapi v", lucent, sun, google, simonov, metaschemas}},
		{"./cmd/spg-wsdl-validation", "amd64", []string{"Go 1.", "\ngithub.com/jacoelho/xsd v", lucent, sun, google, w3c, "\ninternal/wsdl/envelope11.xsd\n"}},
	} {
		t.Run(tt.pkg+" "+tt.arch, func(t *testing.T) {
			t.Setenv("GOARCH", tt.arch)
			var b strings.Builder
			if err := notices(&b, tt.pkg); err != nil {
				t.Fatal(err)
			}
			for _, text := range tt.want {
				if !strings.Contains(b.String(), text) {
					t.Errorf("%q is missing", text)
				}
			}
			for _, text := range all {
				if !slices.Contains(tt.want, text) && strings.Contains(b.String(), text) {
					t.Errorf("%q is there without its code", text)
				}
			}
			if tt.pkg == "./cmd/spg-agent" && !strings.Contains(b.String(), "/gddo/LICENSE\n") {
				t.Error("a license below the root of a module is missing")
			}
			if tt.pkg == "./cmd/spg-agent" && !regexp.MustCompile(`(?s)\ngithub\.com/prometheus/client_golang v\S+, NOTICE\n.*\ngolang\.org/x/sys v\S+, PATENTS\n`).MatchString(b.String()) {
				t.Error("a NOTICE or a PATENTS file is missing")
			}
			if strings.Contains(b.String(), "\ngithub.com/symplegate/symplegate") {
				t.Error("the notices name this module")
			}
		})
	}
}

func TestLicenses(t *testing.T) {
	const grant = "Permission is hereby\n// granted, free of charge\n"
	for name, tt := range map[string]struct {
		source string
		want   []string
	}{
		"a comment without a license":       {"// Package x.\npackage x\n", nil},
		"at the start":                      {"// Copyright A\n//\n// " + grant + "package x\n", []string{"Copyright A\n\nPermission is hereby\ngranted, free of charge\n"}},
		"after the code":                    {"package x\n\n// " + grant + "\n// more\n", []string{"Permission is hereby\ngranted, free of charge\n"}},
		"at the end of the file":            {"package x\n// Permission to use, copy", []string{"Permission to use, copy\n"}},
		"between /* and */":                 {"/*\nCopyright B\n  Redistribution and use in source\n*/\npackage x\n", []string{"\nCopyright B\n  Redistribution and use in source\n\n"}},
		"two of them":                       {"// Permission to use, copy a\npackage x\n// Permission to use, copy b\n", []string{"Permission to use, copy a\n", "Permission to use, copy b\n"}},
		"a comment on one line and a block": {"/* a */ package x\n// Permission to use, copy\n", []string{"Permission to use, copy\n"}},
	} {
		if got := licenses(tt.source); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}

// TestNoticesMissing builds notices for a module that links another one.
func TestNoticesMissing(t *testing.T) {
	files := map[string]string{
		"go.mod":              "module github.com/symplegate/symplegate\n\ngo 1.27\n\nrequire example.com/other v1.0.0\n\nreplace example.com/other => ./other\n",
		"cmd/x/main.go":       "package main\n\nimport _ \"example.com/other/data\"\n\nfunc main() {}\n",
		"other/go.mod":        "module example.com/other\n\ngo 1.27\n",
		"other/data/x.go":     "package data\n\nimport _ \"embed\"\n\n//go:embed list.txt\nvar List string\n",
		"other/data/list.txt": "a\n",
	}
	for _, tt := range []struct {
		name  string
		files map[string]string
		err   string
		want  []string
	}{
		{"no license", nil, "example.com/other v1.0.0 has no license file", nil},
		{"an embedded file of unknown origin", map[string]string{"other/LICENSE": "free"}, "write their license into third_party/notices/example.com/other/data.txt", nil},
		{"two licenses in one file", map[string]string{"other/LICENSE": "free", "other/data/x.go": "// Permission to use, copy a\n\n// Permission to use, copy b\npackage data\n"}, "",
			[]string{"\nexample.com/other v1.0.0, data/x.go\n" + strings.Repeat("-", 80) + "\n\nPermission to use, copy a\n\nPermission to use, copy b\n"}},
		{"a notice for it", map[string]string{"other/LICENSE": "free", "third_party/notices/example.com/other/data.txt": "from a list"}, "",
			[]string{"\nexample.com/other v1.0.0, LICENSE\n", "\nfree\n", "\nexample.com/other v1.0.0, example.com/other/data\n", "\nfrom a list\n"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, set := range []map[string]string{files, tt.files} {
				for name, text := range set {
					path := filepath.Join(dir, name)
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			t.Chdir(dir)
			var b strings.Builder
			err := notices(&b, "./cmd/x")
			if tt.err == "" && err != nil || tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)) {
				t.Errorf("the error is %v, want %q", err, tt.err)
			}
			for _, text := range tt.want {
				if !strings.Contains(b.String(), text) {
					t.Errorf("%q is missing in\n%s", text, b.String())
				}
			}
		})
	}
}
