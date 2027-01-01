package index

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/model"
)

func gatewayText(name, rest string) string {
	const digest = "digest: \"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\""
	return header + "kind: Gateway\nmetadata: { name: " + name + " }\nspec:\n  apis: { selector: {} }\n  bundle: { repository: r.io/" + name + " }\n" +
		"  envoy: { image: \"e:v1.40.2\", " + digest + " }\n  agent: { image: \"a:0.1.0\", " + digest + " }\n" + rest
}

func gatewayOverride(metadata, spec string) string {
	return header + "kind: GatewayOverride\nmetadata: { " + metadata + " }\nspec: " + spec + "\n"
}

// describe writes the variants of an index with their port and replicas, "?"
// for a value that is not known.
func describe(ix *Index) []string {
	var out []string
	number := func(v model.Value[int64]) string {
		switch {
		case v.Unknown:
			return "?"
		case !v.Set():
			return "-"
		}
		return fmt.Sprint(v.V)
	}
	for _, v := range ix.GatewayVariants {
		s := v.ID.Name
		if v.HasBundle {
			s += fmt.Sprintf("/%s of %d", v.BundleName, v.Of)
		}
		s += " " + number(v.Listener.V.Port) + " " + number(v.Replicas)
		if v.Unsure {
			s += " unsure"
		}
		out = append(out, s)
	}
	return out
}

func TestGatewayVariants(t *testing.T) {
	const bundles = "  bundles: { b: { groups: [x] }, a: { groups: [x] } }\n"
	port := func(n int) string { return fmt.Sprintf("{ listener: { port: %d } }", n) }
	for _, tt := range []struct {
		name  string
		files map[string]string
		// base, prod and test are the variants without environment and in
		// prod and test.
		base, prod, test []string
	}{
		{"without overrides", map[string]string{"m": gatewayText("main", "  replicas: 2\n"), "e": gatewayText("edge", bundles)},
			[]string{"edge - -", "main - 2"}, []string{"edge/a of 2 - -", "edge/b of 2 - -", "main - 2"}, []string{"edge/a of 2 - -", "edge/b of 2 - -", "main - 2"}},
		{"the later one wins", map[string]string{
			"m":  gatewayText("main", bundles+"  listener: { port: 9000 }\n  replicas: 1\n"),
			"o1": gatewayOverride("gateway: main, environment: prod, bundle: a", port(9003)),
			"o2": gatewayOverride("gateway: main, bundle: a", "{ listener: { port: 9002 }, replicas: 2 }"),
			"o3": gatewayOverride("gateway: main, environment: prod", "{ listener: { port: 9001 }, replicas: 3 }")},
			[]string{"main 9000 1"}, []string{"main/a of 2 9003 2", "main/b of 2 9001 3"}, []string{"main/a of 2 9002 2", "main/b of 2 9000 1"}},
		{"one that names nothing known", map[string]string{
			"m":  gatewayText("main", "  replicas: 1\n"),
			"o1": gatewayOverride("gateway: main, bundle: a", "{ replicas: 2 }"),
			"o2": gatewayOverride("gateway: main, environment: staging", "{ replicas: 3 }"),
			"o3": gatewayOverride("gateway: edge, environment: prod", "{ replicas: 4 }")},
			[]string{"main - 1"}, []string{"main - 1"}, []string{"main - 1"}},
		{"left out for an environment", map[string]string{
			"m": gatewayText("main", bundles+"  replicas: 1\n"),
			"o": strings.Replace(gatewayOverride("gateway: main, environment: prod", "{ replicas: 3 }"), "v1alpha1", "v1", 1)},
			[]string{"main - 1"}, []string{"main/a of 2 - 1 unsure", "main/b of 2 - 1 unsure"}, []string{"main/a of 2 - 1", "main/b of 2 - 1"}},
		{"left out for a bundle", map[string]string{
			"m": gatewayText("main", bundles+"  replicas: 1\n"),
			"o": strings.Replace(gatewayOverride("gateway: main, bundle: a", "{ replicas: 3 }"), "v1alpha1", "v1", 1)},
			[]string{"main - 1"}, []string{"main/a of 2 - 1 unsure", "main/b of 2 - 1"}, []string{"main/a of 2 - 1 unsure", "main/b of 2 - 1"}},
		{"left out next to the one that is used", map[string]string{
			"m":  gatewayText("main", "  replicas: 1\n"),
			"o1": gatewayOverride("gateway: main, environment: prod", "{ replicas: 2 }"),
			"o2": gatewayOverride("gateway: main, environment: prod", "{ replicas: 3 }")},
			[]string{"main - 1"}, []string{"main - 2"}, []string{"main - 1"}},
		{"a spec that is not known", map[string]string{
			"m":  gatewayText("main", bundles+"  replicas: 1\n"),
			"o1": gatewayOverride("gateway: main, environment: prod, bundle: b", "5"),
			"o2": gatewayOverride("gateway: main, environment: test, bundle: c", "5")},
			[]string{"main - 1"}, []string{"main/a of 2 - 1", "main/b of 2 ? ? unsure"}, []string{"main/a of 2 - 1", "main/b of 2 - 1"}},
		{"parts that are not known", map[string]string{
			"m":  gatewayText("main", "  listener: { port: x }\n  replicas: 1\n"),
			"o1": gatewayOverride("gateway: main, environment: prod", "{ listener: { port: 9000 }, replicas: x }"),
			"o2": gatewayOverride("gateway: main, environment: test", "{ replicas: 2 }")},
			[]string{"main ? 1"}, []string{"main ? ?"}, []string{"main ? 2"}},
		{"bundles that are not known", map[string]string{
			"m":  gatewayText("main", "  bundles: {}\n  replicas: 1\n"),
			"e":  gatewayText("edge", "  bundles: {}\n"),
			"o1": gatewayOverride("gateway: main, environment: prod, bundle: a", "{ replicas: 2 }")},
			[]string{"edge - -", "main - 1"}, []string{"edge - -", "main - 1 unsure"}, []string{"edge - -", "main - 1"}},
		{"bundles that are not known, with one for a bundle left out", map[string]string{
			"m": gatewayText("main", "  bundles: {}\n  replicas: 1\n"),
			"o": strings.Replace(gatewayOverride("gateway: main, bundle: a", "{ replicas: 2 }"), "v1alpha1", "v1", 1)},
			[]string{"main - 1"}, []string{"main - 1 unsure"}, []string{"main - 1 unsure"}},
		{"left out for another gateway", map[string]string{
			"m": gatewayText("main", "  replicas: 1\n"),
			"e": gatewayText("edge", ""),
			"o": strings.Replace(gatewayOverride("gateway: edge, environment: prod", "{ replicas: 2 }"), "v1alpha1", "v1", 1)},
			[]string{"edge - -", "main - 1"}, []string{"edge - - unsure", "main - 1"}, []string{"edge - -", "main - 1"}},
		{"a bundle left out by a finding", map[string]string{
			"m": gatewayText("main", "  bundles: { a: { groups: 5 }, b: { groups: [x] } }\n"),
			"o": gatewayOverride("gateway: main, bundle: a", "{ replicas: 2 }")},
			[]string{"main - -"}, []string{"main/a of 2 - 2", "main/b of 2 - -"}, []string{"main/a of 2 - 2", "main/b of 2 - -"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			files := map[string]string{"platform/prod.yaml": environment("prod"), "platform/test.yaml": environment("test"), "groups/x.yaml": header + "kind: Group\nmetadata: { name: x }\nspec: { owner: o@example.com }\n"}
			for n, text := range tt.files {
				files["platform/gateways/"+n+".yaml"] = text
			}
			writeFiles(t, files)
			b, _ := build(t)
			for env, want := range map[string][]string{"": tt.base, "prod": tt.prod, "test": tt.test} {
				if got := describe(variant(t, b, env)); !slices.Equal(got, want) {
					t.Errorf("%q:\n\t%s\nwant\n\t%s", env, strings.Join(got, "\n\t"), strings.Join(want, "\n\t"))
				}
			}
		})
	}
}

