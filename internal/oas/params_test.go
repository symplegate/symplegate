package oas

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	counted "github.com/andreaseri/gatewright/third_party/regexp"
	"github.com/getkin/kin-openapi/openapi3"
)

// marker is the marker of the log test (spec 003), which holds bytes that
// a request escapes.
const marker = "MARKER<7f3a>"

// markers are the marker of the log test, one of digits only, such as a
// card number, and one of digits and letters, such as a key.
var markers = []string{marker, "4111111111111111", "7x9z8y6w"}

// A marker in every place of a request, also in undeclared names, never
// appears in a violation, an operation or an error (spec 010, acceptance
// criterion 12).
func TestCheckMarker(t *testing.T) {
	for i, m := range markers {
		violations, n := checkMarker(t, m)
		// Nearly all of them break a rule with the first marker; a check
		// that passed them would hide the places where it could leak.
		if want := 2 * (n - 6); i == 0 && violations < want {
			t.Errorf("%d violations, want at least %d", violations, want)
		}
	}
}

// checkMarker sends the requests with a marker and gives the number of
// violations and of requests.
func checkMarker(t *testing.T, m string) (int, int) {
	e := url.QueryEscape(m)
	q := func(s string) string { return url.QueryEscape(s) }
	requests := []Request{
		get("/v1/" + m),
		get("/v1/" + e),
		get("/v1/invoices/" + m),
		get("/v1/invoices/" + e + "?verbose=" + e),
		get("/v1/files/" + e),
		get("/v1/r%C3%A4ume/" + e),
		get("/v1/" + e + "%2F" + e),
		get("/v1/invoices?" + m + "=" + m + "&" + e + "=" + e),
		get("/v1/invoices?limit=" + e),
		get("/v1/invoices?limit=" + e + "&limit=" + e),
		get("/v1/invoices?status=" + e),
		get("/v1/invoices?filter[" + m + "]=" + e),
		get("/v1/invoices?filter[amount][" + e + "]=1"),
		get("/v1/invoices?filter[amount][min]=" + e),
		get("/v1/invoices?filter[" + e + "]=1&filter[" + e + "]=2"),
		get("/v1/invoices?filter[status][" + e + "]=1"),
		get("/v1/invoices?filter[cards][" + e + "][n]=x"),
		get("/v1/invoices?filter[cards][" + e + "][n]=-1"),
		get("/v1/invoices?filter[cards][" + e + "][" + e + "]=1"),
		get("/v1/invoices?filter[cards][0][n]=" + e),
		get("/v1/invoices?filter[cards][0][" + e + "]=1"),
		get("/v1/invoices?range=from," + e + ",to,2"),
		get("/v1/invoices?range=" + e + ",1"),
		get("/v1/invoices?range=" + e),
		get("/v1/invoices?ids=" + e),
		get("/v1/invoices?tags=" + e + "," + e),
		get("/v1/invoices?since=" + e),
		get("/v1/invoices?count=" + e),
		get("/v1/invoices?min=" + e),
		get("/v1/invoices?q=" + q(`{"`+m+`":1}`)),
		get("/v1/invoices?q=" + q(`{"a":"`+m+`"}`)),
		get("/v1/invoices?q=" + q(`{"`+m+`"`)),
		get("/v1/invoices?q=" + q(`{"`+m+`":1,"`+m+`":1}`)),
		get("/v1/invoices?" + e + "=%zz"),
		get("/v1/invoices?" + e + ";" + e),
		get("/v1/invoices", "x-tenant", m),
		get("/v1/invoices", "x-ids", m),
		get("/v1/invoices", "x-ids", "1,"+m),
		get("/v1/invoices", strings.ToLower(m), m, "x-"+strings.ToLower(m), m),
		get("/v1/invoices", "cookie", m),
		get("/v1/invoices", "cookie", "session="+m),
		get("/v1/invoices", "cookie", m+"="+m),
		get("/v1/invoices", "cookie", "a="+m+"; "+m),
		get("/v1/invoices/7?verbose=true", "x-request", m),
		get("/v1/invoices?LIMIT=" + e + "&" + e + "%1F=1"),
		get("/v1/invoices?Filter[" + e + "]=" + e),
		get("/v1/invoices?point=1&x%1F" + e + "=" + e),
		get("/v1/invoices", "x_tenant", m),
		get("/v1/invoices", "cookie", "SESSION="+m),
		get("/v1/invoices/LATEST?verbose=" + e),
		send(m, "/v1/invoices", "", ""),
		send("POST", "/v1/invoices", "application/"+m, validInvoice),
		send("POST", "/v1/invoices", m, validInvoice),
		send("POST", "/v1/invoices", "application/json; a="+m, validInvoice),
		post("/v1/invoices", validInvoice, "content-encoding", m),
		send("GET", "/v1/ping", m, m),
		post("/v1/invoices", invoiceWith(`"`+m+`":"`+m+`"`)),
		post("/v1/invoices", `{"customer":"ACME","amount":{"value":1,"currency":"EUR","`+m+`":1}}`),
		post("/v1/invoices", `{"customer":"ACME","amount":{"value":1,"currency":"`+m+`"}}`),
		post("/v1/invoices", `{"customer":"`+m+m+`","amount":{"value":1,"currency":"EUR"}}`),
		post("/v1/invoices", invoiceWith(`"color":"`+m+`"`)),
		post("/v1/invoices", invoiceWith(`"dueDate":"`+m+`"`)),
		post("/v1/invoices", invoiceWith(`"attachment":"`+m+`"`)),
		post("/v1/invoices", invoiceWith(`"lines":[{"qty":"`+m+`"}]`)),
		post("/v1/invoices", invoiceWith(`"lines":[{"`+m+`":1}]`)),
		post("/v1/invoices", invoiceWith(`"lines":[{"qty":1,"Sku":"`+m+`"}]`)),
		post("/v1/invoices", invoiceWith(`"lines":[{"qty":1,"`+m+`":1,"SKU":"`+m+`"}]`)),
		post("/v1/invoices", `{"`+m+`":1,"`+m+`":2}`),
		post("/v1/invoices", `{"`+m+`":`),
		post("/v1/pets", `{"petType":"`+m+`"}`),
		post("/v1/pets", `{"petType":"cat","`+m+`":1}`),
		post("/v1/anything", `{"`+m+`":{"`+m+`":1}}`),
		send("PATCH", "/v1/invoices/7", "application/merge-patch+json", `{"`+m+`":"`+m+`"}`),
	}
	core := strings.ToLower(strings.Trim(m, "<>"))
	if m == marker {
		core = "marker"
	}
	violations := 0
	for version, c := range checkers(t, "") {
		for _, r := range requests {
			op, got := outcome(t, c, r)
			if strings.Contains(strings.ToLower(op+got), core) {
				t.Errorf("%s, %s %s: %q, %s", version, r.Method, r.Path, op, got)
			}
			if got != "pass" {
				violations++
			}
		}
	}
	return violations, len(requests)
}

