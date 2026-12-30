package wsdl

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The memory table of design 7.4, rows M1 to M18 and two more for the
// identity term. Cost reserves for the live heap of a check: under
// pressure the soft memory limit of the library keeps the heap near its
// live set, and the garbage above it is not reserved (F-A). TestCostCovers
// therefore measures each row with GOGC=1 and logs the peak at GOGC=100
// beside it.

// memoryRowEnv names the row that a test process of TestCostCovers
// measures, and memoryGCEnv the GOGC of the measure. The process loads the
// document and builds the message at the default, which at GOGC=1 would
// take half a second.
const (
	memoryRowEnv = "GWR_WSDL_MEMORY_ROW"
	memoryGCEnv  = "GWR_WSDL_MEMORY_GOGC"
)

// memoryRow is one row of the table: a request against one of the
// documents of memoryDocument, and the verdict it gets.
type memoryRow struct {
	name, doc string
	request   func() *Request
	want      string // as verdictOf writes it
}

var memoryRows = []memoryRow{
	{"M1 inline base64, 1 × 4 MiB", "plain", func() *Request { return putRequest("", blobs(1, 4<<20)) }, "pass @ Store/put"},
	{"M2 inline base64, 1 × 30 MiB", "plain", func() *Request { return putRequest("", blobs(1, 30<<20)) }, "pass @ Store/put"},
	{"M3 inline base64, 5 × 10 MiB", "plain", func() *Request { return putRequest("", blobs(5, 10<<20)) }, "pass @ Store/put"},
	{"M4 inline base64, 25 × 2 MiB", "plain", func() *Request { return putRequest("", blobs(25, 2<<20)) }, "pass @ Store/put"},
	{"M5 xs:list of strings, 4 MiB", "plain", func() *Request {
		return putRequest("", "<t:words>"+strings.Repeat("abc ", 1<<20)+"</t:words>")
	}, "pass @ Store/put"},
	{"M6 MTOM 1 × 10 MiB with maxLength", "plain", func() *Request { return putMTOM(0, attachment(10<<20)) }, "pass @ Store/put"},
	{"M7 MTOM 1 × 40 MiB with maxLength", "plain", func() *Request { return putMTOM(0, attachment(40<<20)) }, "pass @ Store/put"},
	{"M8 MTOM 5 × 10 MiB", "plain", func() *Request {
		return putMTOM(0, attachment(10<<20), attachment(10<<20), attachment(10<<20), attachment(10<<20), attachment(10<<20))
	}, "pass @ Store/put"},
	// J6's body: 5.08 MB, each tag 51 KB. The scope limit refuses the
	// second level.
	{"M9 100 levels × 250 namespace declarations", "plain", func() *Request {
		var tag strings.Builder
		tag.WriteString("<x:n")
		for i := range 250 {
			fmt.Fprintf(&tag, ` xmlns:p%d="urn:%s%d"`, i, strings.Repeat("u", 190), i)
		}
		tag.WriteString(">")
		return putRequest("", strings.Repeat(tag.String(), 100)+strings.Repeat("</x:n>", 100))
	}, "request_too_complex 400 /Envelope/Body/put: scope @ Store/put"},
	{"M10 10,000 IDs of 16 B", "ids", func() *Request {
		return putRequest("", repeatf(10_000, `<t:item id="i%015d"/>`))
	}, "pass @ Store/put"},
	{"M11 10,000 IDs of 4,000 B", "ids", func() *Request {
		return putRequest("", repeatf(10_000, `<t:item id="i%04d`+strings.Repeat("a", 3995)+`"/>`))
	}, "pass @ Store/put"},
	{"M12 20,000 items with xs:unique", "unique", func() *Request {
		return putRequest("", repeatf(20_000, `<t:item sku="s%05d"/>`))
	}, "pass @ Store/put"},
	// R2's message: 3 MB, 106,677 elements with the envelope.
	{"M13 3 MB with 106,677 elements", "plain", func() *Request {
		return putRequest("", strings.Repeat("<t:item>abcdefghijk</t:item>", 106_674))
	}, "pass @ Store/put"},
	{"M14 one tag with 256 attributes", "plain", func() *Request {
		return putRequest("<x:h"+repeatf(256, ` a%d="`+strings.Repeat("v", 250)+`"`)+"/>", "")
	}, "pass @ Store/put"},
	{"M15 1,024 removal edits", "plain", func() *Request {
		return putRequest(strings.Repeat(`<x:h s:mustUnderstand="1"/>`, maxHeaderEdits), "")
	}, "pass @ Store/put"},
	{"M16 100 parts with 16 KiB headers each", "plain", func() *Request {
		parts := make([][]byte, maxParts-1)
		for i := range parts {
			parts[i] = []byte("0123456789")
		}
		return putMTOM(maxPartHeaderBytes, parts...)
	}, "pass @ Store/put"},
	// K1's body: the 17th value of type ID is above the limit of a
	// document without identity.
	{"M17 1,000 header blocks of type xs:ID, 4,000 B each", "plain", func() *Request {
		return putRequest(repeatf(1000, `<x:h xsi:type="xs:ID">i%04d`+strings.Repeat("a", 3995)+`</x:h>`), "")
	}, "request_too_complex 400 /Envelope/Header: limit @ Store/put"},
	// K2's body: 19.6 MB of names. The scope limit refuses the first.
	{"M18 98 nested elements with names of 100 KB, unprefixed", "plain", func() *Request {
		name := strings.Repeat("n", 100_000)
		return putRequest("", strings.Repeat("<"+name+` xmlns="urn:x">`, 98)+strings.Repeat("</"+name+">", 98))
	}, "request_too_complex 400 /Envelope/Body/put: scope @ Store/put"},
	// Two rows beyond the design's table, for the identity term. Go keeps
	// a value of 3,457 bytes in 4,096, the most it rounds up below the 4
	// KiB that a value may hold.
	{"M19 10,000 IDs of 3,457 B", "ids", func() *Request {
		return putRequest("", repeatf(10_000, `<t:item id="i%04d`+strings.Repeat("a", 3452)+`"/>`))
	}, "pass @ Store/put"},
	// Each value is an entry in each of the six scopes above it, so the
	// entries reach their limit, one per start tag, after a sixth of the
	// values: the most entries for the bytes of a message.
	{"M20 100,000 values of xs:unique in 6 nested scopes", "nested", func() *Request {
		return putRequest("", strings.Repeat("<t:g>", 6)+repeatf(100_000, `<t:item sku="%d"/>`)+strings.Repeat("</t:g>", 6))
	}, "request_too_complex 400 /Envelope/Body/put/g/g/g/g/g/g/item: limit @ Store/put"},
}

