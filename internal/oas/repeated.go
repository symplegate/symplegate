package oas

import (
	"net/http"
	"strings"

	"github.com/symplegate/symplegate/internal/oasload"

	"github.com/getkin/kin-openapi/openapi3"
)

// repeat is a name of the request under which a parameter is sent more
// than once where the library takes one value (spec 010, Parameters): a
// name or a key of the query, a header on several lines, or a cookie.
type repeat struct {
	in, name string   // name is the key of the query, the canonical name of a header or the name of a cookie
	values   []string // in their order
}

// repeats gives the names under which p is sent more than once where the
// library takes one value; a key twice in an object value is no such name.
func (s *sent) repeats(p *openapi3.Parameter, params []*openapi3.Parameter) []repeat {
	sm, err := p.SerializationMethod()
	if err != nil {
		return nil
	}
	shape := ""
	if p.Content == nil {
		shape = oasload.ShapeOf(p.Schema)
	}
	var out []repeat
	query := func(key string) {
		if values := s.query[key]; len(values) > 1 {
			out = append(out, repeat{in: openapi3.ParameterInQuery, name: key, values: values})
		}
	}
	switch p.In {
	case openapi3.ParameterInQuery:
		switch {
		case shape != "" && sm.Style == openapi3.SerializationDeepObject:
			for key := range s.query {
				if strings.HasPrefix(key, p.Name+"[") {
					query(key)
				}
			}
		case shape == openapi3.TypeObject && sm.Style == openapi3.SerializationForm && sm.Explode:
			for _, key := range s.explodedKeys(p, params) {
				query(key)
			}
		case shape == openapi3.TypeArray && sm.Explode:
		default:
			query(p.Name)
		}
	case openapi3.ParameterInHeader:
		// The library joins the lines of an array header.
		if lines := s.header.Values(p.Name); shape != openapi3.TypeArray && len(lines) > 1 {
			out = append(out, repeat{in: openapi3.ParameterInHeader, name: http.CanonicalHeaderKey(p.Name), values: lines})
		}
	case openapi3.ParameterInCookie:
		var values []string
		for _, c := range s.cookies {
			if c.Name == p.Name {
				values = append(values, c.Value)
			}
		}
		if len(values) > 1 {
			out = append(out, repeat{in: openapi3.ParameterInCookie, name: p.Name, values: values})
		}
	}
	return out
}

// eachValue runs the check of the parameter p once, or under
// rules.repeated: allow once for each value of its repeated name or key
// sent most often (spec 010, Parameters). Check i takes the i-th value of
// each repeated name or key, or its last where it has fewer, as if p had
// been sent once. Where its object value holds a key twice, each check of
// that value runs once for each value of the key sent most often, in the
// same way. The first violation ends the checks. Every check counts on
// the budget b as the first does, and each check after the first counts
// one unit more for each name of the query, each cookie of the request
// and each key of the object value, which it walks again (spec 010,
// Memory, Work per request): set writes the Cookie header again from all
// cookies, and the library reads it again. The checks set the values in s and in header, which the
// library reads too, and restore them at the end.
func (s *sent) eachValue(p *openapi3.Parameter, params []*openapi3.Parameter, b *schemaBudget, header http.Header, check func() (*Violation, error)) (*Violation, error) {
	if !s.options.AllowRepeated {
		return check()
	}
	names := s.repeats(p, params)
	most := 1
	for _, r := range names {
		most = max(most, len(r.values))
	}
	sm, err := p.SerializationMethod()
	object := err == nil && p.Content == nil && oasload.ShapeOf(p.Schema) == openapi3.TypeObject
	cookies, lines := s.cookies, header["Cookie"]
	var rewritten *objectValue // an object value that a check rewrote
	defer func() {
		if rewritten != nil {
			s.setObject(p, rewritten.raw, header)
		}
		for _, r := range names {
			s.set(r, r.values, cookies, header)
		}
		s.cookies = cookies
		if lines == nil {
			delete(header, "Cookie")
		} else {
			header["Cookie"] = lines
		}
	}()
	first := true
	for i := range most {
		for _, r := range names {
			s.set(r, []string{r.values[min(i, len(r.values)-1)]}, cookies, header)
		}
		var f objectValue
		var keys, vals []string
		ok := false
		if object {
			if f, ok = s.objectForm(p, sm); ok {
				keys, vals, ok = f.split()
			}
		}
		inner := 1
		if ok {
			inner = mostOften(keys)
		}
		for k := range inner {
			if !first {
				if b.left -= int64(len(s.query) + len(cookies) + len(keys)); b.left < 0 {
					return tooManySchemas(p.In, p.Name), nil
				}
			}
			first = false
			if inner > 1 {
				rewritten = &f
				s.setObject(p, f.join(pick(keys, vals, k)), header)
			}
			if v, err := check(); v != nil || err != nil {
				return v, err
			}
		}
		if rewritten != nil {
			s.setObject(p, f.raw, header)
			rewritten = nil
		}
	}
	return nil, nil
}