// The formats of the library are those of the spec, checked as in bodies
// (spec 010, format).
func TestSetFormats(t *testing.T) {
	// Formats that another package defined are gone.
	openapi3.DefineStringFormatValidator("uuid", openapi3.NewRegexpFormatValidator("^x$"))
	openapi3.DefineNumberFormatValidator("float", openapi3.NewRangeFormatValidator(0.0, 1.0))
	openapi3.DefineIntegerFormatValidator("int8", openapi3.NewRangeFormatValidator[int64](-128, 127))
	SetFormats()
	if got := slices.Sorted(maps.Keys(openapi3.SchemaStringFormats)); !slices.Equal(got, []string{"byte", "date", "date-time"}) {
		t.Errorf("string formats %v", got)
	}
	if got := slices.Sorted(maps.Keys(openapi3.SchemaIntegerFormats)); !slices.Equal(got, []string{"int32", "int64"}) {
		t.Errorf("integer formats %v", got)
	}
	if len(openapi3.SchemaNumberFormats) != 0 {
		t.Errorf("number formats %v", slices.Collect(maps.Keys(openapi3.SchemaNumberFormats)))
	}
	strs := openapi3.SchemaStringFormats
	for _, c := range []struct {
		format, value string
		ok            bool
	}{
		{"byte", "aGVsbG8=", true}, {"byte", "", true},
		{"byte", "aGVsbG8", false}, {"byte", "aGVs-G8=", false}, {"byte", "aGVs\nbG8=", false}, // the library's own accepts all three
		{"date", "2024-02-29", true}, {"date", "2023-02-29", false}, {"date", "2024-1-1", false},
		{"date-time", "2024-01-01T10:00:00Z", true}, {"date-time", "2024-01-01t10:00:00.5+01:00", true},
		{"date-time", "2024-01-01 10:00", false}, {"date-time", "2024-01-01", false},
	} {
		if err := strs[c.format].Validate(c.value); (err == nil) != c.ok {
			t.Errorf("%s %q: %v, want ok %v", c.format, c.value, err, c.ok)
		}
	}
	ints := openapi3.SchemaIntegerFormats
	for _, c := range []struct {
		format string
		value  int64
		ok     bool
	}{
		{"int32", 2147483647, true}, {"int32", -2147483648, true}, {"int32", 2147483648, false}, {"int32", -2147483649, false},
		{"int64", 9223372036854775807, true}, {"int64", -9223372036854775808, true},
	} {
		if err := ints[c.format].Validate(c.value); (err == nil) != c.ok {
			t.Errorf("%s %d: %v, want ok %v", c.format, c.value, err, c.ok)
		}
	}
}

// Check never panics and gives the same verdict twice, and for both
// versions of the document.
func FuzzCheck(f *testing.F) {
	for _, c := range []struct{ method, target, headers, body string }{
		{"GET", "/v1/invoices?limit=5&ids=1&ids=2&filter[status]=open&range=from,1,to,2", "x-tenant: abc\ncookie: session=abc", ""},
		{"GET", "/v1/invoices?limit=5&range=from, ,to,r", "", ""}, // two properties that do not decode
		{"GET", "/v1/invoices?filter[amount][min]=-1&tags=a,b&q=%7B%22a%22%3A1%7D", "x-ids: 1,2\nx-ids: 3", ""},
		{"GET", "/v1/invoices/7?verbose=true", "x-request: a", ""},
		{"HEAD", "/v1/r%C3%A4ume/abc", "", ""},
		{"GET", "/v1/files/a%2Fb", "", ""},
		{"POST", "/v1/invoices", "content-type: application/json", validInvoice},
		{"POST", "/v1/invoices", "content-type: application/json", invoiceWith(`"lines":[{"qty":1},{"qty":1}],"color":null`)},
		{"POST", "/v1/pets", "content-type: application/json", `{"petType":"dog","bark":true}`},
		{"PATCH", "/v1/invoices/7", "content-type: application/merge-patch+json\ncontent-encoding: identity", `{"note":null}`},
		{"POST", "/v1/anything", "", "x"},
	} {
		f.Add(c.method, c.target, c.headers, []byte(c.body))
	}
	cs := checkers(f, "")
	f.Fuzz(func(t *testing.T, method, target, headers string, body []byte) {
		r := Request{Method: method, Path: target, Body: body}
		for line := range strings.Lines(headers) {
			name, value, _ := strings.Cut(strings.TrimRight(line, "\n"), ":")
			r.Headers = append(r.Headers, Header{strings.ToLower(name), strings.TrimSpace(value)})
		}
		var verdicts []string
		for _, version := range []string{"3.0", "3.1", "3.0"} {
			op, got := outcome(t, cs[version], r)
			verdicts = append(verdicts, op+" "+got)
		}
		if verdicts[0] != verdicts[1] || verdicts[0] != verdicts[2] {
			t.Errorf("%q %q %q: %q", method, target, headers, verdicts)
		}
		if strings.HasPrefix(strings.SplitN(verdicts[0], " ", 2)[1], "error") {
			t.Errorf("%q %q %q: %s", method, target, headers, verdicts[0])
		}
	})
}

// A token is an index only in a schema that allows arrays and no objects;
// in an object it is a name that the request chose.
func TestChildOf(t *testing.T) {
	items := &openapi3.SchemaRef{Value: &openapi3.Schema{Type: &openapi3.Types{"integer"}}}
	array := &openapi3.SchemaRef{Value: &openapi3.Schema{Type: &openapi3.Types{"array"}, Items: items}}
	either := &openapi3.SchemaRef{Value: &openapi3.Schema{Type: &openapi3.Types{"array", "object"}, Items: items}}
	untyped := &openapi3.SchemaRef{Value: &openapi3.Schema{Items: items}}
	for _, c := range []struct {
		name   string
		schema *openapi3.SchemaRef
		tok    string
		want   *openapi3.SchemaRef
	}{
		{"an index", array, "0", items}, {"a large index", array, "12", items},
		{"a leading zero", array, "01", nil}, {"a name", array, "a", nil}, {"empty", array, "", nil},
		{"an array or an object", either, "0", nil}, {"no type", untyped, "0", nil},
		{"a string", &openapi3.SchemaRef{Value: &openapi3.Schema{Type: &openapi3.Types{"string"}, Items: items}}, "0", nil},
	} {
		if got := childOf(c.schema, c.tok); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// Below the top of a deepObject, the library checks a not next to a type or
// an enum, and the load refuses a not without either (spec 010,
// DOCUMENT_UNSUPPORTED).
func TestCheckDeepObjectNot(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /search:
    get:
      parameters:
        - name: f
          in: query
          style: deepObject
          schema:
            type: object
            properties:
              number: { type: integer, not: { enum: [5] } }
              word: { enum: [a, b], not: { enum: [a] } }
      responses: { "204": { description: done } }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for _, x := range []struct{ query, want string }{
			{"f[number]=4&f[word]=b", "pass"},
			{"f[number]=5", "request_invalid query f/number: not"},
			{"f[word]=a", "request_invalid query f/word: not"},
		} {
			if _, got := outcome(t, c, get("/search?"+x.query)); got != x.want {
				t.Errorf("%s, %s: %s, want %s", version, x.query, got, x.want)
			}
		}
	}
}

// The library builds every array of a deepObject up to its largest index
// before it checks maxItems. Indexes from 0 without a gap keep a query of
// 60 KB within milliseconds and a few MB (spec 010, Parameters); with an
// index 9999 in every item, the library took seconds and nearly 1 GB.
func TestCheckDeepObjectArrays(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /search:
    get:
      parameters:
        - name: f
          in: query
          style: deepObject
          schema:
            type: object
            properties:
              m: { type: array, maxItems: 5, items: { type: array, maxItems: 5, items: { type: integer } } }
              rows: { type: array, items: { type: object, properties: { tags: { type: array, items: { type: integer } } } } }
        - name: g
          in: query
          style: deepObject
          schema: { type: object, additionalProperties: { type: array, items: { type: array, items: { type: integer } } } }
      responses: { "204": { description: done } }
`
	query := func(key func(i int) string) string {
		var sb strings.Builder
		for i := 0; ; i++ {
			pair := key(i) + "=1"
			if sb.Len()+len(pair)+1 > 60000 {
				return sb.String()
			}
			if i > 0 {
				sb.WriteByte('&')
			}
			sb.WriteString(pair)
		}
	}
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for _, x := range []struct{ query, want string }{
			{query(func(i int) string { return fmt.Sprintf("f[m][%d][9999]", i) }), "request_invalid query f/m: style"},
			{query(func(i int) string { return fmt.Sprintf("f%%5Bm%%5D%%5B%d%%5D%%5B9999%%5D", i) }), "request_invalid query f/m: style"},
			{query(func(i int) string { return fmt.Sprintf("f[rows][%d][tags][9999]", i) }), "request_invalid query f/rows: style"},
			{query(func(i int) string { return fmt.Sprintf("g[k%d][0][9999]", i) }), "request_invalid query g: style"},
			{"f[m][0][0]=1&f[m][0][1]=2&f[m][1][0]=3", "pass"},
			{"f[m][0][0]=1&f[m][1][0]=2&f[m][2][0]=3&f[m][3][0]=4&f[m][4][0]=5&f[m][5][0]=6", "request_invalid query f/m: maxItems"},
		} {
			var got string
			var peak uint64
			took := timed(func() { peak, _ = heapPeak(func() { _, got = outcome(t, c, get("/search?"+x.query)) }) })
			if got != x.want {
				t.Errorf("%s, %.40s…: %s, want %s", version, x.query, got, x.want)
			}
			if b := bar(time.Second); took.over(b) || peak > 64<<20 {
				t.Errorf("%s, %.40s…: %v, %v, and %d MB", version, x.query, took, b, peak>>20)
			}
		}
	}
}

// A name or key of an object parameter with a control character breaks
// style in every style and place, before the library splits it at U+001F
// (spec 010, Parameters). Each of these queries of 60 KB took the library
// about 5 s and 1 GB.
func TestCheckControlNames(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /path/{p}:
    get:
      parameters:
        - { name: p, in: path, required: true, schema: { $ref: "#/components/schemas/M" } }
      responses: { "204": { description: done } }
  /form:
    get:
      parameters:
        - { name: e, in: query, schema: { $ref: "#/components/schemas/M" } }
        - { name: limit, in: query, schema: { type: integer } }
      responses: { "204": { description: done } }
  /flat:
    get:
      parameters:
        - { name: o, in: query, explode: false, schema: { $ref: "#/components/schemas/M" } }
      responses: { "204": { description: done } }
  /header:
    get:
      parameters:
        - { name: X-H, in: header, schema: { $ref: "#/components/schemas/M" } }
      responses: { "204": { description: done } }
  /deep:
    get:
      parameters:
        - { name: d, in: query, style: deepObject, schema: { $ref: "#/components/schemas/M" } }
      responses: { "204": { description: done } }
components:
  schemas:
    M: { type: object, properties: { m: { type: array, items: { type: array, items: { type: integer } } } } }
`
	fill := func(sep string, item func(i int) string) string {
		var sb strings.Builder
		for i := 0; ; i++ {
			s := item(i)
			if sb.Len()+len(s)+len(sep) > 60000 {
				return sb.String()
			}
			if i > 0 {
				sb.WriteString(sep)
			}
			sb.WriteString(s)
		}
	}
	b := bar(250 * time.Millisecond)
	if raceEnabled {
		b *= 10
	}
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for _, x := range []struct {
			r    Request
			want string
		}{
			{get("/form?" + fill("&", func(i int) string { return fmt.Sprintf("m%%1F%d%%1F9999=1", i) })), "request_invalid query e: style"},
			{get("/flat?o=" + fill(",", func(i int) string { return fmt.Sprintf("m%%1F%d%%1F9999,1", i) })), "request_invalid query o: style"},
			{get("/path/" + fill(",", func(i int) string { return fmt.Sprintf("m%%1F%d%%1F9999,1", i) })), "request_invalid path p: style"},
			{get("/header", "x-h", fill(",", func(i int) string { return fmt.Sprintf("m\x1f%d\x1f9999,1", i) })), "request_invalid header X-H: style"},
			{get("/deep?" + fill("&", func(i int) string { return fmt.Sprintf("d[m%%1F%d%%1F9999]=1", i) })), "request_invalid query d: style"},
			{get("/form?m=1&x%7F=1"), "request_invalid query e: style"}, // every name of the query
			{get("/form?limit=1&x%01=1"), "request_invalid query e: style"},
			{get("/form?limit=1&x=1"), "pass"},
			{get("/flat?o=m%01,1"), "request_invalid query o: style"},
			{get("/path/m%7F,1"), "request_invalid path p: style"},
			{get("/deep?d[m][0][0]=1"), "pass"},
		} {
			var got string
			var peak uint64
			d := timed(func() { peak, _ = heapPeak(func() { _, got = outcome(t, c, x.r) }) })
			if got != x.want {
				t.Errorf("%s, %.40s…: %s, want %s", version, x.r.Path, got, x.want)
			}
			if d.over(b) || peak > 8<<20 {
				t.Errorf("%s, %.40s…: %v, %v, and %d MB", version, x.r.Path, d, b, peak>>20)
			}
		}
	}
}

