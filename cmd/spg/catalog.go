package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/symplegate/symplegate/catalog"
	"github.com/symplegate/symplegate/internal/catalogimport"
	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/imageref"
	"github.com/symplegate/symplegate/internal/report"
	"github.com/symplegate/symplegate/internal/version"
)

// definitions is the catalog. A test replaces it, because the real one holds
// one version of each policy.
var definitions fs.FS = catalog.Definitions

type catalogImportFlags struct {
	platforms, sources []string
	to, mirror         string
	policies           []string
	format             string
	given              map[string]bool // options on the command line, also with an empty value
}

func newCatalogCommand() *cobra.Command {
	cmd := newParentCommand("catalog", "Work with the standard policies that spg carries")
	cmd.AddCommand(newCatalogImportCommand())
	return cmd
}

func newCatalogImportCommand() *cobra.Command {
	var fl catalogImportFlags
	cmd := &cobra.Command{
		Use:   "import --platform <path>... --to <dir> [--policy <name>[,<name>]...]... [--mirror <prefix>] [--format text|json]",
		Short: "Copy the definitions of the standard policies into a configuration",
		Args:  noInputArguments,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fl.given = map[string]bool{}
			cmd.Flags().Visit(func(f *pflag.Flag) { fl.given[f.Name] = true })
			return runCatalogImport(cmd, fl)
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&fl.platforms, "platform", nil, "a file or directory with platform resources; repeatable, at least one")
	f.StringArrayVar(&fl.sources, "source", nil, "accepted as by the other commands, so that a pipeline can pass the same inputs, but not read; --to must not belong to it")
	f.StringVar(&fl.to, "to", "", "the directory for the definitions, in a directory that --platform names; created if missing")
	f.StringArrayVar(&fl.policies, "policy", nil, "import only this policy; comma-separated, repeatable (default: all)")
	f.StringVar(&fl.mirror, "mirror", "", "a registry with an optional path, which takes the place of "+catalog.ImagePrefix+" at the start of every image")
	f.StringVar(&fl.format, "format", "text", "output format: text or json")
	return cmd
}

// options checks the command line in the order of spec 014, Exit codes.
func (fl catalogImportFlags) options() (catalogimport.Options, error) {
	o := catalogimport.Options{To: fl.to, Prefix: catalog.ImagePrefix, Mirror: strings.TrimSuffix(fl.mirror, "/")}
	if fl.format != "text" && fl.format != "json" {
		return o, fmt.Errorf("invalid value %q for --format: want text or json", fl.format)
	}
	var err error
	if o.Inputs, err = parseInputs(fl.platforms, fl.sources); err != nil {
		return o, err
	}
	if fl.to == "" && fl.given["to"] {
		return o, errors.New(`invalid value "" for --to: want a directory`)
	}
	if fl.to == "" {
		return o, errors.New("--to is required: name the directory for the definitions")
	}
	if o.Catalog, err = catalogimport.Read(definitions); err != nil {
		return o, err
	}
	if o.Policies, err = splitList("--policy", fl.policies, false); err != nil {
		return o, err
	}
	names := o.Catalog.Names()
	for _, p := range o.Policies {
		if !slices.Contains(names, p) {
			return o, fmt.Errorf("unknown value %q for --policy: want one of %s", p, strings.Join(names, ", "))
		}
	}
	if fl.given["mirror"] && !imageref.Valid(o.Mirror+"/x") {
		return o, fmt.Errorf("invalid value %q for --mirror: want a host with an optional port and path, without tag and digest", fl.mirror)
	}
	return o, nil
}

func runCatalogImport(cmd *cobra.Command, fl catalogImportFlags) error {
	o, err := fl.options()
	if err != nil {
		return err
	}
	r, err := catalogimport.Run(o)
	if err != nil {
		return err
	}
	signal.Ignore(syscall.SIGPIPE) // see runRender
	if fl.format == "json" {
		release, _ := version.Release()
		err = writeImportJSON(cmd.OutOrStdout(), r, release)
	} else {
		err = writeImportText(cmd.OutOrStdout(), r)
	}
	if err != nil {
		r.Undo()
		return err
	}
	if fails(finding.Count(r.Findings), false) {
		return errFindings
	}
	return nil
}

// writeImportText writes the text output of spec 014, Command.
func writeImportText(w io.Writer, r *catalogimport.Result) error {
	var lines []string
	for _, a := range r.Added {
		lines = append(lines, report.OneLine("added "+a.File))
	}
	slices.Sort(lines)
	for _, f := range r.Findings {
		lines = append(lines, report.Line(f))
	}
	c := finding.Count(r.Findings)
	lines = append(lines, fmt.Sprintf("%s added, %s, %s (catalog of %s)",
		report.Count(len(r.Added), "definition"), report.Count(c.Errors, "error"), report.Count(c.Warnings, "warning"), version.Phrase()))
	_, err := io.WriteString(w, strings.Join(lines, "\n")+"\n")
	return err
}

type importedDefinition struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	File    string `json:"file"`
}

type importSummary struct {
	Added    int `json:"added"`
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
}

type importReport struct {
	Catalog  string               `json:"catalog"`
	Added    []importedDefinition `json:"added"`
	Findings []report.JSONFinding `json:"findings"`
	Summary  importSummary        `json:"summary"`
}

// writeImportJSON writes the JSON output of spec 014, Command. release is the
// version of spg, "" for a build that is no release.
func writeImportJSON(w io.Writer, r *catalogimport.Result, release string) error {
	c := finding.Count(r.Findings)
	out := importReport{
		Catalog:  release,
		Added:    []importedDefinition{},
		Findings: report.JSONFindings(r.Findings),
		Summary:  importSummary{Added: len(r.Added), Errors: c.Errors, Warnings: c.Warnings},
	}
	for _, a := range r.Added {
		out.Added = append(out.Added, importedDefinition(a))
	}
	return report.EncodeJSON(w, out)
}
