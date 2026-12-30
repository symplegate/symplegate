package wsdl

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// patterns is a document whose operation takes values under three
// patterns: a table pattern, one that the library runs as an NFA at about
// 33 units per byte, and one at about 400 (RESOURCE_LIMITS.md of the
// library; R2).
func patterns(t *testing.T) *Document {
	t.Helper()
	files := map[string]string{"svc.wsdl": doc(`      <xs:element name="values"><xs:complexType><xs:sequence>
        <xs:element name="table" type="tns:Table" minOccurs="0" maxOccurs="unbounded"/>
        <xs:element name="nfa" type="tns:NFA" minOccurs="0" maxOccurs="unbounded"/>
        <xs:element name="slow" type="tns:Slow" minOccurs="0" maxOccurs="unbounded"/>
      </xs:sequence></xs:complexType></xs:element>
      <xs:simpleType name="Table"><xs:restriction base="xs:string"><xs:pattern value="[a-z]+"/></xs:restriction></xs:simpleType>
      <xs:simpleType name="NFA"><xs:restriction base="xs:string"><xs:pattern value="(a|b)*a(a|b){12}"/></xs:restriction></xs:simpleType>
      <xs:simpleType name="Slow"><xs:restriction base="xs:string"><xs:pattern value="(a|b)*a(a|b){24000}"/></xs:restriction></xs:simpleType>`,
		`  <message name="Values"><part name="body" element="tns:values"/></message>
  <portType name="Values"><operation name="put"><input message="tns:Values"/></operation></portType>
`+bindingOver("B", "tns:Values", 11, "document")+`    <operation name="put"><input><soap:body/></input></operation>
  </binding>
`)}
	return mustLoad(t, files, "svc.wsdl")
}

// values is an envelope with elements of the patterns document.
func values(elements ...string) []byte {
	return []byte(`<s:Envelope xmlns:s="` + nsEnvelope11 + `" xmlns:t="urn:t"><s:Body><t:values>` + strings.Join(elements, "") + `</t:values></s:Body></s:Envelope>`)
}

func value(name, text string) string { return "<t:" + name + ">" + text + "</t:" + name + ">" }

// span is the time that a run took, on the wall clock and in the CPU time
// of the test process. CPU time does not count the time the process waits
// for a CPU, but it counts the collector on every CPU.
type span struct{ wall, cpu time.Duration }

// timed runs f and gives the span it took. Where either read of the CPU
// time gives 0, the span has a CPU time of 0, and the wall clock decides.
func timed(f func()) span {
	cpu, start := cpuTime(), time.Now()
	f()
	wall, end := time.Since(start), cpuTime()
	if cpu == 0 || end == 0 {
		return span{wall, 0}
	}
	return span{wall, end - cpu}
}

// lower gives what a bar on time counts: the lower of the wall clock and
// CPU time. A CPU time of 0, unread or below its resolution, leaves the
// wall clock.
func (s span) lower() time.Duration {
	if s.cpu <= 0 {
		return s.wall
	}
	return min(s.wall, s.cpu)
}

// String gives the span for the log.
func (s span) String() string {
	return fmt.Sprintf("%v (CPU %v)", s.wall.Round(time.Millisecond), s.cpu.Round(time.Millisecond))
}

// checkTimed runs Cost and Check and returns the verdict and the span.
func checkTimed(t *testing.T, ctx context.Context, d *Document, body []byte) (*Violation, span, error) {
	t.Helper()
	r := &Request{Method: "POST", Path: "/", Headers: []Header{{"content-type", "text/xml"}}, Body: body}
	var v *Violation
	var err error
	took := timed(func() {
		c := d.Checker(Options{})
		if _, cv := c.Cost(r); cv != nil {
			t.Fatalf("Cost: %+v", cv)
		}
		_, v, err = c.Check(ctx, r)
	})
	return v, took, err
}

