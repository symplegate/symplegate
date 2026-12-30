package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// allowed are the licenses that a module may have which a binary links (spec 013,
// Third-party code).
var allowed = []string{"Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "ISC", "MIT", "MPL-2.0"}

// knownLicenses holds a line for each license text that a person has read: its hash
// and its name.
const knownLicenses = "third_party/licenses.txt"

// holder is a line that names the holder of a copyright. It differs between two copies
// of one license.
var holder = regexp.MustCompile(`(?im)^\s*copyright\s+(\(c\)|©|[0-9]|\[yyyy\]|\{yyyy\}).*$`)

// checkLicenses fails if a binary links a module under a license that is not allowed,
// or under a text that nobody has read yet (spec 013, F-03).
func checkLicenses(pkgs []string) error {
	data, err := os.ReadFile(knownLicenses)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(line, "#") {
			continue
		}
		if len(fields) < 2 || !slices.Contains(allowed, fields[1]) {
			return fmt.Errorf("%s: %q does not name one of %s", knownLicenses, strings.TrimSpace(line), strings.Join(allowed, ", "))
		}
		known[fields[0]] = true
	}

	var problems []string
	for _, pkg := range pkgs {
		packages, err := linked(pkg)
		if err != nil {
			return err
		}
		for _, p := range packages {
			if p.Standard {
				continue
			}
			files, err := p.licenseFiles()
			if err != nil {
				problems = append(problems, err.Error())
				continue
			}
			for _, name := range files {
				if !hasTerms(path.Base(name)) {
					continue
				}
				file := filepath.Join(p.Module.Dir, name)
				text, err := os.ReadFile(file)
				if err != nil {
					return err
				}
				if hash := licenseHash(string(text)); !known[hash] {
					problems = append(problems, fmt.Sprintf("%s has a license that nobody has read yet: %s\n  If it is one of %s, add this line to %s:\n  %s <license> %s",
						p.Module.Path, file, strings.Join(allowed, ", "), knownLicenses, hash, path.Join(p.Module.Path, name)))
				}
			}
		}
	}
	if len(problems) > 0 {
		slices.Sort(problems)
		return errors.New(strings.Join(slices.Compact(problems), "\n"))
	}
	return nil
}

// licenseHash is the hash of the words of a license, without the lines that name the
// holder of the copyright.
func licenseHash(text string) string {
	words := strings.Fields(holder.ReplaceAllString(text, ""))
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(words, " "))))
}
