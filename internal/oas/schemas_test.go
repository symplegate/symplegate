package oas

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// schemasDoc has a body and parameters of every shape whose schemas meet
// one schema for each value and one for the array or object.
func schemasDoc(version string) string {
	return `openapi: ` + version + `
info: { title: t, version: "1" }
paths:
  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: array, items: { type: integer } } } } }
      responses: { "204": { description: done } }
  /s:
    post:
      requestBody: { content: { application/json: { schema: { type: string, maxLength: 100000 } } } }
      responses: { "204": { description: done } }
  /n:
    post:
      requestBody: { content: { application/json: { schema: { type: object, properties: { a: { type: integer } } } } } }
      responses: { "204": { description: done } }
  /q:
    get:
      parameters:
        - { name: ids, in: query, schema: { type: array, items: { type: integer } } }
        - { name: csv, in: query, explode: false, schema: { type: array, items: { type: integer } } }
        - { name: f, in: query, content: { application/json: { schema: { type: array, items: { type: integer } } } } }
        - { name: d, in: query, style: deepObject, schema: { type: object, additionalProperties: { type: object, additionalProperties: { type: integer } } } }
        - { name: X-Ids, in: header, schema: { type: array, items: { type: integer } } }
      responses: { "204": { description: done } }
  /o:
    get:
      parameters:
        - { name: o, in: query, schema: { type: object, additionalProperties: { type: integer } } }
      responses: { "204": { description: done } }
`
}

// zeros gives n zeros joined by sep.
func zeros(n int, sep string) string { return strings.TrimSuffix(strings.Repeat("0"+sep, n), sep) }

// fill gives a JSON array of item, as many as fit into size bytes.
func fill(item string, size int) string {
	var sb strings.Builder
	sb.WriteString("[" + item)
	for sb.Len()+len(item)+2 <= size {
		sb.WriteString("," + item)
	}
	sb.WriteByte(']')
	return sb.String()
}

// ipv6 is a common pattern for an IPv6 address, of 967 instructions, and
// ipv6YAML the same in a double-quoted YAML string.
const ipv6 = `^(([0-9a-fA-F]{1,4}:){7,7}[0-9a-fA-F]{1,4}|([0-9a-fA-F]{1,4}:){1,7}:|([0-9a-fA-F]{1,4}:){1,6}:[0-9a-fA-F]{1,4}|([0-9a-fA-F]{1,4}:){1,5}(:[0-9a-fA-F]{1,4}){1,2}|([0-9a-fA-F]{1,4}:){1,4}(:[0-9a-fA-F]{1,4}){1,3}|([0-9a-fA-F]{1,4}:){1,3}(:[0-9a-fA-F]{1,4}){1,4}|([0-9a-fA-F]{1,4}:){1,2}(:[0-9a-fA-F]{1,4}){1,5}|[0-9a-fA-F]{1,4}:((:[0-9a-fA-F]{1,4}){1,6})|:((:[0-9a-fA-F]{1,4}){1,7}|:)|fe80:(:[0-9a-fA-F]{0,4}){0,4}%[0-9a-zA-Z]{1,}|::(ffff(:0{1,4}){0,1}:){0,1}((25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])\.){3,3}(25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])|([0-9a-fA-F]{1,4}:){1,4}:((25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])\.){3,3}(25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9]))$`