// An object parameter whose schema is a oneOf or an anyOf is checked
// against each member: the library decodes it with the first member that
// reads it and drops the other keys (spec 010, Parameters).
func TestCheckObjectAlternatives(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /one:
    get:
      parameters:
        - { name: f, in: query, style: deepObject, schema: { type: object, oneOf: [ { type: object, properties: { a: { type: integer } } } ] } }
      responses: { "204": { description: done } }
  /pet:
    get:
      parameters:
        - { name: p, in: query, style: deepObject, schema: { $ref: "#/components/schemas/Pet" } }
      responses: { "204": { description: done } }
  /flat:
    get:
      parameters:
        - { name: p, in: query, explode: false, schema: { $ref: "#/components/schemas/Pet" } }
      responses: { "204": { description: done } }
  /any:
    get:
      parameters:
        - name: f
          in: query
          style: deepObject
          schema:
            type: object
            anyOf:
              - { type: object, additionalProperties: false, properties: { x: { type: integer } } }
              - { type: object, properties: { m: { type: array, items: { type: array, items: { type: integer, maximum: 3 } } } } }
      responses: { "204": { description: done } }
  /open:
    get:
      parameters:
        - name: f
          in: query
          style: deepObject
          schema:
            type: object
            anyOf:
              - { type: object, properties: { x: { type: integer } } }
              - { type: object, properties: { m: { type: array, items: { type: array, items: { type: integer, maximum: 3 } } } } }
      responses: { "204": { description: done } }
  /shapes:
    get:
      parameters:
        - name: f
          in: query
          style: deepObject
          schema:
            type: object
            anyOf:
              - { type: object, properties: { m: { type: string } } }
              - { type: object, properties: { m: { type: array, items: { type: integer } } } }
      responses: { "204": { description: done } }
  /keys:
    get:
      parameters:
        - { name: k, in: query, style: deepObject, schema: { type: object, properties: { a: { type: string } }, oneOf: [ { required: [a] }, { required: [b] } ] } }
      responses: { "204": { description: done } }
  /must:
    get:
      parameters:
        - name: g
          in: query
          required: true
          style: deepObject
          schema:
            type: object
            minProperties: 1
            oneOf:
              - { type: object, required: [a], properties: { a: { type: integer } } }
              - { type: object, required: [b], properties: { b: { type: integer } } }
      responses: { "204": { description: done } }
  /form:
    get:
      parameters:
        - { name: q, in: query, schema: { type: object, anyOf: [ { type: object, required: [x], properties: { x: { type: integer } } }, { type: object, required: [y], properties: { y: { type: integer } } } ] } }
      responses: { "204": { description: done } }
  /tagged:
    get:
      parameters:
        - name: t
          in: query
          style: deepObject
          schema:
            type: object
            anyOf: [ { $ref: "#/components/schemas/Cat" }, { $ref: "#/components/schemas/Dog" } ]
            discriminator: { propertyName: kind }
      responses: { "204": { description: done } }
  /typed:
    get:
      parameters:
        - { name: k, in: query, style: deepObject, schema: { type: object, properties: { a: { type: integer } }, oneOf: [ { required: [a] }, { required: [b] } ] } }
      responses: { "204": { description: done } }
  /both:
    get:
      parameters:
        - { name: f, in: query, style: deepObject, schema: { type: object, oneOf: [ { type: object } ], anyOf: [ { type: object, properties: { a: { type: integer } } } ] } }
      responses: { "204": { description: done } }
  /wrapped:
    get:
      parameters:
        - { name: f, in: query, style: deepObject, schema: { type: object, allOf: [ { oneOf: [ { type: object, properties: { a: { type: integer } } } ] } ] } }
        - { name: g, in: query, explode: false, schema: { type: object, allOf: [ { oneOf: [ { type: object, properties: { a: { type: integer } } } ] } ] } }
        - { name: h, in: query, style: deepObject, schema: { allOf: [ { $ref: "#/components/schemas/One" } ] } }
      responses: { "204": { description: done } }
  /inner:
    get:
      parameters:
        - name: f
          in: query
          style: deepObject
          schema:
            type: object
            oneOf:
              - type: object
                required: [a]
                properties: { a: { type: integer } }
                oneOf: [ { required: [b] }, { required: [c] } ]
      responses: { "204": { description: done } }
components:
  schemas:
    One: { type: object, oneOf: [ { type: object, properties: { a: { type: integer } } } ] }
    Pet:
      type: object
      oneOf: [ { $ref: "#/components/schemas/Cat" }, { $ref: "#/components/schemas/Dog" } ]
      discriminator: { propertyName: kind, mapping: { cat: "#/components/schemas/Cat" } }
    Cat: { type: object, required: [kind], properties: { kind: { type: string }, lives: { type: integer } } }
    Dog: { type: object, required: [kind], properties: { kind: { type: string }, bark: { type: boolean } } }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for target, want := range map[string]string{
			"/one?f[a]=x": "request_invalid query f: oneOf", // the library let it pass
			"/one?f[a]=1": "pass",
			"/one":        "pass",
			// The discriminator chooses the member, also with explode false.
			"/pet?p[kind]=Cat&p[lives]=x":   "request_invalid query p/lives: type",
			"/pet?p[kind]=cat&p[lives]=1":   "pass",
			"/pet?p[kind]=Dog&p[bark]=true": "pass",
			"/pet?p[kind]=Dog&p[bark]=x":    "request_invalid query p/bark: type",
			"/pet?p[kind]=Bird":             "request_invalid query p/kind: discriminator",
			"/pet?p[lives]=1":               "request_invalid query p/kind: required",
			"/flat?p=kind,Cat,lives,x":      "request_invalid query p/lives: type",
			"/flat?p=kind,Dog,bark,x":       "request_invalid query p/bark: type",
			"/flat?p=kind,Dog,bark,true":    "pass",
			"/flat?p=lives,1":               "request_invalid query p/kind: required",
			"/any?f[m][0][0]=9":             "request_invalid query f: anyOf",
			"/any?f[m][0][0]=1":             "pass",
			"/any?f[x]=1":                   "pass",
			"/any?f[m][0][9999]=1":          "request_invalid query f/m: style", // the gap check follows the second member
			"/open?f[m][0][0]=9":            "pass",                             // the first member allows m
			"/shapes?f[m][5]=1":             "request_invalid query f/m: style", // m is an array in the second member
			"/shapes?f[m][0]=1":             "pass",
			"/shapes?f[m]=x":                "pass",
			"/keys?k[a]=1":                  "pass", // the library refused it
			"/keys?k[b]=1":                  "pass",
			"/keys?k[a]=1&k[b]=1":           "request_invalid query k: oneOf",
			"/keys?k[c]=1":                  "request_invalid query k: oneOf",
			"/must":                         "request_invalid query g: required",
			"/must?g[a]=x":                  "request_invalid query g: oneOf", // the library called it missing
			"/must?g[b]=1":                  "pass",
			"/must?g[a]=1&g[b]=1":           "request_invalid query g: oneOf",
			"/form?x=1":                     "pass",
			"/form?y=x":                     "request_invalid query q: anyOf",
			"/form?z=1":                     "pass", // q is not sent
			// An anyOf with a discriminator breaks anyOf at the object.
			"/tagged?t[kind]=Cat&t[lives]=x": "request_invalid query t: anyOf",
			"/tagged?t[kind]=Dog&t[lives]=x": "pass", // Dog allows lives
			"/tagged?t[lives]=1":             "request_invalid query t/kind: required",
			"/tagged?t[kind]=Bird":           "request_invalid query t/kind: discriminator",
			// The keywords next to the members are checked too.
			"/typed?k[a]=x": "request_invalid query k/a: type",
			"/typed?k[a]=1": "pass",
			// An anyOf next to a oneOf is checked at the parameter as well.
			"/both?f[a]=x": "request_invalid query f: anyOf",
			"/both?f[a]=1": "pass",
			// A oneOf in a member of an allOf is checked as one at the top.
			"/wrapped?f[a]=x": "request_invalid query f: oneOf",
			"/wrapped?f[a]=1": "pass",
			"/wrapped?g=a,x":  "request_invalid query g: oneOf",
			"/wrapped?h[a]=x": "request_invalid query h: oneOf",
			"/wrapped?h[a]=1": "pass",
			// A oneOf in a member of a oneOf is left to the library.
			"/inner?f[a]=1&f[b]=1": "pass",
		} {
			if _, got := outcome(t, c, get(target)); got != want {
				t.Errorf("%s, %s: %s, want %s", version, target, got, want)
			}
		}
	}
}

