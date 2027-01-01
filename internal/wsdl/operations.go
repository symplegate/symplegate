package wsdl

import (
	"encoding/xml"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// opKey names an operation of a portType. Two bindings of one portType
// operation give one operation (design 3.7 step 6).
type opKey struct {
	portType xml.Name
	name     string // the operation of the portType
	input    string // wsdl:input/@name, "" if absent
}

// operation is what a request can call.
type operation struct {
	key  opKey
	name string // "<portType local name>/<operation>", for the log
	// actions are the actions that belong to it: the soapAction of every
	// binding operation that binds it, its WS-Addressing action, or else
	// the default action of WS-Addressing. One set for both versions.
	actions map[string]bool
	// inMessage and outMessage are the local names of the messages of its
	// input and output, "" for none. A piece of the target names the
	// operation by them as well (decided, Andreas, 2026-12-29).
	inMessage, outMessage string
	file                  string
	line                  int // of the first binding operation
}

// table holds the operations of one SOAP version.
type table struct {
	bound bool // a SOAP binding over HTTP exists for this version
	// byBody holds the candidates by the first element in Body, in the
	// order of the document. Several operations may share an element; the
	// action then chooses (decided, Andreas, 2026-12-28).
	byBody  map[xml.Name][]*operation
	noParts []*operation // operations without body parts, in the order of the document
	added   map[tableEntry]bool
}

// tableEntry is an operation under its key in a table.
type tableEntry struct {
	key     xml.Name
	op      *operation
	noParts bool
}

// add puts an operation into the table once per key.
func (t *table) add(key xml.Name, op *operation, noParts bool) {
	e := tableEntry{key, op, noParts}
	if noParts {
		e.key = xml.Name{}
	}
	if t.added[e] {
		return
	}
	if t.added == nil {
		t.added = map[tableEntry]bool{}
		t.byBody = map[xml.Name][]*operation{}
	}
	t.added[e] = true
	if noParts {
		t.noParts = append(t.noParts, op)
		return
	}
	t.byBody[key] = append(t.byBody[key], op)
}

// httpTransport reports whether a transport is SOAP over HTTP: one of the
// two that the spec names, with or without the last slash. Both count for
// both versions: WCF writes the SOAP 1.1 one on soap12:binding.
func httpTransport(transport string) bool {
	switch strings.TrimSuffix(transport, "/") {
	case "http://schemas.xmlsoap.org/soap/http", "http://www.w3.org/2003/05/soap/bindings/HTTP":
		return true
	}
	return false
}

// wsdlIndex holds the components of every WSDL file by name. The first
// declaration counts; a second one has a finding of its own.
type wsdlIndex struct {
	messages  map[xml.Name]*message
	portTypes map[xml.Name]*portType
}

func (l *loader) wsdlIndex() *wsdlIndex {
	x := &wsdlIndex{messages: map[xml.Name]*message{}, portTypes: map[xml.Name]*portType{}}
	for _, w := range l.wsdl {
		for _, m := range w.messages {
			if _, ok := x.messages[m.name]; !ok && m.name.Local != "" {
				x.messages[m.name] = m
			}
		}
		for _, p := range w.portTypes {
			if _, ok := x.portTypes[p.name]; !ok && p.name.Local != "" {
				x.portTypes[p.name] = p
			}
		}
	}
	return x
}

// part returns the first part of a message by name. The index is built
// once: soap:body/@parts may name a hundred thousand parts.
func (m *message) part(name string) *messagePart {
	if m.byName == nil {
		m.byName = make(map[string]*messagePart, len(m.parts))
		for _, p := range m.parts {
			if _, ok := m.byName[p.name]; !ok {
				m.byName[p.name] = p
			}
		}
	}
	return m.byName[name]
}

// bindingWarnings reports the bindings that the validator does not use
// (design 3.10, W1 and W2).
func (l *loader) bindingWarnings() {
	for _, w := range l.wsdl {
		for _, b := range w.bindings {
			switch {
			case b.soap == nil:
				l.warn(w.path, b.line, "the binding %s is not a SOAP binding: the validator refuses requests for operations that only it binds", quote(b.name.Local))
			case !httpTransport(b.soap.transport):
				l.warn(w.path, b.soap.line, "the SOAP binding %s has the transport %s, not HTTP: the validator ignores it", quote(b.name.Local), quote(b.soap.transport))
			}
		}
	}
}

// rpcWrapper is the element that a generated schema declares for an
// operation of rpc style (design 3.8).
type rpcWrapper struct {
	name  xml.Name // the namespace of soap:body and the name of the operation
	parts []*messagePart
	file  string // the first binding operation
	line  int
}

// operations builds the tables of operations per SOAP version and the
// wrappers of rpc operations (design 3.7). It checks the WSDL references
// that a binding makes on the way.
func (l *loader) operations(x *wsdlIndex) (tables [3]table, wrappers []*rpcWrapper) {
	ops := map[opKey]*bound{}
	byWrapper := map[xml.Name]*rpcWrapper{}
	found := false
	for _, w := range l.wsdl {
		for _, b := range w.bindings {
			if b.soap == nil || !httpTransport(b.soap.transport) {
				continue
			}
			found = true
			v := b.soap.version
			tables[v].bound = true
			if b.portType.Local == "" {
				continue // a finding of its own
			}
			pt := x.portTypes[b.portType]
			if pt == nil {
				l.add(CodeDocumentInvalid, w.path, b.line, "the binding %s refers to the portType %s, which the document does not declare", quote(b.name.Local), quote(expanded(b.portType)))
				continue
			}
			for _, bo := range b.operations {
				l.bindOperation(w, b, pt, bo, x, ops, byWrapper, &wrappers, &tables[v])
			}
		}
	}
	if !found {
		line := 0
		if f := l.files[l.root]; f != nil {
			line = f.rootLine
		}
		l.add(CodeDocumentUnsupported, l.root, line, "the document has no SOAP 1.1 or 1.2 binding over HTTP: the validator checks SOAP 1.1 and 1.2 over HTTP only")
	}
	for _, b := range ops {
		addActions(b.op, b.pt, b.po)
	}
	return tables, wrappers
}

// bound is an operation with the portType operation it binds.
type bound struct {
	op *operation
	pt *portType
	po *portTypeOperation
}

// bindOperation adds one operation of a SOAP binding to the table of its
// version.
func (l *loader) bindOperation(w *wsdlFile, b *binding, pt *portType, bo *bindingOperation, x *wsdlIndex,
	ops map[opKey]*bound, byWrapper map[xml.Name]*rpcWrapper, wrappers *[]*rpcWrapper, t *table) {
	if bo.name == "" {
		return // a finding of its own
	}
	po := l.portTypeOperation(w, pt, bo)
	if po == nil || po.input == nil {
		return // a finding, or an operation without an input, which no request calls
	}
	m := x.messages[po.input.message]
	if m == nil {
		return // the portType has the finding
	}
	in := bo.input
	if in == nil {
		in = &bindingInput{line: bo.line}
	}
	if in.body != nil && in.body.use == "encoded" || slices.ContainsFunc(in.headers, func(h *soapHeader) bool { return h.use == "encoded" }) {
		return // refused with use="encoded"
	}
	if in.multipart != 0 {
		l.add(CodeDocumentUnsupported, w.path, in.multipart, "mime:multipartRelated is SOAP with Attachments without XOP, which the validator does not support: use MTOM")
		return
	}
	parts, ok := l.bodyParts(w, m, in, x)
	if !ok {
		return
	}
	style := "document"
	switch {
	case bo.soap != nil && bo.soap.style != "":
		style = bo.soap.style
	case b.soap.style != "":
		style = b.soap.style
	}
	var key xml.Name
	noParts := false
	switch style {
	case "rpc":
		ns := ""
		if in.body != nil {
			ns = in.body.namespace
		}
		if ns == "" {
			l.add(CodeDocumentUnsupported, w.path, bo.line, "the rpc operation %s has no soap:body/@namespace, which the WS-I Basic Profile requires (R2717): add the namespace", quote(bo.name))
			return
		}
		for _, p := range parts {
			if p.typ.Local == "" {
				l.add(CodeDocumentUnsupported, w.path, bo.line, "the rpc operation %s has the part %s with element=, which the WS-I Basic Profile forbids (R2203): use type=", quote(bo.name), quote(p.name))
				return
			}
		}
		key = xml.Name{Space: ns, Local: bo.name}
		if old := byWrapper[key]; old != nil {
			if !sameParts(old.parts, parts) {
				l.add(CodeDocumentUnsupported, w.path, bo.line, "the rpc operation %s in the namespace %s has other parts than in %s at line %d: give the operations different names or namespaces", quote(bo.name), quote(ns), old.file, old.line)
				return
			}
		} else {
			wr := &rpcWrapper{name: key, parts: parts, file: w.path, line: bo.line}
			byWrapper[key] = wr
			*wrappers = append(*wrappers, wr)
		}
	default:
		switch {
		case len(parts) == 0:
			noParts = true
		case len(parts) > 1:
			l.add(CodeDocumentUnsupported, w.path, bo.line, "the document operation %s has %d body parts, which the WS-I Basic Profile forbids (R2201): wrap the body parts in one element", quote(bo.name), len(parts))
			return
		case parts[0].element.Local == "":
			l.add(CodeDocumentUnsupported, w.path, bo.line, "the document operation %s has the body part %s with type=, which the WS-I Basic Profile forbids (R2204): wrap the body parts in one element", quote(bo.name), quote(parts[0].name))
			return
		default:
			key = parts[0].element
		}
	}
	k := opKey{portType: pt.name, name: po.name, input: po.input.name}
	bd := ops[k]
	if bd == nil {
		bd = &bound{op: &operation{key: k, name: pt.name.Local + "/" + po.name, actions: map[string]bool{},
			inMessage: po.input.message.Local, outMessage: po.outMessage, file: w.path, line: bo.line}, pt: pt, po: po}
		ops[k] = bd
	}
	op := bd.op
	if bo.soap != nil {
		if a := strings.TrimSpace(bo.soap.action); a != "" {
			op.actions[a] = true
		}
	}
	t.add(key, op, noParts)
}

// portTypeOperation finds the operation of a portType that a binding
// operation binds: by name, then by the name of its input (design 3.7 step
// 1).
func (l *loader) portTypeOperation(w *wsdlFile, pt *portType, bo *bindingOperation) *portTypeOperation {
	if pt.byName == nil {
		pt.byName = map[string][]*portTypeOperation{}
		for _, po := range pt.operations {
			pt.byName[po.name] = append(pt.byName[po.name], po)
		}
	}
	named := pt.byName[bo.name]
	switch len(named) {
	case 0:
		l.add(CodeDocumentInvalid, w.path, bo.line, "the binding operation %s has no operation of that name in the portType %s", quote(bo.name), quote(pt.name.Local))
		return nil
	case 1:
		return named[0]
	}
	if bo.input != nil && bo.input.name != "" {
		var same []*portTypeOperation
		for _, po := range named {
			if po.input != nil && po.input.name == bo.input.name {
				same = append(same, po)
			}
		}
		if len(same) == 1 {
			return same[0]
		}
	}
	l.add(CodeDocumentUnsupported, w.path, bo.line, "the operation %s is overloaded, and the binding cannot tell its operations apart, which the WS-I Basic Profile forbids (R2304): give the operations different names", quote(bo.name))
	return nil
}

// bodyParts returns the parts of the input message that go into Body: those
// that soap:body/@parts names, in its order, or else every part that no
// soap:header of the input binds from the same message (design 3.7 step 3).
// Without soap:body the input takes the defaults of an empty one.
func (l *loader) bodyParts(w *wsdlFile, m *message, in *bindingInput, x *wsdlIndex) ([]*messagePart, bool) {
	ok := true
	inHeader := map[string]bool{}
	for _, h := range in.headers {
		if h.message.Local == "" || h.part == "" {
			continue // a finding of its own
		}
		hm := x.messages[h.message]
		if hm == nil {
			l.add(CodeDocumentInvalid, w.path, h.line, "the %sheader refers to the message %s, which the document does not declare", soapPrefix(h.version), quote(expanded(h.message)))
			ok = false
			continue
		}
		p := hm.part(h.part)
		if p == nil {
			l.add(CodeDocumentInvalid, w.path, h.line, "the %sheader refers to the part %s, which the message %s does not have", soapPrefix(h.version), quote(h.part), quote(expanded(h.message)))
			ok = false
			continue
		}
		if p.typ.Local != "" {
			l.add(CodeDocumentUnsupported, w.path, h.line, "the %sheader binds the part %s with type=, which the WS-I Basic Profile forbids (R2205): use element=", soapPrefix(h.version), quote(h.part))
			ok = false
			continue
		}
		if hm == m {
			inHeader[h.part] = true
		}
	}
	var parts []*messagePart
	if in.body != nil && in.body.hasParts {
		for _, name := range in.body.parts {
			p := m.part(name)
			if p == nil {
				l.add(CodeDocumentInvalid, w.path, in.body.line, "%sbody names the part %s, which the message %s does not have", soapPrefix(in.body.version), quote(name), quote(expanded(m.name)))
				ok = false
				continue
			}
			parts = append(parts, p)
		}
		return parts, ok
	}
	for _, p := range m.parts {
		if !inHeader[p.name] && p.name != "" {
			parts = append(parts, p)
		}
	}
	return parts, ok
}

// sameParts reports whether two wrappers have the same accessors.
func sameParts(a, b []*messagePart) bool {
	return slices.EqualFunc(a, b, func(p, q *messagePart) bool { return p.name == q.name && p.typ == q.typ })
}

// addActions adds the WS-Addressing actions of an operation.
func addActions(op *operation, pt *portType, po *portTypeOperation) {
	eachInputAction(pt, po, func(a string) { op.actions[a] = true })
}

// eachInputAction calls f with the WS-Addressing actions of the input of a
// portType operation: its Action attributes, or else its default action
// (decided, Andreas, 2026-12-28; WS-Addressing 1.0 Metadata 4.4.4). For an
// input without a name the default action also counts without "Request",
// as CXF builds it (documented in its source).
func eachInputAction(pt *portType, po *portTypeOperation, f func(string)) {
	explicit := false
	for _, a := range po.input.actions {
		if a = strings.TrimSpace(a); a != "" {
			f(a)
			explicit = true
		}
	}
	if !explicit {
		a := defaultAction(pt.name, po)
		f(a)
		if po.input.name == "" && po.output {
			f(strings.TrimSuffix(a, "Request"))
		}
	}
}

// defaultAction is the default action of WS-Addressing 1.0 Metadata 4.4.4:
// [target namespace][delimiter][portType name][delimiter][input name]. The
// delimiter is ":" for a urn: namespace and "/" otherwise, and none follows
// a namespace that ends with it. The input name is that of wsdl:input, else
// the operation name with "Request" if the operation has an output (WSDL
// 1.1, 2.4.5).
func defaultAction(portType xml.Name, po *portTypeOperation) string {
	d := "/"
	if len(portType.Space) >= 4 && strings.EqualFold(portType.Space[:4], "urn:") {
		d = ":"
	}
	input := po.input.name
	if input == "" {
		input = po.name
		if po.output {
			input += "Request"
		}
	}
	tns := portType.Space
	if !strings.HasSuffix(tns, d) {
		tns += d
	}
	return tns + portType.Local + d + input
}

// rpcSources builds one schema per namespace of rpc wrappers (design 3.8).
// It returns the sources, sorted by namespace, and for each the binding
// operation that every line of it stands for.
func rpcSources(wrappers []*rpcWrapper) []generated {
	byNS := map[string][]*rpcWrapper{}
	for _, w := range wrappers {
		byNS[w.name.Space] = append(byNS[w.name.Space], w)
	}
	namespaces := slices.Sorted(maps.Keys(byNS))
	out := make([]generated, 0, len(namespaces))
	for i, ns := range namespaces {
		out = append(out, rpcSchema(fmt.Sprintf("spg:rpc/%d.xsd", i+1), ns, byNS[ns]))
	}
	return out
}

// generated is a schema of the validator's own making.
type generated struct {
	name string
	data []byte
	// lines maps a line of data, from 1, to the binding operation it
	// stands for; the first entry stands for the lines without one.
	lines []origin
	// elements are the names it declares, for the cut of the place.
	elements []string
	// particles counts its elements in content models, for Bytes.
	particles int64
}

// origin is a place in the document.
type origin struct {
	file string
	line int
}

// rpcSchema writes the wrappers of one namespace: an element per operation
// with an unqualified element per part, typed by the part (WS-I BP R2735).
func rpcSchema(name, ns string, wrappers []*rpcWrapper) generated {
	g := generated{name: name}
	prefixes := map[string]string{}
	var imports []string
	var decls strings.Builder
	noNamespace := false
	for _, w := range wrappers {
		for _, p := range w.parts {
			s := p.typ.Space
			if s == nsXSD {
				continue
			}
			if _, ok := prefixes[s]; ok || s == "" {
				if s == "" && !noNamespace {
					noNamespace = true
					imports = append(imports, "")
				}
				continue
			}
			prefixes[s] = fmt.Sprintf("p%d", len(prefixes)+1)
			if s != ns {
				imports = append(imports, s)
			}
			fmt.Fprintf(&decls, " xmlns:%s=\"%s\"", prefixes[s], appendEscaped(nil, s))
		}
	}
	var b strings.Builder
	first := origin{file: wrappers[0].file, line: wrappers[0].line}
	line := func(o origin, format string, args ...any) {
		fmt.Fprintf(&b, format, args...)
		b.WriteByte('\n')
		g.lines = append(g.lines, o)
	}
	line(first, "<xs:schema xmlns:xs=\"%s\"%s targetNamespace=\"%s\">", nsXSD, decls.String(), appendEscaped(nil, ns))
	for _, s := range imports {
		if s == "" {
			line(first, "<xs:import/>")
		} else {
			line(first, "<xs:import namespace=\"%s\"/>", appendEscaped(nil, s))
		}
	}
	for _, w := range wrappers {
		o := origin{file: w.file, line: w.line}
		g.elements = append(g.elements, w.name.Local)
		line(o, "<xs:element name=\"%s\"><xs:complexType><xs:sequence>", appendEscaped(nil, w.name.Local))
		for _, p := range w.parts {
			typ := p.typ.Local
			switch s := p.typ.Space; s {
			case nsXSD:
				typ = "xs:" + typ
			case "":
			default:
				typ = prefixes[s] + ":" + typ
			}
			g.elements = append(g.elements, p.name)
			g.particles++
			line(o, "<xs:element name=\"%s\" type=\"%s\"/>", appendEscaped(nil, p.name), appendEscaped(nil, typ))
		}
		line(o, "</xs:sequence></xs:complexType></xs:element>")
	}
	line(first, "</xs:schema>")
	g.data = []byte(b.String())
	return g
}

// at returns the place in the document that a line of a generated schema
// stands for.
func (g *generated) at(line int) origin {
	if line < 1 || line > len(g.lines) {
		return g.lines[0]
	}
	return g.lines[line-1]
}