var ipv6YAML = strings.ReplaceAll(ipv6, `\`, `\\`)

// A request whose check would meet more schemas than the bound is
// request_too_complex with the rule schemas: the parameters by what the keys
// and items that the request sends can meet, before the library checks them
// (spec 010, Memory). The test lowers the bound to ten. The body has a bound
// of its own (TestCheckBodyWork).
func TestCheckSchemas(t *testing.T) {
	defer func(p int64) { maxParameterSchemas = p }(maxParameterSchemas)
	maxParameterSchemas = 10
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, schemasDoc(version), "")
		names := func(n int) string {
			var q []string
			for i := range n {
				q = append(q, fmt.Sprintf("n%d=0", i))
			}
			return strings.Join(q, "&")
		}
		deep := func(n int) string {
			var q []string
			for i := range n {
				q = append(q, fmt.Sprintf("d[a][b%d]=0", i))
			}
			return strings.Join(q, "&")
		}
		for _, cc := range []struct {
			name string
			r    Request
			want string
		}{
			{"nine query items", get("/q?ids=" + zeros(9, "&ids=")), "pass"},
			{"ten query items", get("/q?ids=" + zeros(10, "&ids=")), "request_too_complex query ids: schemas"},
			{"nine items in one value", get("/q?csv=" + zeros(9, ",")), "pass"},
			{"ten items in one value", get("/q?csv=" + zeros(10, ",")), "request_too_complex query csv: schemas"},
			{"nine items of a content parameter", get("/q?f=" + url.QueryEscape("["+zeros(9, ",")+"]")), "pass"},
			{"ten items of a content parameter", get("/q?f=" + url.QueryEscape("["+zeros(10, ",")+"]")), "request_too_complex query f: schemas"},
			// The object, its key a and the keys below it.
			{"eight keys of a deepObject", get("/q?" + deep(8)), "pass"},
			{"nine keys of a deepObject", get("/q?" + deep(9)), "request_too_complex query d: schemas"},
			{"nine header items", get("/q", "x-ids", zeros(9, ",")), "pass"},
			{"ten header items", get("/q", "x-ids", zeros(10, ",")), "request_too_complex header X-Ids: schemas"},
			{"nine names of an exploded object", get("/o?" + names(9)), "pass"},
			{"ten names of an exploded object", get("/o?" + names(10)), "request_too_complex query o: schemas"},
			// The parameters of a request share the bound.
			{"two parameters", get("/q?ids=" + zeros(5, "&ids=") + "&csv=" + zeros(3, ",")), "pass"},
			{"two parameters above the bound", get("/q?ids=" + zeros(5, "&ids=") + "&csv=" + zeros(4, ",")), "request_too_complex query csv: schemas"},
		} {
			if _, got := outcome(t, c, cc.r); got != cc.want {
				t.Errorf("%s, %s: %s, want %s", version, cc.name, got, cc.want)
			}
		}
	}
}

// The check of a body may do bodyWorkFloor units of work, and
// bodyWorkPerValue more for each value that the scan counts and for each
// 16 bytes of the body (spec 010, Memory). The test lowers them. [0,…] of n
// items costs 2n+1 units: the array, the walk of its items, and each item.
// A string that maxLength reads costs one unit for each 16 bytes.
func TestCheckBodyWork(t *testing.T) {
	defer func(f, p int64) { bodyWorkFloor, bodyWorkPerValue = f, p }(bodyWorkFloor, bodyWorkPerValue)
	thousand := post("/b", "["+zeros(1000, ",")+"]")        // 2,001 units, 1,002 values, 2,001 bytes
	long := post("/s", `"`+strings.Repeat("a", 16_000)+`"`) // 1,001 units, 1 value, 16,002 bytes
	// 1,002 units: the object, the one name that properties looks up, and
	// the 1,000 names that nameCase walks.
	var names []string
	for i := range 1000 {
		names = append(names, `"n`+strconv.Itoa(i)+`":1`)
	}
	wide := post("/n", "{"+strings.Join(names, ",")+"}")
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, schemasDoc(version), "")
		for _, cc := range []struct {
			name       string
			floor, per int64
			r          Request
			want       string
		}{
			{"nine items within the floor", 20, 0, post("/b", "["+zeros(9, ",")+"]"), "pass"},
			{"ten items above it", 20, 0, post("/b", "["+zeros(10, ",")+"]"), "request_too_complex body: schemas"},
			{"two units for each value", 0, 2, thousand, "pass"},
			{"one unit for each value", 0, 1, thousand, "request_too_complex body: schemas"},
			{"a string, by its bytes", 0, 2, long, "pass"},
			{"a string within the floor", 1001, 0, long, "pass"},
			{"a string above it", 1000, 0, long, "request_too_complex body: schemas"},
			{"an object, by its names", 1002, 0, wide, "pass"},
			{"an object above it", 1001, 0, wide, "request_too_complex body: schemas"},
		} {
			bodyWorkFloor, bodyWorkPerValue = cc.floor, cc.per
			if _, got := outcome(t, c, cc.r); got != cc.want {
				t.Errorf("%s, %s: %s, want %s", version, cc.name, got, cc.want)
			}
		}
	}
}

// A oneOf of objects that a property with an enum tells apart, the usual
// tagged union of both versions, stays below the bound for each value
// whatever the size of the body: each member that does not apply stops at
// its tag (spec 010, Memory). The body chooses the last of 20 members, so
// the check meets all of them before the match; 3.1 adds
// unevaluatedProperties, which copies the names for each member. A check
// that walked every name of each member needed about 23 units per value,
// the bound gives 14 to this body.
func TestCheckBodyWorkTaggedUnion(t *testing.T) {
	defer func(f int64) { bodyWorkFloor = f }(bodyWorkFloor)
	bodyWorkFloor = 0
	var branches []string
	for k := range 20 {
		branches = append(branches, fmt.Sprintf(`{ type: object, required: [t], properties: { t: { type: string, enum: [k%d] }, a: { type: integer }, b: { type: integer }, c: { type: integer }, d: { type: integer }, e: { type: integer }, f: { type: integer }, g: { type: integer }, h: { type: integer }, i: { type: integer } } }`, k))
	}
	item := `{"t":"k19","a":7,"b":2,"c":3,"d":4,"e":5,"f":6,"g":7,"h":8,"i":9}`
	body := post("/b", "["+strings.TrimSuffix(strings.Repeat(item+",", 300), ",")+"]")
	for _, version := range []string{"3.0.3", "3.1.0"} {
		items := "{ oneOf: [ " + strings.Join(branches, ", ") + " ] }"
		if version == "3.1.0" {
			items = "{ oneOf: [ " + strings.Join(branches, ", ") + " ], unevaluatedProperties: false }"
		}
		c := checkerOf(t, `openapi: `+version+`
info: { title: t, version: "1" }
paths:
  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: array, items: `+items+` } } } }
      responses: { "204": { description: done } }
