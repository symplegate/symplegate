// Command gwr-agent runs next to Envoy and gives it its configuration (spec
// 004).
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	// The public root certificates, for the image, which holds no others (spec
	// 015, Images). A file of the system or in SSL_CERT_FILE comes first.
	_ "golang.org/x/crypto/x509roots/fallback"

	"github.com/andreaseri/gatewright/internal/agent"
	"github.com/andreaseri/gatewright/internal/agent/config"
	"github.com/andreaseri/gatewright/internal/probe"
	"github.com/andreaseri/gatewright/internal/version"
)

func main() {
	debug.SetMemoryLimit(agent.MemoryLimit(os.Getenv("GOMEMLIMIT")))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

// run runs the agent until ctx ends and returns the exit code: 0 after a signal,
// 1 for what the log tells, 2 for a wrong flag or a version that it cannot print.
// With --probe it asks an agent that runs already: 0 if that one is ready, or 1.
func run(ctx context.Context, args []string, env func(string) string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("gwr-agent", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", "", "directory in front of every fixed path, for local runs and tests")
	show := flags.Bool("version", false, "print the version and exit")
	ask := flags.Bool("probe", false, "exit with 0 if the agent that runs with this configuration is ready, otherwise with 1")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(stderr, "gwr-agent takes no argument, got %q\n", flags.Arg(0))
		return 2
	}
	if *show {
		if _, err := fmt.Fprintln(stdout, version.Line("gwr-agent")); err != nil {
			fmt.Fprintln(stderr, "gwr-agent:", err)
			return 2
		}
		return 0
	}
	if *ask {
		if err := ready(env("GWR_AGENT_CONFIG")); err != nil {
			fmt.Fprintln(stderr, "gwr-agent:", err)
			return 1
		}
		return 0
	}
	release, _ := version.Release()
	err := agent.Run(ctx, agent.Options{
		Config: env("GWR_AGENT_CONFIG"), Bootstrap: env("GWR_ENVOY_BOOTSTRAP"),
		Version: release, Root: *root, Log: stdout,
	})
	if err != nil {
		return 1
	}
	return 0
}

// ready asks the agent that runs with a configuration for /ready.
func ready(text string) error {
	c, err := config.Read(text)
	if err != nil {
		return fmt.Errorf("GWR_AGENT_CONFIG: %w", err)
	}
	return probe.Ready(c.Listen)
}