// The documents of the rows. plain uses neither ID nor identity
// constraints, ids uses xs:ID, and unique and nested use one xs:unique
// each, nested on an element that holds itself.
var memorySchemas = map[string]string{
	"plain": `      <xs:element name="put"><xs:complexType><xs:sequence>
        <xs:element name="blob" type="tns:Blob" minOccurs="0" maxOccurs="unbounded"/>
        <xs:element name="words" type="tns:Words" minOccurs="0"/>
        <xs:element name="item" type="xs:string" minOccurs="0" maxOccurs="unbounded"/>
      </xs:sequence></xs:complexType></xs:element>
      <xs:simpleType name="Blob"><xs:restriction base="xs:base64Binary"><xs:maxLength value="100000000"/></xs:restriction></xs:simpleType>
      <xs:simpleType name="Words"><xs:list itemType="xs:string"/></xs:simpleType>`,
	"ids": `      <xs:element name="put"><xs:complexType><xs:sequence>
        <xs:element name="item" minOccurs="0" maxOccurs="unbounded"><xs:complexType><xs:attribute name="id" type="xs:ID"/></xs:complexType></xs:element>
      </xs:sequence></xs:complexType></xs:element>`,
	"unique": `      <xs:element name="put"><xs:complexType><xs:sequence>
        <xs:element name="item" minOccurs="0" maxOccurs="unbounded"><xs:complexType><xs:attribute name="sku" type="xs:string"/></xs:complexType></xs:element>
      </xs:sequence></xs:complexType>
        <xs:unique name="skus"><xs:selector xpath="tns:item"/><xs:field xpath="@sku"/></xs:unique>
      </xs:element>`,
	"nested": `      <xs:element name="put"><xs:complexType><xs:sequence>
        <xs:element ref="tns:g" minOccurs="0"/>
      </xs:sequence></xs:complexType></xs:element>
      <xs:element name="g"><xs:complexType><xs:sequence>
        <xs:element ref="tns:g" minOccurs="0"/>
        <xs:element name="item" minOccurs="0" maxOccurs="unbounded"><xs:complexType><xs:attribute name="sku" type="xs:string"/></xs:complexType></xs:element>
      </xs:sequence></xs:complexType>
        <xs:unique name="skus"><xs:selector xpath=".//tns:item"/><xs:field xpath="@sku"/></xs:unique>
      </xs:element>`,
}

