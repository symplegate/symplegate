package schema

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// schemaPointer is a JSON pointer into a schema, read as keywords.
type schemaPointer struct {
	// tokens are the decoded tokens of the pointer.
	tokens []string
	// keyword[i] reports whether tokens[i] stands where a keyword stands,
	// not a property name or an index.
	keyword []bool
	// complete reports whether every token was read as a schema position:
	// false if the pointer goes on into a keyword whose value is no schema.
	complete bool
}

// readPointer reads a fragment such as "/properties/a%20b/then": the
// library percent-encodes it, and its tokens escape / and ~ as ~1 and ~0.
func readPointer(fragment string) (schemaPointer, bool) {
	fragment, err := url.PathUnescape(fragment)
	if err != nil {
		return schemaPointer{}, false
	}
	p := schemaPointer{complete: true}
	if fragment == "" {
		return p, true
	}
	if !strings.HasPrefix(fragment, "/") {
		return schemaPointer{}, false
	}
	for _, t := range strings.Split(fragment[1:], "/") {
		p.tokens = append(p.tokens, strings.ReplaceAll(strings.ReplaceAll(t, "~1", "/"), "~0", "~"))
	}
	// expect is what the next token is: a keyword, a name below a keyword
	// whose value is a map of schemas, or an index below a list of them.
	expect := "keyword"
	for _, t := range p.tokens {
		switch expect {
		case "keyword":
			p.keyword = append(p.keyword, true)
			switch {
			case slices.Contains(schemaMapKeywords, t):
				expect = "name"
			case slices.Contains(schemaListKeyword, t):
				expect = "index"
			case slices.Contains(schemaKeywords, t):
			default:
				p.complete = false
				return p, true
			}
		default:
			p.keyword = append(p.keyword, false)
			expect = "keyword"
		}
	}
	p.complete = expect == "keyword"
	return p, true
}

// endsWithKeyword reports whether the last token of the pointer is the
// keyword k, not a property named k.
func (p schemaPointer) endsWithKeyword(k string) bool {
	n := len(p.tokens)
	return p.complete && n > 0 && p.tokens[n-1] == k && p.keyword[n-1]
}

// walkTokens returns the part of a document at the decoded tokens.
func walkTokens(doc any, tokens []string) (any, bool) {
	for _, t := range tokens {
		switch n := doc.(type) {
		case map[string]any:
			v, ok := n[t]
			if !ok {
				return nil, false
			}
			doc = v
		case []any:
			i, err := strconv.Atoi(t)
			if err != nil || i < 0 || i >= len(n) {
				return nil, false
			}
			doc = n[i]
		default:
			return nil, false
		}
	}
	return doc, true
}
