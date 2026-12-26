package management

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"gopkg.in/yaml.v3"
)

func TestNamedCodexQuotaProviderScopeRecognized(t *testing.T) {
	plugin, field, ok := quotaProvider("codex-pool-personal")
	if !ok || plugin != "codex-key-quota" || field != "codex" {
		t.Fatalf("named Codex scope is not recognized: %q %q %v", plugin, field, ok)
	}
}

func namedCodexFixture(t *testing.T) (*Handler, *gin.Engine) {
	t.Helper()
	h, r, _, _ := quotaSetupFixture(t)
	t.Cleanup(func() { _ = helps.CloseManagedQuotaLedgers() })
	for _, id := range []string{"personal-oauth", "business-oauth"} {
		if _, err := h.authManager.Register(context.Background(), &coreauth.Auth{ID: id, Provider: "codex", Status: coreauth.StatusActive, Label: id, Metadata: map[string]any{"access_token": "fictional-test-token", "account_id": id, "id_token": codexIdentityToken(id, "member", "unknown")}}); err != nil {
			t.Fatal(err)
		}
	}
	helps.RegisterManagedUpstreamRefresher("codex", func(_ context.Context, _ *config.Config, _ *coreauth.Auth, p config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		return helps.ManagedUpstreamState{Provider: "codex", AccountID: p.AccountID, PoolID: p.PoolID, Source: "isolated-test", QuotaScope: p.AccountID, WeeklyWindowSeconds: 604800, ObservedAt: time.Now().UTC(), WeeklyReset: time.Now().UTC().Add(6 * 24 * time.Hour), Allowed: true, WeeklyUsedPercent: "12"}, nil
	})
	t.Cleanup(func() { helps.RegisterManagedUpstreamRefresher("codex", nil) })
	r.GET("/codex-oauth-providers", h.GetCodexOAuthProviders)
	r.POST("/codex-oauth-providers", h.PostCodexOAuthProvider)
	r.PATCH("/codex-oauth-providers/:id", h.PatchCodexOAuthProvider)
	return h, r
}
func namedRevision(t *testing.T, r *gin.Engine) string {
	t.Helper()
	data := policyCall(t, r, http.MethodGet, "/codex-oauth-providers", "", 200)
	var revision string
	if err := json.Unmarshal(data["revision"], &revision); err != nil {
		t.Fatal(err)
	}
	return revision
}
func namedChange(t *testing.T, r *gin.Engine, method, path string, body map[string]any, status int) map[string]json.RawMessage {
	t.Helper()
	if body["expected_revision"] == nil {
		body["expected_revision"] = namedRevision(t, r)
	}
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return policyCall(t, r, method, path, string(data), status)
}
func namedCreate(t *testing.T, r *gin.Engine, connection, name string) codexOAuthProvider {
	t.Helper()
	data := namedChange(t, r, http.MethodPost, "/codex-oauth-providers", map[string]any{"connection_id": connection, "name": name}, 200)
	var provider codexOAuthProvider
	if err := json.Unmarshal(data["provider"], &provider); err != nil {
		t.Fatal(err)
	}
	return provider
}
func namedBudget(t *testing.T, r *gin.Engine, id, connection, credits string) {
	t.Helper()
	namedChange(t, r, http.MethodPost, "/policies/"+id+"/setup", map[string]any{"connection_id": connection, "limits": map[string]string{"weekly-credits": credits}}, 200)
}

