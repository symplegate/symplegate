package wsdl

import (
	_ "embed" // the schemas that come with the validator
	"slices"
	"strings"
)

// The schemas that come with the validator. third_party/README.md names the
// source of each W3C file; every file lists its changes in a comment.
var (
	//go:embed envelope11.xsd
	envelope11XSD []byte
	//go:embed envelope12.xsd
	envelope12XSD []byte
	//go:embed xmlmime.xsd
	xmlmimeXSD []byte
	//go:embed xmldsig-core-schema.xsd
	xmldsigXSD []byte
	//go:embed exc-c14n.xsd
	excC14NXSD []byte
	//go:embed xenc-schema.xsd
	xencXSD []byte
	//go:embed xsdstub.xsd
	xsdStubXSD []byte
)

// joinRule says when a compile holds an embedded schema.
type joinRule uint8

const (
	// joinAlways: every compile holds it.
	joinAlways joinRule = iota + 1
	// joinImport: a compile holds it if a schema of the document imports
	// its namespace or a part of a message uses it, or if another embedded
	// schema of the compile requires it.
	joinImport
	// joinReference: a compile holds it only if a schema of the document
	// refers to one of its components. An import of its namespace is no
	// reason: the stub for {XSD}schema would otherwise let a strict
	// wildcard accept <xs:schema> in every document.
	joinReference
)

// componentKind is a symbol space of XML Schema. Complex and simple types
// share one.
type componentKind uint8

const (
	kindElement componentKind = iota + 1
	kindType
	kindAttribute
	kindAttributeGroup
	kindGroup
)

// component is a global component, named by its local name in the
// namespace of its schema.
type component struct {
	kind componentKind
	name string
}

// wellKnown is a schema that comes with the validator. The loader takes it
// for its namespace in place of a copy in the document.
type wellKnown struct {
	name      string // the Source Name; no location of a document can reach it
	namespace string
	data      []byte
	// locations are the official addresses of the schema. The loader maps
	// them, and an absent location, to name.
	locations []string
	join      joinRule
	// requires names the embedded schemas that join whenever this one
	// joins: those it imports, and for XML Signature exclusive
	// canonicalization, whose element its strict wildcard in
	// CanonicalizationMethod must find (decided, Andreas, 2026-12-28).
	requires []string
	// refs maps the locations of its own imports to Source Names.
	refs map[string]string
	// components are its global components, for the index of references.
	components []component
	// omitted are components of the W3C file that this copy leaves out. A
	// reference to one is DOCUMENT_UNSUPPORTED.
	omitted []component
}

// source is the schema as the compile takes it.
func (w *wellKnown) source() Source {
	return Source{Name: w.name, Data: w.data, Refs: w.refs}
}

// officialAt lists address in its forms with http and https.
func officialAt(addresses ...string) []string {
	var out []string
	for _, a := range addresses {
		out = append(out, "http://"+a, "https://"+a)
	}
	return out
}

// withSlash lists address with and without the last slash.
func withSlash(address string) []string {
	address = strings.TrimSuffix(address, "/")
	return []string{address, address + "/"}
}

const (
	nameEnvelope11 = "gwr:envelope11.xsd"
	nameEnvelope12 = "gwr:envelope12.xsd"
	nameXMLMime    = "gwr:xmlmime.xsd"
	nameXMLDSig    = "gwr:xmldsig-core-schema.xsd"
	nameExcC14N    = "gwr:exc-c14n.xsd"
	nameXMLEnc     = "gwr:xenc-schema.xsd"
	nameXSDStub    = "gwr:xsdstub.xsd"
)

