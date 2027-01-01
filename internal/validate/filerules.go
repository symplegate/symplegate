package validate

import (
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
	"github.com/andreaseri/gatewright/internal/trust"
)

// The codes of the rules on files (spec 001, Files; Trust).
var (
	codeFileLocation       = finding.Define("FILE_LOCATION", finding.Error, "A path leads outside the input of its resource, goes through a symbolic link, or has a form that gwr refuses, such as an absolute path.")
	codePolicyFileNotFound = finding.Define("POLICY_FILE_NOT_FOUND", finding.Error, "A resource names a data file that does not exist.")
	codeFileUnused         = finding.Define("FILE_UNUSED", finding.Warning, "A YAML file below an input is no resource, and no resource refers to it, directly or through a document.")
	codeTrustRootMissing   = finding.Define("TRUST_ROOT_MISSING", finding.Error, "`keyless.trustedRoot` names no file, or the file is no Sigstore trusted root.")
)

// rootProblems are the messages of TRUST_ROOT_MISSING for a file that is
// not a trusted root. They are gwr's own and quote nothing of the file.
var rootProblems = map[trust.RootProblem]string{
	trust.RootBOM:          "it starts with a byte-order mark",
	trust.RootJSON:         "it is not valid JSON",
	trust.RootDuplicateKey: "it holds an object with a duplicate key",
	trust.RootTrailing:     "it holds more than one JSON value",
	trust.RootNotObject:    "it is not a JSON object",
	trust.RootMediaType:    "its mediaType must be a string that starts with application/vnd.dev.sigstore.trustedroot",
	trust.RootAuthorities:  "its certificateAuthorities must be a non-empty list",
}

// rules returns the rules on files, which look up what the stage found.
func (f *files) rules() []rule {
	return []rule{
		{everyVariant, f.groupFiles},
		{everyVariant, f.documentVersions},
		{once, f.platformFiles},
		{once, f.unused},
		{everyGateway, f.gatewayCA},
	}
}

// groupFiles checks the paths of every group of the variant: openapi, wsdl
// and upstreamTls.ca, with its content, of each API that exists in it, openapi of the rules of
// its rulesets, the file marks in the configs of its policy entries, and
// those in the rateLimit of its plans.
func (f *files) groupFiles(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	rl, _ := rateLimitSchema(ix)
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			out = append(out, f.check(a.OpenAPI.Node, a.OpenAPI.Path, g.Units, codePolicyFileNotFound)...)
			out = append(out, f.check(a.WSDL.Node, a.WSDL.Path, g.Units, codePolicyFileNotFound)...)
			if a.UpstreamTLS.Set() {
				out = append(out, f.caFile(a.UpstreamTLS.V.CA, g.Units, codeAPIUpstreamTLS)...)
			}
			if rl == nil {
				continue
			}
			for _, p := range sortedValues(a.Plans) {
				if p.Unknown || !p.RateLimit.Set() {
					continue
				}
				n := p.RateLimit.Node
				out = append(out, f.configFiles(rl, n, p.RateLimit.Path, g.Units, true, func(loc []string) []finding.Position {
					return configParts(n, loc)
				})...)
			}
		}
		for _, rs := range sortedValues(g.Rulesets) {
			if !rs.Unknown {
				out = append(out, f.ruleFiles(rs, g.Units)...)
			}
		}
	}
	return append(out, f.entryFiles(ix, ix.GroupEntries())...)
}

// platformFiles checks the paths of the platform's resources and the
// contracts once: openapi of the rules of every Ruleset, the file marks in
// the configs of its policy entries, in the default values of every
// definition's configSchema and in the overrides of every contract, and
// keyless.trustedRoot of the signers and tls.ca of the services of every
// environment.
func (f *files) platformFiles(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, name := range slices.Sorted(maps.Keys(ix.Rulesets)) {
		rs := ix.Rulesets[name]
		if rs.Spec != nil && !rs.Spec.Unknown {
			out = append(out, f.ruleFiles(rs.Spec, rs.Units)...)
		}
	}
	out = append(out, f.entryFiles(ix, ix.PlatformEntries())...)
	out = append(out, f.defaultFiles(ix)...)
	out = append(out, f.overrideFiles(ix)...)
	out = append(out, f.trustedRoots(ix)...)
	for _, name := range slices.Sorted(maps.Keys(ix.Environments)) {
		env := ix.Environments[name]
		for _, s := range knownServices(env) {
			if s.TLS.Set() {
				out = append(out, f.caFile(s.TLS.V.CA, env.Units, codeEnvServiceTLS)...)
			}
		}
	}
	return out
}

// ruleFiles checks openapi of the known rules of a ruleset.
func (f *files) ruleFiles(rs *model.RulesetSpec, units []finding.Unit) []finding.Finding {
	var out []finding.Finding
	for _, r := range sortedValues(rs.Rules) {
		if !r.Unknown {
			out = append(out, f.check(r.OpenAPI.Node, r.OpenAPI.Path, units, codePolicyFileNotFound)...)
		}
	}
	return out
}

