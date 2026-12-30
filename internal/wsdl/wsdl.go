// Package wsdl checks SOAP requests against a WSDL 1.1 document and its
// schemas (spec 010, Checking SOAP requests). It knows nothing about
// ext_proc: a service passes it the method, the path, the headers and the
// collected body, and gets back a violation or none.
//
// Only xsd.go talks to the XSD library. The rest of the package sees the
// narrow interface Schemas, so that another implementation could stand
// behind it (open decision 10 of the concept).
package wsdl

// Namespaces the package treats in a fixed way.
const (
	nsXSD        = "http://www.w3.org/2001/XMLSchema"
	nsEnvelope11 = "http://schemas.xmlsoap.org/soap/envelope/"
	nsEnvelope12 = "http://www.w3.org/2003/05/soap-envelope"
	nsXMLMime    = "http://www.w3.org/2005/05/xmlmime"
	nsXMLDSig    = "http://www.w3.org/2000/09/xmldsig#"
	nsExcC14N    = "http://www.w3.org/2001/10/xml-exc-c14n#"
	nsXMLEnc     = "http://www.w3.org/2001/04/xmlenc#"
	nsXML        = "http://www.w3.org/XML/1998/namespace"

	nsWSDL        = "http://schemas.xmlsoap.org/wsdl/"
	nsWSDL20      = "http://www.w3.org/ns/wsdl"
	nsSOAPBinding = "http://schemas.xmlsoap.org/wsdl/soap/"   // SOAP 1.1 bindings
	nsSOAP12      = "http://schemas.xmlsoap.org/wsdl/soap12/" // SOAP 1.2 bindings
	nsMIME        = "http://schemas.xmlsoap.org/wsdl/mime/"

	// The Action attribute of an input: WS-Addressing Metadata, the WSDL
	// binding of WS-Addressing, and the submission of 2004. Axis2 reads it
	// also in the namespace of WS-Addressing 1.0, nsWSA10 below.
	nsWSAM    = "http://www.w3.org/2007/05/addressing/metadata"
	nsWSAW    = "http://www.w3.org/2006/05/addressing/wsdl"
	nsWSA2004 = "http://schemas.xmlsoap.org/ws/2004/08/addressing"

	// WS-SecurityPolicy, whose sp:EncryptedParts, sp:EncryptedElements and
	// sp:ContentEncryptedElements encrypt parts of a message.
	nsSP2005   = "http://schemas.xmlsoap.org/ws/2005/07/securitypolicy"
	nsSP200702 = "http://docs.oasis-open.org/ws-sx/ws-securitypolicy/200702"
)

// Namespaces of XML Schema before the recommendation of 2001.
var oldXSDNamespaces = []string{"http://www.w3.org/1999/XMLSchema", "http://www.w3.org/2000/10/XMLSchema"}

// Namespaces of the message that pass 1 reads (spec 010, Checking SOAP
// requests).
const (
	nsXSI = "http://www.w3.org/2001/XMLSchema-instance"
	// WS-Addressing 1.0 and its submissions of 2004/08 and 2004/03, which CXF
	// all accepts: wsa:Action is an action of the request, and their
	// attributes on header blocks are left out of the check.
	nsWSA10   = "http://www.w3.org/2005/08/addressing"
	nsWSA04   = nsWSA2004
	nsWSA0403 = "http://schemas.xmlsoap.org/ws/2004/03/addressing"
	// WS-Security: the attributes of wsu, wsse and wsse11 on header blocks
	// are left out of the check.
	nsWSU    = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd"
	nsWSSE   = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd"
	nsWSSE11 = "http://docs.oasis-open.org/wss/oasis-wss-wssecurity-secext-1.1.xsd"
	// XOP 1.0: xop:Include names a part of an MTOM message.
	nsXOP = "http://www.w3.org/2004/08/xop/include"
)

// The codes of a check (spec 010, Errors).
const (
	CodeNotFound   = "operation_not_found"    // 400 in this validator
	CodeMethod     = "method_not_allowed"     // 405
	CodeMediaType  = "media_type_unsupported" // 415
	CodeInvalid    = "request_invalid"        // 400
	CodeAction     = "action_mismatch"        // 400
	CodeAttachment = "attachment_invalid"     // 400
	CodeTooComplex = "request_too_complex"    // 400
)

// The parts of a request that a violation names in Violation.In.
const (
	InMessage = "message" // At is an element path; a detail leaves In out
	InHeader  = "header"  // At is the name of a header: Content-Type, Content-Encoding or SOAPAction
	InPart    = "part"    // At is the number of a MIME part, 1 for the first, or empty for the package
	InPath    = "path"    // At is empty: a piece of the target names another operation
)

// Violation is the first rule that a request breaks. In and At never hold a
// value of the request or a name that the schemas do not declare.
type Violation struct {
	Code   string
	Status int
	In, At string
	Rule   string
}

// Header is one line of a header.
type Header struct{ Name, Value string }

// Request is a complete request as the client sent it.
type Request struct {
	Method string // :method
	Path   string // :path, with the query
	// Headers have lower-case names, in the order of the request.
	Headers []Header
	// Body is nil for a request without one. The check never writes it.
	Body []byte
	// Step writes a step of the check at the level debug; nil writes none.
	// data never holds a value of the request.
	Step func(message string, data any)
}

// step writes a step if the request takes them.
func (r *Request) step(message string, data any) {
	if r.Step != nil {
		r.Step(message, data)
	}
}

// Options are the switches of the strict rules of a configuration (spec
// 010, rules). The zero value of each field is the default of its switch.
type Options struct {
	// AllowCharsetMissing reads a body or an MTOM root part beyond ASCII
	// that names no charset as UTF-8 (charsetMissing: allow).
	AllowCharsetMissing bool
	// AllowEncryptedHeader lets an encrypted header block pass. Pass 2
	// checks it where the schemas declare its element (encryptedHeader:
	// allow).
	AllowEncryptedHeader bool
	// AllowSchemaLocation lets xsi:schemaLocation and
	// xsi:noNamespaceSchemaLocation pass. Pass 2 never uses them
	// (schemaLocation: allow).
	AllowSchemaLocation bool
	// AllowTargetAction keeps the request target from refusing a request.
	// Its pieces only choose among the operations that the element in Body
	// and the other carriers leave (targetAction: allow).
	AllowTargetAction bool
	// RejectWSDLRequests refuses a GET or HEAD for the WSDL or a schema
	// (wsdlRequests: reject).
	RejectWSDLRequests bool
}

// The rules that a switch turns off, named like the switch (spec 010,
// rules).
const (
	ruleCharsetMissing  = "charsetMissing"
	ruleEncryptedHeader = "encryptedHeader"
	ruleSchemaLocation  = "schemaLocation"
	ruleTargetAction    = "targetAction"
	ruleWSDLRequests    = "wsdlRequests"
)

// The rules beyond the document that have no switch yet (spec 010, rules,
// Without a switch). Each has a name of its own, so that report mode names
// it and a later switch can turn it off.
const (
	ruleActionInValue     = "actionInValue"
	ruleAfterBody         = "afterBody"
	ruleBoundaryCase      = "boundaryCase"
	ruleBoundaryInValue   = "boundaryInValue"
	ruleCharsetCase       = "charsetCase"
	ruleCharsetInValue    = "charsetInValue"
	ruleRepeatedAction    = "repeatedAction"
	ruleRepeatedParameter = "repeatedParameter"
	ruleRestType          = "restType"
	ruleSingleWSDL        = "singleWsdl"
	ruleUnknownParameter  = "unknownParameter"
	ruleWSDLBody          = "wsdlBody"
)
