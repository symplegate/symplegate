package validate

import (
	"slices"
	"testing"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
)

// The environments of a listed contract are those in which it applies
// (spec 001, --changed-files, All of the contract): those its environments
// names that exist; without a list those of its API; every environment if
// either list is unknown, the API has no list or does not exist.
func TestContractEnvironments(t *testing.T) {
	contract := func(client, extra string) string {
		return header + "kind: Contract\nspec: { client: billing:" + client + ", api: billing:invoices, plan: gold" + extra + " }\n"
	}
	env := func(name string) string {
		return header + "kind: Environment\nmetadata: { name: " + name + " }\nspec: { secretStore: { type: env } }\n"
	}
	writeRepo(t, map[string]string{
		"platform/prod.yaml":          env("prod"),
		"platform/test.yaml":          env("test"),
		"platform/stage.yaml":         env("stage"),
		"groups/billing/group.yaml":   header + "kind: Group\nmetadata: { name: billing }\nspec:\n  owner: o@example.com\n  clients: { a: {}, b: {}, c: {}, d: {}, e: {}, f: {} }\n  apis:\n    invoices: { host: i.example.com, upstream: https://i, plans: { gold: {} }, environments: [test, prod] }\n    open: { host: o.example.com, upstream: https://o, plans: { gold: {} } }\n",
		"groups/billing/listed.yaml":  contract("a", ", environments: [prod, dev]"),
		"groups/billing/empty.yaml":   contract("b", ", environments: []"),
		"groups/billing/of-api.yaml":  contract("c", ""),
		"groups/billing/unknown.yaml": contract("d", ", environments: prod"),
		"groups/billing/open.yaml":    header + "kind: Contract\nspec: { client: billing:e, api: billing:open, plan: gold }\n",
		"groups/billing/no-api.yaml":  header + "kind: Contract\nspec: { client: billing:f, api: billing:receipts, plan: gold }\n",
	})
	built, _, err := index.Build([]load.Input{
		{Value: "platform", Path: "platform", Platform: true},
		{Value: "groups", Path: "groups"},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := newScope(Options{HasChanged: true}, built.Loaded)
	sel := &selection{s: s, built: built, contracts: map[string]*model.Contract{}}
	for _, c := range built.Base.Contracts {
		sel.contracts[c.Units[0].Key] = c
	}
	for _, tt := range []struct {
		client string
		all    bool
		names  []string
	}{
		{"a", false, []string{"prod"}},
		{"b", false, nil},
		{"c", false, []string{"prod", "test"}},
		{"d", true, nil},
		{"e", true, nil},
		{"f", true, nil},
	} {
		key := "billing:" + tt.client + ">billing:invoices"
		if tt.client == "e" {
			key = "billing:e>billing:open"
		}
		if tt.client == "f" {
			key = "billing:f>billing:receipts"
		}
		got := sel.contractEnvs(finding.Unit{Kind: finding.UnitContract, Key: key})
		var names []string
		for n := range got.names {
			names = append(names, n)
		}
		slices.Sort(names)
		if got.all != tt.all || !slices.Equal(names, tt.names) {
			t.Errorf("contract of %s: all %v, names %q; want all %v, names %q", tt.client, got.all, names, tt.all, tt.names)
		}
	}
}
