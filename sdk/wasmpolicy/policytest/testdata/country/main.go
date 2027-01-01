// Command country passes the callers of one country and names them as a client. It
// answers the others. Each request gets a header with its path. The policy uses its
// memory again at once, so what it left at the host before is overwritten.
package main

import (
	"bytes"
	"runtime"

	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm"

	"github.com/andreaseri/gatewright/sdk/policylog"
	"github.com/andreaseri/gatewright/sdk/wasmpolicy"
)

func main() {}

func init() {
	println("a VM of country starts")
	proxywasm.LogInfo("Envoy takes a line from here too")
	wasmpolicy.Register(func(*policylog.Document) (wasmpolicy.Policy, error) {
		return wasmpolicy.Policy{Request: decide, Identifies: true}, nil
	})
}

func decide(m *wasmpolicy.Message) policylog.Verdict {
	path := m.Header(":path")
	m.Step("the caller is known", nil)
	overwrite()
	if proxywasm.AddHttpRequestHeader("x-seen", "path "+path) != nil || proxywasm.SetProperty([]string{"seen", "last"}, []byte("path "+path)) != nil {
		return policylog.Fail("Envoy takes no header or no property")
	}
	if m.Header("x-country") != "DE" {
		return policylog.Reject(403, "country_is_not_on_the_list_of_the_policy", "the country is not on the list", nil)
	}
	m.Identify("caller", "gold")
	m.RemoveHeader("x-country")
	return policylog.Pass("", nil)
}

var kept [][]byte

// overwrite fills the memory that the policy no longer uses.
func overwrite() {
	kept = nil
	runtime.GC()
	for i := range 4096 {
		kept = append(kept, bytes.Repeat([]byte{'#'}, 8+i%1024))
	}
}
