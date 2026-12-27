package render

import (
	"slices"
	"strings"

	xdscore "github.com/cncf/xds/go/xds/core/v3"
	matcher "github.com/cncf/xds/go/xds/type/matcher/v3"
	accesslog "github.com/envoyproxy/go-control-plane/envoy/config/accesslog/v3"
	custom "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/custom_response/v3"
	hcm "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	local "github.com/envoyproxy/go-control-plane/envoy/extensions/http/custom_response/local_response_policy/v3"
	envoymatcher "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/andreaseri/gatewright/internal/resolve"
)

// soapVersion is a version of SOAP and how its faults look.
type soapVersion struct {
	// condition is true for the requests that use the version.
	condition, contentType string
	// client and server are the fault codes, and clientStatus the status for
	// an error of the client.
	client, server string
	clientStatus   uint32
	// envelope has the fault code, the code twice and the detail in place of
	// FAULT, CODE and DETAIL.
	envelope string
}

// soapError is what gwr puts into a fault of every version.
const soapError = `<e:error xmlns:e="https://gatewright.org/error"><e:code>CODE</e:code><e:requestId>%REQ(x-request-id)%</e:requestId><e:detail>DETAIL</e:detail></e:error>`

// soapVersions are in the order in which Envoy tries them.
var soapVersions = []soapVersion{
	{
		condition:   "xds.route_metadata.filter_metadata['gatewright']['soap'] && request.headers['content-type'].contains('application/soap+xml')",
		contentType: "application/soap+xml; charset=utf-8",
		client:      "Sender", server: "Receiver", clientStatus: 400,
		envelope: `<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><s:Fault><s:Code><s:Value>s:FAULT</s:Value></s:Code><s:Reason><s:Text xml:lang="en">CODE</s:Text></s:Reason><s:Detail>` +
			soapError + `</s:Detail></s:Fault></s:Body></s:Envelope>`,
	},
	{
		condition:   "xds.route_metadata.filter_metadata['gatewright']['soap']",
		contentType: "text/xml; charset=utf-8",
		client:      "Client", server: "Server", clientStatus: 500,
		envelope: `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:FAULT</faultcode><faultstring>CODE</faultstring><detail>` +
			soapError + `</detail></s:Fault></s:Body></s:Envelope>`,
	},
}

// mapper returns the mapper of a row for errors of the client, or for all
// others.
func (v soapVersion) mapper(r errorRow, client bool, filter *accesslog.AccessLogFilter) *hcm.ResponseMapper {
	fault, status := v.server, uint32(500)
	if client {
		fault, status = v.client, v.clientStatus
	}
	// Envoy cannot escape XML, and these texts are not those of gwr.
	code, detail := r.code, "<![CDATA["+detailFormat+"]]>"
	if code == "" {
		code = "<![CDATA[%LOCAL_REPLY_BODY%]]>"
	}
	if code == upstreamError {
		detail = "%LOCAL_REPLY_BODY%"
	}
	format := text(strings.NewReplacer("FAULT", fault, "CODE", code, "DETAIL", detail).Replace(v.envelope))
	format.ContentType, format.OmitEmptyValues = v.contentType, true
	return &hcm.ResponseMapper{Filter: filter, StatusCode: wrapperspb.UInt32(status), BodyFormatOverride: format}
}

// soapFaults reports whether the errors of a route chain are faults. In the
// chain of an API that is gone, a policy may have an error, which nobody
// reports, and no adapter.
func soapFaults(c *resolve.Chain) bool {
	return slices.ContainsFunc(c.Instances, func(i *resolve.Instance) bool { return i.Adapter != nil && i.Adapter.Name == soapAdapter })
}

// buildSOAP returns a filter that replaces an error of the backend that is
// no SOAP by an answer of Envoy, which gets the form of a fault like every
// other one.
func buildSOAP(in input) message {
	extension := func(name string, m message) *xdscore.TypedExtensionConfig {
		return &xdscore.TypedExtensionConfig{Name: name, TypedConfig: in.pack(m)}
	}
	single := func(input *xdscore.TypedExtensionConfig, value *matcher.StringMatcher) *matcher.Matcher_MatcherList_Predicate {
		return &matcher.Matcher_MatcherList_Predicate{MatchType: &matcher.Matcher_MatcherList_Predicate_SinglePredicate_{
			SinglePredicate: &matcher.Matcher_MatcherList_Predicate_SinglePredicate{
				Input: input, Matcher: &matcher.Matcher_MatcherList_Predicate_SinglePredicate_ValueMatch{ValueMatch: value},
			},
		}}
	}
	var soap []*matcher.Matcher_MatcherList_Predicate
	for _, prefix := range []string{"text/xml", "application/soap+xml", "multipart/related"} {
		soap = append(soap, single(extension("content-type", &envoymatcher.HttpResponseHeaderMatchInput{HeaderName: "content-type"}),
			&matcher.StringMatcher{MatchPattern: &matcher.StringMatcher_Prefix{Prefix: prefix}, IgnoreCase: true}))
	}
	var matchers []*matcher.Matcher_MatcherList_FieldMatcher
	for _, class := range []string{"4xx", "5xx"} {
		status := single(extension("status", &envoymatcher.HttpResponseStatusCodeClassMatchInput{}),
			&matcher.StringMatcher{MatchPattern: &matcher.StringMatcher_Exact{Exact: class}})
		notSOAP := &matcher.Matcher_MatcherList_Predicate{MatchType: &matcher.Matcher_MatcherList_Predicate_NotMatcher{
			NotMatcher: &matcher.Matcher_MatcherList_Predicate{MatchType: &matcher.Matcher_MatcherList_Predicate_OrMatcher{
				OrMatcher: &matcher.Matcher_MatcherList_Predicate_PredicateList{Predicate: soap},
			}},
		}}
		matchers = append(matchers, &matcher.Matcher_MatcherList_FieldMatcher{
			Predicate: &matcher.Matcher_MatcherList_Predicate{MatchType: &matcher.Matcher_MatcherList_Predicate_AndMatcher{
				AndMatcher: &matcher.Matcher_MatcherList_Predicate_PredicateList{Predicate: []*matcher.Matcher_MatcherList_Predicate{status, notSOAP}},
			}},
			OnMatch: &matcher.Matcher_OnMatch{OnMatch: &matcher.Matcher_OnMatch_Action{Action: extension("fault", &local.LocalResponsePolicy{
				BodyFormat:                text("backend answered %RESPONSE_CODE%"),
				ResponseCodeDetailsAction: &local.LocalResponsePolicy_ResponseCodeDetails{ResponseCodeDetails: upstreamError + "_" + class},
			})}},
		})
	}
	return &custom.CustomResponse{CustomResponseMatcher: &matcher.Matcher{MatcherType: &matcher.Matcher_MatcherList_{
		MatcherList: &matcher.Matcher_MatcherList{Matchers: matchers},
	}}}
}
