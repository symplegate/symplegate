package sitedata

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/symplegate/symplegate/internal/model"
)

// policy is the data of a policy page, written to site/data/policies. The
// summary and the settings come from the highest version.
type policy struct {
	Name         string        `yaml:"name"`
	Version      string        `yaml:"version"`
	Category     string        `yaml:"category"`
	Runs         []*runsIn     `yaml:"runs"`
	Capabilities []*capability `yaml:"capabilities"`
	Provides     []string      `yaml:"provides,omitempty"`
	Requires     []string      `yaml:"requires,omitempty"`
	CarriedBy    *carrier      `yaml:"carriedBy"`
	Settings     []*level      `yaml:"settings"`
	Versions     []string      `yaml:"versions"`
}

// runsIn is a direction in which the policy acts, with the phase in which
// it runs unless an entry names another.
type runsIn struct {
	Direction string `yaml:"direction"`
	Phase     string `yaml:"phase"`
}

// capability is what the policy may do. When names the setting that turns
// it on, if it depends on one, and Directions limits it to some directions.
type capability struct {
	Name       string   `yaml:"name"`
	When       string   `yaml:"when,omitempty"`
	Directions []string `yaml:"directions,omitempty"`
}

// carrier is what carries the policy out. Type is envoy for a filter of
// Envoy, with its name and, for some, what else of Envoy takes part; wasm
// for a module, with its image; extProc and extAuthz for a service, with
// its name and, if it runs in the pod of the gateway, its image.
type carrier struct {
	Type    string `yaml:"type"`
	Name    string `yaml:"name,omitempty"`
	Also    string `yaml:"also,omitempty"`
	Service string `yaml:"service,omitempty"`
	Image   string `yaml:"image,omitempty"`
}

// feature is the part of Envoy that carries out an adapter of spg, and
// what else takes part, in words.
type feature struct{ name, also string }

// features are the adapters of spg whose name starts with spg.: they are no
// filter of their own, and the renderer carries them out with the part of
// Envoy named here (spec 003, Adapters). spg.route is in no definition of
// the catalog.
var features = map[string]feature{
	"spg.access_log":          {name: "envoy.access_loggers.stdout"},
	"spg.contract_rate_limit": {name: "envoy.filters.http.local_ratelimit"},
	// The filter turns the answers of the backend into faults, the local
	// replies those of the gateway (spec 003, SOAP faults).
	"spg.soap_fault": {name: "envoy.filters.http.custom_response", also: "the local replies of Envoy for the errors of the gateway"},
}

// Policies returns the data files of the policies by file name,
// spg-cors.yaml for the definitions in spg-cors/, from the definitions of
// the catalog as <name>/<version>.yaml. It also returns the settings
// without a description, each once.
func Policies(defs fs.FS) (map[string][]byte, []Missing, error) {
	byName := map[string][]string{}
	err := fs.WalkDir(defs, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		dir, file := path.Split(p)
		name := strings.TrimSuffix(dir, "/")
		if name == "" || strings.Contains(name, "/") || path.Ext(file) != ".yaml" {
			return fmt.Errorf("%s: a definition belongs in <name>/<version>.yaml", p)
		}
		byName[name] = append(byName[name], strings.TrimSuffix(file, ".yaml"))
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	out := map[string][]byte{}
	var missing []Missing
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		versions := byName[name]
		slices.SortFunc(versions, func(a, b string) int { return model.CompareVersions(b, a) })
		file := name + "/" + versions[0] + ".yaml"
		data, err := fs.ReadFile(defs, file)
		if err != nil {
			return nil, nil, err
		}
		p, m, err := readPolicy(file, data)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", file, err)
		}
		if p.Name != name || p.Version != versions[0] {
			return nil, nil, fmt.Errorf("%s: the file holds %s %s", file, p.Name, p.Version)
		}
		p.Versions = versions
		if out[name+".yaml"], err = dump(p); err != nil {
			return nil, nil, err
		}
		missing = append(missing, m...)
	}
	return out, missing, nil
}

