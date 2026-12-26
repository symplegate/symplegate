package explain

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/report"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// The text output (spec 002, Text output). Every value goes through a cell
// of a row or through text, so that no name can break a line.

// WriteText writes one section per environment, or per slice of each, and
// the findings.
func (a *API) WriteText(w io.Writer) error {
	var sections [][]string
	for _, e := range a.Environments {
		var before []string
		for _, s := range a.shown(e) {
			head := text(fmt.Sprintf("%s in %s from %s", a.Name, e.Name, day(s.From)))
			lines := a.section(e, s)
			if slices.Equal(lines, before) {
				sections = append(sections, []string{head, "unchanged"})
				continue
			}
			before = lines
			sections = append(sections, slices.Insert(slices.Clone(lines), 0, head))
		}
	}
	return write(w, sections, a.Findings)
}

// shown are the slices of an environment that have a section or a model.
func (a *API) shown(e *Environment) []*Slice {
	if a.Every {
		return e.Slices
	}
	return e.Slices[:1]
}

// write writes the sections and the findings, with an empty line between
// them and without spaces at the end of a line.
func write(w io.Writer, sections [][]string, fs []finding.Finding) error {
	if len(fs) > 0 {
		lines := []string{"findings"}
		for _, f := range fs {
			lines = append(lines, report.Line(f))
		}
		sections = append(sections, lines)
	}
	var b strings.Builder
	for n, lines := range sections {
		if n > 0 {
			b.WriteByte('\n')
		}
		for _, l := range lines {
			b.WriteString(strings.TrimRight(l, " ") + "\n")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// text is a name or another value of a resource on its line, with control
// characters as escapes.
func text(s string) string { return report.OneLine(s) }

// prose is a description or a reason on one line: every run of white space
// is one space, and any other control character U+FFFD.
func prose(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return utf8.RuneError
		}
		return r
	}, strings.Join(strings.Fields(s), " "))
}

// columns aligns the cells of rows: two spaces between columns, each as wide
// as its longest cell, without a column that is empty in every row.
func columns(rows [][]string) []string {
	var widths []int
	for _, row := range rows {
		for n, cell := range row {
			if n == len(widths) {
				widths = append(widths, 0)
			}
			widths[n] = max(widths[n], utf8.RuneCountInString(cell))
		}
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		var b strings.Builder
		for n, cell := range row {
			if widths[n] == 0 {
				continue
			}
			b.WriteString(cell)
			b.WriteString(strings.Repeat(" ", widths[n]-utf8.RuneCountInString(cell)+2))
		}
		out = append(out, b.String())
	}
	return out
}

// part writes a part of a section: its name and its lines, or none.
func part(name string, lines []string) []string {
	if len(lines) == 0 {
		lines = []string{"none"}
	}
	out := []string{name}
	for _, l := range lines {
		out = append(out, "  "+l)
	}
	return out
}

// section returns the lines of a section behind the first one.
func (a *API) section(e *Environment, s *Slice) []string {
	switch e.State {
	case Missing:
		return []string{"the API does not exist in this environment"}
	case Unresolved:
		return []string{"not resolved, see findings"}
	}
	var out []string
	if !a.One {
		out = append(out, part("labels", labels(e, s.API))...)
		out = append(out, part("bindings", bindings(s.API.Bindings))...)
		out = append(out, part("exemptions", exemptions(s))...)
	}
	if s.API.Gone {
		since, _ := resolve.Sunset(s.API.API)
		return append(out, "every request gets 410 since "+day(since))
	}
	for _, c := range s.Chains {
		out = append(out, a.chain(c)...)
	}
	if !a.One {
		var rows [][]string
		for _, c := range s.API.Contracts {
			plan, _ := c.Plan.Node.Text()
			rows = append(rows, []string{text(c.Client.V), text(plan), status(c), until(c.Expires.V)})
		}
		out = append(out, part("contracts", columns(rows))...)
	}
	if !a.Every {
		out = append(out, part("changes", a.changes(e.Slices))...)
	}
	return out
}

func until(date string) string {
	if date == "" {
		return ""
	}
	return "until " + text(date)
}

func labels(e *Environment, api *resolve.API) []string {
	all := resolve.Labels(api.Group.Path, api.API)
	var rows [][]string
	for _, key := range slices.Sorted(maps.Keys(all)) {
		rows = append(rows, []string{text(key), text(all[key]), prose(e.Descriptions[key])})
	}
	return columns(rows)
}

func bindings(all []*resolve.Binding) []string {
	var rows [][]string
	for _, b := range all {
		rows = append(rows, []string{text(bindingName(b)), prose(b.Reason.V)})
	}
	return columns(rows)
}

func bindingName(b *resolve.Binding) string {
	if b.Group != nil {
		return "group binding " + b.FullName()
	}
	return "platform binding " + b.FullName()
}