// A discriminator of a parameter whose mapping names a schema outside its
// members chooses that schema, as in a body: in this file, by name, and in
// another file.
func TestCheckMappingOutside(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /pets:
    get:
      parameters:
        - name: p
          in: query
          style: deepObject
          schema:
            type: object
            oneOf: [ { $ref: "#/components/schemas/Cat" } ]
            discriminator:
              propertyName: kind
              mapping: { bird: "#/components/schemas/Bird", wren: Bird, owl: "other.yaml#/components/schemas/Owl" }
      requestBody:
        content:
          application/json:
            schema:
              type: object
              oneOf: [ { $ref: "#/components/schemas/Cat" } ]
              discriminator:
                propertyName: kind
                mapping: { bird: "#/components/schemas/Bird", wren: Bird, owl: "other.yaml#/components/schemas/Owl" }
      responses: { "204": { description: done } }
components:
  schemas:
    Cat: { type: object, required: [kind], properties: { kind: { type: string }, lives: { type: integer } } }
    Bird: { type: object, required: [kind], properties: { kind: { type: string }, wings: { type: integer } } }
`
	other := `components:
  schemas:
    Owl: { type: object, required: [kind], properties: { kind: { type: string }, hoots: { type: integer } } }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		d := mustLoad(t, files("openapi.yaml", fmt.Sprintf(doc, version), "other.yaml", other), "openapi.yaml")
		c, err := d.Checker("")
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range []struct {
			r    Request
			want string
		}{
			{get("/pets?p[kind]=bird&p[wings]=x"), "request_invalid query p/wings: type"},
			{get("/pets?p[kind]=bird&p[wings]=2"), "pass"},
			{get("/pets?p[kind]=wren&p[wings]=x"), "request_invalid query p/wings: type"},
			{get("/pets?p[kind]=owl&p[hoots]=x"), "request_invalid query p/hoots: type"},
			{get("/pets?p[kind]=owl&p[hoots]=1"), "pass"},
			{get("/pets?p[kind]=Cat&p[lives]=x"), "request_invalid query p/lives: type"},
			{send("GET", "/pets", "application/json", `{"kind":"bird","wings":2}`), "pass"},
			{send("GET", "/pets", "application/json", `{"kind":"bird","wings":"x"}`), "request_invalid body /wings: type"},
		} {
			if _, got := outcome(t, c, x.r); got != x.want {
				t.Errorf("%s, %s: %s, want %s", version, x.r.Path, got, x.want)
			}
		}
	}
}

// Of the properties of an object parameter that the library cannot decode,
// the first by name is named, at every level, though the library walks
// them in the order of a Go map.
func TestCheckFirstParse(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /r:
    get:
      parameters:
        - { name: range, in: query, explode: false, schema: { type: object, additionalProperties: false, properties: { from: { type: integer }, to: { type: integer }, mid: { type: integer } } } }
        - name: f
          in: query
          style: deepObject
          schema:
            type: object
            properties:
              a: { type: object, properties: { x: { type: integer }, y: { type: integer }, z: { type: integer } } }
            additionalProperties: { type: integer }
      responses: { "204": { description: done } }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for _, x := range []struct{ target, want string }{
			{"/r?range=to,y,from,x,mid,z", "request_invalid query range/from: type"},
			{"/r?range=to,y,mid,z", "request_invalid query range/mid: type"},
			{"/r?f[a][z]=1&f[a][y]=q&f[a][x]=q", "request_invalid query f/a/x: type"},
			{"/r?f[a][z]=q&f[a][y]=q", "request_invalid query f/a/y: type"},
			{"/r?f[b]=q&f[c]=q", "request_invalid query f: additionalProperties"},
		} {
			for range 20 {
				if _, got := outcome(t, c, get(x.target)); got != x.want {
					t.Errorf("%s, %s: %s, want %s", version, x.target, got, x.want)
					break
				}
			}
		}
	}
}