// entryFiles checks the file marks in the config of each entry that
// POLICY_CONFIG checks, against the same definition: not the replacement of
// an exemption without ref, an entry with POLICY_ENTRY_FORM, one whose ref
// has a finding or an unknown target, or one whose configSchema is invalid.
// The values that take part are those of a POLICY_CONFIG finding.
func (f *files) entryFiles(ix *index.Index, lists []index.EntryList) []finding.Finding {
	var out []finding.Finding
	for _, l := range lists {
		if l.CredentialsOnly {
			continue
		}
		for _, e := range l.Entries {
			if !e.Config.Set() || !resolve.WellFormed(l.Place, e) {
				continue
			}
			d := resolve.Definition(ix, e.Ref)
			if d == nil {
				continue
			}
			cs, _, err := ix.ConfigSchema(d)
			if err != nil {
				panic(err) // the embedded vocabulary is broken; its tests rule that out
			}
			if cs == nil {
				continue
			}
			ref, n := e.Ref.Node, e.Config.Node
			out = append(out, f.configFiles(cs, n, e.Config.Path, l.Units, false, func(loc []string) []finding.Position {
				return append([]finding.Position{pos(ref)}, configParts(n, loc)...)
			})...)
		}
	}
	return out
}

// configFiles checks the paths that the file marks of cs name in the
// value n, whose path in messages is path.
func (f *files) configFiles(cs *schema.ConfigSchema, n *source.Node, path string, units []finding.Unit, required bool, parts func([]string) []finding.Position) []finding.Finding {
	v, bad := n.Plain()
	if len(bad) > 0 && len(bad[0].Location) == 0 {
		return nil // SCHEMA reports the value
	}
	locs, err := cs.Files(v, required)
	if err != nil {
		panic(err) // the configSchema compiled as a whole, so its subschemas compile too
	}
	var out []finding.Finding
	for _, loc := range locs {
		at, p, ok := locate(n, path, loc)
		if !ok {
			continue
		}
		for _, fd := range f.check(at, p, units, codePolicyFileNotFound) {
			fd.Parts = parts(loc)
			out = append(out, fd)
		}
	}
	return out
}

// defaultFiles checks the paths in the default values of the configSchema
// of every definition whose configSchema is valid, resolved from the file
// of the definition.
func (f *files) defaultFiles(ix *index.Index) []finding.Finding {
	var out []finding.Finding
	for _, name := range slices.Sorted(maps.Keys(ix.Definitions)) {
		for _, d := range ix.Definitions[name] {
			cs, _, err := ix.ConfigSchema(d)
			if err != nil {
				panic(err)
			}
			if cs == nil || !d.Interface.Set() {
				continue
			}
			locs, err := cs.DefaultFiles()
			if err != nil {
				panic(err)
			}
			n := d.Interface.V.ConfigSchema.Node
			for _, loc := range locs {
				if at, p, ok := locate(n, "interface.configSchema", loc); ok {
					out = append(out, f.check(at, p, d.Units, codePolicyFileNotFound)...)
				}
			}
		}
	}
	return out
}

// overrideFiles checks the paths in the overrides of every contract that
// CONTRACT_OVERRIDE checks: the marks are found by applying the whole
// configSchema to the map, and only those below a declared key count.
func (f *files) overrideFiles(ix *index.Index) []finding.Finding {
	cs, _ := rateLimitSchema(ix)
	if cs == nil {
		return nil
	}
	var out []finding.Finding
	for _, c := range ix.Contracts {
		n := c.Overrides.Node
		if !c.Overrides.Set() || n.Kind != source.Mapping {
			continue
		}
		v, _ := n.Plain()
		locs, err := cs.Files(v, true)
		if err != nil {
			panic(err)
		}
		for _, loc := range locs {
			if len(loc) == 0 || !cs.Declared(loc[0]) {
				continue
			}
			if _, leftOut := c.OverridesOut[loc[0]]; leftOut {
				continue
			}
			if at, p, ok := locate(n, c.Overrides.Path, loc); ok {
				out = append(out, f.check(at, p, c.Units, codePolicyFileNotFound)...)
			}
		}
	}
	return out
}

// trustedRoots checks keyless.trustedRoot of the signers that no SCHEMA
// finding leaves out, in every environment: FILE_LOCATION, or
// TRUST_ROOT_MISSING for a path that names no regular file or a file that
// is not a trusted root.
func (f *files) trustedRoots(ix *index.Index) []finding.Finding {
	var out []finding.Finding
	for _, name := range slices.Sorted(maps.Keys(ix.Environments)) {
		env := ix.Environments[name]
		if !env.Trust.Set() {
			continue
		}
		for _, s := range knownSigners(env.Trust.V) {
			if !s.Keyless.Set() {
				continue
			}
			tr := s.Keyless.V.TrustedRoot
			fs := f.check(tr.Node, tr.Path, env.Units, codeTrustRootMissing)
			out = append(out, fs...)
			if len(fs) > 0 || !tr.Set() {
				continue
			}
			res, ok := f.lookup(tr.Node)
			if !ok || res.Problem != load.PathOK {
				continue
			}
			data, ok := f.data(res, tr.Node)
			if !ok {
				continue
			}
			if p := trust.CheckTrustedRoot(data); p != trust.RootOK {
				out = append(out, at(codeTrustRootMissing, tr.Node, env.Units, "%s: %q is not a Sigstore trusted root: %s", tr.Path, res.Written, rootProblems[p]))
			}
		}
	}
	return out
}

