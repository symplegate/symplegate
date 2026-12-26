package model

import "testing"

func TestLookup(t *testing.T) {
	for kind, platform := range map[string]bool{
		"Group": false, "GroupOverride": false, "Contract": false,
		"Environment": true, "PolicyDefinition": true, "Policy": true, "PolicyBinding": true,
		"Exemption": true, "LabelDefinition": true, "Ruleset": true, "Gateway": true, "GatewayOverride": true,
	} {
		info, ok := Lookup(kind)
		if !ok || info.Platform != platform || info.Schema == "" {
			t.Errorf("%s: %+v, %v", kind, info, ok)
		}
	}
	for _, kind := range []string{"", "Gateways", "group", "Groups"} {
		if _, ok := Lookup(kind); ok {
			t.Errorf("%q: known, want unknown", kind)
		}
	}
}

func TestParseReference(t *testing.T) {
	tests := []struct {
		in, group, name string
	}{
		{in: "billing:invoices", group: "billing", name: "invoices"},
		{in: "sales/orders:orders-app", group: "sales/orders", name: "orders-app"},
	}
	for _, tt := range tests {
		g, n, ok := ParseReference(tt.in)
		if !ok || g != tt.group || n != tt.name {
			t.Errorf("%q: %q %q %v", tt.in, g, n, ok)
		}
	}
	for _, in := range []string{"", "invoices", "billing:", ":invoices", "/billing:invoices", "sales/orders/orders-app", "a:b:c", "Billing:invoices", "billing:Invoices"} {
		if g, n, ok := ParseReference(in); ok {
			t.Errorf("%q: got %q %q, want invalid", in, g, n)
		}
	}
}

func TestIdentityGroup(t *testing.T) {
	tests := []struct {
		id    Identity
		group string
		ok    bool
	}{
		{id: Identity{Kind: KindGroup, Name: "sales/orders"}, group: "sales/orders", ok: true},
		{id: Identity{Kind: KindGroupOverride, GroupPath: "billing", Environment: "prod"}, group: "billing", ok: true},
		{id: Identity{Kind: KindGroup, Name: ""}, group: "", ok: true},
		{id: Identity{Kind: KindGroupOverride, GroupPath: "", Environment: "prod"}, group: "", ok: true},
		{id: Identity{Kind: KindContract, Client: "sales/orders:orders-app", API: "billing:invoices"}, group: "billing", ok: true},
		{id: Identity{Kind: KindContract, Client: "x:y", API: "billing/invoices"}, ok: false},
		{id: Identity{Kind: KindEnvironment, Name: "prod"}, ok: false},
	}
	for _, tt := range tests {
		g, ok := tt.id.Group()
		if g != tt.group || ok != tt.ok {
			t.Errorf("%v: %q %v", tt.id, g, ok)
		}
	}
}

func TestWithin(t *testing.T) {
	for _, tt := range []struct {
		group, base string
		want        bool
	}{
		{"sales", "sales", true},
		{"sales/orders", "sales", true},
		{"salesforce", "sales", false},
		{"billing", "sales", false},
		{"sales", "sales/orders", false},
	} {
		if got := Within(tt.group, tt.base); got != tt.want {
			t.Errorf("Within(%q, %q) = %v", tt.group, tt.base, got)
		}
	}
}