// TestPatternLimits: a value above 1<<25 units of pattern work, and a total
// above max(1<<25, 8 × bytes), are request_too_complex limit; 16 MiB of
// text under a table pattern passes, and no byte more (design 7.4). Three
// values of 8 MiB under it pass: their 48 Mi units lie above 1<<25, so the
// total limit must grow with the bytes.
func TestPatternLimits(t *testing.T) {
	if testing.Short() {
		t.Skip("checks 16 MiB values")
	}
	d := patterns(t)
	ab := func(n int) string { return strings.Repeat("ab", n/2) + strings.Repeat("a", 13) }
	limit := tooComplexAt("/Envelope/Body/values/nfa", "limit")
	cases := []struct {
		name string
		body []byte
		want *Violation
	}{
		{"a value of 512 KiB under the NFA pattern", values(value("nfa", ab(512<<10))), nil},
		{"a value of 2 MiB under the NFA pattern", values(value("nfa", ab(2<<20))), limit},
		{"ten values of 512 KiB under the NFA pattern", values(strings.Split(strings.Repeat(value("nfa", ab(512<<10))+"|", 10), "|")...), limit},
		{"16 MiB under the table pattern", values(value("table", strings.Repeat("a", 16<<20))), nil},
		{"three values of 8 MiB under the table pattern", values(value("table", strings.Repeat("a", 8<<20)), value("table", strings.Repeat("b", 8<<20)), value("table", strings.Repeat("c", 8<<20))), nil},
		// A table pattern costs 2 units per byte, and the limit holds:
		// one byte more is above it (tested, 2026-12-28).
		{"16 MiB and 1 byte under the table pattern", values(value("table", strings.Repeat("a", 16<<20+1))), tooComplexAt("/Envelope/Body/values/table", "limit")},
	}
	for _, c := range cases {
		v, took, err := checkTimed(t, context.Background(), d, c.body)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if (v == nil) != (c.want == nil) || v != nil && *v != *c.want {
			t.Errorf("%s: %+v, want %+v", c.name, v, c.want)
		}
		t.Logf("%s: %v", c.name, took)
	}
}

// unions is a document whose operation takes values of a union of 100
// members, each but the last a token of an unreachable length, and lists of
// it; and, for what real messages send, a list of ints and a list of a
// union of two.
func unions(t *testing.T) *Document {
	t.Helper()
	var members strings.Builder
	for i := range 99 {
		fmt.Fprintf(&members, `      <xs:simpleType name="M%d"><xs:restriction base="xs:token"><xs:minLength value="100000000"/></xs:restriction></xs:simpleType>
`, i)
	}
	names := make([]string, 0, 100)
	for i := range 99 {
		names = append(names, fmt.Sprintf("tns:M%d", i))
	}
	names = append(names, "xs:token")
	files := map[string]string{"svc.wsdl": doc(members.String()+`      <xs:simpleType name="U100"><xs:union memberTypes="`+strings.Join(names, " ")+`"/></xs:simpleType>
      <xs:simpleType name="U2"><xs:union memberTypes="tns:M0 xs:token"/></xs:simpleType>
      <xs:element name="values"><xs:complexType><xs:sequence>
        <xs:element name="union" type="tns:U100" minOccurs="0"/>
        <xs:element name="list" minOccurs="0"><xs:simpleType><xs:list itemType="tns:U100"/></xs:simpleType></xs:element>
        <xs:element name="ints" minOccurs="0"><xs:simpleType><xs:list itemType="xs:int"/></xs:simpleType></xs:element>
        <xs:element name="pairs" minOccurs="0"><xs:simpleType><xs:list itemType="tns:U2"/></xs:simpleType></xs:element>
      </xs:sequence></xs:complexType></xs:element>`,
		`  <message name="Values"><part name="body" element="tns:values"/></message>
  <portType name="Values"><operation name="put"><input message="tns:Values"/></operation></portType>
`+bindingOver("B", "tns:Values", 11, "document")+`    <operation name="put"><input><soap:body/></input></operation>
  </binding>
`)}
	return mustLoad(t, files, "svc.wsdl")
}

// TestValueWork: the work on one value outside patterns, every union
// member and list item the check tries, is bounded as well (spec 010,
// Memory). Without the bound a list of the union of 100 members in 4 MiB
// held a check for 11 seconds, after its time limit (tested, 2026-12-28).
// Lists of ints and of a union of two pass.
func TestValueWork(t *testing.T) {
	if testing.Short() {
		t.Skip("checks values of 4 MiB")
	}
	d := unions(t)
	text := strings.Repeat("a ", 2<<20)
	cases := []struct {
		name string
		body []byte
		want *Violation
	}{
		{"a list of the union of 100, 4 MiB", values(value("list", text)), tooComplexAt("/Envelope/Body/values/list", "limit")},
		{"the union of 100, 4 MiB", values(value("union", strings.Repeat("a", 4<<20))), tooComplexAt("/Envelope/Body/values/union", "limit")},
		{"a list of ints, 4 MiB", values(value("ints", strings.Repeat("1 ", 2<<20))), nil},
		{"a list of a union of two, 4 MiB", values(value("pairs", text)), nil},
		// Above 4 MiB the bound grows with the bytes.
		{"a list of a union of two, 16 MiB", values(value("pairs", strings.Repeat("a ", 8<<20))), nil},
		{"the union of 100, 64 KiB", values(value("union", strings.Repeat("a", 64<<10))), nil},
	}
	for _, c := range cases {
		v, took, err := checkTimed(t, context.Background(), d, c.body)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if (v == nil) != (c.want == nil) || v != nil && *v != *c.want {
			t.Errorf("%s: %+v, want %+v", c.name, v, c.want)
		}
		t.Logf("%s: %v", c.name, took)
	}
}