// An object parameter with an allOf is checked against each member as a
// parameter of its own (spec 010, Parameters): the library decodes the value
// with each member in turn and keeps only the last one, so it drops the
// properties of the others and those next to the allOf.
func TestCheckObjectAllOf(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /form:
    get:
      parameters:
        - { name: f, in: query, schema: { type: object, allOf: [ { $ref: "#/components/schemas/Paging" }, { $ref: "#/components/schemas/Sorting" } ] } }
      responses: { "204": { description: done } }
  /next:
    get:
      parameters:
        - { name: f, in: query, schema: { type: object, properties: { sort: { type: string, enum: [asc, desc] } }, allOf: [ { $ref: "#/components/schemas/Paging" } ] } }
      responses: { "204": { description: done } }
  /deep:
    get:
      parameters:
        - { name: f, in: query, style: deepObject, schema: { $ref: "#/components/schemas/Query" } }
        - { name: X-F, in: header, schema: { $ref: "#/components/schemas/Query" } }
        - { name: c, in: cookie, explode: false, schema: { $ref: "#/components/schemas/Query" } }
      responses: { "204": { description: done } }
  /twice:
    get:
      parameters:
        - { name: f, in: query, style: deepObject, required: true, schema: { type: object, allOf: [ { $ref: "#/components/schemas/Paging" }, { $ref: "#/components/schemas/Paging" } ] } }
      responses: { "204": { description: done } }
  /p/{f}:
    get:
      parameters:
        - { name: f, in: path, required: true, schema: { $ref: "#/components/schemas/Query" } }
      responses: { "204": { description: done } }
components:
  schemas:
    Paging: { type: object, properties: { page_size: { type: integer, maximum: 100 } } }
    Sorting: { type: object, properties: { sort: { type: string, enum: [asc, desc] } } }
    Query: { type: object, allOf: [ { $ref: "#/components/schemas/Paging" }, { $ref: "#/components/schemas/Sorting" } ] }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for _, x := range []struct {
			r    Request
			want string
		}{
			{get("/form?page_size=1000"), "request_invalid query f/page_size: maximum"},
			{get("/form?sort=up"), "request_invalid query f/sort: enum"},
			{get("/form?page_size=10&sort=asc"), "pass"},
			{get("/form"), "pass"},
			{get("/next?sort=up"), "request_invalid query f/sort: enum"},
			{get("/next?page_size=1000"), "request_invalid query f/page_size: maximum"},
			{get("/next?page_size=10&sort=desc"), "pass"},
			{get("/deep?f[page_size]=1000"), "request_invalid query f/page_size: maximum"},
			{get("/deep?f[sort]=up"), "request_invalid query f/sort: enum"},
			{get("/deep?f[page_size]=1&f[sort]=asc"), "pass"},
			{get("/deep", "x-f", "page_size,1000"), "request_invalid header X-F/page_size: maximum"},
			{get("/deep", "x-f", "sort,up"), "request_invalid header X-F/sort: enum"},
			{get("/deep", "x-f", "page_size,1,sort,asc"), "pass"},
			{get("/deep", "cookie", "c=page_size,1000"), "request_invalid cookie c/page_size: maximum"},
			{get("/deep", "cookie", "c=sort,asc"), "pass"},
			{get("/p/page_size,1000"), "request_invalid path f/page_size: maximum"},
			{get("/p/sort,up"), "request_invalid path f/sort: enum"},
			{get("/p/sort,asc"), "pass"},
			{get("/twice?f[page_size]=1000"), "request_invalid query f/page_size: maximum"},
			{get("/twice?f[page_size]=1"), "pass"},
			{get("/twice"), "request_invalid query f: required"},
		} {
			if _, got := outcome(t, c, x.r); got != x.want {
				t.Errorf("%s, %s %v: %s, want %s", version, x.r.Path, x.r.Headers, got, x.want)
			}
		}
	}
}

