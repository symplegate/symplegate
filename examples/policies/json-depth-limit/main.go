// Command json-depth-limit is a service that rejects a request whose JSON is nested
// deeper than its settings allow. Deep nesting costs a backend much memory and, in
// some parsers, its stack.
//
// It counts the brackets of every body, whatever its type, so it suits only APIs that take
// JSON. It reads the body as UTF-8: JSON in another encoding, such as UTF-16, can pass.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/symplegate/symplegate/sdk/extproc"
	"github.com/symplegate/symplegate/sdk/policylog"
)

const version = "1.0.0"

func main() { os.Exit(extproc.Main(version, configure, nil)) }

// configure reads the settings of one API or route. After an error, every request
// under these settings fails.
func configure(d *policylog.Document) (extproc.Instance, error) {
	var settings struct {
		MaxDepth int `json:"maxDepth"`
	}
	if json.Unmarshal(d.Config, &settings) != nil || settings.MaxDepth < 1 {
		return nil, errors.New("maxDepth is no number above 0")
	}
	return limit{settings.MaxDepth}, nil
}

type limit struct{ maxDepth int }

// Report is false: the policy rejects and does not only log.
func (limit) Report() bool { return false }

// Cost is the memory that Check needs besides the body, which is none.
func (limit) Cost(*extproc.Request) (int64, *extproc.Violation) { return 0, nil }

func (l limit) Check(_ context.Context, r *extproc.Request) (extproc.Outcome, error) {
	if len(r.Body) == 0 {
		return extproc.Outcome{}, nil
	}
	for _, coding := range r.Values("content-encoding") {
		if !strings.EqualFold(coding, "identity") { // such as gzip, which hides the JSON
			return violation(415, "media_type_unsupported", "header", "content-encoding"), nil
		}
	}
	if depth(r.Body) > l.maxDepth {
		return violation(400, "json_too_deep", "body", "maxDepth"), nil
	}
	return extproc.Outcome{}, nil
}

func violation(status int, code, in, rule string) extproc.Outcome {
	return extproc.Outcome{Total: 1, Violations: []extproc.Violation{{Status: status, Code: code, In: in, Rule: rule}}}
}

// depth returns how deep the arrays and objects of a JSON text are nested. Brackets in
// a string do not count.
func depth(body []byte) int {
	now, deepest, inString := 0, 0, false
	for i := 0; i < len(body); i++ {
		switch c := body[i]; {
		case inString && c == '\\':
			i++ // the next character is escaped
		case c == '"':
			inString = !inString
		case inString:
		case c == '[' || c == '{':
			now++
			deepest = max(deepest, now)
		case (c == ']' || c == '}') && now > 0:
			now--
		}
	}
	return deepest
}
