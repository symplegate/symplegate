// Command gwr checks Gatewright configuration repositories.
package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// Exit codes of gwr, as defined in specs/001-resource-model/spec.md.
const (
	exitOK    = 0
	exitUsage = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run executes gwr with args and returns the exit code. Every error is
// printed as one line on stderr.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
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
	if err := root.Execute(); err != nil {
		fmt.Fprintf(stderr, "gwr: %v\n", err)
		return exitUsage
	}
	return exitOK
}