// check reports what is wrong with the path that the value n names, whose
// path in messages is path: FILE_LOCATION, or missing for a path that names
// no regular file. A value that is not set, not a string or at or below a
// credential is no path.
func (f *files) check(n *source.Node, path string, units []finding.Unit, missing finding.Code) []finding.Finding {
	if n == nil {
		return nil
	}
	res, ok := f.lookup(n)
	if !ok || res.Problem == load.PathOK {
		return nil
	}
	code := missing
	if res.Problem.Location() {
		code = codeFileLocation
	}
	return []finding.Finding{at(code, n, units, "%s: %s", path, problemText(res, f.origin(n).Input))}
}

// caFile checks the path of a file of CA certificates and what the file
// holds, which code reports (spec 011, GATEWAY_CA).
func (f *files) caFile(ca model.Value[string], units []finding.Unit, code finding.Code) []finding.Finding {
	if !ca.Set() {
		return nil
	}
	if out := f.check(ca.Node, ca.Path, units, codePolicyFileNotFound); len(out) > 0 {
		return out
	}
	res, ok := f.lookup(ca.Node)
	if !ok || res.Problem != load.PathOK {
		return nil
	}
	p, ok := f.certificates[res.Abs]
	if !ok {
		data, ok := f.data(res, ca.Node)
		if !ok {
			return nil
		}
		p = trust.CheckCertificates(data)
		f.certificates[res.Abs] = p
	}
	if p != trust.CertificatesOK {
		return []finding.Finding{at(code, ca.Node, units, "%s: %q is no file of CA certificates: %s", ca.Path, res.Written, p)}
	}
	return nil
}

// problemText describes what is wrong with a resolved path named from the
// input in. A value that is absolute, a URL or holds a backslash is not
// quoted, since it names no file of the input and may hold anything.
func problemText(res load.Resolved, in *load.Input) string {
	q := quote(res.Written)
	switch res.Problem {
	case load.PathAbsolute:
		return "the path is absolute; a path is relative to the file that names it"
	case load.PathURL:
		if in == nil {
			return "the path is a URL; a path names a file"
		}
		return "the path is a URL; a path names a file inside the input"
	case load.PathBackslash:
		return `the path holds a backslash; a path separates its segments with "/"`
	case load.PathOutside:
		return q + " lies outside " + in.Option()
	case load.PathDotName:
		return q + ` goes through a name that starts with "."`
	case load.PathControl:
		if !utf8.ValidString(res.Written) {
			return q + " goes through a name that is not UTF-8"
		}
		return q + " goes through a name with a control character or a backslash"
	case load.PathLink:
		return q + " goes through the symbolic link " + quote(res.Link)
	case load.PathOwner:
		var owners []string
		for _, in := range res.Owners {
			owners = append(owners, in.Option())
		}
		return q + " belongs to " + strings.Join(owners, " and ")
	case load.PathNoFile:
		return "the path names no file"
	case load.PathNotFound:
		if res.Case != "" {
			return q + " does not exist; there is " + quote(res.Case) + ", which differs only in letter case"
		}
		return q + " does not exist"
	case load.PathDirectory:
		return q + " is a directory, not a file"
	case load.PathNotRegular:
		return q + " is not a regular file"
	}
	return ""
}

// unused warns about every data file ending in .yaml or .yml below a
// directory input that is valid YAML and not used, at its start.
func (f *files) unused(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, file := range f.loaded.Files {
		if !file.YAMLData() || file.Unparsable || f.used[file] {
			continue
		}
		out = append(out, finding.Finding{
			Code:     codeFileUnused,
			Severity: codeFileUnused.Severity(),
			Position: finding.Position{File: file.Path, Line: 1, Column: 1},
			Message:  "no resource names this file, and no document it names refers to it",
			Units:    []finding.Unit{file.Unit()},
		})
	}
	return out
}

// dropLoadYAML removes the LOAD_YAML findings of the files below a directory
// that are not valid YAML but used as data files, which are no resource
// files (spec 001, Files), and returns those files. An -f input written the
// same keeps its own LOAD_YAML.
func (f *files) dropLoadYAML(fs []finding.Finding) ([]finding.Finding, map[*load.File]bool) {
	dropped := map[*load.File]bool{}
	paths := map[string]bool{}
	for _, file := range f.loaded.Files {
		if file.Syntax && f.used[file] {
			dropped[file], paths[file.Path] = true, true
		}
	}
	for _, p := range f.loaded.Piped {
		delete(paths, p.Path)
	}
	if len(paths) == 0 {
		return fs, dropped
	}
	return slices.DeleteFunc(fs, func(x finding.Finding) bool {
		return x.Code == load.CodeLoadYAML && paths[x.Position.File]
	}), dropped
}
