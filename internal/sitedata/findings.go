package sitedata

import (
	"github.com/symplegate/symplegate/internal/finding"
)

// findingCode is a row of the page Findings, written to
// site/data/findings/codes.yaml. Lower and When are the lower severity of a
// code that has one, and its condition in Markdown.
type findingCode struct {
	Code     string `yaml:"code"`
	Severity string `yaml:"severity"`
	Lower    string `yaml:"lower,omitempty"`
	When     string `yaml:"when,omitempty"`
	Meaning  string `yaml:"meaning"`
}

// Findings returns the data of the page Findings, by file name: codes.yaml
// with every code of codes, in their order, with its severity and meaning
// from the registry (spec 012, Generated pages). Only a binary that links
// every package of spg knows every code, so the caller passes them.
func Findings(codes []finding.Code) (map[string][]byte, error) {
	rows := make([]findingCode, 0, len(codes))
	for _, c := range codes {
		row := findingCode{Code: string(c), Severity: c.Severity().String(), Meaning: c.Meaning()}
		if l, ok := c.Lower(); ok {
			row.Lower, row.When = l.Severity.String(), l.When
		}
		rows = append(rows, row)
	}
	data, err := dump(rows)
	if err != nil {
		return nil, err
	}
	return map[string][]byte{"codes.yaml": data}, nil
}