// A member of an allOf that the value has passed is not checked again, so
// that a diamond of allOf members costs time by its levels, not by its
// paths: 11 levels of allOf: [$ref L1, $ref L1] took 16 ms without this and
// 0.06 ms with it (tested, 2026-12-28). With 12 levels above a property, the
// diamond meets more schemas than the load allows.
func TestCheckAllOfDiamond(t *testing.T) {
	timeOf := func(depth int) time.Duration {
		var sb strings.Builder
		sb.WriteString(`openapi: 3.0.3
info: { title: t, version: "1" }
paths:
  /s:
    get:
      parameters:
        - { name: f, in: query, style: deepObject, schema: { $ref: "#/components/schemas/L0" } }
      responses: { "204": { description: done } }
components:
  schemas:
`)
		for i := range depth {
			fmt.Fprintf(&sb, "    L%d: { type: object, allOf: [ { $ref: \"#/components/schemas/L%d\" }, { $ref: \"#/components/schemas/L%d\" } ] }\n", i, i+1, i+1)
		}
		fmt.Fprintf(&sb, "    L%d: { type: object, properties: { a: { type: string, maxLength: 3 } } }\n", depth)
		c := checkerOf(t, sb.String(), "")
		best := time.Hour
		for range 3 {
			start := time.Now()
			if _, got := outcome(t, c, get("/s?f[a]=x")); got != "pass" {
				t.Fatalf("depth %d: %s, want pass", depth, got)
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	one, eleven := timeOf(1), timeOf(11)
	if eleven > 100*one {
		t.Errorf("11 levels took %v, one level %v", eleven, one)
	}
}

// The walks through the members of a deepObject meet each schema once, so
// that a query of 60 KB against 12 levels of allOf: [$ref L1, $ref L1],
// just below the bound of the load, takes as long as against a few schemas:
// 120 ms against anyOf, and 7.5 s if each walk follows every path (tested,
// 2026-12-28). The load counts each member of an anyOf of a parameter
// twice, so 12 levels of anyOf no longer load. The budget of the
// parameters counts every path and the names of the object at each schema,
// so the test puts it out of reach.
func TestCheckDeepDiamondQuery(t *testing.T) {
	if raceEnabled {
		t.Skip("measures time")
	}
	defer func(p int64) { maxParameterSchemas = p }(maxParameterSchemas)
	maxParameterSchemas = 1 << 50
	c := checkerOf(t, diamondDoc("3.0.3", deepL0, allOfLevel, "{ type: object }", 12), "")
	var keys []string
	for i, n := 0, 0; n < 60_000; i++ {
		keys = append(keys, fmt.Sprintf("f[k%d]=x", i))
		n += len(keys[i]) + 1
	}
	var got string
	took := timed(func() { _, got = outcome(t, c, get("/q?"+strings.Join(keys, "&"))) })
	if got != "pass" {
		t.Fatalf("%s, want pass", got)
	}
	if b := bar(2 * time.Second); took.over(b) {
		t.Errorf("a query of 60 KB took %v, %v", took, b)
	}
}

// A schema that asserts nothing below it is checked in a parameter as in a
// body (spec 010, Memory): the load stops the library's question whether a
// schema is empty, and the library's answer let every value pass these
// schemas, also where not: {} refuses them. A value that is not an object
// chooses no branch of a discriminator: a body must fit every branch, and
// a parameter one branch of a oneOf, so that 1 against two branches that
// assert nothing passes in a body and breaks oneOf in a parameter (spec
// 010, discriminator, a known limit).
func TestCheckEmptySchemas(t *testing.T) {
	discriminated := `{ oneOf: [ { $ref: "#/components/schemas/A" }, { $ref: "#/components/schemas/B" } ], discriminator: { propertyName: t } }`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for _, c := range []struct{ schema, value, param, body string }{
			{"{ not: {} }", "1", "request_invalid query f: not", "request_invalid body: not"},
			{"{ oneOf: [ {}, {} ] }", "1", "request_invalid query f: oneOf", "request_invalid body: oneOf"},
			{"{ properties: { a: { not: {} } } }", `{"a":1}`, "request_invalid query f/a: not", "request_invalid body /a: not"},
			{discriminated, "1", "request_invalid query f: oneOf", "pass"},
			{discriminated, `"x"`, "request_invalid query f: oneOf", "pass"},
		} {
			ch := checkerOf(t, "openapi: "+version+`
info: { title: t, version: "1" }
paths:
  /q:
    get:
      parameters:
        - { name: f, in: query, content: { application/json: { schema: `+c.schema+` } } }
      responses: { "204": { description: done } }
  /b:
    post:
      requestBody: { content: { application/json: { schema: `+c.schema+` } } }
      responses: { "204": { description: done } }
components:
  schemas:
    A: { description: a }
    B: { description: b }
`, "")
			if _, got := outcome(t, ch, get("/q?f="+url.QueryEscape(c.value))); got != c.param {
				t.Errorf("%s, %s, %s in a parameter: %s, want %s", version, c.schema, c.value, got, c.param)
			}
			if _, got := outcome(t, ch, post("/b", c.value)); got != c.body {
				t.Errorf("%s, %s, %s in a body: %s, want %s", version, c.schema, c.value, got, c.body)
			}
		}
	}
}

// For each required name that an object lacks, the library searches the
// members of allOf for a readOnly property of that name, and the budget
// counts the search (spec 010, Memory): 5 empty objects against 1,000 such
// names at the end of a chain of 1,000 levels took 1.5 s. A short chain
// with few names passes.
func TestCheckRequiredSearch(t *testing.T) {
	doc := func(version string, levels, names int) string {
		var required, props []string
		for i := range names {
			required = append(required, fmt.Sprintf("k%d", i))
			props = append(props, fmt.Sprintf("k%d: { readOnly: true }", i))
		}
		return strings.Replace(chainDoc(version, `  /q:
    get:
      parameters:
        - { name: f, in: query, content: { application/json: { schema: { type: array, items: { $ref: "#/components/schemas/L0" } } } } }
      responses: { "204": { description: done } }
`, "{ properties: { "+strings.Join(props, ", ")+" } }", levels), "L0: { allOf:", "L0: { type: object, required: [ "+strings.Join(required, ", ")+" ], allOf:", 1)
	}
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for _, c := range []struct {
			levels, names, objects int
			want                   string
		}{
			{100, 100, 5, "pass"},
			{1000, 1000, 5, "request_too_complex query f: schemas"},
			{1000, 1000, 0, "pass"},
		} {
			value := "[" + strings.TrimSuffix(strings.Repeat("{},", c.objects), ",") + "]"
			if _, got := outcome(t, checkerOf(t, doc(version, c.levels, c.names), ""), get("/q?f="+url.QueryEscape(value))); got != c.want {
				t.Errorf("%s, %d empty objects against %d names at the end of %d levels: %s, want %s", version, c.objects, c.names, c.levels, got, c.want)
			}
		}
	}
}

// The JSON value of a content parameter is checked for names in another
// case as a body is (spec 010, Names in another case): ASP.NET Core with the
// web defaults binds QTY to Qty.
func TestCheckContentNameCase(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /search:
    get:
      parameters:
        - name: filter
          in: query
          content:
            application/json:
              schema:
                type: object
                properties:
                  qty: { type: integer, minimum: 0 }
                  inner: { type: object, properties: { size: { type: integer } } }
                  list: { type: array, items: { type: object, properties: { tag: { type: string } } } }
                  pick: { oneOf: [ { type: object, required: [a], properties: { a: { type: integer, maximum: 1 } } }, { type: object, required: [b] } ] }
        - name: X-F
          in: header
          content: { application/json: { schema: { type: object, properties: { qty: { type: integer } } } } }
        - name: free
          in: query
          content: { application/json: { schema: { type: object, additionalProperties: { type: object, properties: { qty: { type: integer } } } } } }
        - name: pet
          in: query
          content:
            application/json:
              schema:
                oneOf: [ { $ref: "#/components/schemas/Cat" }, { $ref: "#/components/schemas/Dog" } ]
                discriminator: { propertyName: kind }
      responses: { "204": { description: done } }
components:
  schemas:
    Cat: { type: object, required: [kind], properties: { kind: { type: string }, lives: { type: integer } } }
    Dog: { type: object, required: [kind], properties: { kind: { type: string }, bark: { type: boolean } } }
`
	q := url.QueryEscape
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for _, x := range []struct {
			r    Request
			want string
		}{
			{get("/search?filter=" + q(`{"qty":-5}`)), "request_invalid query filter/qty: minimum"},
			{get("/search?filter=" + q(`{"QTY":-5}`)), "request_invalid query filter: nameCase"},
			{get("/search?filter=" + q(`{"qty":1,"QTY":-5}`)), "request_invalid query filter: duplicateName"},
			{get("/search?filter=" + q(`{"qty":1,"other":2}`)), "pass"},
			{get("/search?filter=" + q(`{"inner":{"Size":1}}`)), "request_invalid query filter: nameCase"},
			{get("/search?filter=" + q(`{"list":[{"tag":"x"},{"TAG":"y"}]}`)), "request_invalid query filter: nameCase"},
			{get("/search?filter=" + q(`{"pick":{"b":1,"A":5}}`)), "request_invalid query filter: nameCase"},
			{get("/search?filter=" + q(`{"pick":{"b":1}}`)), "pass"},
			{get("/search?filter=" + q(`{"İnner":{}}`)), "request_invalid query filter: nameCase"},
			{get("/search?free=" + q(`{"k":{"QTY":1}}`)), "request_invalid query free: nameCase"},
			{get("/search?free=" + q(`{"K":{"qty":1}}`)), "pass"},
			{get("/search", "x-f", `{"Qty":1}`), "request_invalid header X-F: nameCase"},
			{get("/search", "x-f", `{"qty":1}`), "pass"},
			// Of the branches of a discriminator, only the chosen one counts.
			{get("/search?pet=" + q(`{"kind":"Cat","LIVES":1}`)), "request_invalid query pet: nameCase"},
			{get("/search?pet=" + q(`{"kind":"Dog","LIVES":1}`)), "pass"},
			{get("/search?pet=" + q(`{"kind":"Dog","Bark":true}`)), "request_invalid query pet: nameCase"},
		} {
			if _, got := outcome(t, c, x.r); got != x.want {
				t.Errorf("%s, %s %v: %s, want %s", version, x.r.Path, x.r.Headers, got, x.want)
			}
		}
	}
}

// A query, header or cookie name that a backend may read as a declared
// parameter counts as it (spec 010, Parameters; decided, Andreas,
// 2026-12-28). rules.alias: allow turns the check off.
func TestCheckAliases(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /a:
    get:
      parameters:
        - { name: page_size, in: query, schema: { type: integer, maximum: 10 } }
        - { name: Page.Size, in: query, schema: { type: integer } }
        - { name: filter, in: query, style: deepObject, schema: { type: object, properties: { a: { type: integer } } } }
        - { name: point, in: query, schema: { type: object, properties: { x: { type: integer } } } }
        - { name: X-Api-Key, in: header, schema: { type: string } }
        - { name: X_Trace, in: header, schema: { type: string } }
        - { name: sess, in: cookie, schema: { type: string } }
      responses: { "204": { description: done } }
  /b:
    get:
      parameters:
        - { name: page_size, in: query, schema: { type: integer, maximum: 10 } }
        - { name: ids, in: query, schema: { type: array, maxItems: 2, items: { type: string } } }
        - { name: shape, in: query, schema: { type: object, allOf: [ { properties: { w: { type: integer } } } ] } }
        - { name: point, in: query, schema: { type: object, properties: { x: { type: integer }, y: { type: integer } } } }
        - { name: page_size, in: cookie, schema: { type: integer, maximum: 10 } }
      responses: { "204": { description: done } }
  /c:
    get:
      parameters:
        - { name: point, in: query, schema: { type: object, properties: { x: { type: integer }, X: { type: integer } } } }
        - { name: sess, in: cookie, schema: { type: string } }
        - { name: Sess, in: cookie, schema: { type: string } }
        - { name: "tags[]", in: query, schema: { type: array, items: { type: string } } }
      responses: { "204": { description: done } }
  /d:
    get:
      parameters:
        - { name: "page[size]", in: query, schema: { type: integer, maximum: 10 } }
        - { name: "filter[status]", in: query, schema: { type: string } }
        - { name: "fields[articles]", in: query, schema: { type: string } }
      responses: { "204": { description: done } }
`
	cases := []struct {
		r    Request
		want string
	}{
		{get("/a?page_size=1&filter[a]=1&x=1", "x-api-key", "k", "cookie", "sess=1"), "pass"},
		{get("/a?PAGE_SIZE=99"), "request_invalid query page_size: alias"},
		{get("/a?page%20size=99"), "request_invalid query page_size: alias"},
		{get("/a?page[size=99"), "request_invalid query page_size: alias"},
		{get("/a?page_size=1&Page_Size=99"), "request_invalid query page_size: repeated"},
		{get("/a?Filter[a]=x"), "request_invalid query filter: alias"},
		{get("/a?filter[a]=1&FILTER[a]=x"), "request_invalid query filter: repeated"},
		{get("/a?X=1"), "request_invalid query point: alias"},
		{get("/a", "x_api_key", "k"), "request_invalid header X-Api-Key: alias"},
		{get("/a", "x-api-key", "k", "x_api_key", "j"), "request_invalid header X-Api-Key: repeated"},
		{get("/a", "x_trace", "t", "x-trace", "u"), "request_invalid header X_Trace: repeated"},
		{get("/a", "cookie", "SESS=1"), "request_invalid cookie sess: alias"},
		{get("/a", "cookie", "sess=1; Sess=2"), "request_invalid cookie sess: repeated"},
		// PHP reads . as _, also where the document declares no Page.Size.
		{get("/b?page.size=99"), "request_invalid query page_size: alias"},
		// qs, PHP, Rack, Spring and ASP.NET Core read name[] and name[0] as
		// name.
		{get("/b?page_size[]=99"), "request_invalid query page_size: alias"},
		{get("/b?page_size[0]=99"), "request_invalid query page_size: alias"},
		{get("/b?page_size%5B0%5D%5B%5D=99"), "request_invalid query page_size: alias"},
		{get("/b?page_size=1&page_size[]=99"), "request_invalid query page_size: repeated"},
		{get("/b?ids[]=x&ids[]=y&ids[]=z"), "request_invalid query ids: alias"},
		{get("/b?ids=x&ids=y"), "pass"},
		// qs and PHP read name[a] as a member of name: body-parser reads
		// role[$ne]=user as {"role":{"$ne":"user"}}.
		{get("/b?page_size[x]=99"), "request_invalid query page_size: alias"},
		{get("/b?page_size[$ne]=1"), "request_invalid query page_size: alias"},
		{get("/b?page_size[a][0][]=1"), "request_invalid query page_size: alias"},
		{get("/b?page_size=1&page_size[a]=99"), "request_invalid query page_size: repeated"},
		// PHP ignores what follows the ] of an index, unless it is another [.
		{get("/b?page_size[a]]=99"), "request_invalid query page_size: alias"},
		{get("/b?page_size[a]x=99"), "request_invalid query page_size: alias"},
		{get("/b?page_size[x[a]]=99"), "request_invalid query page_size: alias"},
		{get("/b?page_size]x[=99"), "pass"},
		// qs reads a name that begins with [c] as c: [qty]=999 as qty, and
		// [role][$ne]=user as {"role":{"$ne":"user"}}.
		{get("/b?[page_size]=99"), "request_invalid query page_size: alias"},
		{get("/b?page_size=1&[page_size]=99"), "request_invalid query page_size: repeated"},
		{get("/b?[page_size][$ne]=1"), "request_invalid query page_size: alias"},
		{get("/b?[page_size]x=99"), "request_invalid query page_size: alias"},
		{get("/b?[Page.Size]=99"), "request_invalid query page_size: alias"},
		{get("/a?[filter][a]=x"), "request_invalid query filter: alias"},
		{get("/b?[[page_size]]=99"), "pass"},
		{get("/b?[page_size=99"), "pass"},
		{get("/b?%20[page_size]=99"), "pass"},
		// A declared name with an index other than [] or a number meets
		// only the names with its base and its first index: PHP and qs
		// read page[number] as another member of page, and JSON:API and
		// Rails send such names side by side.
		{get("/d?page[size]=10&page[number]=2"), "pass"},
		{get("/d?filter[status]=a&filter[owner]=b"), "pass"},
		{get("/d?fields[articles]=t&fields[people]=n"), "pass"},
		{get("/d?fields[people]=n"), "pass"},
		{get("/d?page=1"), "pass"},
		{get("/d?PAGE[size]=99"), "request_invalid query page[size]: alias"},
		{get("/d?page.size]=99"), "pass"},
		{get("/d?page[size][0]=99"), "request_invalid query page[size]: alias"},
		{get("/d?page[size]x=99"), "request_invalid query page[size]: alias"},
		{get("/d?[page][size]=99"), "request_invalid query page[size]: alias"},
		{get("/d?page[size]=1&page[SIZE]=99"), "request_invalid query page[size]: repeated"},
		// PHP drops spaces in front of a name and ends it at a NUL; Spring
		// binds !name as name.
		{get("/b?+page_size=99"), "request_invalid query page_size: alias"},
		{get("/b?%20%20page_size=99"), "request_invalid query page_size: alias"},
		{get("/b?page_size%00=99"), "request_invalid query page_size: alias"},
		{get("/b?page_size%00x=99"), "request_invalid query page_size: alias"},
		{get("/b?!page_size=99"), "request_invalid query page_size: alias"},
		{get("/b?W=5"), "request_invalid query shape: alias"},        // a property of a member
		{get("/b?x=1&Y=2"), "request_invalid query point: alias"},    // y itself is not sent
		{get("/b?x=1&X=2"), "request_invalid query point: repeated"}, // x is
		{get("/b", "cookie", "page.size=99"), "request_invalid cookie page_size: alias"},
		{get("/b", "cookie", "PAGE_SIZE=99"), "request_invalid cookie page_size: alias"},
		// Names that the operation declares are no aliases of each other.
		{get("/a?Page.Size=1&page_size=1"), "pass"},
		{get("/a", "x_trace", "t", "x-api-key", "k"), "pass"},
		{get("/a", "X-API-KEY", "k"), "pass"},
		{get("/c?x=1&X=2"), "pass"},
		{get("/c", "cookie", "sess=1; Sess=2"), "pass"},
		{get("/c?tags[]=a&tags[]=b"), "pass"},
		{get("/c?tags=a"), "request_invalid query tags[]: alias"},
	}
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for _, x := range cases {
			if _, got := outcome(t, c, x.r); got != x.want {
				t.Errorf("%s, %s %v: %s, want %s", version, x.r.Path, x.r.Headers, got, x.want)
			}
			// Each switch turns off only its own rule: under rules.alias:
			// allow an alias next to the name is still repeated, under
			// rules.repeated: allow it breaks alias, and with both it is an
			// undeclared name.
			alias, repeated, both := x.want, x.want, "pass"
			if strings.HasSuffix(x.want, ": alias") {
				alias = "pass"
			}
			// A name with a control character breaks style at an exploded
			// object, which reads every name of the query.
			if strings.Contains(x.r.Path, "%00") {
				alias, both = "request_invalid query shape: style", "request_invalid query shape: style"
			}
			if r, ok := strings.CutSuffix(x.want, ": repeated"); ok {
				repeated = r + ": alias"
			}
			for _, o := range []struct {
				name string
				o    Options
				want string
			}{
				{"rules.alias: allow", Options{AllowAlias: true}, alias},
				{"rules.repeated: allow", Options{AllowRepeated: true}, repeated},
				{"both", Options{AllowAlias: true, AllowRepeated: true}, both},
			} {
				if _, got := outcome(t, c.With(o.o), x.r); got != o.want {
					t.Errorf("%s, %s, %s %v: %s, want %s", version, o.name, x.r.Path, x.r.Headers, got, o.want)
				}
			}
		}
	}
	// Go refuses a cookie name with [, which PHP would read as an array.
	c := checkerOf(t, fmt.Sprintf(doc, "3.0.3"), "")
	if _, got := outcome(t, c, get("/b", "cookie", "page_size[]=99")); got != "request_invalid cookie: syntax" {
		t.Errorf("cookie page_size[]: %s, want request_invalid cookie: syntax", got)
	}
}