`, "")
		if _, got := outcome(t, c, body); got != "pass" {
			t.Errorf("%s: %s, want pass", version, got)
		}
	}
}

// The bound counts the values of a body as the scan does.
func TestScanValues(t *testing.T) {
	for _, body := range []string{`0`, `"a"`, `[]`, `{}`, `[0,[1,{}],{"a":null}]`, `{"a":{"b":[true,false]},"c":"x"}`} {
		var v any
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		want, _ := ScanJSON([]byte(body))
		if got := scanValues(v); got != want {
			t.Errorf("%s: %d values, ScanJSON counts %d", body, got, want)
		}
	}
}

// timeLimit is the time limit of the example configuration (spec 010,
// timeout: 5s). A check whose bound ends it must end before it.
const timeLimit = 5 * time.Second

// The bounds end, well within the time limit, the requests that a document
// which loads can make costly (spec 010, Memory), and a body whose values
// each meet a schema once at most passes. Each check runs with a context
// that ends at the time limit: one that the bound does not end gives an
// error, and one that ends after it fails. The costly bodies:
//   - many values that each meet a diamond of 8,191 schemas, which took
//     1.5 s for 1,000 items and would take about 25 minutes for a million;
//   - a schema that meets itself twice below a property, which doubled the
//     time with each level of 30;
//   - a diamond above an object of many names or an array of many items,
//     whose every visit walks or hashes them all: 100,000 names took 14.6 s
//     against 11 levels, and 500,000 items 19.4 s;
//   - an anyOf whose first member meets the bound and whose second passes:
//     if the bound let later schemas pass, 20,000 items took 38.8 s;
//   - a long string against many patterned schemas;
//   - a oneOf or an anyOf of 1,000 members, each of which copies the names
//     or items of a large value for unevaluatedProperties or
//     unevaluatedItems: once the bound was spent, the members after it
//     still copied them, and 400,000 names took 41 s;
//   - a string of 8 MB against maxLength and a pattern, which went on to
//     match the pattern for 18 s after maxLength had failed;
//   - a not that turns the failure of its member into a pass, after which
//     unevaluatedItems sorted 4 million items for 0.27 s after the time
//     limit.
//
// The parameters are refused by Cost before the library checks them, which
// took 1.2 to 2.4 s for 1,000 ids.
func TestCheckSchemasTime(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures time")
	}
	defer func(f int64) { bodyWorkFloor = f }(bodyWorkFloor)
	arrayOf := func(doc string) string {
		return strings.Replace(doc, `schema: { $ref: "#/components/schemas/L0" }`, `schema: { type: array, items: { $ref: "#/components/schemas/L0" } }`, 1)
	}
	names := func(n int) string {
		var sb strings.Builder
		sb.WriteByte('{')
		for i := range n {
			if i > 0 {
				sb.WriteByte(',')
			}
			fmt.Fprintf(&sb, `"k%d":0`, i)
		}
		return sb.String() + "}"
	}
	numbers := func(n int) string {
		var sb strings.Builder
		sb.WriteByte('[')
		for i := range n {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(strconv.Itoa(i))
		}
		return sb.String() + "]"
	}
	var refs []string
	for range 600 {
		refs = append(refs, `{ $ref: "#/components/schemas/U" }`)
	}
	// A pattern counts the steps of its match: the patterns of real
	// documents pass on 8 MB, and a costly match stops once it has spent
	// the bound. a{0,1000}$ took 8.1 s on 1 MiB and 69 to 78 s on 8 MiB,
	// [A-Za-z0-9._-]{1,255}$ 18 s on 8 MiB, before patterns counted.
	letters := strings.Repeat("a", 8<<20)
	record := `{"id":"3fa85f64-5717-4562-b3fc-2c963f66afa6","code":"invoice","email":"jane.doe@example.com",` +
		`"iban":"DE89370400440532013000123456789012","note":"` + strings.Repeat("x", 255) + `","n":"1234567890"}`
	records := fill(record, 8<<20)
	// The attacks of the sixth round, which counted a pattern by its
	// program before the match (spec 010, Memory). A pattern of 2 million
	// instructions near Go's largest held a CPU for 9.4 s with a body of
	// 642 bytes, 40 s with 7.7 MB and 1 min 51 s with 7.8 MB. The zeros
	// and the unread string raise the bound.
	huge := strings.Repeat(`(?:\\pL?){1000}`, 1000) + "y"
	a4 := `{"s":"` + letters[:4_100_000] + `","z":[` + zeros(2_100_000, ",") + `]}`
	unread77 := `{"s":"` + letters[:2_680] + `","f":"` + strings.Repeat("x", 6_000_000) + `","z":[` + zeros(850_000, ",") + `]}`
	unread78 := `{"s":"` + letters[:7_370] + `","z":[` + zeros(3_900_000, ",") + `]}`
	// Bodies of real patterns that the count by program refused from 1 to
	// 4.5 MB.
	notes := fill(`"`+strings.Repeat("x", 255)+`"`, 8<<20)
	comments := fill(`{"id":"3fa85f64-5717-4562-b3fc-2c963f66afa6","comment":"`+strings.Repeat("c", 200)+`"}`, 8<<20)
	texts := fill(`"`+strings.Repeat("t", 350)+`"`, 8<<20)
	// A search for the literal prefix of a pattern reads the string without
	// a step of a machine: before the search counted, each of 2,000 such
	// patterns read 8 MiB for 3.1 ms, 6.2 s in all, past the time limit.
	var literals []string
	for i := range 2000 {
		literals = append(literals, fmt.Sprintf(`{ pattern: "xy%d" }`, i))
	}
	alphabet := strings.Repeat("abcdefghijklmnopqrstuvwxy", (8<<20)/25)
	address := `"2001:0db8:85a3:0000:0000:8a2e:0370:7334"`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		head := "openapi: " + version + "\ninfo: { title: t, version: \"1\" }\npaths:\n"
		items := arrayOf(bodyL0) + `  /q:
    get:
      parameters:
        - { name: ids, in: query, schema: { type: array, items: { $ref: "#/components/schemas/L0" } } }
        - { name: f, in: query, content: { application/json: { schema: { type: array, items: { $ref: "#/components/schemas/L0" } } } } }
      responses: { "204": { description: done } }