// definition is the part of a PolicyDefinition that a policy page shows.
// The configSchema stays a node, so that its fields keep their order.
type definition struct {
	Metadata struct {
		Name    string `yaml:"name"`
		Version string `yaml:"version"`
	} `yaml:"metadata"`
	Spec struct {
		Interface struct {
			Category     string            `yaml:"category"`
			Directions   []string          `yaml:"directions"`
			DefaultPhase map[string]string `yaml:"defaultPhase"`
			Capabilities []yaml.Node       `yaml:"capabilities"`
			Provides     []string          `yaml:"provides"`
			Requires     []string          `yaml:"requires"`
			ConfigSchema yaml.Node         `yaml:"configSchema"`
		} `yaml:"interface"`
		Implementation struct {
			Type    string `yaml:"type"`
			Filter  string `yaml:"filter"`
			Image   string `yaml:"image"`
			Service string `yaml:"service"`
			Local   struct {
				Image string `yaml:"image"`
			} `yaml:"local"`
		} `yaml:"implementation"`
	} `yaml:"spec"`
}

func readPolicy(file string, data []byte) (*policy, []Missing, error) {
	var d definition
	if err := yaml.Unmarshal(data, &d); err != nil {
		return nil, nil, err
	}
	in, impl := d.Spec.Interface, d.Spec.Implementation
	p := &policy{
		Name:         d.Metadata.Name,
		Version:      d.Metadata.Version,
		Category:     in.Category,
		Runs:         []*runsIn{},
		Capabilities: []*capability{},
		Provides:     in.Provides,
		Requires:     in.Requires,
	}
	for _, dir := range in.Directions {
		p.Runs = append(p.Runs, &runsIn{Direction: dir, Phase: in.DefaultPhase[dir]})
	}
	for _, n := range in.Capabilities {
		c := &capability{}
		switch n.Kind {
		case yaml.ScalarNode:
			c.Name = n.Value
		default:
			if err := n.Decode(c); err != nil {
				return nil, nil, err
			}
		}
		if c.Name == "" {
			return nil, nil, errors.New("a capability without a name")
		}
		p.Capabilities = append(p.Capabilities, c)
	}
	switch impl.Type {
	case "envoy":
		f := feature{name: impl.Filter}
		if strings.HasPrefix(impl.Filter, "spg.") {
			if f = features[impl.Filter]; f.name == "" {
				return nil, nil, fmt.Errorf("the filter %s has no part of Envoy in sitedata.features", impl.Filter)
			}
		}
		p.CarriedBy = &carrier{Type: impl.Type, Name: f.name, Also: f.also}
	case "wasm":
		p.CarriedBy = &carrier{Type: impl.Type, Image: impl.Image}
	case "extProc", "extAuthz":
		// A service with local runs in the pod; without, it is external.
		p.CarriedBy = &carrier{Type: impl.Type, Service: impl.Service, Image: impl.Local.Image}
	default:
		return nil, nil, fmt.Errorf("the implementation type %q", impl.Type)
	}
	schema, err := fromYAML(&in.ConfigSchema)
	if err != nil {
		return nil, nil, err
	}
	w := &walker{docs: map[string]any{file: schema}, kind: file, seen: map[string]string{}, merge: true, whole: map[string]bool{}}
	root := w.expand([]node{{file: file, v: schema}})
	w.seen[root.levelKey()] = ""
	w.level("", root)
	if w.err != nil {
		return nil, nil, w.err
	}
	p.Settings = slices.DeleteFunc(w.levels, func(lv *level) bool { return lv.Path == "" && len(lv.Fields) == 0 })
	return p, w.missing, nil
}

