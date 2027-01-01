package render_test

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/andreaseri/gatewright/internal/tabletest"
)

// envoyAnswers are the rows of the request tables that Envoy answers or
// changes itself, by table and title, with the answer that comes through
// Envoy. A title with the version, such as "<title> [3.1]" or "<title>
// (SOAP 12)", stands for that version alone. No row of the MTOM table that
// expects attachment_invalid may stand here.
var envoyAnswers = map[string]string{
	// Envoy removes dot segments before any filter (normalize_path), also
	// "..;" and "%2e%2e", so the validator sees the path that the backend
	// gets.
	"testdata/oas/rules: a dot segment":                                                     "pass @ GET /admin",
	"testdata/oas/rules: a dot segment stays 404 [rules.pathCase: allow]":                   "pass @ GET /admin",
	"testdata/oas/rules: a dot segment once decoded":                                        "pass @ GET /admin",
	"testdata/oas/rules: a dot segment once cut, whose decoded path is not in the document": "pass @ GET /admin",
	"testdata/oas/rules: a dot segment once cut and decoded":                                "pass @ GET /admin",
	"testdata/oas/rules: a dot segment once cut, deeper":                                    "operation_not_found 404 -",
	"testdata/oas/rules: a dot segment once cut comes before a method that the path lacks":  "method_not_allowed 405 -",
	// Envoy refuses an encoded slash (path_with_escaped_slashes_action).
	"testdata/oas/rules: an encoded slash that leads to another operation":                         "gateway_error 400 -",
	"testdata/oas/rules: an encoded slash whose decoded path is not in the document has no detail": "gateway_error 400 -",
	// Envoy's codec refuses a byte outside ASCII in the target and a
	// method in lower case.
	"internal/wsdl/testdata/check/shipments: O3 a key that folds into one only outside ASCII": "gateway_error 400 -",
	"internal/wsdl/testdata/check/shipments: O4 a method in lower case":                       "gateway_error 400 -",
	// Envoy joins the lines of Content-Type into one with commas. Both
	// validators read Content-Encoding as a list, so its two lines pass.
	"internal/wsdl/testdata/check/shipments: O7 Content-Type on two lines": "media_type_unsupported 415 header Content-Type: syntax",
}

// tableMarks are the marks of a title that set a switch of rules or bound
// Cost; other brackets, such as "[qty]" or "[11]", are none.
var tableMarks = regexp.MustCompile(`\[([A-Za-z.]+)(: | <= )([^\]]+)\]`)

// tableRow is one request of a table in one version, for the API that
// runs its document with its switches.
type tableRow struct {
	table, title, version string
	want                  string
	api                   string
	request               request
}

// keys returns the keys of a row in envoyAnswers: for its version, and for
// all versions.
func (r tableRow) keys() (one, all string) {
	all = r.table + ": " + r.title
	if strings.HasPrefix(r.version, "3.") {
		return all + " [" + r.version + "]", all
	}
	return all + " (SOAP " + r.version + ")", all
}