`
		diamond := checkerOf(t, diamondDoc(version, items, allOfLevel, "{ type: integer }", 12), "")
		twice := checkerOf(t, head+bodyL0+`components:
  schemas:
    L0: { allOf: [ { type: object, properties: { c: { $ref: "#/components/schemas/L0" } } }, { type: object, properties: { c: { $ref: "#/components/schemas/L0" } } } ] }
`, "")
		withX := checkerOf(t, diamondDoc(version, bodyL0, allOfLevel, "{ type: object, properties: { x: { type: integer } } }", 11), "")
		object := checkerOf(t, diamondDoc(version, bodyL0, allOfLevel, "{ type: object }", 12), "")
		patterned := checkerOf(t, diamondDoc(version, bodyL0, allOfLevel, `{ type: string, pattern: "^[a-z]+$" }`, 12), "")
		either := checkerOf(t, strings.Replace(diamondDoc(version, bodyL0, allOfLevel, "{ type: integer }", 12), `schema: { $ref: "#/components/schemas/L0" }`,
			`schema: { type: array, items: { anyOf: [ { $ref: "#/components/schemas/L0" }, {} ] } }`, 1), "")
		plain := checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: array, items: { type: object, properties: { a: { type: integer } } } } } } }
      responses: { "204": { description: done } }
`, "")
		var members []string
		for i := range 100_000 {
			members = append(members, strconv.Itoa(i))
		}
		enum := checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: array, items: { type: integer, enum: [ `+strings.Join(members, ", ")+` ] } } } } }
      responses: { "204": { description: done } }
`, "")
		uniqueStrings := "{ type: array, items: { type: string }, uniqueItems: true }"
		uniqueDiamond := checkerOf(t, diamondDoc(version, bodyL0, allOfLevel, uniqueStrings, 11), "")
		uniqueOnce := checkerOf(t, diamondDoc(version, bodyL0, allOfLevel, uniqueStrings, 0), "")
		var similar []string
		for i := range 20 {
			similar = append(similar, `"`+strings.Repeat("a", 400_000)+fmt.Sprintf("%08d", i)+`"`)
		}
		capped := checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: string, maxLength: 255, pattern: "[A-Za-z0-9._-]{1,255}$" } } } }
      responses: { "204": { description: done } }
`, "")
		// objectOf gives a body schema of an object whose property s has
		// the pattern, and itemsOf one of an array of items with the
		// schema.
		objectOf := func(pattern string) *Checker {
			return checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: object, properties: { s: { type: string, pattern: "`+pattern+`" } } } } } }
      responses: { "204": { description: done } }
`, "")
		}
		itemsOf := func(schema string) *Checker {
			return checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: array, items: `+schema+` } } } }
      responses: { "204": { description: done } }
`, "")
		}
		searches := checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: string, anyOf: [ `+strings.Join(literals, ", ")+` ] } } } }
      responses: { "204": { description: done } }