// memoryDocument loads a document of the rows.
func memoryDocument(t testing.TB, kind string) *Document {
	t.Helper()
	components := `  <message name="Put"><part name="body" element="tns:put"/></message>
  <portType name="Store"><operation name="put"><input message="tns:Put"/></operation></portType>
` + bindingOver("StoreSoap", "tns:Store", 11, "document") + `    <operation name="put"><soap:operation soapAction="urn:t/put"/><input><soap:body use="literal"/></input></operation>
  </binding>
`
	d, err := Load(mapFS(map[string]string{"svc.wsdl": doc(memorySchemas[kind], components)}), "svc.wsdl")
	if err != nil {
		t.Fatalf("load %s: %v", kind, err)
	}
	return d
}

// putEnvelope is a SOAP 1.1 envelope with header blocks and the children
// of put.
func putEnvelope(header, children string) string {
	return soapEnvelopeNS(11, `xmlns:t="urn:t" xmlns:x="urn:x" xmlns:xop="http://www.w3.org/2004/08/xop/include" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xs="http://www.w3.org/2001/XMLSchema"`,
		header, "<t:put>"+children+"</t:put>")
}

func putRequest(header, children string) *Request {
	return soapRequest(11, putEnvelope(header, children))
}

// blobs is n blob elements, each with size bytes of base64 text.
func blobs(n, size int) string {
	return strings.Repeat("<t:blob>"+strings.Repeat("QUJD", size/4)+"</t:blob>", n)
}

// repeatf repeats a format with the numbers from 1 to n.
func repeatf(n int, format string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, format, i)
	}
	return b.String()
}

