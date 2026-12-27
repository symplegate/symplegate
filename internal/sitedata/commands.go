package sitedata

import (
	"cmp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// command is the data of a command page, written to site/data/cli.
type command struct {
	// Command is the path of the command, such as gwr gateway list.
	Command string `yaml:"command"`
	// Use holds the use lines as the usage of the command prints them.
	Use     []string `yaml:"use"`
	Short   string   `yaml:"short"`
	Options []option `yaml:"options"`
}

// OnceAnnotation marks a flag of a list type that may be given only once,
// such as --changed-files of gwr validate: gwr takes a list only to refuse a
// second value. gwr does not link this package and repeats the name.
const OnceAnnotation = "gatewright.org/once"

// option is a flag of a command. Type is the type of one value; Repeatable
// says that the flag can be given more than once. Default is empty for the
// zero values "", false and [].
type option struct {
	Name       string `yaml:"name"`
	Shorthand  string `yaml:"shorthand,omitempty"`
	Type       string `yaml:"type"`
	Repeatable bool   `yaml:"repeatable"`
	Default    string `yaml:"default,omitempty"`
	Usage      string `yaml:"usage"`
}

// Commands returns the data files of the commands below root that run, by
// file name: the path of the command with hyphens, such as
// gwr-gateway-list.yaml. help and the commands that only hold subcommands
// get none. It adds the help flag to every command, as cobra does before it
// runs one, so that the use lines end as gwr prints them.
func Commands(root *cobra.Command) (map[string][]byte, error) {
	out := map[string][]byte{}
	var walk func(c *cobra.Command) error
	walk = func(c *cobra.Command) error {
		for _, sub := range c.Commands() {
			if err := walk(sub); err != nil {
				return err
			}
		}
		if !c.IsAvailableCommand() || !c.Runnable() || c.HasSubCommands() || c.Name() == "help" {
			return nil
		}
		data, err := dump(describeCommand(c))
		if err != nil {
			return err
		}
		out[strings.ReplaceAll(c.CommandPath(), " ", "-")+".yaml"] = data
		return nil
	}
	return out, walk(root)
}

func describeCommand(c *cobra.Command) command {
	c.InitDefaultHelpFlag()
	out := command{Command: c.CommandPath(), Short: c.Short, Options: []option{}}
	for line := range strings.SplitSeq(c.UseLine(), "\n") {
		out.Use = append(out.Use, strings.TrimSpace(line))
	}
	c.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Name == "help" || f.Hidden || f.Deprecated != "" {
			return
		}
		o := option{Name: f.Name, Type: f.Value.Type(), Usage: f.Usage}
		if f.ShorthandDeprecated == "" {
			o.Shorthand = f.Shorthand
		}
		list := false
		for _, suffix := range []string{"Array", "Slice"} {
			if base, ok := strings.CutSuffix(o.Type, suffix); ok {
				o.Type, list = base, true
			}
		}
		_, once := f.Annotations[OnceAnnotation]
		o.Repeatable = list && !once
		zero := f.DefValue == "" || o.Type == "bool" && f.DefValue == "false" || list && f.DefValue == "[]"
		if !zero {
			o.Default = f.DefValue
		}
		out.Options = append(out.Options, o)
	})
	slices.SortFunc(out.Options, func(a, b option) int { return cmp.Compare(a.Name, b.Name) })
	return out
}