`, "")
		stringOf := func(pattern string) *Checker {
			return checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: string, pattern: "`+pattern+`" } } } }
      responses: { "204": { description: done } }
`, "")
		}
		real := checkerOf(t, head+`  /b:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: array
              items:
                type: object
                properties:
                  id: { type: string, pattern: "^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$" }
                  code: { type: string, pattern: "^[a-z]+$" }
                  email: { type: string, pattern: "^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\\.[a-zA-Z]{2,}$" }
                  iban: { type: string, pattern: "^[A-Z]{2}[0-9]{2}[A-Z0-9]{1,30}$" }
                  note: { type: string, pattern: ".{1,255}" }
                  n: { type: string, pattern: "^\\d{1,10}$" }
      responses: { "204": { description: done } }
`, "")
		const tooComplex = "request_too_complex body: schemas"
		cases := []struct {
			name string
			c    *Checker
			r    Request
			want string
		}{
			{"a body of one item", diamond, post("/b", "[0]"), "pass"},
			{"a body of a million items", diamond, post("/b", "["+zeros(1_000_000, ",")+"]"), tooComplex},
			{"a body nested 30 levels", twice, post("/b", strings.Repeat(`{"c":`, 30)+"{}"+strings.Repeat("}", 30)), tooComplex},
			{"100,000 names against 11 levels above a property", withX, post("/b", names(100_000)), tooComplex},
			{"400,000 names against 11 levels above a property", withX, post("/b", names(400_000)), tooComplex},
			{"100,000 names against 12 levels above an object", object, post("/b", names(100_000)), "pass"},
			{"a string of 1 MB against 4,096 patterns", patterned, post("/b", `"`+strings.Repeat("a", 1<<20)+`"`), tooComplex},
			{"20,000 items against anyOf of the bound and a pass", either, post("/b", "["+zeros(20_000, ",")+"]"), tooComplex},
			{"8 MB of a million small objects", plain, post("/b", "["+strings.TrimSuffix(strings.Repeat(`{"a":1},`, 1<<20), ",")+"]"), "pass"},
			// An enum looks a number up: comparing each with 100,000
			// members took 31 s for 1,100 numbers.
			{"300 numbers against an enum of 100,000", enum, post("/b", "["+strings.TrimSuffix(strings.Repeat("99999,", 300), ",")+"]"), "pass"},
			// A name counts its bytes where a keyword hashes it; nameCase
			// folded an 8 MB name at each schema.
			{"a name of 8 MB against 11 levels above a property", withX, post("/b", `{"`+strings.Repeat("a", 8<<20)+`":0}`), tooComplex},
			// uniqueItems counts the bytes of the strings it compares.
			{"20 strings of 400 KB against 11 levels of uniqueItems", uniqueDiamond, post("/b", "["+strings.Join(similar, ",")+"]"), tooComplex},
			{"20 strings of 400 KB against uniqueItems", uniqueOnce, post("/b", "["+strings.Join(similar, ",")+"]"), "pass"},
			// A pattern does not run once maxLength has failed.
			{"a string of 8 MB against maxLength and a pattern", capped, post("/b", `"`+letters+`"`), "request_invalid body: maxLength"},
			{"8 MB of records against the patterns of real documents", real, post("/b", records), "pass"},
			{"a string of 8 MB against ^[a-z]+$", stringOf("^[a-z]+$"), post("/b", `"`+letters[2:]+`"`), "pass"},
			{"a string of 1 MiB against a{0,1000}$", stringOf("a{0,1000}$"), post("/b", `"`+letters[:1<<20]+`"`), tooComplex},
			{"a string of 8 MiB against a{0,1000}$", stringOf("a{0,1000}$"), post("/b", `"`+letters+`"`), tooComplex},
			{"a string of 8 MiB against [A-Za-z0-9._-]{1,255}$", stringOf("[A-Za-z0-9._-]{1,255}$"), post("/b", `"`+letters+`"`), tooComplex},
			{"a string of 640 bytes against 2 million instructions", stringOf(huge), post("/b", `"`+letters[:640]+`"`), tooComplex},
			{"a{0,1000}$ on 4.1 MB next to 2.1 million zeros", objectOf("a{0,1000}$"), post("/b", a4), tooComplex},
			{"2,680 bytes against 2 million instructions in 7.7 MB", objectOf(huge), post("/b", unread77), tooComplex},
			{"7,370 bytes against 2 million instructions in 7.8 MB", objectOf(huge), post("/b", unread78), tooComplex},
			{"a string of 8 MiB against [a-z]{1,171}$", stringOf("[a-z]{1,171}$"), post("/b", `"`+letters+`"`), tooComplex},
			{"a string of 8 MiB against [\\p{L} .'-]{1,171}$", stringOf(`[\\p{L} .'-]{1,171}$`), post("/b", `"`+letters+`"`), tooComplex},
			{"a string of 8 MiB against anyOf of 2,000 literal patterns", searches, post("/b", `"`+alphabet+`"`), tooComplex},
			{"8 MB of 255 characters against .{1,255}", itemsOf(`{ type: string, pattern: ".{1,255}" }`), post("/b", notes), "pass"},
			{"8 MB of comments of 200 characters against ^.{0,1000}$", itemsOf(`{ type: object, properties: { id: { type: string, format: uuid }, comment: { type: string, pattern: "^.{0,1000}$" } } }`), post("/b", comments), "pass"},
			{"8 MB of texts of 350 characters against ^.{1,350}$", itemsOf(`{ type: string, pattern: "^.{1,350}$" }`), post("/b", texts), "pass"},
			{"2 MB of IPv6 addresses", itemsOf(`{ type: string, pattern: "` + ipv6YAML + `" }`), post("/b", fill(address, 2<<20)), "pass"},
			// An address takes 1,000 steps, 125 units, and the bound
			// gives it about 44: from 2.5 MB, the addresses are refused.
			{"8 MB of IPv6 addresses", itemsOf(`{ type: string, pattern: "` + ipv6YAML + `" }`), post("/b", fill(address, 8<<20)), tooComplex},
		}
		// In 3.0 an array needs items, and 3.0 has no patternProperties.
		if version == "3.1.0" {
			var patterns []string
			for i := range 1000 {
				patterns = append(patterns, fmt.Sprintf(`"^x%d$": { type: integer }`, i))
			}
			patternNames := checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: object, patternProperties: { `+strings.Join(patterns, ", ")+` } } } } }
      responses: { "204": { description: done } }
