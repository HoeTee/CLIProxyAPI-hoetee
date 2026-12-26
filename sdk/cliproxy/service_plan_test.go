package cliproxy

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func TestPlanModelReconciliationRetainsAccountCatalogAndRemovesOldStore(t *testing.T) {
	ctx := coreauth.WithSkipPersist(context.Background())
	manager := coreauth.NewManager(nil, nil, nil)
	defer manager.StopAutoRefresh()
	dir := t.TempDir()
	s := &Service{cfg: &config.Config{AuthDir: dir}, coreManager: manager, planCatalogs: map[string][]*ModelInfo{
		"plan:fixture": {{ID: "verified-account-model", Object: "model"}},
	}}
	// The runtime value is a catalog-reconciliation fixture only. A zero session
	// cannot authenticate inference; the auth package tests real signed grants.
	a := &coreauth.Auth{ID: "plan:fixture", Provider: "codex", Prefix: "team", Status: coreauth.StatusActive, Runtime: &codex.PlanSession{}, Attributes: map[string]string{"plan_store_dir": filepath.Join(dir, "codex-plan-v1")}}
	if _, err := manager.Register(ctx, a); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { GlobalModelRegistry().UnregisterClient(a.ID) })
	GlobalModelRegistry().RegisterClient(a.ID, "codex", []*ModelInfo{{ID: "unverified-static-model"}})
	s.registerModelsForAuth(ctx, a)
	models := GlobalModelRegistry().GetModelsForClient(a.ID)
	if len(models) != 1 || models[0].ID != "team-verified-account-model" || models[0].RouteModelID != "verified-account-model" {
		t.Fatalf("generic catalog replaced account catalog: %+v", models)
	}
	coreauth.SetOAuthModelAliasesAttribute(a, []config.OAuthModelAlias{{Name: "verified-account-model", Alias: "writer"}})
	if _, err := manager.Update(ctx, a); err != nil {
		t.Fatal(err)
	}
	s.registerModelsForAuth(ctx, a)
	models = GlobalModelRegistry().GetModelsForClient(a.ID)
	if len(models) != 1 || models[0].ID != "team-writer" || s.planCatalogs[a.ID][0].ID != "verified-account-model" {
		t.Fatalf("Plan routes %+v", models)
	}
	a.Disabled = true
	if _, err := manager.Update(ctx, a); err != nil {
		t.Fatal(err)
	}
	s.registerModelsForAuth(ctx, a)
	if len(GlobalModelRegistry().GetModelsForClient(a.ID)) != 0 {
		t.Fatal("disabled Plan connection retained advertised models")
	}
	a.Disabled = false
	if _, err := manager.Update(ctx, a); err != nil {
		t.Fatal(err)
	}
	s.cfgMu.Lock()
	s.cfg = &config.Config{AuthDir: filepath.Join(dir, "different-store")}
	s.cfgMu.Unlock()
	s.reconcilePlanRuntime(ctx)
	if _, exists := manager.GetByID(a.ID); exists {
		t.Fatal("old Plan runtime survived auth store switch")
	}
}
