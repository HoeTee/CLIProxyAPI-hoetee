package cliproxy

import (
	"context"
	"errors"
	"testing"
	"time"

	internalconfig "github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func TestProviderPrefixPublishesOnlyHyphenatedModels(t *testing.T) {
	for _, force := range []bool{false, true} {
		models := applyModelPrefixes([]*ModelInfo{{ID: "gpt-6.2-sol"}}, "rewardee", force)
		if len(models) != 1 || models[0].ID != "rewardee-gpt-6.2-sol" || models[0].MetadataModelID != "gpt-6.2-sol" {
			t.Fatalf("force=%v models=%+v", force, models)
		}
	}
}

func TestGLMProviderPublishesOnlyRawModelsWithVerifiedRates(t *testing.T) {
	const id = "glm-verified-public-models"
	r := registry.GetGlobalRegistry()
	t.Cleanup(func() { r.UnregisterClient(id) })
	cfg := &config.Config{}
	cfg.OpenAICompatibility = []internalconfig.OpenAICompatibility{{Name: "Custom GLM", ProviderID: "openai-compatible-custom-glm", BaseURL: "https://open.bigmodel.cn/api/coding/paas/v4"}}
	cfg.GLMRateSource = func(time.Time) (quotameter.Rates, error) {
		return quotameter.Rates{Catalog: map[string]quotameter.Price{"glm-5.3:standard": {Input: "1", Cached: "0.1", Output: "2", Divisor: 1000000}}}, nil
	}
	s := &Service{cfg: cfg}
	a := &coreauth.Auth{ID: id, Provider: "openai-compatible-custom-glm", Prefix: "public", Attributes: map[string]string{"compat_name": "Custom GLM", "config_index": "0"}}
	models := applyModelPrefixes([]*ModelInfo{{ID: "alias", MetadataModelID: "glm-5.3"}, {ID: "new-model", MetadataModelID: "glm-unpriced"}}, a.Prefix, false)
	s.registerResolvedModelsForAuth(a, a.Provider, models)
	if got := r.GetModelsForClient(id); len(got) != 1 || got[0].ID != "public-alias" {
		t.Fatalf("unverified raw model was published or alias was priced incorrectly: %+v", got)
	}
	cfg.GLMRateSource = func(time.Time) (quotameter.Rates, error) {
		return quotameter.Rates{}, errors.New("rate source temporarily unavailable")
	}
	s.registerResolvedModelsForAuth(a, a.Provider, models)
	if got := r.GetModelsForClient(id); len(got) != 1 || got[0].ID != "public-alias" {
		t.Fatalf("verified catalog lost on rate query failure: %+v", got)
	}
}

func TestUnknownCodexPlanKeepsLastVerifiedCatalog(t *testing.T) {
	const id = "unknown-plan-no-pro-fallback"
	r := registry.GetGlobalRegistry()
	t.Cleanup(func() { r.UnregisterClient(id) })
	s := &Service{cfg: &config.Config{}}
	if err := s.cfg.SetCodexPools(map[string]internalconfig.CodexQuotaPool{"codex-pool-unknown": {Name: "Unknown plan", ProviderQuotaPolicy: internalconfig.ProviderQuotaPolicy{AccountID: id}}}); err != nil {
		t.Fatal(err)
	}
	a := &coreauth.Auth{ID: id, Provider: "codex", Attributes: map[string]string{"plan_type": "unrecognized"}}
	s.registerModelsForAuth(context.Background(), a)
	if got := r.GetModelsForClient(id); len(got) != 0 {
		t.Fatalf("unknown plan advertised %d guessed models", len(got))
	}
	r.RegisterClient(id, "codex", []*ModelInfo{{ID: "last-verified"}})
	s.registerModelsForAuth(context.Background(), a)
	if got := r.GetModelsForClient(id); len(got) != 1 || got[0].ID != "last-verified" {
		t.Fatalf("last verified catalog replaced: %+v", got)
	}
}

func TestProliteCodexPlanPublishesKnownCatalog(t *testing.T) {
	const id = "known-prolite-catalog"
	r := registry.GetGlobalRegistry()
	t.Cleanup(func() { r.UnregisterClient(id) })
	s := &Service{cfg: &config.Config{}}
	if err := s.cfg.SetCodexPools(map[string]internalconfig.CodexQuotaPool{"codex-pool-prolite": {Name: "Prolite", ProviderQuotaPolicy: internalconfig.ProviderQuotaPolicy{AccountID: id}}}); err != nil {
		t.Fatal(err)
	}
	s.registerModelsForAuth(context.Background(), &coreauth.Auth{ID: id, Provider: "codex", Prefix: "personal", Attributes: map[string]string{"plan_type": "prolite", "model_aliases": `[{"name":"gpt-6-astra","alias":"gpt-6.1-sol"}]`}})
	for _, model := range r.GetModelsForClient(id) {
		if model.ID == "personal-gpt-6.1-sol" {
			return
		}
	}
	t.Fatal("known prolite catalog did not publish personal-gpt-6.1-sol")
}

func TestUnboundCodexOAuthRequiresManualProvider(t *testing.T) {
	const id = "unbound-oauth-catalog"
	r := registry.GetGlobalRegistry()
	t.Cleanup(func() { r.UnregisterClient(id) })
	s := &Service{cfg: &config.Config{}}
	a := &coreauth.Auth{ID: id, Provider: "codex", Attributes: map[string]string{"plan_type": "pro"}}
	s.registerModelsForAuth(context.Background(), a)
	if got := r.GetModelsForClient(id); len(got) != 0 {
		t.Fatalf("unbound OAuth advertised %d models", len(got))
	}
	r.RegisterClient(id, "codex", []*ModelInfo{{ID: "previously-published"}})
	s.registerModelsForAuth(context.Background(), a)
	if got := r.GetModelsForClient(id); len(got) != 1 || got[0].ID != "previously-published" {
		t.Fatalf("historical snapshot lost: %+v", got)
	}
}

func TestProviderModelConflictKeepsExistingSnapshot(t *testing.T) {
	r := registry.GetGlobalRegistry()
	first := &coreauth.Auth{ID: "namespace-first", Provider: "first", Attributes: map[string]string{"provider_key": "first", "compat_name": "first"}}
	second := &coreauth.Auth{ID: "namespace-second", Provider: "second", Attributes: map[string]string{"provider_key": "second", "compat_name": "second"}}
	t.Cleanup(func() { r.UnregisterClient(first.ID); r.UnregisterClient(second.ID) })
	s := &Service{cfg: &config.Config{}}
	s.registerResolvedModelsForAuth(first, "first", []*ModelInfo{{ID: "occupied-public-model"}})
	s.registerResolvedModelsForAuth(second, "second", []*ModelInfo{{ID: "last-safe-model"}})
	s.registerResolvedModelsForAuth(second, "second", []*ModelInfo{{ID: "occupied-public-model"}})
	if got := r.GetModelsForClient(second.ID); len(got) != 1 || got[0].ID != "last-safe-model" {
		t.Fatalf("conflicting refresh replaced last safe snapshot: %+v", got)
	}
}