func TestNamedCodexProvidersCreateIndependentBudgetsAndAllocations(t *testing.T) {
	h, r := namedCodexFixture(t)
	personal := namedCreate(t, r, "personal-oauth", "个人工作区")
	business := namedCreate(t, r, "business-oauth", "Business workspace")
	if personal.ID == business.ID || personal.Kind != "codex" || business.Kind != "codex" {
		t.Fatal("separate credentials did not produce separate Codex scopes")
	}
	namedBudget(t, r, personal.ID, "personal-oauth", "100")
	namedBudget(t, r, business.ID, "business-oauth", "200")
	namedChange(t, r, http.MethodPatch, "/policies/"+personal.ID, map[string]any{"clients": []any{map[string]any{"id": "owner", "policy": map[string]string{"weekly-credits": "40"}}}}, 200)
	p, err := h.cfg.ProjectCodexPool(personal.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.cfg.ProjectCodexPool(business.ID)
	if err != nil {
		t.Fatal(err)
	}
	pp, _ := p.QuotaPolicy("codex")
	bp, _ := b.QuotaPolicy("codex")
	if pp.WeeklyCredits.String() != "100" || bp.WeeklyCredits.String() != "200" || pp.LedgerPath == bp.LedgerPath || pp.AccountID == bp.AccountID {
		t.Fatalf("pool budgets or accounting identities mixed: %+v %+v", pp, bp)
	}
	if p.Clients[0].Quotas.Codex == nil || p.Clients[0].Quotas.Codex.WeeklyCredits.String() != "40" || b.Clients[0].Quotas.Codex != nil || h.cfg.Clients[0].Quotas.Codex != nil {
		t.Fatal("allocation escaped its named pool")
	}
	namedChange(t, r, http.MethodPatch, "/policies/"+personal.ID, map[string]any{"policy": map[string]any{"account-id": "business-oauth"}}, 400)
	response := policyCall(t, r, http.MethodGet, "/policies/"+personal.ID, "", 200)
	var revision string
	_ = json.Unmarshal(response["revision"], &revision)
	if revision != quotaConfigRevision(h.cfg) {
		t.Fatal("named scope returned a projected rather than global revision")
	}
	if _, err := h.authManager.Register(t.Context(), &coreauth.Auth{ID: "deepseek-connection", Provider: "deepseek", Status: coreauth.StatusActive}); err != nil {
		t.Fatal(err)
	}
	r.GET("/provider-overview", h.GetProviderOverview)
	overview := policyCall(t, r, http.MethodGet, "/provider-overview", "", 200)
	var providers []overviewProvider
	if err := json.Unmarshal(overview["providers"], &providers); err != nil {
		t.Fatal(err)
	}
	units := make(map[string]string, len(providers))
	for _, provider := range providers {
		units[provider.ID] = provider.Unit
	}
	for id, want := range map[string]string{personal.ID: "credits", business.ID: "credits", "glm-coding-plan": "points", "deepseek": "CNY"} {
		if units[id] != want {
			t.Errorf("provider %q has unit %q, want %q", id, units[id], want)
		}
	}
}

func TestNamedCodexProviderRenamePreservesIdentityAndRejectsConflicts(t *testing.T) {
	h, r := namedCodexFixture(t)
	personal := namedCreate(t, r, "personal-oauth", "Personal")
	namedBudget(t, r, personal.ID, "personal-oauth", "100")
	before, _ := h.cfg.CodexPools()
	stale := namedRevision(t, r)
	namedChange(t, r, http.MethodPatch, "/codex-oauth-providers/"+personal.ID, map[string]any{"name": "我的个人工作区"}, 200)
	after, _ := h.cfg.CodexPools()
	if !reflect.DeepEqual(before[personal.ID].ProviderQuotaPolicy, after[personal.ID].ProviderQuotaPolicy) {
		t.Fatal("rename changed accounting policy")
	}
	namedChange(t, r, http.MethodPatch, "/codex-oauth-providers/"+personal.ID, map[string]any{"expected_revision": stale, "name": "Stale"}, 409)
	namedChange(t, r, http.MethodPost, "/codex-oauth-providers", map[string]any{"connection_id": "business-oauth", "name": " 我的个人工作区 "}, 409)
	namedChange(t, r, http.MethodPost, "/codex-oauth-providers", map[string]any{"connection_id": "missing", "name": "Other"}, 409)
	namedChange(t, r, http.MethodPatch, "/codex-oauth-providers/"+personal.ID, map[string]any{"connection_id": "business-oauth", "name": "Rebind"}, 400)
}

func TestNamedCodexProviderAdoptsLegacyPoolWithoutReplacingLedger(t *testing.T) {
	h, r := namedCodexFixture(t)
	namedBudget(t, r, "codex", "business-oauth", "10")
	namedChange(t, r, http.MethodPatch, "/policies/codex", map[string]any{"clients": []any{map[string]any{"id": "owner", "policy": map[string]string{"weekly-credits": "7"}}}}, 200)
	before, _ := h.cfg.QuotaPolicy("codex")
	oldAllocation := h.cfg.Clients[0].Quotas.Codex.WeeklyCredits
	provider := namedCreate(t, r, "business-oauth", "Company Business")
	after, _ := h.cfg.QuotaPolicy("codex")
	if provider.ID != "codex" || before.AccountID != after.AccountID || before.PoolID != after.PoolID || before.LedgerPath != after.LedgerPath || before.WeeklyCredits != after.WeeklyCredits || h.cfg.Clients[0].Quotas.Codex.WeeklyCredits != oldAllocation {
		t.Fatal("naming the legacy pool replaced accounting identity or allocation")
	}
	pools, _ := h.cfg.CodexPools()
	if len(pools) != 0 {
		t.Fatal("legacy adoption duplicated its account into another pool")
	}
}

func TestNamedCodexDiscoveryOnlyListsOrdinaryOAuthCredentials(t *testing.T) {
	h, r := namedCodexFixture(t)
	for _, auth := range []*coreauth.Auth{
		{ID: "api-key-only", Provider: "codex", Status: coreauth.StatusActive, Attributes: map[string]string{"api_key": "fictional-api-key"}},
		{ID: "protected-plan", Provider: "codex", Status: coreauth.StatusActive, Attributes: map[string]string{"connection_type": "chatgpt-plan-v1"}},
	} {
		if _, err := h.authManager.Register(context.Background(), auth); err != nil {
			t.Fatal(err)
		}
	}
	response := policyCall(t, r, http.MethodGet, "/codex-oauth-providers", "", 200)
	var connections []quotaSetupConnection
	if err := json.Unmarshal(response["connections"], &connections); err != nil {
		t.Fatal(err)
	}
	if len(connections) != 2 {
		t.Fatalf("expected the two ordinary OAuth credentials, got %+v", connections)
	}
	for _, row := range connections {
		if row.ID != "personal-oauth" && row.ID != "business-oauth" {
			t.Fatalf("ineligible credential offered for naming: %s", row.ID)
		}
	}
	for _, id := range []string{"api-key-only", "protected-plan"} {
		namedChange(t, r, http.MethodPost, "/codex-oauth-providers", map[string]any{"connection_id": id, "name": "Invalid"}, 409)
	}
}

func TestNamedCodexPolicyEditsSurvivePersistedYAMLReload(t *testing.T) {
	h, r := namedCodexFixture(t)
	namedBudget(t, r, "codex", "business-oauth", "10")
	personal := namedCreate(t, r, "personal-oauth", "Personal")
	namedBudget(t, r, personal.ID, "personal-oauth", "100")
	namedChange(t, r, http.MethodPatch, "/policies/"+personal.ID, map[string]any{"clients": []any{map[string]any{"id": "owner", "policy": map[string]string{"weekly-credits": "40"}}}}, 200)
	before, err := h.cfg.CodexPools()
	if err != nil {
		t.Fatal(err)
	}
	rootBefore, _ := h.cfg.QuotaPolicy("codex")
	reload := func() {
		next, err := config.LoadConfig(h.configFilePath)
		if err != nil {
			t.Fatal(err)
		}
		h.SetConfig(next)
	}
	reload()
	namedChange(t, r, http.MethodPatch, "/codex-oauth-providers/codex", map[string]any{"name": "Business renamed after reload"}, 200)
	namedChange(t, r, http.MethodPatch, "/policies/"+personal.ID, map[string]any{"policy": map[string]string{"weekly-credits": "150"}}, 200)
	namedChange(t, r, http.MethodPatch, "/codex-oauth-providers/"+personal.ID, map[string]any{"name": "Personal renamed after reload"}, 200)
	reload()
	after, err := h.cfg.CodexPools()
	if err != nil {
		t.Fatal(err)
	}
	rootAfter, _ := h.cfg.QuotaPolicy("codex")
	old, current := before[personal.ID], after[personal.ID]
	if old.AccountID != current.AccountID || old.PoolID != current.PoolID || old.LedgerPath != current.LedgerPath || !old.CalendarValidFrom.Equal(current.CalendarValidFrom) || !old.CalendarValidUntil.Equal(current.CalendarValidUntil) {
		t.Fatal("persisted reload edits changed financial identity or calendar fields")
	}
	if current.Name != "Personal renamed after reload" || current.WeeklyCredits.String() != "150" || h.cfg.Clients[0].Quotas.CodexPools[personal.ID].WeeklyCredits.String() != "40" {
		t.Fatal("reload edits lost name, budget, or existing allocation")
	}
	if rootBefore.AccountID != rootAfter.AccountID || rootBefore.PoolID != rootAfter.PoolID || rootBefore.LedgerPath != rootAfter.LedgerPath || rootBefore.WeeklyCredits != rootAfter.WeeklyCredits {
		t.Fatal("editing nested pool changed legacy financial identity")
	}
}

func TestPluginJSONObjectNormalizesPersistedNestedTimestamp(t *testing.T) {
	var node yaml.Node
	const timestamp = "2026-11-23T09:00:01.123456789+08:00"
	if err := yaml.Unmarshal([]byte("pools:\n  personal:\n    calendar-valid-from: "+timestamp+"\n"), &node); err != nil {
		t.Fatal(err)
	}
	value, err := yamlNodeToJSONValue(node.Content[0])
	if err != nil {
		t.Fatal(err)
	}
	body := value.(map[string]any)
	restored, err := yamlNodeFromJSONObject(body)
	if err != nil {
		t.Fatalf("persisted YAML timestamp cannot cross JSON boundary: %v", err)
	}
	var decoded map[string]any
	if err := restored.Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	got := decoded["pools"].(map[string]any)["personal"].(map[string]any)["calendar-valid-from"]
	if got != timestamp {
		t.Fatalf("timestamp value changed across JSON roundtrip: %#v", got)
	}
}

func TestNamedCodexReloadKeepsBothPoliciesAppliedBeforeModelRequest(t *testing.T) {
	h, r := namedCodexFixture(t)
	namedBudget(t, r, "codex", "business-oauth", "10")
	h.cfg.Clients = append(h.cfg.Clients, config.ClientConfig{ID: "other", APIKey: "fictional-other-client"})
	personal := namedCreate(t, r, "personal-oauth", "Personal")
	h.SetQuotaPolicyState(func(context.Context, string, *config.Config) (QuotaRuntimeState, error) {
		return QuotaRuntimeState{Applied: true, Active: true}, nil
	})
	h.SetConfigReloadHook(func(_ context.Context, _ *config.Config) {
		applied, err := config.LoadConfig(h.configFilePath)
		if err != nil {
			t.Fatal(err)
		}
		h.mu.Lock()
		h.runtimeConfig = applied.CloneForRuntime()
		h.runtimeClients = applied.Clients
		h.mu.Unlock()
	})
	namedBudget(t, r, personal.ID, "personal-oauth", "10")
	namedChange(t, r, http.MethodPatch, "/policies/"+personal.ID, map[string]any{"clients": []any{map[string]any{"id": "owner", "policy": map[string]string{"weekly-credits": "4"}}}}, 200)
	for _, id := range []string{"codex", personal.ID} {
		response := policyCall(t, r, http.MethodGet, "/policies/"+id, "", 200)
		if string(response["active"]) != "true" || string(response["applied_revision"]) != string(response["revision"]) {
			t.Fatalf("policy %s is falsely unapplied before any model request: active=%s applied=%s", id, response["active"], response["applied_revision"])
		}
	}
	if h.cfg.Clients[1].Quotas.CodexPools != nil {
		t.Fatal("unallocated client retained a materialized null pool grant")
	}
	if h.cfg.Clients[0].Quotas.CodexPools[personal.ID].WeeklyCredits.String() != "4" {
		t.Fatal("allocated quota was lost while pruning null grants")
	}
}

func codexIdentityToken(workspace, member, plan string) string {
	payload, _ := json.Marshal(map[string]any{"sub": "subject-" + member, "https://api.openai.com/auth": map[string]string{"chatgpt_account_id": workspace, "chatgpt_user_id": member, "chatgpt_plan_type": plan}})
	return "e30." + base64.RawURLEncoding.EncodeToString(payload) + ".fixture"
}

func TestSameEmailOAuthConnectionsCanConfigureIndependentPrefixesAndProviders(t *testing.T) {
	h, r := namedCodexFixture(t)
	r.PATCH("/auth-files/fields", h.PatchAuthFileFields)
	for _, item := range []struct{ id, prefix, name string }{{"personal-oauth", "personal", "Personal"}, {"business-oauth", "business", "Business"}} {
		auth, _ := h.authManager.GetByID(item.id)
		auth.Label = "same@example.test"
		if _, err := h.authManager.Update(context.Background(), auth); err != nil {
			t.Fatal(err)
		}
		policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"`+item.id+`","prefix":"`+item.prefix+`"}`, http.StatusOK)
		namedCreate(t, r, item.id, item.name)
	}
	pools, _ := h.cfg.CodexPools()
	if len(pools) != 2 {
		t.Fatalf("expected separate provider identities, got %d", len(pools))
	}
}

func TestDuplicateOAuthWorkspaceAndMemberRetainsExistingProvider(t *testing.T) {
	h, r := namedCodexFixture(t)
	first := namedCreate(t, r, "personal-oauth", "First provider")
	original, _ := h.authManager.GetByID("personal-oauth")
	duplicate := original.Clone()
	duplicate.ID = "repeat-oauth"
	if _, err := h.authManager.Register(context.Background(), duplicate); err != nil {
		t.Fatal(err)
	}
	response := namedChange(t, r, http.MethodPost, "/codex-oauth-providers", map[string]any{"connection_id": "repeat-oauth", "name": "Duplicate"}, http.StatusConflict)
	if !strings.Contains(string(response["error"]), "First provider") {
		t.Fatalf("missing occupied provider: %s", response["error"])
	}
	pools, _ := h.cfg.CodexPools()
	if len(pools) != 1 || pools[first.ID].Name != "First provider" {
		t.Fatal("duplicate identity replaced original pool")
	}
}

func TestOAuthPrefixConflictNamesCurrentOwnerRegardlessOfCredentialImportOrder(t *testing.T) {
	h, r := namedCodexFixture(t)
	r.PATCH("/auth-files/fields", h.PatchAuthFileFields)
	business, _ := h.authManager.GetByID("business-oauth")
	business.CreatedAt = time.Unix(1, 0)
	if _, err := h.authManager.Update(context.Background(), business); err != nil {
		t.Fatal(err)
	}
	policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"personal-oauth","prefix":"personal"}`, 200)
	namedCreate(t, r, "personal-oauth", "Local Personal")
	policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"business-oauth","prefix":"business"}`, 200)
	namedCreate(t, r, "business-oauth", "Local Business")
	response := policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"business-oauth","prefix":"personal"}`, http.StatusConflict)
	if !strings.Contains(string(response["error"]), "Local Personal") || strings.Contains(string(response["error"]), "Local Business") {
		t.Fatalf("wrong occupied provider: %s", response["error"])
	}
	saved, _ := h.authManager.GetByID("business-oauth")
	if saved.Prefix != "business" {
		t.Fatal("rejected prefix changed saved provider")
	}
}