`, "")
			var short strings.Builder
			short.WriteByte('{')
			for i := range 100_000 {
				if i > 0 {
					short.WriteByte(',')
				}
				fmt.Fprintf(&short, `"%s":0`, strconv.FormatInt(int64(i), 26))
			}
			short.WriteByte('}')
			unique := checkerOf(t, diamondDoc(version, bodyL0, allOfLevel, "{ type: array, uniqueItems: true }", 11), "")
			shared := checkerOf(t, head+"  /b:\n    post:\n      requestBody: { content: { application/json: { schema: { allOf: [ "+strings.Join(refs, ", ")+` ] } } } }
      responses: { "204": { description: done } }
components:
  schemas:
    U: { type: array, uniqueItems: true }
`, "")
			// members gives a body schema whose keyword has 1,000 members,
			// with the unevaluated keyword next to it.
			members := func(keyword, member, unevaluated string) *Checker {
				var all []string
				for i := range 1000 {
					all = append(all, fmt.Sprintf(member, i))
				}
				return checkerOf(t, head+"  /b:\n    post:\n      requestBody: { content: { application/json: { schema: { "+keyword+": [ "+strings.Join(all, ", ")+" ], "+unevaluated+` } } } }
      responses: { "204": { description: done } }
`, "")
			}
			tagged := `{ type: object, required: [t], properties: { t: { const: k%d } } }`
			oneOfNames := members("oneOf", tagged, "unevaluatedProperties: { type: integer }")
			anyOfNames := members("anyOf", tagged, "unevaluatedProperties: { type: integer }")
			oneOfItems := members("oneOf", `{ type: array, prefixItems: [ { const: %d } ] }`, "unevaluatedItems: { type: integer }")
			cases = append(cases, []struct {
				name string
				c    *Checker
				r    Request
				want string
			}{
				{"100,000 items against 11 levels of uniqueItems", unique, post("/b", numbers(100_000)), tooComplex},
				{"500,000 items against 11 levels of uniqueItems", unique, post("/b", numbers(500_000)), tooComplex},
				{"100,000 items against 600 references to uniqueItems", shared, post("/b", numbers(100_000)), tooComplex},
				// Each pattern counts for each name, also a short one: the
				// walk counted nothing and passed after 2.3 s.
				{"100,000 short names against 1,000 patterns", patternNames, post("/b", short.String()), tooComplex},
				// Once the bound was spent, each member still copied the
				// names or items before its count failed: 400,000 names
				// took 41 s, 400,000 items 13 s.
				{"400,000 names against oneOf of 1,000 members", oneOfNames, post("/b", `{"t":"zz",`+names(400_000)[1:]), tooComplex},
				{"400,000 names against anyOf of 1,000 members", anyOfNames, post("/b", `{"t":"zz",`+names(400_000)[1:]), tooComplex},
				{"400,000 items against oneOf of 1,000 members", oneOfItems, post("/b", "[-1,"+numbers(399_999)[1:]), tooComplex},
			}...)
		}
		for _, c := range cases {
			ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
			start := time.Now()
			_, got := outcomeIn(t, ctx, c.c, c.r)
			took := time.Since(start)
			cancel()
			t.Logf("%s, %s: %s in %v", version, c.name, got, took.Round(time.Millisecond))
			// A check that ignored the context would end late with any
			// verdict.
			if got != c.want || took > timeLimit {
				t.Errorf("%s, %s: %s after %v, want %s within %v", version, c.name, got, took.Round(time.Millisecond), c.want, timeLimit)
			}
		}
		// A check that the bound does not end ends at the time limit, and
		// within 0.1 s after it (spec 010, Memory); the test puts the bound
		// out of reach. In 3.1 a not turns the failure of its member into a
		// pass, and unevaluatedItems sorted the items that were left after
		// the end.
		if version == "3.1.0" {
			behindNot := checkerOf(t, diamondDoc(version, strings.Replace(bodyL0, `schema: { $ref: "#/components/schemas/L0" }`,
				`schema: { type: array, not: { items: { $ref: "#/components/schemas/L0" } }, unevaluatedItems: { type: integer } }`, 1), allOfLevel, "{ type: integer }", 12), "")
			floor := bodyWorkFloor
			bodyWorkFloor = 1 << 50
			ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
			start := time.Now()
			_, got := outcomeIn(t, ctx, behindNot, post("/b", "["+zeros(4_000_000, ",")+"]"))
			took := time.Since(start)
			cancel()
			bodyWorkFloor = floor
			t.Logf("%s, 4 million items behind a not: %s in %v", version, got, took.Round(time.Millisecond))
			if !strings.Contains(got, "time limit") || took > timeLimit+100*time.Millisecond {
				t.Errorf("%s, 4 million items behind a not: %s after %v, want the time limit within %v", version, got, took.Round(time.Millisecond), timeLimit+100*time.Millisecond)
			}
		}
		// A match that the bound does not stop ends at the time limit too,
		// and within 0.1 s after it: each charge of its steps looks at the
		// context. The match would take about 10 s.
		{
			slow := stringOf(huge)
			floor := bodyWorkFloor
			bodyWorkFloor = 1 << 50
			const limit = time.Second
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			start := time.Now()
			_, got := outcomeIn(t, ctx, slow, post("/b", `"`+letters[:640]+`"`))
			took := time.Since(start)
			cancel()
			bodyWorkFloor = floor
			t.Logf("%s, a match beyond the time limit: %s in %v", version, got, took.Round(time.Millisecond))
			if !strings.Contains(got, "time limit") || took > limit+100*time.Millisecond {
				t.Errorf("%s, a match beyond the time limit: %s after %v, want the time limit within %v", version, got, took.Round(time.Millisecond), limit+100*time.Millisecond)
			}
		}
		// The parameters end in Cost, well before the library would take
		// more than a second.
		for _, c := range []struct{ name, target, want string }{
			{"1,000 query items", "/q?ids=" + zeros(1000, "&ids="), "request_too_complex query ids: schemas"},
			{"1,000 items of a content parameter", "/q?f=" + url.QueryEscape("["+zeros(1000, ",")+"]"), "request_too_complex query f: schemas"},
		} {
			start := time.Now()
			_, got := outcome(t, diamond, get(c.target))
			took := time.Since(start)
			if got != c.want || took > 500*time.Millisecond {
				t.Errorf("%s, %s: %s in %v, want %s within 500 ms", version, c.name, got, took, c.want)
			}
		}
	}
}

// A pattern of a parameter charges the steps of its match to the bound of
// the parameters, in Cost and in Check, and a match that the bound stops
// is request_too_complex, also where an anyOf would turn it into a pass
// (spec 010, Memory). Before, a{0,1000}$ took 0.51 s on a header of
// 60 KiB, about the most that the public listener lets through, and a
// pattern of 2 million instructions 38 s on 4 KiB, in each check.
func TestCheckParameterPatterns(t *testing.T) {
	huge := strings.Repeat(`(?:\\pL?){1000}`, 1000) + "y"
	long := strings.Repeat("a", 60<<10)
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, `openapi: `+version+`
info: { title: t, version: "1" }
paths:
  /h:
    get:
      parameters:
        - { name: X-Code, in: header, schema: { type: string, pattern: "^[a-z]{1,8}$" } }
        - { name: X-Text, in: header, schema: { type: string, pattern: "a{0,1000}$" } }
        - { name: X-Any, in: header, schema: { anyOf: [ { type: string, pattern: "a{0,1000}$" }, { type: string, maxLength: 100000 } ] } }
        - { name: X-Huge, in: header, schema: { type: string, pattern: "`+huge+`" } }
        - { name: q, in: query, schema: { type: string, pattern: "^caf\\u00e9$" } }
      responses: { "204": { description: done } }
`, "")
		for _, tc := range []struct {
			name    string
			target  string
			headers []string
			want    string
		}{
			{"a value that matches", "/h", []string{"x-code", "abc", "x-text", "aaa"}, "pass"},
			{"a value that does not match", "/h", []string{"x-code", "ABC"}, "request_invalid header X-Code: pattern"},
			// The load writes \u00e9 as \x{00e9}, as the library does before
			// it compiles.
			{"an escape that matches", "/h?q=caf%C3%A9", nil, "pass"},
			{"an escape that does not match", "/h?q=cafe", nil, "request_invalid query q: pattern"},
			{"60 KiB against a{0,1000}$", "/h", []string{"x-text", long}, "request_too_complex header X-Text: schemas"},
			{"60 KiB against an anyOf of a{0,1000}$ and a pass", "/h", []string{"x-any", long}, "request_too_complex header X-Any: schemas"},
			{"60 KiB against 2 million instructions", "/h", []string{"x-huge", long}, "request_too_complex header X-Huge: schemas"},
		} {
			start := time.Now()
			_, got := outcome(t, c, get(tc.target, tc.headers...))
			took := time.Since(start)
			t.Logf("%s, %s: %s in %v", version, tc.name, got, took)
			if got != tc.want || !raceEnabled && took > 200*time.Millisecond {
				t.Errorf("%s, %s: %s after %v, want %s within 200 ms", version, tc.name, got, took, tc.want)
			}
		}
	}
}

// A match takes only its own steps, however many threads an earlier match
// left in the pool of machines that every large pattern shares (spec 010,
// Memory). Go's matcher walked them all at the start of each match: after
// the body ["xa"] against a pattern of 2 million instructions, which left
// 2 million threads, 1,000 query items of 6 KB took 10.5 to 11.2 s, not
// counted and past the time limit, and a body of ["xa"] and 1,000 items
// "z", 4 KB, passed after 4.6 s or ended at the time limit.
func TestCheckPatternsAfterFullPool(t *testing.T) {
	if raceEnabled {
		t.Skip("measures time")
	}
	large := "^(?:z|x" + strings.Repeat("(?:a?){1000}", 1000) + ")$"
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, `openapi: `+version+`
info: { title: t, version: "1" }
paths:
  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: array, items: { type: string, pattern: "`+large+`" } } } } }
      responses: { "204": { description: done } }
  /p:
    get:
      parameters:
        - { name: ids, in: query, schema: { type: array, items: { type: string, pattern: "`+large+`" } } }
      responses: { "204": { description: done } }
