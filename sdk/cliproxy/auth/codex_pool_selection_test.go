package auth

import (
	"context"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func TestCodexPoolSelectionRejectsUnallocatedAndWrongAccount(t *testing.T) {
	for _, status := range []string{"allowed", "nil", "zero", "disabled", "wrong-permission", "unknown-client"} {
		t.Run(status, func(t *testing.T) {
			cfg := &config.Config{SDKConfig: config.SDKConfig{Clients: []config.ClientConfig{{ID: "member", APIKey: "fixture-key", AllowedProviders: []string{"codex-pool-business"}, Quotas: config.ClientQuotas{CodexPools: map[string]*config.CodexClientQuota{"codex-pool-business": {WeeklyCredits: quotameter.Amount(3 * quotameter.Scale)}}}}}}}
			policy := config.ProviderQuotaPolicy{Enabled: true, AccountID: "business-auth", PoolID: "business", WeeklyCredits: quotameter.Amount(10 * quotameter.Scale)}
			if err := cfg.SetCodexPools(map[string]config.CodexQuotaPool{"codex-pool-business": {Name: "Business", ProviderQuotaPolicy: policy}}); err != nil {
				t.Fatal(err)
			}
			clientID := "member"
			switch status {
			case "nil":
				cfg.Clients[0].Quotas.CodexPools = nil
			case "zero":
				cfg.Clients[0].Quotas.CodexPools["codex-pool-business"].WeeklyCredits = 0
			case "disabled":
				cfg.Clients[0].Disabled = true
			case "wrong-permission":
				cfg.Clients[0].AllowedProviders = []string{"codex"}
			case "unknown-client":
				clientID = "missing"
			}
			m := NewManager(nil, nil, nil)
			m.SetConfig(cfg)
			opts := cliproxyexecutor.Options{Metadata: map[string]any{cliproxyexecutor.ClientIDMetadataKey: clientID}}
			ctx := m.withCodexPoolEligibility(context.Background(), opts)
			eligible := authSelectionEligibilityForRequest(ctx, opts)
			if got := eligible.allows(&Auth{ID: "business-auth", Provider: "codex"}); got != (status == "allowed") {
				t.Fatalf("scope %s admitted=%v", status, got)
			}
			if eligible.allows(&Auth{ID: "personal-auth", Provider: "codex"}) {
				t.Fatal("Business permission selected personal workspace")
			}
		})
	}
}

func TestBoundLegacyCodexPoolIgnoresNewUnregisteredOAuth(t *testing.T) {
	cfg, err := config.ParseConfigBytes([]byte(`clients:
  - id: member
    api-key: fixture
    quotas: {codex: {weekly-credits: "2"}}
plugins:
  enabled: true
  configs:
    codex-key-quota:
      enabled: true
      account-id: existing-business
      weekly-credits: "10"
      account-protection: {stop-used-percent: 90}
`))
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil, nil, nil)
	m.SetConfig(cfg)
	opts := cliproxyexecutor.Options{Metadata: map[string]any{cliproxyexecutor.ClientIDMetadataKey: "member"}}
	e := authSelectionEligibilityForRequest(m.withCodexPoolEligibility(context.Background(), opts), opts)
	if !e.allows(&Auth{ID: "existing-business", Provider: "codex"}) || e.allows(&Auth{ID: "new-personal", Provider: "codex"}) {
		t.Fatal("unregistered OAuth disrupted configured account scope")
	}
}