// TestDeadline: the work on one value runs without a read, so the context
// cannot stop it; the pattern limit does (design 7.4; R2: 45 and 144 ms).
// The bound is relative to the machine: one value of 64 KiB already trips
// the limit, at about 60 ms on an Apple M4. Without the limit it takes 12 s,
// 200 times as long, and the three values of 4 MiB far longer (tested,
// 2026-12-28). A busy runner slows both runs alike, so ten times the pace
// and the time limit leave room. The pace grows with the limit, though:
// with the library's default the check took 1.0 to 1.05 s alone and 1.1 to
// 1.9 s under load, within ten times its pace. So the check must also end
// within half a second of the time limit on the Apple M4 (bar); the time
// limit is a wait and counts as it is. A ceiling of 1 s let that run pass
// on an idle machine. With the limits, pace and check stayed between 65 and
// 180 ms under load (tested, 2026-12-28).
func TestDeadline(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures time")
	}
	d := patterns(t)
	limit := tooComplexAt("/Envelope/Body/values/slow", "limit")
	v, pace, err := checkTimed(t, context.Background(), d, values(value("slow", strings.Repeat("ab", 32<<10))))
	if err != nil || v == nil || *v != *limit {
		t.Fatalf("one value of 64 KiB: %+v %v", v, err)
	}
	v4 := strings.Repeat("ab", 2<<20)
	body := values(value("slow", v4), value("slow", v4), value("slow", v4))
	const timeLimit = 50 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
	defer cancel()
	v, took, err := checkTimed(t, ctx, d, body)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
	case err == nil && v != nil && *v == *limit:
	default:
		t.Errorf("%+v %v", v, err)
	}
	if b := bar(500 * time.Millisecond); took.lower() > timeLimit+10*pace.lower() || !b.allows(took.lower()-timeLimit) {
		t.Errorf("took %v, at a pace of %v per tripped limit; want the time limit of %v and at most ten times the pace or the %v", took, pace, timeLimit, b)
	}
	t.Logf("%+v %v in %v, pace %v", v, err, took, pace)
}

// TestDeepRefusedFast: 100,000 nested elements in Body, 2.5 MB, are
// refused by pass 1 at depth 101 within milliseconds (design 7.4; R1
// measured 2.4 ms for the bound and 10 µs for pass 1).
func TestDeepRefusedFast(t *testing.T) {
	d := checkDocument(t, "shipments", "svc.wsdl")
	body := []byte(soapEnvelope(11, "", `<t:getShipment>`+strings.Repeat("<t:abcdefgh>", 100_000)+strings.Repeat("</t:abcdefgh>", 100_000)+`</t:getShipment>`))
	if len(body) < 2_500_000 {
		t.Fatalf("%d bytes", len(body))
	}
	v, took, err := checkTimed(t, context.Background(), d, body)
	if err != nil || v == nil || *v != *tooComplexAt("", "depth") {
		t.Errorf("%+v %v", v, err)
	}
	if b := bar(50 * time.Millisecond); !raceEnabled && took.over(b) {
		t.Errorf("took %v, %v", took, b)
	}
	t.Logf("%v", took)
}

// TestCostAllocations: Cost allocates nothing for a message without MTOM or
// for a request for the WSDL (design 7.4).
func TestCostAllocations(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector allocates")
	}
	d := checkDocument(t, "shipments", "svc.wsdl")
	c := d.Checker(Options{})
	r := soapRequest(12, soapEnvelope(12, `<x:h s:mustUnderstand="1"/>`, shipmentBody), Header{"soapaction", `"urn:shop/getShipment"`}, Header{"content-encoding", "identity"})
	r.Headers[0].Value = `application/soap+xml; charset="utf-8"; action="urn:shop/getShipment"`
	r.Path = "/services/Shipments/getShipment/urn:shop:Shipments:getShipment?x=Shipments/getShipment"
	if n := testing.AllocsPerRun(100, func() { c.Cost(r) }); n != 0 {
		t.Errorf("Cost allocates %v times", n)
	}
	// A request for the WSDL: Cost reads every piece of its target.
	w := d.Checker(Options{})
	g := &Request{Method: "GET", Path: "/services/Shipments?wsdl&x=" + strings.Repeat("Shipments/x?", 100)}
	if n := testing.AllocsPerRun(100, func() { w.Cost(g) }); n != 0 {
		t.Errorf("Cost of a request for the WSDL allocates %v times", n)
	}
}