// A list that an override replaces is known, whatever the Gateway holds
// there, and a value of an override belongs to it.
func TestGatewayVariantParts(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFiles(t, map[string]string{
		"platform/prod.yaml": environment("prod"),
		"platform/m.yaml":    gatewayText("main", "  bundles: { a: { groups: [x] } }\n  policyContainers: [oas, 5]\n"),
		"platform/o.yaml":    gatewayOverride("gateway: main, environment: prod", "{ policyContainers: [oas, wsdl], listener: { port: 9000 } }"),
		"platform/p.yaml":    gatewayOverride("gateway: main, bundle: a", "{ replicas: 2 }"),
		"groups/x.yaml":      header + "kind: Group\nmetadata: { name: x }\nspec: { owner: o@example.com }\n",
	})
	b, _ := build(t)
	if l := b.Base.GatewayVariants[0].PolicyContainers.V; l[0].Unknown || !l[1].Unknown {
		t.Errorf("the list of the Gateway: %+v", l)
	}
	ix := variant(t, b, "prod")
	v := ix.GatewayVariants[0]
	if l := v.PolicyContainers.V; len(l) != 2 || l[0].V != "oas" || l[1].V != "wsdl" || l[1].Unknown {
		t.Errorf("the list of the override: %+v", l)
	}
	port, replicas, repository := v.Listener.V.Port.Node, v.Replicas.Node, v.Bundle.V.Repository.Node
	for _, on := range []struct {
		name string
		ix   *Index
		want []string
	}{
		{"the index", ix, []string{"GatewayOverride main for prod", "", ""}},
		{"the index of the variant", ix.ForGateway(v), []string{"GatewayOverride main for prod", "GatewayOverride main for bundle a", ""}},
	} {
		var got []string
		for _, n := range []finding.Position{{File: port.File, Line: port.Line, Column: port.Column}, {File: replicas.File, Line: replicas.Line, Column: replicas.Column}, {File: repository.File, Line: repository.Line, Column: repository.Column}} {
			u, ok := on.ix.OverrideUnit(n)
			if ok != (u.Key != "") {
				t.Errorf("%s: %+v, %t", on.name, u, ok)
			}
			got = append(got, u.Key)
		}
		if !slices.Equal(got, on.want) {
			t.Errorf("%s: units %q, want %q", on.name, got, on.want)
		}
	}
	if ix.Gateway != nil {
		t.Error("ForGateway changed the index")
	}
}

func TestGatewayNamed(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFiles(t, map[string]string{
		"platform/m.yaml": gatewayText("main", ""),
		"platform/o.yaml": strings.Replace(gatewayText("old", ""), "v1alpha1", "v1", 1),
	})
	b, _ := build(t, load.Input{Value: "platform", Path: "platform", Platform: true})
	for name, want := range map[string]Status{"main": Found, "old": Unknown, "edge": NotFound} {
		if g, st := b.Base.GatewayNamed(name); st != want || (g != nil) != (want == Found) {
			t.Errorf("%s: %v, %v", name, g, st)
		}
	}
}
