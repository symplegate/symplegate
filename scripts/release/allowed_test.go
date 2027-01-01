package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mit = "Permission is hereby granted, free of charge, to any person"

// TestCheckLicenses checks a module that links another one, under the licenses of a
// table (spec 013, criterion 2). make licenses checks the modules of this repository.
func TestCheckLicenses(t *testing.T) {
	list := "# read\n\n" + licenseHash(mit) + " MIT example.com/one\n"
	for _, tt := range []struct {
		name  string
		files map[string]string
		err   string
	}{
		{"a text that somebody has read", map[string]string{"other/LICENSE": mit}, ""},
		{"with other white space and another holder", map[string]string{"other/LICENSE.txt": "Copyright (c) 2026 Ada\n  Copyright 2025 Bob. All rights reserved.\n\n" + strings.ReplaceAll(mit, " ", "\n ")}, ""},
		{"one more word", map[string]string{"other/LICENSE": mit + " except Ada"}, licenseHash(mit+" except Ada") + " <license> example.com/other/LICENSE"},
		{"a line about the copyright that names no holder", map[string]string{"other/LICENSE": mit + "\ncopyright notice for Ada"}, "nobody has read"},
		{"no license", nil, "example.com/other v1.0.0 has no license file"},
		{"only a notice in the root", map[string]string{"other/NOTICE": "Ada", "other/data/LICENSE": mit}, "example.com/other v1.0.0 has no license file"},
		{"another spelling", map[string]string{"other/License.txt": mit}, ""},
		{"a second license in another spelling", map[string]string{"other/LICENSE": mit, "other/data/GO-LICENSE": "GPL"}, "example.com/other/data/GO-LICENSE"},
		{"a second license", map[string]string{"other/LICENSE": mit, "other/COPYING": "GPL"}, "example.com/other/COPYING"},
		{"a license below the root", map[string]string{"other/LICENSE": mit, "other/data/LICENCE": "GPL"}, "example.com/other/data/LICENCE"},
		{"files without terms", map[string]string{"other/LICENSE": mit, "other/NOTICE": "Ada", "other/PATENTS": "none", "other/LICENSE.docs": "CC", "other/license.go": "package other\n"}, ""},
		{"a copy in this module", map[string]string{"other/LICENSE": mit, "third_party/copy/LICENSE": "GPL"}, "github.com/symplegate/symplegate/third_party/copy/LICENSE"},
		{"a license that is not allowed in the list", map[string]string{"other/LICENSE": mit, "third_party/licenses.txt": list + licenseHash("GPL") + " GPL-3.0-only example.com/two\n"}, `GPL-3.0-only example.com/two" does not name one of`},
		{"a line without a license", map[string]string{"other/LICENSE": mit, "third_party/licenses.txt": licenseHash(mit)}, "does not name one of"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{
				"go.mod":                   "module github.com/symplegate/symplegate\n\ngo 1.27\n\nrequire example.com/other v1.0.0\n\nreplace example.com/other => ./other\n",
				"cmd/x/main.go":            "package main\n\nimport (\n\t_ \"example.com/other/data\"\n\t_ \"github.com/symplegate/symplegate/third_party/copy\"\n)\n\nfunc main() {}\n",
				"third_party/copy/x.go":    "package copy\n",
				"third_party/licenses.txt": list,
				"other/go.mod":             "module example.com/other\n\ngo 1.27\n",
				"other/data/x.go":          "package data\n",
			}
			for name, text := range tt.files {
				files[name] = text
			}
			for name, text := range files {
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			t.Chdir(dir)
			err := checkLicenses([]string{"./cmd/..."})
			if tt.err == "" && err != nil || tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)) {
				t.Errorf("the error is %v, want %q", err, tt.err)
			}
		})
	}
}
