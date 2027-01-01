// Command open passes every request. It ends the program for the header x-exit, and
// for the configuration "exit" while it reads its document.
package main

import (
	"os"

	"github.com/symplegate/symplegate/sdk/policylog"
	"github.com/symplegate/symplegate/sdk/wasmpolicy"
)

func main() {}

func init() {
	wasmpolicy.Register(func(d *policylog.Document) (wasmpolicy.Policy, error) {
		if string(d.Config) == `"exit"` {
			os.Exit(1)
		}
		return wasmpolicy.Policy{Request: func(m *wasmpolicy.Message) policylog.Verdict {
			if m.Header("x-exit") != "" {
				os.Exit(0)
			}
			return policylog.Pass("", nil)
		}}, nil
	})
}