// TestValidatorTables runs every row of the request tables of both
// validators through Envoy, the OpenAPI tables in both versions of their
// documents and the WSDL tables in both versions of SOAP (spec 010,
// acceptance criteria 4, 25 and 27). Each row gets the verdict of its
// table, with the operation that the line names; a row that passes reaches
// the backend byte by byte. A size limit of 40 MiB stands behind the
// validator, so that the largest row fits.
func TestValidatorTables(t *testing.T) {
	needValidators(t)
	tables := serve(t, nil)
	repo := catalog(t, platform(t))
	var rows []tableRow
	apis := map[string]string{} // by the document and the switches
	var spec strings.Builder
	spec.WriteString("  apis:\n")
	// api returns the API of a document with switches, and declares it the
	// first time.
	api := func(kind, document, rules string) string {
		key := document + " " + rules
		if name, ok := apis[key]; ok {
			return name
		}
		name := "t" + strconv.Itoa(len(apis)+1)
		apis[key] = name
		policy, field := "gwr-oas-validation", "openapi: files/"+document
		if kind == "wsdl" {
			policy, field = "gwr-wsdl-validation", "wsdl: files/"+document+"\n      wsdlVersion: 1.0.0"
		}
		fmt.Fprintf(&spec, "    %s:\n      %s\n      host: %s.example.com\n      upstream: http://tables.internal\n"+
			"      policies: [ { ref: %s@1, config: { rules: %s } }, { ref: gwr-size-limit@1, config: { maxRequestBytes: 41943040 } } ]\n",
			name, field, name, policy, rules)
		return name
	}
	// switches reads the switches of a title, as YAML, and the versions of
	// SOAP that its marks name.
	switches := func(title string) (string, []string) {
		set := map[string]string{}
		for _, m := range tableMarks.FindAllStringSubmatch(title, -1) {
			if name, ok := strings.CutPrefix(m[1], "rules."); ok && m[2] == ": " {
				set[name] = m[3]
			}
		}
		var out []string
		for _, name := range slices.Sorted(maps.Keys(set)) {
			out = append(out, name+": "+set[name])
		}
		var versions []string
		for _, m := range tabletest.Marks(title) {
			if m == "11" || m == "12" {
				versions = append(versions, m)
			}
		}
		return "{ " + strings.Join(out, ", ") + " }", versions
	}

	oas, err := filepath.Glob(filepath.Join(root, "testdata/oas/*/requests.txt"))
	if err != nil || len(oas) < 5 {
		t.Fatalf("the OpenAPI tables: %v %v", oas, err)
	}
	for _, path := range oas {
		dir := filepath.Dir(path)
		table, _ := filepath.Rel(root, dir)
		for _, l := range tabletest.Read(t, path) {
			if l.Refuse {
				continue
			}
			for _, version := range []string{"3.0", "3.1"} {
				document := "oas/" + filepath.Base(dir) + "/" + l.Name + "-" + version + ".yaml"
				repo["groups/tables/files/"+document] = versioned(t, repoFile(t, filepath.Join(table, l.Name+"-"+version+".yaml")))
				for _, row := range l.Rows {
					rules, _ := switches(row.Title)
					rows = append(rows, tableRow{table: table, title: row.Title, version: version, want: row.Want, api: api("oas", document, rules),
						request: sent(row.Request(t, tabletest.OpenAPI))})
				}
			}
		}
	}
	wsdl, err := filepath.Glob(filepath.Join(root, "internal/wsdl/testdata/check/*/requests.txt"))
	if err != nil || len(wsdl) < 6 {
		t.Fatalf("the WSDL tables: %v %v", wsdl, err)
	}
	for _, path := range wsdl {
		dir := filepath.Dir(path)
		table, _ := filepath.Rel(root, dir)
		files, err := filepath.Glob(filepath.Join(dir, "*.wsdl"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			repo["groups/tables/files/wsdl/"+filepath.Base(dir)+"/"+filepath.Base(f)] = repoFile(t, filepath.Join(table, filepath.Base(f)))
		}
		for _, l := range tabletest.Read(t, path) {
			document := "wsdl/" + filepath.Base(dir) + "/" + l.Name
			for _, row := range l.Rows {
				rules, versions := switches(row.Title)
				if len(versions) == 0 {
					versions = []string{"11", "12"}
				}
				for _, version := range versions {
					n, _ := strconv.Atoi(version)
					rows = append(rows, tableRow{table: table, title: row.Title, version: version, want: row.Want, api: api("wsdl", document, rules),
						request: sent(row.Request(t, tabletest.Version(n)))})
				}
			}
		}
	}
	repo.group("tables", spec.String())
	g := startValidators(t, setup{repo: repo, validators: []string{"oas", "wsdl"}, backends: map[string]*backend{"tables.internal": tables}})
	t.Logf("%d requests to %d APIs", len(rows), len(apis))

	// Eight clients at once, each request on a connection of its own:
	// Envoy closes a connection after some of its own answers.
	answers := make([]response, len(rows))
	var next sync.Mutex
	i := 0
	parallel(8, func(int) {
		for {
			next.Lock()
			k := i
			i++
			next.Unlock()
			if k >= len(rows) {
				return
			}
			r := rows[k].request
			r.host = rows[k].api + ".example.com"
			var err error
			if answers[k], err = g.try(r); err != nil {
				t.Errorf("%s (%s): %v", rows[k].title, rows[k].version, err)
			}
		}
	})
	// The lines of both validators by correlation ID. Each wrote the line of
	// a request before its answer, and writes its lines in order, so the
	// line of a request sent last comes after all of them.
	lines := map[string]map[string]any{}
	for kind, api := range map[string]string{"oas": rows[0].api, "wsdl": rows[len(rows)-1].api} {
		v := g.validator(kind)
		v.verdicts(g.send(request{host: api + ".example.com", path: "/gwr-flush"}).id)
		for id, ls := range v.read() {
			if len(ls) > 1 {
				t.Errorf("%s wrote %d lines for %s", v.service, len(ls), id)
			}
			lines[id] = ls[0]
		}
	}

	listed, mtom := map[string]bool{}, map[string]bool{}
	for k, row := range rows {
		a := answers[k]
		got := verdictOf(a, lines[a.id])
		one, all := row.keys()
		envoy, isListed := envoyAnswers[one]
		if !isListed {
			envoy, isListed = envoyAnswers[all]
			listed[all] = listed[all] || isListed
		} else {
			listed[one] = true
		}
		want := row.want
		if isListed {
			want = envoy
		}
		if row.request.method == "HEAD" {
			got, want = strconv.Itoa(a.status), strconv.Itoa(statusOf(want))
		}
		switch {
		case isListed && strings.HasSuffix(row.table, "/mtom") && strings.HasPrefix(row.want, "attachment_invalid"):
			t.Errorf("%s: a row of attachment_invalid in the list of Envoy's answers", one)
		case isListed && got == row.want:
			t.Errorf("%s: Envoy no longer changes the answer %s", one, got)
		case got != want:
			var reached []string
			for _, c := range tables.got(a.id) {
				reached = append(reached, c.method+" "+c.path)
			}
			t.Errorf("%s:\n got %s\nwant %s\n(sent to %s, reached the backend as %q)", one, got, want, row.request.path, reached)
		case got == "pass" || strings.HasPrefix(got, "pass @") || row.request.method == "HEAD" && a.status == 200:
			tables.reached(t, one, row.request, a)
		}
		if strings.HasSuffix(row.table, "/mtom") && strings.HasPrefix(row.want, "attachment_invalid") && !isListed {
			mtom[row.title] = true
		}
	}
	for key := range envoyAnswers {
		if !listed[key] {
			t.Errorf("%s stands in the list of Envoy's answers, but no row has this key", key)
		}
	}
	if len(mtom) != 72 {
		t.Errorf("%d rows of attachment_invalid of the MTOM table, want 72", len(mtom))
	}
	g.noneDropped()
}

// sent is a request of a table as the harness sends it.
func sent(r tabletest.Request) request {
	out := request{method: r.Method, path: r.Target, body: r.Body}
	for _, h := range r.Headers {
		out.headers = append(out.headers, [2]string{h.Name, h.Value})
	}
	return out
}

// verdictOf writes an answer as the tables expect it: the code, the status
// and the detail, or pass, and the operation that the line of the
// validator names.
func verdictOf(a response, line map[string]any) string {
	out := "pass"
	if a.status != 200 {
		out = fmt.Sprintf("%s %d %s", cmp.Or(a.code(), "-"), a.status, cmp.Or(a.detail(), "-"))
	}
	if op := field(line, "data.operation"); op != "" {
		out += " @ " + op
	}
	return out
}

// statusOf returns the status of a verdict of a table.
func statusOf(want string) int {
	fields := strings.Fields(want)
	if len(fields) > 1 && fields[0] != "pass" {
		if n, err := strconv.Atoi(fields[1]); err == nil {
			return n
		}
	}
	return 200
}
