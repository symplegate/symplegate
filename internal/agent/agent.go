// Package agent is gwr-agent (spec 004): it runs next to Envoy, hands it the
// bootstrap and answers for it, because nothing outside the pod reaches Envoy's
// admin interface.
package agent

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/andreaseri/gatewright/internal/agent/apply"
	"github.com/andreaseri/gatewright/internal/agent/config"
	"github.com/andreaseri/gatewright/internal/agent/envoy"
	"github.com/andreaseri/gatewright/internal/agent/files"
	"github.com/andreaseri/gatewright/internal/agent/status"
	"github.com/andreaseri/gatewright/internal/bundle"
)

// Options are what an agent learns from its pod.
type Options struct {
	// Config and Bootstrap are the contents of the two variables.
	Config, Bootstrap string
	// Version is the release of the agent, "" for a build that is none.
	Version string
	// Root stands in front of every fixed path, "" in a pod.
	Root string
	// Log gets the lines of the log.
	Log io.Writer
}

// Agent is a running agent.
type Agent struct {
	config *config.Config
	report *status.Reporter
	envoy  *envoy.Client

	// ready says that Envoy can start, confirmed that it has once taken over
	// everything that the agent wrote, and changing that the agent writes files
	// or waits for Envoy to take them over.
	ready, confirmed, changing atomic.Bool
	readiness                  readiness
	drain                      drain
	// syncs tells the loop of a POST /sync.
	syncs chan struct{}
	sync  syncLimit
}

// Run runs an agent until ctx ends. An error is already in the log.
func Run(ctx context.Context, o Options) error {
	c, err := config.Read(o.Config)
	envoyVersion := ""
	if err == nil {
		envoyVersion = c.Envoy.Version
	}
	version := o.Version
	if version == "" {
		version = "dev"
	}
	report := status.NewReporter(o.Log, time.Now, status.NewMetrics(version, strconv.Itoa(bundle.FormatVersion), envoyVersion))
	fail := func(code status.Code, what string, err error) error {
		p := &status.Problem{Code: code, Text: fmt.Sprintf("%s: %v", what, err)}
		report.Report(p)
		return p
	}
	if err != nil {
		return fail(status.Config, "GWR_AGENT_CONFIG", err)
	}
	if err := config.CheckBootstrap(o.Bootstrap); err != nil {
		return fail(status.Bootstrap, "GWR_ENVOY_BOOTSTRAP", err)
	}
	for _, text := range c.Unused() {
		report.Report(&status.Problem{Code: status.Config, Warning: true, Text: text})
	}
	a := &Agent{config: c, report: report, envoy: envoy.New(o.Root + envoy.Socket), syncs: make(chan struct{}, 1)}
	report.SetStatus(a.first(version))
	l, err := a.newLoop(o.Version, o.Root)
	if err != nil {
		return fail(status.Config, "secretStore", err)
	}

	generated := files.Volume{Dir: o.Root + apply.Generated, Mode: files.Mode, DirMode: files.DirMode}
	if err := generated.Write("bootstrap.yaml", files.Bytes([]byte(o.Bootstrap))); err != nil {
		return fail(status.Bootstrap, "the bootstrap cannot be written", err)
	}

	web, at, err := a.serve(c.Listen, a.endpoints())
	if err != nil {
		return fail(status.Config, "listen", err)
	}
	defer web.Close()
	drains, _, err := a.serve(c.DrainListen, a.drainEndpoints())
	if err != nil {
		return fail(status.Config, "drainListen", err)
	}
	defer drains.Close()

	report.Info("the agent runs", "version", version, "gateway", c.Gateway, "environment", c.Environment, "listen", at)
	l.run(ctx, o.Root)
	report.Info("the agent stops")
	return nil
}

// serve answers requests to an address until the server is closed. It returns
// the address with its port, also if that is any free one.
func (a *Agent) serve(address string, h http.Handler) (*http.Server, string, error) {
	l, err := net.Listen("tcp", address)
	if err != nil {
		return nil, "", err
	}
	s := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.Serve(l) }()
	return s, l.Addr().String(), nil
}