// TestTargetPiecesKeepNothing: Check compares the pieces of the target as
// it cuts them from it and keeps none of them, so what it allocates does
// not grow with them. The document has 30,000 operations of one to four
// letters that no binding serves. A target of 60 KiB that names one of
// them in each of its 15,000 pieces allocates no more than one that names
// one, and a target of 60 KiB that names the operation of the body in each
// piece, by its name or by the name of its message, no more than one that
// names it once. The soapAction of getShipment is a, the name of an
// operation, so the piece a names none; a target that ends in it after
// 60 KiB of getShipment allocates no more than a alone. A list of the
// pieces took 3.8 MB, which Cost did not reserve (tested, 2026-12-29).
func TestTargetPiecesKeepNothing(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector allocates")
	}
	var ops strings.Builder
	names := make([]string, 30_000)
	for i := range names {
		for n := i + 1; n > 0; n = (n - 1) / 26 {
			names[i] = string(rune('a'+(n-1)%26)) + names[i]
		}
		fmt.Fprintf(&ops, "<operation name=%q/>", names[i])
	}
	svc := doc(`      <xs:element name="getShipment"><xs:complexType/></xs:element>`, `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <portType name="Svc"><operation name="getShipment"><input message="tns:Get"/></operation></portType>
  <portType name="Many">`+ops.String()+`</portType>
`+bindingOver("B", "tns:Svc", 11, "document")+`    <operation name="getShipment"><soap:operation soapAction="a"/><input><soap:body/></input></operation>
  </binding>
`)
	d := mustLoad(t, map[string]string{"svc.wsdl": svc}, "svc.wsdl")
	target := func(piece func(i int) string) string {
		var b strings.Builder
		for i := 0; b.Len() < 60<<10; i++ {
			b.WriteString("/" + piece(i))
		}
		return b.String()
	}
	env := `<s:Envelope xmlns:s="` + nsEnvelope11 + `" xmlns:t="urn:t"><s:Body><t:getShipment/></s:Body></s:Envelope>`
	allocated := func(path, want string) uint64 {
		t.Helper()
		r := soapRequest(11, env, Header{"soapaction", `""`})
		r.Path = path
		c := d.Checker(Options{})
		op, v, err := c.Check(context.Background(), r)
		if got := verdictOf(op, v); err != nil || got != want {
			t.Fatalf("%.40s: %s %v, want %s", path, got, err, want)
		}
		const runs = 20
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for range runs {
			c.Check(context.Background(), r)
		}
		runtime.ReadMemStats(&after)
		return (after.TotalAlloc - before.TotalAlloc) / runs
	}
	const mismatch, pass = "action_mismatch 400 path: targetAction", "pass @ Svc/getShipment"
	if many, one := allocated(target(func(i int) string { return names[i] }), mismatch), allocated("/"+names[0], mismatch); many > one+1024 {
		t.Errorf("a target that names an operation in each piece: %d bytes, one that names one: %d", many, one)
	}
	if many, one := allocated(target(func(int) string { return "getShipment" }), pass), allocated("/getShipment", pass); many > one+1024 {
		t.Errorf("a target that names the operation in each piece: %d bytes, one that names it once: %d", many, one)
	}
	if many, one := allocated(target(func(int) string { return "Get" }), pass), allocated("/Get", pass); many > one+1024 {
		t.Errorf("a target that names the message of the operation in each piece: %d bytes, one that names it once: %d", many, one)
	}
	if many, one := allocated(target(func(int) string { return "getShipment" })+"/a", mismatch), allocated("/a", mismatch); many > one+1024 {
		t.Errorf("a target that names the operation in each piece and ends in a piece that names none: %d bytes, the last piece alone: %d", many, one)
	}
}