// fromYAML turns a YAML node into the values of decodeJSON: a map becomes
// an *object in the order of its keys, a number a json.Number.
func fromYAML(n *yaml.Node) (any, error) {
	switch n.Kind {
	case 0:
		return false, nil // no configSchema: the policy takes no settings
	case yaml.DocumentNode:
		return fromYAML(n.Content[0])
	case yaml.AliasNode:
		return fromYAML(n.Alias)
	case yaml.MappingNode:
		o := &object{vals: map[string]any{}}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i].Value
			if _, dup := o.vals[k]; dup {
				return nil, fmt.Errorf("line %d: key %q appears twice", n.Content[i].Line, k)
			}
			v, err := fromYAML(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			o.keys = append(o.keys, k)
			o.vals[k] = v
		}
		return o, nil
	case yaml.SequenceNode:
		l := []any{}
		for _, c := range n.Content {
			v, err := fromYAML(c)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
		}
		return l, nil
	}
	// Like spg (internal/source), a date keeps its text.
	if tag := n.ShortTag(); tag == "!!str" || tag == "!!timestamp" {
		return n.Value, nil
	}
	var v any
	if err := n.Decode(&v); err != nil {
		return nil, err
	}
	switch v := v.(type) {
	case int:
		return json.Number(strconv.Itoa(v)), nil
	case int64:
		return json.Number(strconv.FormatInt(v, 10)), nil
	case uint64:
		return json.Number(strconv.FormatUint(v, 10)), nil
	case float64:
		return json.Number(strconv.FormatFloat(v, 'g', -1, 64)), nil
	}
	return v, nil
}

// xTypes are the names that the settings of a policy show for a string
// with x-type: a duration such as 30s, a network such as 10.0.0.0/8.
var xTypes = map[string]string{"duration": "duration", "cidr": "network"}

// mergeText says what a lower level may do with a setting that a higher
// level wrote, as the column Lower levels of a policy page shows it (spec
// 002, Merging configuration). types are the types that the walker found.
func (w *walker) mergeText(s set, types []*alt) string {
	switch rule := textOf(s, "x-merge"); rule {
	case "":
		for _, a := range types {
			if a.Text == "object" && a.Level != nil {
				return "can change its fields as they allow"
			}
		}
		if !slices.ContainsFunc(types, func(a *alt) bool {
			return a.Text == "object" || strings.HasPrefix(a.Text, "map of")
		}) {
			return "cannot change it"
		}
		// A map merges key by key. Its keys take the x-merge of
		// additionalProperties; those that patternProperties match are
		// locked.
		var values []node
		for _, n := range s.post {
			if ap, ok := n.get("additionalProperties"); ok {
				if _, ok := ap.(*object); ok {
					values = append(values, n.child(ap, "additionalProperties"))
				}
			}
		}
		if v := w.expand(values); len(values) > 0 && textOf(v, "x-merge") != "" {
			return "can add keys; for a key it inherits: " + w.mergeText(v, nil)
		}
		return "can add keys, not change one"
	case "override":
		return "can set any value"
	case "min", "max":
		lower := rule == "min"
		switch orderedKind(s) {
		case "duration":
			return pick(lower, "can shorten it", "can lengthen it")
		case "enum":
			return pick(lower, "can pick an earlier value", "can pick a later value")
		case "boolean":
			return pick(lower, "can change true to false", "can change false to true")
		}
		return pick(lower, "can lower it", "can raise it")
	case "intersect":
		if slices.ContainsFunc(types, func(a *alt) bool { return a.Text == "list of network" }) {
			return "can remove networks or narrow them, not all"
		}
		return "can remove items, not all"
	default:
		return rule
	}
}

// orderedKind tells how min and max order a value of s: a duration by its
// length, a string of an enum by its position, a number and a boolean by
// its value, false before true (spec 002, Ordered types).
func orderedKind(s set) string {
	if textOf(s, "x-type") == "duration" {
		return "duration"
	}
	if v, ok := s.first("enum"); ok {
		l, _ := v.([]any)
		kinds := map[string]bool{}
		for _, e := range l {
			switch e.(type) {
			case string:
				kinds["enum"] = true
			case bool:
				kinds["boolean"] = true
			default:
				kinds["number"] = true
			}
		}
		if len(kinds) != 1 {
			return "" // mixed values allow only override
		}
		for k := range kinds {
			return k
		}
	}
	if slices.Equal(s.types(), []string{"boolean"}) {
		return "boolean"
	}
	return "number"
}

func pick(first bool, a, b string) string {
	if first {
		return a
	}
	return b
}

// textOf returns the first string of a keyword in s.
func textOf(s set, keyword string) string {
	v, _ := s.first(keyword)
	t, _ := v.(string)
	return t
}
