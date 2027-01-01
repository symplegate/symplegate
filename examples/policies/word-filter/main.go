// Command word-filter is a service that rejects a request whose body holds a word of its
// settings. It compares bytes, so a word in another spelling or encoding passes: it
// shows how a service works and protects nothing.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/symplegate/symplegate/sdk/extproc"
	"github.com/symplegate/symplegate/sdk/policylog"
)

const version = "1.0.0"

// main runs the service in the pod of the gateway. With SPG_PROC_ADDRESS it runs
// outside, in a deployment of its own.
func main() { os.Exit(extproc.Main(version, configure, nil)) }

// configure reads the settings of one API or route. After an error, every request
// under these settings fails.
func configure(d *policylog.Document) (extproc.Instance, error) {
	var settings struct {
		Words []string `json:"words"`
	}
	if json.Unmarshal(d.Config, &settings) != nil || len(settings.Words) == 0 {
		return nil, errors.New("words is no list of words")
	}
	return filter{settings.Words}, nil
}

type filter struct{ words []string }

// Report is false: the policy rejects and does not only log.
func (filter) Report() bool { return false }

// Cost is the memory that Check needs besides the body, which is none.
func (filter) Cost(*extproc.Request) (int64, *extproc.Violation) { return 0, nil }

func (f filter) Check(_ context.Context, r *extproc.Request) (extproc.Outcome, error) {
	if len(r.Body) == 0 {
		return extproc.Outcome{}, nil
	}
	for _, coding := range r.Values("content-encoding") {
		if !strings.EqualFold(coding, "identity") { // such as gzip, which hides the words
			return violation(415, "media_type_unsupported", "header", "content-encoding"), nil
		}
	}
	for _, word := range f.words {
		if bytes.Contains(r.Body, []byte(word)) {
			return violation(400, "word_not_allowed", "body", "words"), nil
		}
	}
	return extproc.Outcome{}, nil
}

func violation(status int, code, in, rule string) extproc.Outcome {
	return extproc.Outcome{Total: 1, Violations: []extproc.Violation{{Status: status, Code: code, In: in, Rule: rule}}}
}
