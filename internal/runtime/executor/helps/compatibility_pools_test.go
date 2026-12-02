package helps

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"gopkg.in/yaml.v3"
)

func TestNamedCompatibilityAdmissionSharesKeysAndIsolatesPools(t *testing.T) {
	cfg := &config.Config{AuthDir: t.TempDir(), SDKConfig: config.SDKConfig{Clients: []config.ClientConfig{{ID: "member", APIKey: "fixture-key", AllowedProviders: []string{"openai-compatible-one", "openai-compatible-two"}}}}, OpenAICompatibility: []config.OpenAICompatibility{
		{Name: "One", Prefix: "one", BaseURL: "https://open.bigmodel.cn/api/coding/paas/v4", Models: []config.OpenAICompatibilityModel{{Name: "glm-5.3"}}},
		{Name: "Two", Prefix: "two", BaseURL: "https://open.bigmodel.cn/api/coding/paas/v4", Models: []config.OpenAICompatibilityModel{{Name: "glm-5.3"}}},
	}}
	now := time.Now().UTC()
	for _, id := range []string{"openai-compatible-one", "openai-compatible-two"} {
		view, err := cfg.ProjectCompatibilityPool(id)
		if err != nil {
			t.Fatal(err)
		}
		p, err := view.QuotaPolicy("glm-coding-plan")
		if err != nil {
			t.Fatal(err)
		}
		p.Enabled, p.FiveHourPoints, p.WeeklyPoints, p.WeeklyAnchor = true, quotameter.Amount(100*quotameter.Scale), quotameter.Amount(500*quotameter.Scale), now.Add(-24*time.Hour)
		var node yaml.Node
		if err := node.Encode(p); err != nil {
			t.Fatal(err)
		}
		view.Plugins.Configs["glm-key-quota"] = config.PluginInstanceConfig{Raw: node}
		view.Plugins.Enabled = true
		limit := quotameter.Amount(quotameter.Scale)
		view.Clients[0].Quotas.GLM = &config.GLMClientQuota{FiveHourPoints: &limit, WeeklyPoints: &limit}
		if err := cfg.MergeCompatibilityPool(id, view); err != nil {
			t.Fatal(err)
		}
		if err := ObserveManagedUpstreamState(ManagedUpstreamState{Provider: "glm-coding-plan", AccountID: p.AccountID, PoolID: p.PoolID, Source: "fixture", ObservedAt: now, WeeklyReset: now.Add(6 * 24 * time.Hour), Allowed: true}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { InvalidateManagedUpstreamState("glm-coding-plan", p.AccountID, p.PoolID) })
	}
	SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return overcommitQuotaContract{} })
	t.Cleanup(func() { SetManagedQuotaPluginLookup(nil); _ = CloseManagedQuotaLedgers() })
	if err := cfg.ValidateClients(); err != nil {
		t.Fatal(err)
	}
	auth := func(key, provider string) *coreauth.Auth {
		return &coreauth.Auth{ID: key, Provider: provider, Attributes: map[string]string{"provider_key": provider, "quota_account_id": provider}}
	}
	opts := coreexecutor.Options{Metadata: map[string]any{coreexecutor.ClientIDMetadataKey: "member"}}
	first, err := BeginManagedAttempt(context.Background(), cfg, "openai-compatible-one", auth("key-a", "openai-compatible-one"), opts, "glm-5.3")
	if err != nil || first == nil {
		t.Fatalf("named pool did not admit actual attempt: %v", err)
	}
	if err := first.Dispatch(); err != nil {
		t.Fatal(err)
	}
	first.Finish()
	if _, err := BeginManagedAttempt(context.Background(), cfg, "openai-compatible-one", auth("key-b", "openai-compatible-one"), opts, "glm-5.3"); err == nil {
		t.Fatal("second key bypassed shared pool reservation")
	}
	second, err := BeginManagedAttempt(context.Background(), cfg, "openai-compatible-two", auth("key-c", "openai-compatible-two"), opts, "glm-5.3")
	if err != nil || second == nil {
		t.Fatalf("first pool consumed another provider allowance: %v", err)
	}
	if first.snapshot.PoolID == second.snapshot.PoolID || first.snapshot.Policy.Rates.Provider != "glm-coding-plan" || first.snapshot.Policy.AllowedModels[0] != "glm-5.3" {
		t.Fatal("pool, billing type or upstream model identity was lost")
	}
	second.Finish()
	one, _ := cfg.ProjectCompatibilityPool("openai-compatible-one")
	two, _ := cfg.ProjectCompatibilityPool("openai-compatible-two")
	p1, _ := one.QuotaPolicy("glm-coding-plan")
	p2, _ := two.QuotaPolicy("glm-coding-plan")
	if filepath.Clean(p1.LedgerPath) == filepath.Clean(p2.LedgerPath) || managedBindingPath(cfg, p1) == managedBindingPath(cfg, p2) {
		t.Fatal("named provider journals are not isolated")
	}
}
