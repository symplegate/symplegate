package resolve

import (
	"reflect"
	"testing"

	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/selector"
	"github.com/symplegate/symplegate/internal/source"
)

func TestVersion(t *testing.T) {
	for name, want := range map[string]string{
		"invoices": "v1", "invoices-v2": "v2", "invoices-v1": "v1", "a-v0": "v0", "a-v10": "v10", "a-v2-v3": "v3",
		"a-v02": "v1", "a-v": "v1", "v2": "v1", "a-v2-beta": "v1", "av2": "v1", "a-v00": "v1", "a-v99999999999999999999": "v99999999999999999999",
	} {
		if got := Version(name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

func TestLabels(t *testing.T) {
	str := func(s string) model.Value[string] {
		return model.Value[string]{V: s, Node: &source.Node{Kind: source.Scalar, Value: s}}
	}
	a := &model.API{Part: model.Part{Name: "invoices-v2"}}
	builtIn := map[string]string{selector.Group: "billing/eu", selector.API: "invoices-v2", selector.Version: "v2"}
	if got := Labels("billing/eu", a); !reflect.DeepEqual(got, builtIn) {
		t.Errorf("without labels: %v", got)
	}
	a.Labels = model.Value[map[string]model.Value[string]]{Node: &source.Node{Kind: source.Mapping}, V: map[string]model.Value[string]{
		"team": str("a"), selector.Group: str("sales"), selector.Prefix + "stage": str("stable"),
	}}
	builtIn["team"] = "a"
	if got := Labels("billing/eu", a); !reflect.DeepEqual(got, builtIn) {
		t.Errorf("a reserved label must not count: %v", got)
	}
}