// set gives a repeated name the values of a check. For a cookie, cookies
// are those of the request, of which the check keeps the other cookies and
// the given values of the name, and the Cookie header that the library
// reads is written again from them.
func (s *sent) set(r repeat, values []string, cookies []*http.Cookie, header http.Header) {
	switch r.in {
	case openapi3.ParameterInQuery:
		s.query[r.name] = values
	case openapi3.ParameterInHeader:
		header[r.name] = values
	case openapi3.ParameterInCookie:
		kept := make([]*http.Cookie, 0, len(cookies))
		n := 0
		for _, c := range cookies {
			if c.Name != r.name {
				kept = append(kept, c)
				continue
			}
			if n < len(values) {
				cp := *c
				cp.Value = values[n]
				kept = append(kept, &cp)
			}
			n++
		}
		s.cookies = kept
		header["Cookie"] = []string{cookieLine(kept)}
	}
}

// setObject sets the value of an object parameter that is written in its
// value, where objectForm reads it. Its name is not repeated then, so the
// query, the header and the cookie hold one value of it.
func (s *sent) setObject(p *openapi3.Parameter, raw string, header http.Header) {
	switch p.In {
	case openapi3.ParameterInPath:
		s.path[p.Name] = raw
	case openapi3.ParameterInQuery:
		s.query[p.Name] = []string{raw}
	case openapi3.ParameterInHeader:
		header[http.CanonicalHeaderKey(p.Name)] = []string{raw}
	case openapi3.ParameterInCookie:
		kept := make([]*http.Cookie, len(s.cookies))
		copy(kept, s.cookies)
		for i, c := range kept {
			if c.Name == p.Name {
				cp := *c
				cp.Value = raw
				kept[i] = &cp
				break
			}
		}
		s.cookies = kept
		header["Cookie"] = []string{cookieLine(kept)}
	}
}

// cookieLine writes cookies as one line of a Cookie header, in their
// order, a quoted value with its quotes.
func cookieLine(cookies []*http.Cookie) string {
	var b strings.Builder
	for i, c := range cookies {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(c.Name)
		b.WriteByte('=')
		if c.Quoted {
			b.WriteByte('"')
			b.WriteString(c.Value)
			b.WriteByte('"')
		} else {
			b.WriteString(c.Value)
		}
	}
	return b.String()
}

// mostOften gives the number of times that the name sent most often
// comes, at least 1.
func mostOften(names []string) int {
	counts := make(map[string]int, len(names))
	most := 1
	for _, n := range names {
		counts[n]++
		most = max(most, counts[n])
	}
	return most
}

// pick keeps, of the names and values of an object, the k-th value of each
// name, or its last where it has fewer, in their order.
func pick(names, values []string, k int) (keptNames, keptValues []string) {
	counts := make(map[string]int, len(names))
	for _, n := range names {
		counts[n]++
	}
	seen := make(map[string]int, len(names))
	for i, n := range names {
		if seen[n] == min(k, counts[n]-1) {
			keptNames, keptValues = append(keptNames, n), append(keptValues, values[i])
		}
		seen[n]++
	}
	return keptNames, keptValues
}