// TestTargetPiecesEndAtDeadline: pass 1 reads the context while it compares
// the pieces of the target with the operations of the element in Body, or
// with those without body parts. The document has 20,000 operations with
// the input message M and 20,000 with the input message E, which has no
// parts. A target of 60 KiB names M or E in each of its 30,720 pieces, and
// each piece is compared with each operation. That took 1.1 s, and a check
// with a time limit of 50 ms ended only after it (tested, 2026-12-29). Both
// checks would end in a violation if they ran on: the body element carries
// xsi:schemaLocation, and an empty Body fits many operations. A check may
// run on for 0.1 s on the Apple M4 (bar) after the deadline, on the wall
// clock or in the CPU time of the test process, which does not count the
// time the process waits for a CPU: under make check, the wall clock alone
// once measured 130 ms (tested, 2026-12-30). Where the CPU time reads 0,
// the wall clock decides alone.
func TestTargetPiecesEndAtDeadline(t *testing.T) {
	if testing.Short() {
		t.Skip("measures time")
	}
	const k = 20_000
	var ops, binding strings.Builder
	for i := range k {
		fmt.Fprintf(&ops, `<operation name="m%d"><input message="tns:M"/></operation><operation name="e%d"><input message="tns:E"/></operation>`, i, i)
		fmt.Fprintf(&binding, `<operation name="m%d"><soap:operation soapAction=""/><input><soap:body/></input></operation>`, i)
		fmt.Fprintf(&binding, `<operation name="e%d"><soap:operation soapAction=""/><input><soap:body/></input></operation>`, i)
	}
	svc := doc(`      <xs:element name="req"><xs:complexType/></xs:element>`, `  <message name="M"><part name="body" element="tns:req"/></message>
  <message name="E"/>
  <portType name="Svc">`+ops.String()+`</portType>
`+bindingOver("B", "tns:Svc", 11, "document")+binding.String()+`
  </binding>
`)
	d := mustLoad(t, map[string]string{"svc.wsdl": svc}, "svc.wsdl")
	for message, body := range map[string]string{
		"M": `<t:req xsi:schemaLocation="urn:t x.xsd"/>`,
		"E": "",
	} {
		env := `<s:Envelope xmlns:s="` + nsEnvelope11 + `" xmlns:t="urn:t" xmlns:xsi="` + nsXSI + `"><s:Body>` + body + `</s:Body></s:Envelope>`
		r := soapRequest(11, env, Header{"soapaction", `""`})
		r.Path = "/s" + strings.Repeat("/"+message, 30_720)
		const timeLimit = 50 * time.Millisecond
		ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
		deadline, _ := ctx.Deadline()
		cpuAtDeadline := make(chan time.Duration, 1)
		go func() {
			<-ctx.Done()
			cpuAtDeadline <- cpuTime()
		}()
		_, v, err := d.Checker(Options{}).Check(ctx, r)
		late, cpu := time.Since(deadline), cpuTime()
		cancel()
		lateCPU := late
		if at := <-cpuAtDeadline; cpu > 0 && at > 0 {
			lateCPU = max(cpu-at, 0)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: %+v %v", message, v, err)
		}
		if b := bar(100 * time.Millisecond); !b.allows(min(late, lateCPU)) {
			t.Errorf("%s: ran on for %v after the deadline, %v in CPU time, %v", message, late, lateCPU, b)
		}
		t.Logf("%s: %v after the deadline, %v in CPU time", message, late, lateCPU)
	}
}

// TestTargetOfDotsInLinearTime: the text after a "." is looked up only if
// it is no longer than the longest name, so a piece of 1 MiB with 2^19 of
// them is checked in milliseconds. Hashing each text took 3.1 s (tested,
// 2026-12-29).
func TestTargetOfDotsInLinearTime(t *testing.T) {
	d := checkDocument(t, "shipments", "svc.wsdl")
	r := soapRequest(11, soapEnvelope(11, "", shipmentBody), Header{"soapaction", `""`})
	r.Path = "/x" + strings.Repeat(".a", 1<<19) + ".ping"
	var op string
	var v *Violation
	var err error
	took := timed(func() { op, v, err = d.Checker(Options{}).Check(context.Background(), r) })
	if got := verdictOf(op, v); err != nil || got != "action_mismatch 400 path: targetAction" {
		t.Fatalf("%s %v", got, err)
	}
	if b := bar(time.Second); took.over(b) {
		t.Errorf("took %v, %v", took, b)
	}
}

// BenchmarkTextBound logs the speed of the raw scan.
func BenchmarkTextBound(b *testing.B) {
	env := []byte(soapEnvelope(11, "", `<t:getShipment>`+strings.Repeat(`<t:item a="1">some text &amp; more</t:item>`, 70_000)+`</t:getShipment>`))
	b.SetBytes(int64(len(env)))
	for b.Loop() {
		textBound(env)
	}
}