// wellKnownSchemas holds every embedded schema, one per namespace.
var wellKnownSchemas = []*wellKnown{
	{
		name:      nameEnvelope11,
		namespace: nsEnvelope11,
		data:      envelope11XSD,
		locations: officialAt(withSlash("schemas.xmlsoap.org/soap/envelope")...),
		join:      joinAlways,
		components: []component{
			{kindElement, "Envelope"}, {kindElement, "Header"}, {kindElement, "Body"}, {kindElement, "Fault"},
			{kindType, "Envelope"}, {kindType, "Header"}, {kindType, "Body"}, {kindType, "encodingStyle"},
			{kindType, "Fault"}, {kindType, "detail"},
			{kindAttribute, "mustUnderstand"}, {kindAttribute, "actor"}, {kindAttribute, "encodingStyle"},
			{kindAttributeGroup, "encodingStyle"},
		},
	},
	{
		name:      nameEnvelope12,
		namespace: nsEnvelope12,
		data:      envelope12XSD,
		locations: officialAt(withSlash("www.w3.org/2003/05/soap-envelope")...),
		join:      joinAlways,
		components: []component{
			{kindElement, "Envelope"}, {kindElement, "Header"}, {kindElement, "Body"},
			{kindType, "Envelope"}, {kindType, "Header"}, {kindType, "Body"},
			{kindAttribute, "mustUnderstand"}, {kindAttribute, "relay"}, {kindAttribute, "role"},
			{kindAttribute, "encodingStyle"},
		},
		omitted: []component{
			{kindElement, "Fault"}, {kindElement, "NotUnderstood"}, {kindElement, "Upgrade"},
			{kindType, "Fault"}, {kindType, "faultreason"}, {kindType, "reasontext"}, {kindType, "faultcode"},
			{kindType, "faultcodeEnum"}, {kindType, "subcode"}, {kindType, "detail"},
			{kindType, "NotUnderstoodType"}, {kindType, "SupportedEnvType"}, {kindType, "UpgradeType"},
		},
	},
	{
		name:      nameXMLMime,
		namespace: nsXMLMime,
		data:      xmlmimeXSD,
		locations: officialAt("www.w3.org/2005/05/xmlmime"),
		join:      joinAlways,
		components: []component{
			{kindAttribute, "contentType"}, {kindAttribute, "expectedContentTypes"},
			{kindType, "base64Binary"}, {kindType, "hexBinary"},
		},
	},
	{
		name:      nameXMLDSig,
		namespace: nsXMLDSig,
		data:      xmldsigXSD,
		locations: officialAt(
			"www.w3.org/TR/xmldsig-core/xmldsig-core-schema.xsd",
			"www.w3.org/TR/2002/REC-xmldsig-core-20020212/xmldsig-core-schema.xsd",
			"www.w3.org/TR/2008/REC-xmldsig-core-20080610/xmldsig-core-schema.xsd",
			"www.w3.org/TR/xmldsig-core1/xmldsig-core-schema.xsd",
		),
		join:     joinImport,
		requires: []string{nameExcC14N},
		components: []component{
			{kindType, "CryptoBinary"}, {kindType, "SignatureType"}, {kindType, "SignatureValueType"},
			{kindType, "SignedInfoType"}, {kindType, "CanonicalizationMethodType"}, {kindType, "SignatureMethodType"},
			{kindType, "ReferenceType"}, {kindType, "TransformsType"}, {kindType, "TransformType"},
			{kindType, "DigestMethodType"}, {kindType, "DigestValueType"}, {kindType, "KeyInfoType"},
			{kindType, "KeyValueType"}, {kindType, "RetrievalMethodType"}, {kindType, "X509DataType"},
			{kindType, "X509IssuerSerialType"}, {kindType, "PGPDataType"}, {kindType, "SPKIDataType"},
			{kindType, "ObjectType"}, {kindType, "ManifestType"}, {kindType, "SignaturePropertiesType"},
			{kindType, "SignaturePropertyType"}, {kindType, "HMACOutputLengthType"}, {kindType, "DSAKeyValueType"},
			{kindType, "RSAKeyValueType"},
			{kindElement, "Signature"}, {kindElement, "SignatureValue"}, {kindElement, "SignedInfo"},
			{kindElement, "CanonicalizationMethod"}, {kindElement, "SignatureMethod"}, {kindElement, "Reference"},
			{kindElement, "Transforms"}, {kindElement, "Transform"}, {kindElement, "DigestMethod"},
			{kindElement, "DigestValue"}, {kindElement, "KeyInfo"}, {kindElement, "KeyName"},
			{kindElement, "MgmtData"}, {kindElement, "KeyValue"}, {kindElement, "RetrievalMethod"},
			{kindElement, "X509Data"}, {kindElement, "PGPData"}, {kindElement, "SPKIData"},
			{kindElement, "Object"}, {kindElement, "Manifest"}, {kindElement, "SignatureProperties"},
			{kindElement, "SignatureProperty"}, {kindElement, "DSAKeyValue"}, {kindElement, "RSAKeyValue"},
		},
	},
	{
		name:      nameExcC14N,
		namespace: nsExcC14N,
		data:      excC14NXSD,
		locations: officialAt(
			"www.w3.org/TR/xml-exc-c14n/exc-c14n.xsd",
			"www.w3.org/TR/2002/REC-xml-exc-c14n-20020718/exc-c14n.xsd",
		),
		join:       joinImport,
		components: []component{{kindElement, "InclusiveNamespaces"}, {kindType, "InclusiveNamespaces"}},
	},
	{
		name:      nameXMLEnc,
		namespace: nsXMLEnc,
		data:      xencXSD,
		locations: officialAt(
			"www.w3.org/TR/xmlenc-core/xenc-schema.xsd",
			"www.w3.org/TR/2002/REC-xmlenc-core-20021210/xenc-schema.xsd",
			"www.w3.org/TR/xmlenc-core1/xenc-schema.xsd",
			"www.w3.org/TR/2013/REC-xmlenc-core1-20130411/xenc-schema.xsd",
		),
		join:     joinImport,
		requires: []string{nameXMLDSig},
		refs: map[string]string{
			"http://www.w3.org/TR/2002/REC-xmldsig-core-20020212/xmldsig-core-schema.xsd": nameXMLDSig,
		},
		components: []component{
			{kindType, "EncryptedType"}, {kindType, "EncryptionMethodType"}, {kindType, "KeySizeType"},
			{kindType, "CipherDataType"}, {kindType, "CipherReferenceType"}, {kindType, "TransformsType"},
			{kindType, "EncryptedDataType"}, {kindType, "EncryptedKeyType"}, {kindType, "AgreementMethodType"},
			{kindType, "ReferenceType"}, {kindType, "EncryptionPropertiesType"}, {kindType, "EncryptionPropertyType"},
			{kindType, "DHKeyValueType"},
			{kindElement, "CipherData"}, {kindElement, "CipherReference"}, {kindElement, "EncryptedData"},
			{kindElement, "EncryptedKey"}, {kindElement, "AgreementMethod"}, {kindElement, "ReferenceList"},
			{kindElement, "EncryptionProperties"}, {kindElement, "EncryptionProperty"}, {kindElement, "DHKeyValue"},
		},
	},
	{
		name:       nameXSDStub,
		namespace:  nsXSD,
		data:       xsdStubXSD,
		join:       joinReference,
		components: []component{{kindElement, "schema"}},
	},
}

// wellKnownFor returns the embedded schema of namespace, or nil.
func wellKnownFor(namespace string) *wellKnown {
	i := slices.IndexFunc(wellKnownSchemas, func(w *wellKnown) bool { return w.namespace == namespace })
	if i < 0 {
		return nil
	}
	return wellKnownSchemas[i]
}

// embeddedSource returns the embedded schema that a Source stands for: one
// of wellKnownSchemas by name, with its own bytes. A document's file of the
// same name is not one.
func embeddedSource(s Source) *wellKnown {
	for _, w := range wellKnownSchemas {
		if s.Name == w.name && len(s.Data) == len(w.data) && len(w.data) > 0 && &s.Data[0] == &w.data[0] {
			return w
		}
	}
	return nil
}
