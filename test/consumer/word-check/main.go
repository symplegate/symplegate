// Command word-check is an ext_proc service for the consumer check (spec 019). It
// rejects a body that holds a word of its list, or only reports it.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/andreaseri/gatewright/sdk/extproc"
	"github.com/andreaseri/gatewright/sdk/policylog"
)

func main() { os.Exit(extproc.Main("1.0.0", configure, nil)) }

func configure(d *policylog.Document) (extproc.Instance, error) {
	var config struct {
		Words []string `json:"words"`
		Mode  string   `json:"mode"`
	}
	if json.Unmarshal(d.Config, &config) != nil {
		return nil, errors.New("a setting has another type")
	}
	return check{config.Words, config.Mode == "report"}, nil
}

type check struct {
	words  []string
	report bool
}

func (c check) Report() bool { return c.report }

func (c check) Cost(*extproc.Request) (int64, *extproc.Violation) { return 1, nil }

func (c check) Check(_ context.Context, r *extproc.Request) (extproc.Outcome, error) {
	for _, word := range c.words {
		if bytes.Contains(r.Body, []byte(word)) {
			return extproc.Outcome{Total: 1, Violations: []extproc.Violation{{Code: "word_not_allowed", Status: 400, In: "body", Rule: "words"}}}, nil
		}
	}
	return extproc.Outcome{}, nil
}
