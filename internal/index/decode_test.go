package index

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// Every field of the typed resources is read from its key: the fixture sets
// every field the schemas know, in documents that the schemas accept, so a
// field that the decoder reads under a name the fixture lacks stays unset,
// and one read under another field's name has the wrong key.
func TestDecodeReadsEveryField(t *testing.T) {
	t.Chdir("testdata/every-field")
	b, fs := build(t)
	if len(fs) > 0 {
		t.Fatalf("the fixture has findings: %q", fs)
	}
	ix := b.Base
	var resources []any
	for _, g := range ix.Groups {
		resources = append(resources, g)
	}
	for _, c := range ix.Contracts {
		resources = append(resources, c)
	}
	for _, e := range ix.Environments {
		resources = append(resources, e)
	}
	for _, ds := range ix.Definitions {
		for _, d := range ds {
			resources = append(resources, d)
		}
	}
	for _, m := range []any{ix.Policies, ix.PolicyBindings, ix.Exemptions, ix.LabelDefinitions, ix.Rulesets, ix.Gateways} {
		for _, k := range reflect.ValueOf(m).MapKeys() {
			resources = append(resources, reflect.ValueOf(m).MapIndex(k).Interface())
		}
	}
	w := walk{set: map[string]bool{}}
	for _, r := range resources {
		w.values(reflect.ValueOf(r))
	}
	if len(w.unknown) > 0 {
		t.Errorf("unknown fields: %v", w.unknown)
	}
	for _, k := range w.wrongKey {
		t.Error(k)
	}
	want := map[string]bool{}
	for _, r := range []any{model.Group{}, model.Contract{}, model.Environment{}, model.PolicyDefinition{}, model.Policy{}, model.PolicyBinding{}, model.Exemption{}, model.LabelDefinition{}, model.Ruleset{}, model.Gateway{}} {
		valueFields(reflect.TypeOf(r), map[reflect.Type]bool{}, want)
	}
	for _, f := range slices.Sorted(func(yield func(string) bool) {
		for f := range want {
			if !yield(f) {
				return
			}
		}
	}) {
		if !w.set[f] {
			t.Errorf("%s is never set", f)
		}
	}
	if len(want) < 100 {
		t.Errorf("only %d fields", len(want))
	}
	// a capability written as a map is read from name, not only one
	// written as its name
	caps := ix.Definitions["rate-limit"][0].Interface.V.Capabilities.V
	if c := caps[1]; c.CapabilityName.V != "reads-body" || c.CapabilityName.Key == nil {
		t.Errorf("capability %+v", c.CapabilityName)
	}
}

var nodeType = reflect.TypeOf(&source.Node{})

func isValue(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && strings.HasPrefix(t.Name(), "Value[")
}

type walk struct {
	// set holds <struct>.<field> for every Value field that is set.
	set      map[string]bool
	unknown  []string
	wrongKey []string
}

// keys are the YAML keys of the fields whose key is not their name with a
// lower-case first letter.
var keys = map[string]string{
	"API": "api", "APIs": "apis", "CA": "ca", "CPU": "cpu", "ClientID": "clientId", "ID": "id",
	"OpenAPI": "openapi", "WSDL": "wsdl", "WSDLVersion": "wsdlVersion", "UpstreamTLS": "upstreamTls",
	"URL": "url", "TLS": "tls",
	"RoutePath": "path", "SignerName": "name", "CapabilityName": "name",
}

func keyOf(field string) string {
	if k, ok := keys[field]; ok {
		return k
	}
	return strings.ToLower(field[:1]) + field[1:]
}

// values walks a decoded resource.
func (w *walk) values(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() && v.Type() != nodeType {
			w.values(v.Elem())
		}
	case reflect.Slice:
		for i := range v.Len() {
			w.values(v.Index(i))
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			w.values(v.MapIndex(k))
		}
	case reflect.Struct:
		if isValue(v.Type()) {
			w.values(v.FieldByName("V"))
			return
		}
		for i := range v.NumField() {
			f, fv := v.Type().Field(i), v.Field(i)
			if isValue(f.Type) {
				name := v.Type().Name() + "." + f.Name
				if !fv.FieldByName("Node").IsNil() {
					w.set[name] = true
				}
				if fv.FieldByName("Unknown").Bool() {
					w.unknown = append(w.unknown, fv.FieldByName("Path").String())
				}
				if k := fv.FieldByName("Key"); !k.IsNil() {
					if got := k.Interface().(*source.Node).Value; got != keyOf(f.Name) {
						w.wrongKey = append(w.wrongKey, name+" is read from "+got)
					}
				}
			}
			w.values(fv)
		}
	}
}

// valueFields records, as <struct>.<field>, every Value field of the types
// reachable from t.
func valueFields(t reflect.Type, seen map[reflect.Type]bool, out map[string]bool) {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map:
		if t != nodeType {
			valueFields(t.Elem(), seen, out)
		}
	case reflect.Struct:
		if seen[t] {
			return
		}
		seen[t] = true
		if isValue(t) {
			f, _ := t.FieldByName("V")
			valueFields(f.Type, seen, out)
			return
		}
		for i := range t.NumField() {
			f := t.Field(i)
			if isValue(f.Type) {
				out[t.Name()+"."+f.Name] = true
			}
			valueFields(f.Type, seen, out)
		}
	}
}