`, "")
		if _, got := outcome(t, c, post("/b", `["xa"]`)); got != "pass" {
			t.Fatalf("%s, the body that fills the pool: %s, want pass", version, got)
		}
		for _, tc := range []struct {
			name string
			r    Request
		}{
			{"1,000 query items", get("/p?ids=" + strings.TrimSuffix(strings.Repeat("z&ids=", 1000), "&ids="))},
			{"a body that fills the pool and 1,000 items", post("/b", `["xa"`+strings.Repeat(`,"z"`, 1000)+`]`)},
		} {
			ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
			start := time.Now()
			_, got := outcomeIn(t, ctx, c, tc.r)
			took := time.Since(start)
			cancel()
			t.Logf("%s, %s: %s in %v", version, tc.name, got, took.Round(time.Millisecond))
			if got != "pass" || took > 500*time.Millisecond {
				t.Errorf("%s, %s: %s after %v, want pass within 500 ms", version, tc.name, got, took.Round(time.Millisecond))
			}
		}
	}
}

// The check of a body stops once its context ends: the service answers at
// the time limit, and the check gives back its memory and its CPU (spec
// 010, Library for local services).
func TestCheckEndsWithContext(t *testing.T) {
	c := checkerOf(t, schemasDoc("3.1.0"), "")
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	r := post("/b", "["+zeros(2000, ",")+"]")
	if _, v, err := c.Check(ended, &r); err == nil {
		t.Errorf("an ended context: %v, want an error", v)
	}
	if _, v, err := c.Check(context.Background(), &r); v != nil || err != nil {
		t.Errorf("a context that has not ended: %v, %v", v, err)
	}
}

// A discriminator maps a schema to one that has it as a member, the usual
// form of inheritance in 3.0. The count follows the cycle once, so the
// parameter passes.
func TestCheckSchemasDiscriminator(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, `openapi: `+version+`
info: { title: t, version: "1" }
paths:
  /p:
    get:
      parameters:
        - { name: f, in: query, content: { application/json: { schema: { type: array, items: { $ref: "#/components/schemas/Pet" } } } } }
      responses: { "204": { description: done } }
components:
  schemas:
    Pet:
      type: object
      required: [kind]
      properties: { kind: { type: string } }
      discriminator: { propertyName: kind, mapping: { dog: "#/components/schemas/Dog" } }
    Dog:
      allOf:
        - { $ref: "#/components/schemas/Pet" }
        - { type: object, properties: { bark: { type: boolean } } }
`, "")
		r := get("/p?f=" + url.QueryEscape(`[`+strings.TrimSuffix(strings.Repeat(`{"kind":"dog","bark":true},`, 100), ",")+`]`))
		if _, got := outcome(t, c, r); got != "pass" {
			t.Errorf("%s: %s, want pass", version, got)
		}
	}
}