// A query name that the operation does not declare and that names a
// property at the top of its JSON body breaks alias at that property
// (spec 010, Undeclared parameters and headers): Laravel's input() fills
// the names that the body lacks from the query.
func TestCheckBodyAlias(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /users:
    post:
      parameters:
        - { name: dry_run, in: query, schema: { type: boolean } }
        - { name: tag, in: query, schema: { type: string } }
      requestBody:
        content:
          application/json:
            schema:
              type: object
              additionalProperties: false
              properties:
                name: { type: string }
                role: { type: string, enum: [user] }
                a/b: { type: string }
                tag: { type: string }
              allOf: [ { properties: { team: { type: string } } } ]
          application/xml:
            schema: { type: object, properties: { note: { type: string } } }
      responses: { "204": { description: done } }
    get:
      responses: { "204": { description: done } }
  /rails:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema: { type: object, properties: { "user[name]": { type: string }, "user[email]": { type: string } } }
      responses: { "204": { description: done } }
`
	body := `{"name":"x"}`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for _, x := range []struct {
			r    Request
			want string
		}{
			{post("/users?role=admin", body), "request_invalid body /role: alias"},
			{post("/users?Role=admin", body), "request_invalid body /role: alias"},
			{post("/users?role[]=admin", body), "request_invalid body /role: alias"},
			{post("/users?role[x]=admin", body), "request_invalid body /role: alias"},
			{post("/users?a/b=1", body), "request_invalid body /a~1b: alias"},
			{post("/users?team=x", body), "request_invalid body /team: alias"},
			{post("/users?role=admin", `{"role":"user"}`), "request_invalid body /role: alias"},
			{send("POST", "/users?role=admin", "", ""), "request_invalid body /role: alias"},
			{post("/users?dry_run=true&tag=x", body), "pass"}, // declared names
			{post("/users?other=1&note=x", body), "pass"},
			{get("/users?role=admin"), "pass"},
			// A declared name with an index meets only the names with its
			// base and its first index.
			{form("/rails?user[remember_me]=1", "user[name]=a&user[email]=b"), "pass"},
			{form("/rails?user[name]=x", "user[email]=b"), "request_invalid body /user[name]: alias"},
		} {
			if _, got := outcome(t, c, x.r); got != x.want {
				t.Errorf("%s, %s %s: %s, want %s", version, x.r.Method, x.r.Path, got, x.want)
			}
			if _, got := outcome(t, c.With(Options{AllowAlias: true}), x.r); got != "pass" {
				t.Errorf("%s, rules.alias: allow, %s %s: %s, want pass", version, x.r.Method, x.r.Path, got)
			}
		}
	}
}

// A POST that asks the backend to run it as another method is
// request_invalid with the rule methodOverride (spec 010, Method override):
// Symfony and Laravel would run the operation of that method, whose check
// never ran.
func TestCheckMethodOverride(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /users/{id}:
    parameters:
      - { name: id, in: path, required: true, schema: { type: integer } }
    post:
      requestBody: { content: { application/json: { schema: { type: object } } } }
      responses: { "204": { description: done } }
    put:
      requestBody:
        content:
          application/json:
            schema: { type: object, additionalProperties: false, properties: { role: { enum: [user] } } }
      responses: { "204": { description: done } }
  /tunnel:
    post:
      parameters:
        - { name: x-http-method-override, in: header, schema: { type: string } }
        - { name: _method, in: query, schema: { type: string } }
      responses: { "204": { description: done } }
`
	body := `{"role":"admin"}`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for _, x := range []struct {
			r    Request
			want string
		}{
			{send("PUT", "/users/5", "application/json", body), "request_invalid body /role: enum"},
			{post("/users/5", body), "pass"},
			{post("/users/5", body, "x-http-method-override", "PUT"), "request_invalid header X-HTTP-Method-Override: methodOverride"},
			{post("/users/5", body, "x-http-method-override", " put "), "request_invalid header X-HTTP-Method-Override: methodOverride"},
			{post("/users/5", body, "x_http_method_override", "PUT"), "request_invalid header X-HTTP-Method-Override: methodOverride"},
			{post("/users/5", body, "x-http-method", "DELETE"), "request_invalid header X-HTTP-Method: methodOverride"},
			{post("/users/5", body, "x-method-override", "PATCH"), "request_invalid header X-Method-Override: methodOverride"},
			{post("/users/5", body, "x-http-method-override", "POST"), "pass"},
			{post("/users/5", body, "x-http-method-override", ""), "pass"},
			{post("/users/5?_method=PUT", body), "request_invalid query _method: methodOverride"},
			{post("/users/5?_METHOD=put", body), "request_invalid query _method: methodOverride"},
			{post("/users/5?.method=PUT", body), "request_invalid query _method: methodOverride"},
			{post("/users/5?_method=post", body), "pass"},
			{send("PUT", "/users/5?_method=DELETE", "application/json", `{"role":"user"}`, "x-http-method-override", "DELETE"), "pass"}, // only a POST is overridden
			{post("/tunnel?_method=PUT", "", "x-http-method-override", "PUT"), "pass"},                                                  // the operation declares both
			{post("/tunnel", "", "x-method-override", "PUT"), "request_invalid header X-Method-Override: methodOverride"},
		} {
			if _, got := outcome(t, c, x.r); got != x.want {
				t.Errorf("%s, %s %s %v: %s, want %s", version, x.r.Method, x.r.Path, x.r.Headers, got, x.want)
			}
			// methodOverride: allow turns the check off (decided, Andreas,
			// 2026-12-28).
			want := x.want
			if strings.HasSuffix(want, ": methodOverride") {
				want = "pass"
			}
			if _, got := outcome(t, c.With(Options{AllowMethodOverride: true}), x.r); got != want {
				t.Errorf("%s, methodOverride allow, %s %s %v: %s, want %s", version, x.r.Method, x.r.Path, x.r.Headers, got, want)
			}
		}
	}
}