// attachment is n bytes that hold no delimiter: no two dashes follow each
// other.
func attachment(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

// putMTOM is an MTOM request of SOAP 1.1 whose envelope refers to every
// part from a blob element. With headers > 0 the header block of every
// part has that many bytes.
func putMTOM(headers int, parts ...[]byte) *Request {
	var children strings.Builder
	for i := range parts {
		children.WriteString("<t:blob>" + include(i+1) + "</t:blob>")
	}
	var b bytes.Buffer
	b.WriteString("--" + mtomBoundary + "\r\n")
	b.WriteString(headerLines("Content-Type: application/xop+xml; charset=UTF-8; type=\"text/xml\"\r\nContent-ID: <root@x>\r\n", "Content-Description: root", headers))
	b.WriteString(putEnvelope("", children.String()))
	for i, p := range parts {
		// The longest header of an attachment goes through the parser of
		// media types.
		last := "Content-Type: application/octet-stream"
		if headers > 0 {
			last += "; x="
		}
		fmt.Fprintf(&b, "\r\n--%s\r\n", mtomBoundary)
		b.WriteString(headerLines(fmt.Sprintf("Content-Transfer-Encoding: binary\r\nContent-ID: <p%d@x>\r\n", i+1), last, headers))
		b.Write(p)
	}
	b.WriteString("\r\n--" + mtomBoundary + "--\r\n")
	return &Request{Method: "POST", Path: "/", Headers: []Header{
		{"content-type", `multipart/related; type="application/xop+xml"; boundary="` + mtomBoundary + `"; start="<root@x>"; start-info="text/xml"`},
	}, Body: b.Bytes()}
}

// headerLines ends a header block with a last line and the empty line. With
// size > 0 the last line is filled up so that the block has size bytes.
func headerLines(lines, last string, size int) string {
	if size > 0 {
		last += strings.Repeat("p", size-len(lines)-len(last)-4)
	}
	return lines + last + "\r\n\r\n"
}

// costRatio is how many times as long as scanBytes Cost may take on a body
// of more than 1 MiB. Processing instructions were the slowest, at 7.5
// times the loop and 431 MB/s (tested, 2026-12-30, Apple M4 at a load of
// 6). Sixty times is about the bar of 50 MB/s before, which a slow runner
// under load could miss.
const costRatio = 60

// TestCostSpeed: Cost allocates nothing and takes at most costRatio times
// as long as a loop that looks at each byte once (scanBytes), for every
// row of the memory table and for the shapes that are slowest for the raw
// scan and the splitter (design 7.4). Each try times the loop right before
// Cost, so that a load that comes and goes meets both, and the best of
// five tries counts. Long texts and attachments ran at 17 to 23 GB/s,
// faster than the loop (tested, 2026-12-30).
func TestCostSpeed(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures time on messages of up to 50 MiB")
	}
	const size = 25 << 20
	shapes := []struct {
		name, doc string
		request   func() *Request
	}{
		{"empty elements", "plain", func() *Request { return putRequest("", strings.Repeat("<a/>", size/4)) }},
		{"end tags", "plain", func() *Request { return putRequest("", strings.Repeat("</a>", size/4)) }},
		{"quoted values", "plain", func() *Request { return putRequest("", strings.Repeat(`<a b="" c=''>`, size/13)) }},
		{"comments", "plain", func() *Request { return putRequest("", strings.Repeat("<!---->", size/7)) }},
		{"CDATA sections", "plain", func() *Request { return putRequest("", strings.Repeat("<![CDATA[x]]>", size/13)) }},
		{"processing instructions", "plain", func() *Request { return putRequest("", strings.Repeat("<?x?>", size/5)) }},
		{"unclosed markup", "plain", func() *Request { return putRequest("", strings.Repeat("<?<!--<![CDATA[<a '", size/19)) }},
		{"dashes in an attachment", "plain", func() *Request { return putMTOM(0, bytes.Repeat([]byte("\r\n-"), size/3)) }},
	}
	for _, row := range memoryRows {
		shapes = append(shapes, struct {
			name, doc string
			request   func() *Request
		}{row.name, row.doc, row.request})
	}
	docs := map[string]*Document{}
	for _, sh := range shapes {
		if docs[sh.doc] == nil {
			docs[sh.doc] = memoryDocument(t, sh.doc)
		}
		c := docs[sh.doc].Checker(Options{})
		r := sh.request()
		if _, v := c.Cost(r); v != nil {
			t.Fatalf("%s: %+v", sh.name, v)
		}
		if n := testing.AllocsPerRun(2, func() { c.Cost(r) }); n != 0 {
			t.Errorf("%s: Cost allocates %v times", sh.name, n)
		}
		took, ratio := time.Duration(1<<62), math.Inf(1)
		for range 5 {
			start := time.Now()
			scanSink += scanBytes(r.Body)
			ref := time.Since(start)
			start = time.Now()
			c.Cost(r)
			d := time.Since(start)
			took, ratio = min(took, d), min(ratio, float64(d)/float64(max(ref, 1)))
		}
		rate := float64(len(r.Body)) / took.Seconds() / 1e6
		t.Logf("%s: %.1f MB in %v, %.0f MB/s, %.2f times the loop", sh.name, mb(int64(len(r.Body))), took.Round(time.Microsecond), rate, ratio)
		if len(r.Body) > 1<<20 && ratio > costRatio {
			t.Errorf("%s: Cost takes %.1f times as long as a loop over the bytes", sh.name, ratio)
		}
	}
}

// scanSink keeps what scanBytes counts, so that the compiler keeps its loop.
var scanSink int

// scanBytes is the linear reference of TestCostSpeed: a loop that looks at
// each byte once and counts the bytes '<'.
func scanBytes(b []byte) int {
	n := 0
	for _, c := range b {
		if c == '<' {
			n++
		}
	}
	return n
}

