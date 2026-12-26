package main

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/andreaseri/gatewright/internal/report"
	"github.com/andreaseri/gatewright/internal/validate"
)

type gatewayListFlags struct {
	platforms []string
	sources   []string
	envs      []string
	format    string
}

func newGatewayCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gateway",
		Short: "Work with the gateways of a configuration",
		// Runnable with no arguments, so that cobra rejects unknown subcommands.
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return c.Help()
		},
	}
	cmd.AddCommand(newGatewayListCommand())
	return cmd
}

func newGatewayListCommand() *cobra.Command {
	var fl gatewayListFlags
	cmd := &cobra.Command{
		Use:   "list --platform <path>... [--source [<group-path>=]<path>]... [--env <env>[,<env>]...]...",
		Short: "List the bundles of every gateway per environment",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("unexpected argument %q: name the inputs with --platform and --source", args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runGatewayList(cmd, fl)
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&fl.platforms, "platform", nil, "a file or directory with platform resources; repeatable, at least one")
	f.StringArrayVar(&fl.sources, "source", nil, "a file or directory with groups, overrides and contracts, as [<group-path>=]<path>; repeatable, needed for the hosts")
	f.StringArrayVar(&fl.envs, "env", nil, "list only this environment; comma-separated, repeatable")
	f.StringVar(&fl.format, "format", "text", "output format: text, or json with the hosts")
	return cmd
}

func runGatewayList(cmd *cobra.Command, fl gatewayListFlags) error {
	if fl.format != "text" && fl.format != "json" {
		return fmt.Errorf("invalid value %q for --format: want text or json", fl.format)
	}
	inputs, err := parseInputs(fl.platforms, fl.sources)
	if err != nil {
		return err
	}
	envs, err := splitList("--env", fl.envs, false)
	if err != nil {
		return err
	}
	now, err := validationDate("", false, time.Now()) // the list depends on no date
	if err != nil {
		return err
	}
	list, findings, err := validate.GatewayList(validate.Options{Inputs: inputs, Envs: envs, Now: now}, fl.format == "json")
	if err != nil {
		return err
	}
	if len(findings) > 0 {
		for _, f := range findings {
			if _, err := fmt.Fprintln(cmd.ErrOrStderr(), report.Line(f)); err != nil {
				return err
			}
		}
		return errFindings
	}
	if fl.format == "json" {
		return list.WriteJSON(cmd.OutOrStdout())
	}
	return list.WriteText(cmd.OutOrStdout())
}
