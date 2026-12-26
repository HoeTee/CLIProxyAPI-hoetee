package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProviderNamespaceRejectsConflictingPublicModelsAndPrefixes(t *testing.T) {
	for _, tc := range []struct{ name, prefix, model string }{
		{"same prefix", "team", "another-model"},
		{"public model collision", "", "team-gpt-test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{OpenAICompatibility: []OpenAICompatibility{
				{Name: "First provider", BaseURL: "https://one.test/v1", Prefix: "team", Models: []OpenAICompatibilityModel{{Name: "gpt-test"}}},
				{Name: "Second provider", BaseURL: "https://two.test/v1", Prefix: tc.prefix, Models: []OpenAICompatibilityModel{{Name: tc.model}}},
			}}
			err := cfg.ValidateOpenAICompatibilityNames()
			if err == nil || !strings.Contains(err.Error(), "First provider") {
				t.Fatalf("expected conflict naming its existing owner, got %v", err)
			}
		})
	}
}

func TestDisabledProviderRetainsItsPrefix(t *testing.T) {
	cfg := &Config{OpenAICompatibility: []OpenAICompatibility{
		{Name: "Retained provider", BaseURL: "https://one.test/v1", Prefix: "reserved", Disabled: true},
		{Name: "New provider", BaseURL: "https://two.test/v1", Prefix: "reserved"},
	}}
	if err := cfg.ValidateOpenAICompatibilityNames(); err == nil {
		t.Fatal("disabled provider lost its prefix reservation")
	}
}

func TestAPIProviderRenamePreservesPrivateIdentity(t *testing.T) {
	old := &Config{OpenAICompatibility: []OpenAICompatibility{{Name: "Original", BaseURL: "https://example.test/v1", ProviderID: "openai-compatible-original", CreatedOrder: 7}}}
	next := old.CloneForRuntime()
	next.OpenAICompatibility[0].Name = "Renamed"
	next.PreserveProviderIdentities(old)
	if next.OpenAICompatibility[0].ProviderKey() != "openai-compatible-original" || next.OpenAICompatibility[0].CreatedOrder != 7 {
		t.Fatal("rename replaced provider identity")
	}
}

func TestLegacyJSONProviderRenameKeepsIdentityWithoutExposingMetadata(t *testing.T) {
	old := &Config{OpenAICompatibility: []OpenAICompatibility{{Name: "Original", BaseURL: "https://example.test/v1", ProviderID: "openai-compatible-original", CreatedOrder: 7, APIKeyEntries: []OpenAICompatibilityAPIKey{{APIKey: "fixture-b"}, {APIKey: "fixture-a"}}}}}
	raw, err := json.Marshal(old.OpenAICompatibility)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "provider-id") || strings.Contains(string(raw), "created-order") {
		t.Fatal("internal metadata leaked into API response")
	}
	var entries []OpenAICompatibility
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	entries[0].Name = "Renamed"
	entries[0].APIKeyEntries[0], entries[0].APIKeyEntries[1] = entries[0].APIKeyEntries[1], entries[0].APIKeyEntries[0]
	next := &Config{OpenAICompatibility: entries}
	next.PreserveProviderIdentities(old)
	if next.OpenAICompatibility[0].ProviderKey() != old.OpenAICompatibility[0].ProviderKey() || next.OpenAICompatibility[0].CreatedOrder != 7 {
		t.Fatal("legacy JSON rename or key reordering changed identity")
	}
}

func TestUnverifiedProxyCannotAcquireBillingTypeFromItsDisplayName(t *testing.T) {
	for _, name := range []string{"deepseek", "glm-coding-plan"} {
		cfg := &Config{OpenAICompatibility: []OpenAICompatibility{{Name: name, BaseURL: "https://proxy.example/v1"}}}
		entry := cfg.OpenAICompatibility[0]
		if protocol := cfg.ProtocolProvider(entry.ProviderKey()); protocol != "" || entry.BillingProvider() != "" || cfg.IsCompatibilityPool(entry.ProviderKey()) {
			t.Fatalf("unverified endpoint acquired %q billing from name %q", protocol, name)
		}
	}
}

func TestNamedProvidersAcrossBillingTypesRequireDistinctJournals(t *testing.T) {
	cfg := namedPoolFixture(t)
	cfg.OpenAICompatibility = []OpenAICompatibility{{Name: "Other DeepSeek", Prefix: "ds", BaseURL: "https://api.deepseek.com/v1", Models: []OpenAICompatibilityModel{{Name: "deepseek-flash"}}}}
	id := cfg.OpenAICompatibility[0].ProviderKey()
	view, err := cfg.ProjectCompatibilityPool(id)
	if err != nil {
		t.Fatal(err)
	}
	p, err := view.QuotaPolicy("deepseek")
	if err != nil {
		t.Fatal(err)
	}
	pools, _ := cfg.CodexPools()
	p.LedgerPath = pools["codex-pool-business"].LedgerPath
	settings, err := cfg.compatibilityPoolSettings("deepseek")
	if err != nil {
		t.Fatal(err)
	}
	settings["provider-pools"] = map[string]CompatibilityQuotaPool{id: {ProviderQuotaPolicy: p}}
	if err := cfg.setCompatibilityPoolSettings("deepseek", settings); err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateClients(); err == nil || !strings.Contains(err.Error(), "financial journal") {
		t.Fatalf("cross-provider shared journal accepted: %v", err)
	}
}

func TestPublicModelAliasNamespace(t *testing.T) {
	cfg := Config{OpenAICompatibility: []OpenAICompatibility{{Name: "Owner", Prefix: "team", Models: []OpenAICompatibilityModel{{Name: "raw", Alias: "writer"}, {Name: "spare", Alias: "writer"}}}}}
	if err := cfg.ValidateProviderNamespaces(); err != nil {
		t.Fatal(err)
	}
	cfg.InteractionsKey = []GeminiKey{{Models: []GeminiModel{{Name: "one", Alias: "TEAM-WRITER"}}}}
	cfg.VertexCompatAPIKey = []VertexCompatKey{{Models: []VertexCompatModel{{Name: "v"}}}}
	cfg.MetaKey = []MetaKey{{Models: []MetaModel{{Name: "m"}}}}
	cfg.XAIKey = []XAIKey{{Models: []XAIModel{{Name: "x"}}}}
	if len(cfg.ProviderNamespaces()) != 5 {
		t.Fatal(cfg.ProviderNamespaces())
	}
	if err := cfg.ValidateProviderNamespaces(); err == nil || !strings.Contains(err.Error(), "Owner") {
		t.Fatalf("case-insensitive owner: %v", err)
	}
	if ModelNamespaceKey("ſ") != ModelNamespaceKey("S") {
		t.Fatal("Unicode fold mismatch")
	}
}