// TestMTOMHeadersStayViews: Check reads the headers of the parts where they
// stand. A copy of every header as a string would allocate 1.6 MB for M16,
// garbage that the reservation does not cover (tested, 2026-12-28).
func TestMTOMHeadersStayViews(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector allocates")
	}
	d := memoryDocument(t, "plain")
	var row memoryRow
	for _, row = range memoryRows {
		if strings.HasPrefix(row.name, "M16 ") {
			break
		}
	}
	r := row.request()
	c := d.Checker(Options{})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	op, v, err := c.Check(context.Background(), r)
	runtime.ReadMemStats(&after)
	if got := verdictOf(op, v); err != nil || got != row.want {
		t.Fatalf("%s %v", got, err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 16*maxPartHeaderBytes {
		t.Errorf("Check allocated %d bytes for %d bytes of headers", n, maxParts*maxPartHeaderBytes)
	}
}

// TestCostCovers runs the rows of the memory table (design 7.4), each in a
// test process of its own: the peak heap of Check at GOGC=1 must lie within
// Cost. The collections stop the world and sweep at once
// (gcstoptheworld=2), and the heap is sampled without a pause. A concurrent
// collector at GOGC=1 lags on a busy machine, so its peak held up to 9 MB
// of garbage in one run of five (tested, 2026-12-28); here the peak is the
// live heap and at most the 1 % that GOGC=1 lets it grow before the next
// collection.
func TestCostCovers(t *testing.T) {
	if name := os.Getenv(memoryRowEnv); name != "" {
		measureRow(t, name)
		return
	}
	if testing.Short() || raceEnabled {
		t.Skip("measures the heap of checks of up to 50 MiB")
	}
	for _, row := range memoryRows {
		t.Run(row.name, func(t *testing.T) {
			live := runRow(t, row.name, "1", "gcstoptheworld=2")
			full := runRow(t, row.name, "100", "")
			if live.verdict != row.want {
				t.Errorf("verdict %s, want %s", live.verdict, row.want)
			}
			t.Logf("Cost %.2f MB; peak %.2f MB at GOGC=1 (%.2f of Cost), %.2f MB at GOGC=100",
				mb(live.cost), mb(live.peak), float64(live.peak)/float64(live.cost), mb(full.peak))
			if live.peak > live.cost {
				t.Errorf("the peak at GOGC=1, %d bytes, is above Cost, %d bytes", live.peak, live.cost)
			}
		})
	}
}

func mb(n int64) float64 { return float64(n) / 1e6 }

// rowResult is what a test process of TestCostCovers reports.
type rowResult struct {
	cost, peak int64
	verdict    string
}

var rowLine = regexp.MustCompile(`(?m)^memory row: cost (\d+) peak (\d+) verdict (.+)$`)

// runRow measures a row in a test process with a GOGC and a GODEBUG setting.
func runRow(t *testing.T, name, gogc, godebug string) rowResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCostCovers$", "-test.count=1")
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "GOGC", "GOMEMLIMIT", "GODEBUG", memoryRowEnv, memoryGCEnv:
		default:
			cmd.Env = append(cmd.Env, kv)
		}
	}
	if d := os.Getenv("GODEBUG"); d != "" {
		godebug = strings.Trim(d+","+godebug, ",")
	}
	cmd.Env = append(cmd.Env, "GODEBUG="+godebug, memoryRowEnv+"="+name, memoryGCEnv+"="+gogc)
	out, err := cmd.CombinedOutput()
	m := rowLine.FindSubmatch(out)
	if err != nil || m == nil {
		t.Fatalf("GOGC=%s: %v\n%s", gogc, err, out)
	}
	var r rowResult
	r.cost, _ = strconv.ParseInt(string(m[1]), 10, 64)
	r.peak, _ = strconv.ParseInt(string(m[2]), 10, 64)
	r.verdict = string(m[3])
	return r
}

// measureRow runs Cost and then Check three times and reports Cost, the
// highest peak and the verdict. The document and the body are built
// before, and stay alive across the measure.
func measureRow(t *testing.T, name string) {
	var row *memoryRow
	for i := range memoryRows {
		if memoryRows[i].name == name {
			row = &memoryRows[i]
		}
	}
	if row == nil {
		t.Fatalf("no row %q", name)
	}
	d := memoryDocument(t, row.doc)
	r := row.request()
	c := d.Checker(Options{})
	cost, v := c.Cost(r)
	if v != nil {
		t.Fatalf("Cost: %+v", v)
	}
	gogc, err := strconv.Atoi(os.Getenv(memoryGCEnv))
	if err != nil {
		t.Fatal(err)
	}
	debug.SetGCPercent(gogc)
	var peak int64
	var verdict string
	for range 3 {
		var op string
		var v *Violation
		var err error
		peak = max(peak, heapPeak(func() { op, v, err = c.Check(context.Background(), r) }))
		if err != nil {
			t.Fatal(err)
		}
		verdict = verdictOf(op, v)
	}
	runtime.KeepAlive(r)
	fmt.Printf("memory row: cost %d peak %d verdict %s\n", cost, peak, verdict)
}

// heapPeak runs f and returns the most heap its objects took above what
// they took before, sampled by a goroutine that reads without a pause.
func heapPeak(f func()) int64 {
	runtime.GC()
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(sample)
	base := sample[0].Value.Uint64()
	var peak atomic.Uint64
	var stop atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		for !stop.Load() {
			metrics.Read(s)
			peak.Store(max(peak.Load(), s[0].Value.Uint64()))
		}
	}()
	f()
	stop.Store(true)
	<-done
	return int64(peak.Load()) - int64(base)
}
