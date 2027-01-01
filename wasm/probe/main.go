// Command probe is a Wasm policy that does what the header x-mode of a message
// says, for the tests with a running Envoy.
package main

import (
	"errors"
	"os"
	"strings"

	"github.com/symplegate/symplegate/sdk/policylog"
	"github.com/symplegate/symplegate/sdk/wasmpolicy"
)

func main() {}

func init() { wasmpolicy.Register(configure) }

func configure(d *policylog.Document) (wasmpolicy.Policy, error) {
	if strings.Contains(string(d.Config), "refuse") {
		return wasmpolicy.Policy{}, errors.New("refused by the test")
	}
	if strings.Contains(string(d.Config), "crash") {
		panic("a value of the configuration")
	}
	return wasmpolicy.Policy{Request: probe, Response: probe, Identifies: true}, nil
}

func probe(m *wasmpolicy.Message) policylog.Verdict {
	m.Step("probe called", map[string]any{"headers": 1})
	mode := m.Header("x-mode")
	switch mode {
	case "reject":
		return policylog.Reject(403, "no_contract", "no contract of the client for this API", map[string]string{"rule": "contract"})
	case "report":
		return policylog.Report("", "body /amount: enum", nil)
	case "unchecked":
		return policylog.Verdict{Result: policylog.Unchecked, Message: "body above the limit"}
	case "fail":
		return policylog.Fail("the document is missing")
	case "badcode":
		return policylog.Reject(403, "No Contract "+m.Header("x-marker"), "", nil)
	case "panic":
		panic("cannot read " + m.Header("x-marker"))
	case "index":
		return policylog.Pass(string(mode[len(mode)+len(m.Header("x-marker"))]), nil)
	case "nil":
		var v *policylog.Verdict
		return *v
	case "identify":
		m.Identify("orders-app", "gold")
	case "exit":
		os.Exit(3)
	case "goroutine":
		done := make(chan bool)
		go func() { panic("in goroutine " + m.Header("x-marker")) }()
		<-done
	case "deadlock":
		<-make(chan bool)
	case "stack":
		var f func(int) int
		f = func(n int) int { return f(n+1) + 1 }
		return policylog.Pass(string(rune(f(0))), nil)
	case "memory":
		var keep [][]byte
		for {
			keep = append(keep, make([]byte, 64<<20))
			keep[len(keep)-1][5] = 1
		}
	}
	return policylog.Pass("", nil)
}