// exemptions lists the exemptions that apply to a shown route chain: those
// that remove an entry of a binding, and those that lift a prohibition of
// one of its instances. None does once the API is gone.
func exemptions(s *Slice) []string {
	var all []*resolve.Exemption
	if !s.API.Gone {
		for _, c := range s.Chains {
			for _, x := range c.Applied {
				if !x.Allows() {
					all = append(all, x)
				}
			}
			for _, by := range c.Allowed {
				all = append(all, by...)
			}
		}
	}
	slices.SortFunc(all, resolve.CompareExemptions)
	var rows [][]string
	for _, x := range slices.Compact(all) {
		rows = append(rows, []string{text(x.FullName()), until(x.Expires.V), prose(x.Reason.V)})
	}
	return columns(rows)
}

// named writes an exemption behind what it did, with its last day.
func named(x *resolve.Exemption, what string) string {
	return "exemption " + x.FullName() + what + ends(x)
}

func ends(x *resolve.Exemption) string {
	if x.Expires.V == "" {
		return ""
	}
	return " (until " + x.Expires.V + ")"
}

// chain writes a route chain: its instances in the order they run in each
// direction, and what the route or an exemption leaves out.
func (a *API) chain(c *resolve.Chain) []string {
	var rows [][]string
	add := func(instances []*resolve.Instance, direction string) {
		for _, i := range instances {
			name := i.ID
			if plainID(i) {
				name = version(i)
			}
			rows = append(rows, []string{i.Phases[direction], text(name), text("← " + a.origin(c, i, direction))})
		}
	}
	add(c.Request, model.Request)
	add(c.Response, model.Response)
	lines := columns(rows)
	out := []string{text("route " + c.Name())}
	out = append(out, part("request", lines[:len(c.Request)])...)
	out = append(out, part("response", lines[len(c.Request):])...)
	for _, id := range c.Dropped {
		out = append(out, text("dropped "+id+" ← route"))
	}
	for _, x := range c.Skipped {
		out = append(out, text("skipped "+x.ID+" ← "+named(x.By, "")))
	}
	return out
}

// plainID reports whether the id of an instance is the name of its
// definition.
func plainID(i *resolve.Instance) bool { return i.ID == i.Definition.ID.Name }

// origin says where an instance comes from, in one direction.
func (a *API) origin(c *resolve.Chain, i *resolve.Instance, direction string) string {
	var changed []change
	var fields []field
	if i.Config != nil {
		cfg := a.config(i)
		changed, fields = cfg.changes(), cfg.fields()
	}
	var from []string
	for _, e := range i.Entries {
		// The first entry of a property stands behind its name instead.
		if !slices.ContainsFunc(changed, func(x change) bool { return x.first == e }) {
			from = append(from, entry(i, e))
		}
	}
	parts := []string{strings.Join(from, ", ")}
	for _, x := range changed {
		how := "narrowed"
		if x.replaced {
			how = "changed"
		}
		parts = append(parts, fmt.Sprintf("%s %s from %s", x.path(), how, entry(i, x.first)))
	}
	for _, f := range fields {
		parts = append(parts, fmt.Sprintf("%s from %s (%s:%d)", f.path(), f.Field(), f.Node.File, f.Node.Line))
	}
	for _, b := range i.PlacedBy[direction] {
		parts = append(parts, "placed by "+bindingName(b))
	}
	for _, x := range c.Allowed[i] {
		parts = append(parts, "allowed by "+named(x, ""))
	}
	out := strings.Join(parts, "; ")
	if !plainID(i) {
		out += " (" + version(i) + ")"
	}
	return out
}

// entry names an entry by what holds it.
func entry(i *resolve.Instance, e *resolve.Entry) string {
	switch {
	case e.Binding != nil:
		return bindingName(e.Binding)
	case e.Exemption != nil:
		return named(e.Exemption, ", replaces "+i.Replaces().ID)
	}
	return string(e.Level)
}

// WriteText writes the APIs that a binding matches per environment, and the
// findings.
func (b *Binding) WriteText(w io.Writer) error {
	head := "platform binding " + b.Name
	if b.Group {
		head = "group binding " + b.Name
	}
	head = text(head)
	if reason := prose(b.Reason); reason != "" {
		head += ": " + reason
	}
	lines := []string{head}
	for _, m := range b.Environments {
		if !m.Known {
			lines = append(lines, text(m.Environment)+": not resolved, see findings")
			continue
		}
		noun := "APIs"
		if len(m.APIs) == 1 {
			noun = "API"
		}
		lines = append(lines, fmt.Sprintf("%s: %d %s", text(m.Environment), len(m.APIs), noun))
		for _, a := range m.APIs {
			lines = append(lines, "  "+text(a))
		}
	}
	return write(w, [][]string{lines}, b.Findings)
}
