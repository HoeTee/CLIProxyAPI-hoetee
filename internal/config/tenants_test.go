package config

import (
	"strings"
	"testing"
)

func TestTenantConfigurationAndIdentityDefaults(t *testing.T) {
	cfg := &Config{SDKConfig: SDKConfig{Tenants: []TenantConfig{{ID: "engineering", Name: "研发团队"}}, Clients: []ClientConfig{{ID: "alice", APIKey: "fixture-key"}}}}
	if err := cfg.ValidateClients(); err != nil {
		t.Fatal(err)
	}
	if got := EffectiveTenantID(cfg.Clients[0]); got != "default" || cfg.TenantName(got) != "默认租户" || EffectiveClientName(cfg.Clients[0]) != "alice" {
		t.Fatalf("legacy identity defaults are inconsistent: %q", got)
	}
	if cfg.Clients[0].TenantID != "" {
		t.Fatal("validation must not depend on mutating an effective default")
	}
	clone := cfg.CloneForRuntime()
	clone.Tenants[0].Name = "Changed"
	if cfg.Tenants[0].Name != "研发团队" {
		t.Fatal("runtime clone shares tenants")
	}
	for _, invalid := range []SDKConfig{
		{Tenants: []TenantConfig{{ID: "all", Name: "Reserved"}}},
		{Tenants: []TenantConfig{{ID: "a", Name: "A"}, {ID: "a", Name: "B"}}},
		{Tenants: []TenantConfig{{ID: "a", Name: "name\n"}}},
		{Tenants: []TenantConfig{{ID: "a", Name: strings.Repeat("名", 81)}}},
		{Clients: []ClientConfig{{ID: "a", APIKey: "x", TenantID: "missing"}}},
		{Clients: []ClientConfig{{ID: "a", APIKey: "x", DisplayName: "hidden\x00name"}}},
		{Clients: []ClientConfig{{ID: "a", APIKey: "x", Note: strings.Repeat("n", 501)}}},
	} {
		if err := invalid.ValidateClients(); err == nil {
			t.Fatalf("accepted invalid tenant configuration: %+v", invalid.Tenants)
		}
	}
}
