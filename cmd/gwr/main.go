// Command gwr checks Gatewright configurations and renders them for Envoy.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/andreaseri/gatewright/internal/report"
)

// Exit codes of gwr, as defined in specs/001-resource-model/spec.md.
const (
	exitOK       = 0
	exitFindings = 1
	exitUsage    = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run executes gwr with args and returns the exit code. A run whose findings
// fail it exits with 1; every other error is printed as one line on stderr
// and exits with 2. A panic is an internal error; its value is not printed,
// because it may hold library text or values.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	defer func() {
		if recover() != nil {
			fmt.Fprintln(stderr, "gwr: internal error")
			code = exitUsage
		}
	}()
	if args == nil {
		args = []string{} // cobra reads os.Args when args is nil
	}
	// cobra adds hidden shell-completion commands on demand; gwr offers none.
	if len(args) > 0 && strings.HasPrefix(args[0], "__complete") {
		fmt.Fprintf(stderr, "gwr: unknown command %q for \"gwr\"\n", args[0])
		return exitUsage
	}
	root := newRootCommand()
	root.SetArgs(args)
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	err := root.Execute()
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, errFindings):
		return exitFindings
	}
	fmt.Fprintf(stderr, "gwr: %s\n", login.ReplaceAllString(report.OneLine(err.Error()), "***@"))
	return exitUsage
}

// login matches the login in an address and what stands before it. Any message
// can quote one: an option without its value takes the next argument, such as
// --to=https://<user>:<password>@<host>/<path> (spec 005, Registry access).
var login = regexp.MustCompile(`[^\s"]*:\S*(@|%40)`)
