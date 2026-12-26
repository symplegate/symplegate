package main

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/validate"
)

type explainFlags struct {
	platforms  []string
	sources    []string
	piped      []string
	envs       []string
	context    string
	binding    string
	bindingSet bool
	format     string
	now        string
	nowSet     bool
	slices     bool
	slicesSet  bool
}

// explained is what gwr explain writes.
type explained interface {
	WriteText(io.Writer) error
	WriteJSON(io.Writer) error
}

func newExplainCommand() *cobra.Command {
	var fl explainFlags
	cmd := &cobra.Command{
		Use: `explain <group-path>:<api> [<method> <path>] --env <env>[,<env>]... --platform <path>... [--source [<group-path>=]<path>]... [-f <file> | -f -]... [--context repository|platform]
  gwr explain --binding <name> | --binding <group-path>:<name> [--env <env>[,<env>]...] --platform <path>... [--source [<group-path>=]<path>]... [-f <file> | -f -]... [--context repository|platform]`,
		Short: "Show the policies of an API and where they come from, or the APIs that a binding matches",
		Args:  cobra.ArbitraryArgs, // runExplain checks them in the order of the spec
		RunE: func(cmd *cobra.Command, args []string) error {
			fl.nowSet = cmd.Flags().Changed("now")
			fl.bindingSet = cmd.Flags().Changed("binding")
			fl.slicesSet = cmd.Flags().Changed("slices")
			return runExplain(cmd, fl, args)
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&fl.platforms, "platform", nil, "a file or directory with platform resources; repeatable, at least one")
	f.StringArrayVar(&fl.sources, "source", nil, "a file or directory with groups, overrides and contracts, as [<group-path>=]<path>; repeatable")
	f.StringArrayVarP(&fl.piped, "file", "f", nil, "a file with resources to use in place of those with the same identity, or - for standard input; repeatable")
	f.StringArrayVar(&fl.envs, "env", nil, "an environment to show; comma-separated, repeatable; required for an API, by default every one with --binding")
	f.StringVar(&fl.context, "context", "repository", "repository, or platform if the inputs hold only part of the groups")
	f.StringVar(&fl.binding, "binding", "", "list the APIs that this binding matches: <name> of the platform, or <group-path>:<name>")
	f.BoolVar(&fl.slices, "slices", false, "show every time slice from the reference date on instead of the changes")
	f.StringVar(&fl.format, "format", "text", "output format: text or json")
	f.StringVar(&fl.now, "now", "", "reference date as YYYY-MM-DD (default: today in UTC)")
	return cmd
}

// runExplain checks the command line in the order of spec 002, Command, then
// runs and writes what is asked for.
func runExplain(cmd *cobra.Command, fl explainFlags, args []string) error {
	req, err := parseRequest(args, fl.bindingSet)
	if err != nil {
		return err
	}
	if fl.format != "text" && fl.format != "json" {
		return fmt.Errorf("invalid value %q for --format: want text or json", fl.format)
	}
	if fl.bindingSet && fl.nowSet {
		return errors.New("--now is given with --binding: which APIs a binding matches does not depend on the date")
	}
	now, err := validationDate(fl.now, fl.nowSet, time.Now())
	if err != nil {
		return err
	}
	inputs, err := parseInputs(fl.platforms, fl.sources)
	if err != nil {
		return err
	}
	if !fl.bindingSet && fl.envs == nil {
		return errors.New("--env is required: name the environments to show")
	}
	envs, err := splitList("--env", fl.envs, false)
	if err != nil {
		return err
	}
	if err := checkPiped(fl.piped); err != nil {
		return err
	}
	if fl.context != "repository" && fl.context != "platform" {
		return fmt.Errorf("invalid value %q for --context: want repository or platform", fl.context)
	}
	var group, binding string
	ofGroup := false
	if fl.bindingSet {
		if group, binding, ofGroup, err = parseBinding(fl.binding); err != nil {
			return err
		}
		if fl.slicesSet {
			return errors.New("--slices is given with --binding: which APIs a binding matches does not depend on the date")
		}
	}
	opts := validate.Options{
		Inputs:   inputs,
		Piped:    fl.piped,
		Stdin:    cmd.InOrStdin(),
		Envs:     envs,
		Platform: fl.context == "platform",
		Now:      now,
	}
	var out explained
	var fs []finding.Finding
	if fl.bindingSet {
		b, err := validate.ExplainBinding(opts, group, ofGroup, binding)
		if err != nil {
			return err
		}
		out, fs = b, b.Findings
	} else {
		req.Slices = fl.slices
		a, err := validate.Explain(opts, req)
		if err != nil {
			return err
		}
		out, fs = a, a.Findings
	}
	write := out.WriteText
	if fl.format == "json" {
		write = out.WriteJSON
	}
	if err := write(cmd.OutOrStdout()); err != nil {
		return err
	}
	if fails(finding.Count(fs), false) {
		return errFindings
	}
	return nil
}

// methodPattern is that of an item of methods in the schema of a Group.
var methodPattern = regexp.MustCompile(`^(?:ACL|BIND|CHECKOUT|COPY|DELETE|GET|HEAD|LINK|LOCK|MERGE|MKACTIVITY|MKCALENDAR|MKCOL|MOVE|MSEARCH|NOTIFY|OPTIONS|PATCH|POST|PROPFIND|PROPPATCH|PURGE|PUT|REBIND|REPORT|SEARCH|SOURCE|SUBSCRIBE|TRACE|UNBIND|UNLINK|UNLOCK|UNSUBSCRIBE)$`)

// parseRequest reads the arguments: their number first, then the API, the
// method and the path.
func parseRequest(args []string, binding bool) (validate.Request, error) {
	var req validate.Request
	switch {
	case binding && len(args) > 0:
		return req, fmt.Errorf("unexpected argument %q: name either an API or --binding", args[0])
	case binding:
		return req, nil
	case len(args) == 0:
		return req, errors.New("nothing to explain: name an API as <group-path>:<api>, or --binding")
	case len(args) == 2:
		return req, fmt.Errorf("unexpected argument %q: a request needs both a method and a path", args[1])
	case len(args) > 3:
		return req, fmt.Errorf("unexpected argument %q: want <group-path>:<api> [<method> <path>]", args[3])
	}
	group, api, ok := strings.Cut(strings.TrimPrefix(args[0], "/"), ":")
	if !ok || group == "" || api == "" {
		return req, fmt.Errorf("invalid API %q: want <group-path>:<api>", args[0])
	}
	req.Group, req.API = group, api
	if len(args) == 1 {
		return req, nil
	}
	req.Method = args[1]
	if !methodPattern.MatchString(req.Method) {
		return req, fmt.Errorf("invalid method %q: want one that Envoy accepts, in upper case, such as POST", args[1])
	}
	path, err := requestPath(args[2])
	if err != nil {
		return req, err
	}
	req.Path = path
	return req, nil
}

// requestPath returns the path of a request without its query string. It
// must have the form in which the gateway compares paths.
func requestPath(v string) (string, error) {
	path, _, _ := strings.Cut(v, "?")
	if !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf(`invalid path %q: want one that starts with "/"`, v)
	}
	for _, bad := range []string{"%", "#", ";", `\`, "//"} {
		if strings.Contains(path, bad) {
			return "", fmt.Errorf("invalid path %q: want a normalized path, without %q", v, bad)
		}
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return "", fmt.Errorf("invalid path %q: want a normalized path, without the segment %q", v, segment)
		}
	}
	return path, nil
}

// parseBinding reads the value of --binding: <group-path>:<name> for a
// binding of a group, and without ":" the name of one of the platform.
func parseBinding(v string) (group, name string, ofGroup bool, err error) {
	group, name, ofGroup = strings.Cut(v, ":")
	if !ofGroup {
		group, name = "", v
	}
	group = strings.TrimPrefix(group, "/")
	if name == "" || ofGroup && group == "" {
		return "", "", false, fmt.Errorf("invalid value %q for --binding: want <name> or <group-path>:<name>", v)
	}
	return group, name, ofGroup, nil
}