func TestOAuthSetupCommitsVerifiedCycleBeforeReturning(t *testing.T) {
	h, r := namedCodexFixture(t)
	t.Cleanup(func() {
		if err := helps.CloseManagedQuotaLedgers(); err != nil {
			t.Error(err)
		}
	})
	provider := namedCreate(t, r, "personal-oauth", "Immediate provider")
	auth, _ := h.authManager.GetByID("personal-oauth")
	response := namedChange(t, r, http.MethodPost, "/policies/"+provider.ID+"/preview", map[string]any{"connection_id": auth.ID}, 200)
	if string(response["verified"]) != "true" {
		t.Fatalf("target observation unverified: %s", response["reason"])
	}
	if helps.MonitoredCodexOAuth(h.cfg, auth) {
		t.Fatal("read-only preview committed an accounting cycle")
	}
	namedBudget(t, r, provider.ID, auth.ID, "10")
	if !helps.MonitoredCodexOAuth(h.cfg, auth) {
		t.Fatal("successful setup returned before the verified cycle became callable")
	}
}

func TestCodexOAuthSelectedModelsPatchRefreshAndNamespaceIsolation(t *testing.T) {
	h, r := namedCodexFixture(t)
	r.GET("/auth-files", h.ListAuthFiles)
	r.GET("/auth-files/models", h.GetAuthFileModels)
	r.POST("/auth-files/models/refresh", h.RefreshAuthFileModels)
	r.PATCH("/auth-files/fields", h.PatchAuthFileFields)

	// Wire upstream refresh & lookup hooks simulating chatgpt.com/backend-api/codex/models.
	refreshedIDs := []string{}
	catalog := []codex.CatalogModel{
		{Slug: "gpt-6.1-sol", DisplayName: "GPT-6.1-Sol", Visibility: "list", ContextWindow: 272000},
		{Slug: "gpt-6.2-sol", DisplayName: "GPT-6.2-Sol", Visibility: "list", ContextWindow: 272000},
	}
	fetchedAt := time.Date(2026, 12, 12, 5, 20, 0, 0, time.UTC)
	h.SetCodexCatalogRefreshHook(func(_ context.Context, authID string) error {
		refreshedIDs = append(refreshedIDs, authID)
		return nil
	})
	h.SetCodexCatalogLookupHook(func(authID string) ([]codex.CatalogModel, string, time.Time, bool) {
		if authID == "personal-oauth" && len(refreshedIDs) > 0 {
			return catalog, "0.114.0", fetchedAt, true
		}
		return nil, "", time.Time{}, false
	})

	// Before refresh, ?source=upstream returns static fallback models for the credential's plan.
	staticResp := policyCall(t, r, http.MethodGet, "/auth-files/models?name=personal-oauth&source=upstream", "", http.StatusOK)
	if string(staticResp["source"]) != `"static"` {
		t.Fatalf("expected static fallback before catalog refresh, got %s", staticResp["source"])
	}

	// POST /auth-files/models/refresh triggers single-account refresh and returns full upstream catalog.
	refreshResp := namedChange(t, r, http.MethodPost, "/auth-files/models/refresh", map[string]any{"name": "personal-oauth"}, http.StatusOK)
	if len(refreshedIDs) != 1 || refreshedIDs[0] != "personal-oauth" {
		t.Fatalf("expected single-account refresh for personal-oauth, got %v", refreshedIDs)
	}
	if string(refreshResp["release_version"]) != `"0.114.0"` {
		t.Fatalf("expected release_version 0.114.0, got %s", refreshResp["release_version"])
	}
	var refreshedModels []map[string]any
	if err := json.Unmarshal(refreshResp["models"], &refreshedModels); err != nil || len(refreshedModels) != 2 {
		t.Fatalf("expected 2 refreshed upstream models, got %s err=%v", refreshResp["models"], err)
	}

	// Reject invalid selected_models payloads (wrong type, nested, commas, spaces, empty entry).
	policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"personal-oauth","selected_models":"not-a-list"}`, http.StatusBadRequest)
	policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"personal-oauth","selected_models":[123]}`, http.StatusBadRequest)
	policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"personal-oauth","selected_models.nested":"bad"}`, http.StatusBadRequest)
	policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"personal-oauth","selected_models":["gpt-6.1-sol,gpt-6.2-sol"]}`, http.StatusBadRequest)
	policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"personal-oauth","selected_models":["gpt 6.1"]}`, http.StatusBadRequest)
	policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"personal-oauth","selected_models":[""]}`, http.StatusBadRequest)

	// Register live models into GlobalRegistry to verify namespace checks evaluate the replacement's NEW selected_models,
	// not pre-update registry models.
	reg := registry.GetGlobalRegistry()
	reg.RegisterClient("personal-oauth", "codex", []*registry.ModelInfo{{ID: "gpt-6.1-sol"}, {ID: "gpt-6.2-sol"}})
	reg.RegisterClient("business-oauth", "codex", []*registry.ModelInfo{{ID: "biz-gpt-6.1-sol"}, {ID: "biz-gpt-6.2-sol"}})
	t.Cleanup(func() {
		reg.UnregisterClient("personal-oauth")
		reg.UnregisterClient("business-oauth")
	})

	// Two prefix-less Codex OAuth providers with disjoint selected_models do not collide in namespace validation.
	policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"personal-oauth","selected_models":[" gpt-6.1-sol ","GPT-6.1-SOL"]}`, http.StatusOK)
	reg.RegisterClient("personal-oauth", "codex", []*registry.ModelInfo{{ID: "gpt-6.1-sol"}})
	namedCreate(t, r, "personal-oauth", "Personal Selected")
	policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"business-oauth","prefix":"","selected_models":["gpt-6.2-sol"]}`, http.StatusOK)
	reg.RegisterClient("business-oauth", "codex", []*registry.ModelInfo{{ID: "gpt-6.2-sol"}})
	namedCreate(t, r, "business-oauth", "Business Selected")
	conflict := policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"business-oauth","model_aliases":[{"name":"gpt-6.2-sol","alias":"GPT-6.1-SOL"}]}`, http.StatusConflict)
	if !strings.Contains(string(conflict["error"]), "Personal Selected") {
		t.Fatalf("wrong owner %s", conflict["error"])
	}
	policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"business-oauth","model_aliases":[{"name":"gpt-6.2-sol","alias":"writer"}]}`, http.StatusOK)

	// Updating prefix-less business-oauth to include personal-oauth's gpt-6.1-sol must be rejected as 409 Conflict.
	policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"business-oauth","selected_models":["gpt-6.1-sol","gpt-6.2-sol"]}`, http.StatusConflict)

	savedPersonal, _ := h.authManager.GetByID("personal-oauth")
	if savedPersonal.Attributes["selected_models"] != "gpt-6.1-sol" {
		t.Fatalf("expected normalized attribute selected_models=gpt-6.1-sol, got %q", savedPersonal.Attributes["selected_models"])
	}

	// Clearing selected_models with empty array deletes metadata & attribute (restores legacy all-upstream default).
	policyCall(t, r, http.MethodPatch, "/auth-files/fields", `{"name":"business-oauth","prefix":"biz","selected_models":[]}`, http.StatusOK)
	savedBusiness, _ := h.authManager.GetByID("business-oauth")
	if _, exists := savedBusiness.Metadata["selected_models"]; exists {
		t.Fatalf("expected selected_models metadata deleted on empty list, got %#v", savedBusiness.Metadata["selected_models"])
	}
	if _, exists := savedBusiness.Attributes["selected_models"]; exists {
		t.Fatalf("expected selected_models attribute deleted on empty list, got %q", savedBusiness.Attributes["selected_models"])
	}
}