// kinPattern rewrites a pattern as the library does before it compiles
// one: the copy then matches what the library would match, and fails to
// compile what it would fail to compile. The library rewrites \uXXXX only
// with upper-case digits.
func TestKinPattern(t *testing.T) {
	for _, p := range []string{`^caf\u00e9$`, `^caf\u00E9$`, `^caf\u00e9\u00E9$`, `\u004`, `\\u0041`, `[\u0041-\u005A]+`} {
		re, err := counted.Compile(kinPattern(p))
		for _, s := range []string{"café", "caféé", "cafe", "A", "Z", `\u0041`, `\A`} {
			want := (&openapi3.Schema{Type: &openapi3.Types{openapi3.TypeString}, Pattern: p}).VisitJSON(s)
			switch {
			case err != nil:
				if want == nil || !strings.Contains(want.Error(), "error parsing regexp") {
					t.Errorf("%#q: the copy does not compile it (%v), the library gives %v", p, err, want)
				}
			case re.MatchString(s) != (want == nil):
				t.Errorf("%#q on %q: the copy matches %v, the library gives %v", p, s, re.MatchString(s), want)
			}
		}
	}
}

// The rule of a query that url.ParseQuery refuses (spec 010, Query and
// cookie syntax): more pieces than Go reads are syntax, else the first pair
// with a fault counts, a ; as semicolon and an invalid escape as syntax.
func TestQueryRule(t *testing.T) {
	many := strings.Repeat("a=1&", 10_000) + "b;=1"
	for raw, want := range map[string]string{
		"a=1;b=2":          RuleSemicolon,
		"a;":               RuleSemicolon,
		"a=%3B&b=1;c":      RuleSemicolon,
		"a=1;b&c=%zz":      RuleSemicolon,
		"c=%zz&a=1;b":      RuleSyntax,
		"a=%2&b;":          RuleSyntax,
		"a=%&b;":           RuleSyntax,
		"a=%2z&b;":         RuleSyntax,
		"a=%z2&b;":         RuleSyntax,
		"%zz=1&b;":         RuleSyntax,
		"a=%41%42&b;":      RuleSemicolon,
		many:               RuleSyntax,
		many[len("a=1&"):]: RuleSemicolon,
	} {
		if _, err := url.ParseQuery(raw); err == nil {
			t.Fatalf("%.20q: url.ParseQuery accepts it", raw)
		}
		if got := queryRule(raw); got != want {
			t.Errorf("%.20q: %s, want %s", raw, got, want)
		}
	}
}
