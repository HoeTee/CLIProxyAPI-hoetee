package management

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func quotaSetupFixture(t *testing.T) (*Handler, *gin.Engine, string, time.Time) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	raw := "auth-dir: " + filepath.ToSlash(filepath.Join(dir, "auths")) + "\nclients:\n  - id: owner\n    api-key: local-client-test-secret\nplugins:\n  enabled: false\n  configs: {}\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	manager := coreauth.NewManager(nil, nil, nil)
	for _, entry := range []struct {
		id       string
		disabled bool
	}{{"setup-glm", false}, {"setup-disabled", true}} {
		auth := &coreauth.Auth{ID: entry.id, Provider: "glm-coding-plan", Label: "GLM account", Disabled: entry.disabled,
			Status: coreauth.StatusActive, Attributes: map[string]string{"api_key": "local-upstream-test-secret", "base_url": "https://open.bigmodel.cn/api/coding/paas/v4"}}
		if _, err := manager.Register(context.Background(), auth); err != nil {
			t.Fatal(err)
		}
		registry.GetGlobalRegistry().RegisterClient(auth.ID, "glm-coding-plan", []*registry.ModelInfo{{ID: "glm-5.3"}, {ID: "glm-5.3-flash"}})
		id := auth.ID
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id) })
	}
	reset := time.Now().UTC().Truncate(time.Second).Add(72 * time.Hour)
	helps.RegisterManagedUpstreamRefresher("glm-coding-plan", func(_ context.Context, _ *config.Config, _ *coreauth.Auth, policy config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		five, weekly := quotameter.Amount(28000*quotameter.Scale), quotameter.Amount(90000*quotameter.Scale)
		return helps.ManagedUpstreamState{Provider: "glm-coding-plan", AccountID: policy.AccountID, PoolID: policy.PoolID,
			Source: "isolated-test-adapter", ObservedAt: time.Now().UTC(), WeeklyReset: reset, Allowed: true,
			FiveHourCapacity: &five, WeeklyCapacity: &weekly}, nil
	})
	t.Cleanup(func() {
		helps.RegisterManagedUpstreamRefresher("glm-coding-plan", nil)
		_ = helps.CloseManagedQuotaLedgers()
	})
	h := NewHandler(cfg, path, manager)
	h.SetConfigReloadHook(func(_ context.Context, next *config.Config) { h.SetConfig(next) })
	h.SetQuotaPolicyState(func(context.Context, string, *config.Config) (QuotaRuntimeState, error) {
		return QuotaRuntimeState{Applied: true, Active: false, Reason: "isolated fixture; no upstream inference"}, nil
	})
	router := gin.New()
	router.GET("/policies/:provider", h.GetProviderQuotaPolicy)
	router.PATCH("/policies/:provider", h.PatchProviderQuotaPolicy)
	router.GET("/policies/:provider/connections", h.GetProviderQuotaConnections)
	router.POST("/policies/:provider/preview", h.PreviewProviderQuotaConnection)
	router.POST("/policies/:provider/setup", h.SetupProviderQuota)
	return h, router, path, reset
}

func setupRequest(t *testing.T, router *gin.Engine, suffix string, body any, status int) map[string]json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return policyCall(t, router, http.MethodPost, "/policies/glm-coding-plan/"+suffix, string(raw), status)
}

func setupBody(t *testing.T, router *gin.Engine) map[string]any {
	t.Helper()
	return map[string]any{"expected_revision": policyRevision(t, router, "glm-coding-plan"), "connection_id": "setup-glm"}
}

func TestQuotaSetupConnectionsHideCredentials(t *testing.T) {
	_, router, _, _ := quotaSetupFixture(t)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/policies/glm-coding-plan/connections", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("discovery status %d: %s", rec.Code, rec.Body.String())
	}
	for _, forbidden := range []string{"local-upstream-test-secret", "local-client-test-secret", "base_url", "api_key", "Authorization"} {
		if strings.Contains(rec.Body.String(), forbidden) {
			t.Fatalf("discovery exposed %s", forbidden)
		}
	}
	var response struct {
		Connections []quotaSetupConnection `json:"connections"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Connections) != 2 || len(response.Connections[0].Models) != 2 {
		t.Fatalf("missing registered connection or models: %+v", response)
	}
	disabled := 0
	for _, item := range response.Connections {
		if item.Disabled {
			disabled++
		}
	}
	if disabled != 1 {
		t.Fatal("disabled connection state was lost")
	}
}

func TestQuotaSetupConnectionsHaveDistinctStableLabels(t *testing.T) {
	h, _, _, _ := quotaSetupFixture(t)
	if _, err := h.authManager.Register(context.Background(), &coreauth.Auth{
		ID: "setup-reserved-label", Provider: "glm-coding-plan", Label: "GLM account · 连接 1", Status: coreauth.StatusActive,
	}); err != nil {
		t.Fatal(err)
	}
	first := quotaSetupConnections(h.cfg, h.authManager, "glm-coding-plan")
	second := quotaSetupConnections(h.cfg, h.authManager, "glm-coding-plan")
	labels := map[string]bool{}
	for i, row := range first {
		if labels[row.Label] {
			t.Fatalf("duplicate visible connection label %q", row.Label)
		}
		labels[row.Label] = true
		if row.ID != second[i].ID || row.Label != second[i].Label {
			t.Fatal("connection labels were not stable across reads")
		}
		if strings.Contains(row.Label, row.ID) || strings.Contains(row.Label, "local-upstream-test-secret") {
			t.Fatal("connection label exposed an internal ID or credential")
		}
		if row.ID == "setup-reserved-label" && row.Label != "GLM account · 连接 1" {
			t.Fatal("a distinct configured label was overwritten")
		}
	}
	if len(labels) != 3 {
		t.Fatal("connection choices were lost")
	}
}

func TestQuotaSetupCanonicalModelsMatchSelectedExecution(t *testing.T) {
	h, router, _, _ := quotaSetupFixture(t)
	h.cfg.OpenAICompatibility = []config.OpenAICompatibility{
		{Name: "glm-coding-plan", BaseURL: "https://open.bigmodel.cn/api/coding/paas/v4", Models: []config.OpenAICompatibilityModel{{Name: "glm-5.3", Alias: "team-glm"}, {Name: "glm-5.3-flash", Alias: "team-glm"}}},
		{Name: "other-glm", Models: []config.OpenAICompatibilityModel{{Name: "other-upstream-model", Alias: "foreign-glm"}}},
	}
	auth, _ := h.authManager.GetByID("setup-glm")
	auth.Provider, auth.Prefix = "openai-compatible-glm-coding-plan", "team"
	auth.Attributes["source"] = "config:glm-coding-plan[local-test]"
	auth.Attributes["config_index"] = "0"
	auth.Attributes["compat_name"] = "glm-coding-plan"
	auth.Attributes["provider_key"] = "openai-compatible-glm-coding-plan"
	if _, err := h.authManager.Update(context.Background(), auth); err != nil {
		t.Fatal(err)
	}
	h.authManager.SetConfig(h.cfg)
	registry.GetGlobalRegistry().RegisterClient(auth.ID, "glm-coding-plan", []*registry.ModelInfo{{ID: "team-team-glm", MetadataModelID: "glm-5.3"}})
	choices := quotaSetupConnections(h.cfg, h.authManager, "glm-coding-plan")
	for _, choice := range choices {
		if choice.ID == auth.ID && (len(choice.Models) != 2 || choice.Models[0] != "glm-5.3" || choice.Models[1] != "glm-5.3-flash") {
			t.Fatalf("discovery exposed aliases instead of canonical execution choices: %v", choice.Models)
		}
	}
	body := setupBody(t, router)
	body["allowed_models"] = []string{"team-team-glm"}
	setupRequest(t, router, "setup", body, http.StatusOK)
	policy, err := h.cfg.QuotaPolicy("glm-coding-plan")
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{}
	for _, model := range policy.AllowedModels {
		allowed[model] = true
	}
	if len(allowed) != 2 || allowed["team-team-glm"] {
		t.Fatalf("public alias was not normalized: %v", policy.AllowedModels)
	}
	for i := 0; i < 2; i++ {
		executed := h.authManager.ResolveExecutionModel(auth, "team-team-glm")
		if !allowed[executed] {
			t.Fatalf("configured allowlist rejects actual selected execution model %q", executed)
		}
	}
	body = setupBody(t, router)
	body["allowed_models"] = []string{"glm-5.3"}
	setupRequest(t, router, "setup", body, http.StatusOK)
	policy, _ = h.cfg.QuotaPolicy("glm-coding-plan")
	if len(policy.AllowedModels) != 2 || policy.AllowedModels[0] != "glm-5.3" {
		t.Fatal("legacy allowed_models must not override the connection model scope")
	}
	body = setupBody(t, router)
	body["allowed_models"] = []string{"other-upstream-model"}
	setupRequest(t, router, "setup", body, http.StatusBadRequest)
}

func TestQuotaSetupPreviewDoesNotSaveOrBind(t *testing.T) {
	h, router, path, reset := quotaSetupFixture(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	revision := quotaConfigRevision(h.cfg)
	response := setupRequest(t, router, "preview", map[string]any{"connection_id": "setup-glm"}, http.StatusOK)
	if string(response["verified"]) != "true" {
		t.Fatalf("preview was not verified: %s", response["reason"])
	}
	var capacity map[string]string
	if err := json.Unmarshal(response["capacity"], &capacity); err != nil || capacity["five-hour-points"] != "28000" || capacity["weekly-points"] != "90000" {
		t.Fatalf("incorrect capacity %s: %v", response["capacity"], err)
	}
	var returnedReset time.Time
	if json.Unmarshal(response["weekly_reset"], &returnedReset) != nil || !returnedReset.Equal(reset) {
		t.Fatal("upstream boundary was not preserved")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || quotaConfigRevision(h.cfg) != revision {
		t.Fatal("preview changed configuration")
	}
	if _, err := os.Stat(h.cfg.AuthDir); !os.IsNotExist(err) {
		t.Fatalf("preview created binding files: %v", err)
	}
}

func TestQuotaPreviewReadsTargetCredentialWithoutRebindingExistingPool(t *testing.T) {
	h, router, path, _ := quotaSetupFixture(t)
	setupRequest(t, router, "setup", setupBody(t, router), http.StatusOK)
	if _, err := h.authManager.Register(context.Background(), &coreauth.Auth{ID: "other-glm", Provider: "glm-coding-plan", Status: coreauth.StatusActive}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	response := setupRequest(t, router, "preview", map[string]any{"connection_id": "other-glm"}, http.StatusOK)
	if string(response["verified"]) != "true" || string(response["connection_id"]) != `"other-glm"` {
		t.Fatalf("wrong target preview: %v", response)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("preview changed saved pool")
	}
	p, _ := h.cfg.QuotaPolicy("glm-coding-plan")
	if p.AccountID != "setup-glm" {
		t.Fatal("preview rebound existing pool")
	}
	body := setupBody(t, router)
	body["connection_id"] = "other-glm"
	setupRequest(t, router, "setup", body, http.StatusConflict)
}

func TestQuotaSetupDerivesDefaultsAndPreservesInactiveState(t *testing.T) {
	h, router, path, reset := quotaSetupFixture(t)
	response := setupRequest(t, router, "setup", setupBody(t, router), http.StatusOK)
	if string(response["active"]) != "false" || len(response["saved_revision"]) == 0 {
		t.Fatal("saved setup incorrectly claimed live activation")
	}
	p, err := h.cfg.QuotaPolicy("glm-coding-plan")
	if err != nil {
		t.Fatal(err)
	}
	if p.AccountID != "setup-glm" || p.PoolID == "" || p.LedgerPath == "" || p.Reservation <= 0 || p.AccountProtection.StateTTLSeconds != 60 || !p.Enabled || !h.cfg.Plugins.Enabled {
		t.Fatalf("internal defaults not derived: %+v", p)
	}
	if p.FiveHourPoints.String() != "28000" || p.WeeklyPoints.String() != "90000" || len(p.AllowedModels) != 2 || !p.WeeklyAnchor.Equal(reset.Add(-7*24*time.Hour)) {
		t.Fatal("package capacity, models or verified weekly boundary changed")
	}
	loaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	loadedPolicy, err := loaded.QuotaPolicy("glm-coding-plan")
	if err != nil || loadedPolicy.AccountID != p.AccountID || loadedPolicy.LedgerPath != p.LedgerPath {
		t.Fatalf("setup was not durably saved: %v", err)
	}
}

func TestQuotaSetupValidatesConnectionRevisionCapsAndModels(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(map[string]any)
		status int
	}{
		{"forged connection", func(body map[string]any) { body["connection_id"] = "foreign-account" }, http.StatusConflict},
		{"disabled connection", func(body map[string]any) { body["connection_id"] = "setup-disabled" }, http.StatusConflict},
		{"stale revision", func(body map[string]any) { body["expected_revision"] = "stale" }, http.StatusConflict},
		{"invalid precision", func(body map[string]any) { body["limits"] = map[string]string{"five-hour-points": "28000.0000000001"} }, http.StatusBadRequest},
		{"zero ceiling", func(body map[string]any) { body["limits"] = map[string]string{"weekly-points": "0"} }, http.StatusBadRequest},
		{"unknown ceiling", func(body map[string]any) { body["limits"] = map[string]string{"weekly-usd": "1"} }, http.StatusBadRequest},
		{"forged capacity", func(body map[string]any) { body["capacity"] = map[string]string{"weekly-points": "999999"} }, http.StatusBadRequest},
		{"unregistered model", func(body map[string]any) { body["allowed_models"] = []string{"foreign-model"} }, http.StatusBadRequest},
		{"duplicate model", func(body map[string]any) { body["allowed_models"] = []string{"glm-5.3", "glm-5.3"} }, http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			h, router, _, _ := quotaSetupFixture(t)
			before := quotaConfigRevision(h.cfg)
			body := setupBody(t, router)
			test.change(body)
			setupRequest(t, router, "setup", body, test.status)
			if quotaConfigRevision(h.cfg) != before {
				t.Fatal("rejected setup changed configuration")
			}
		})
	}
}

func TestQuotaSetupRechecksRevisionAfterUpstreamRead(t *testing.T) {
	h, router, _, reset := quotaSetupFixture(t)
	helps.RegisterManagedUpstreamRefresher("glm-coding-plan", func(_ context.Context, _ *config.Config, _ *coreauth.Auth, p config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		h.mu.Lock()
		h.cfg.Host = "127.0.0.2"
		h.mu.Unlock()
		amount := quotameter.Amount(100 * quotameter.Scale)
		return helps.ManagedUpstreamState{Provider: "glm-coding-plan", AccountID: p.AccountID, PoolID: p.PoolID,
			Source: "isolated-test-adapter", ObservedAt: time.Now(), WeeklyReset: reset, Allowed: true,
			FiveHourCapacity: &amount, WeeklyCapacity: &amount}, nil
	})
	setupRequest(t, router, "setup", setupBody(t, router), http.StatusConflict)
	if h.cfg.Host != "127.0.0.2" || len(h.cfg.Plugins.Configs) != 0 {
		t.Fatal("setup overwrote a configuration change made during the upstream read")
	}
}

func TestQuotaSetupLowerCapsAndOldPolicyAPI(t *testing.T) {
	h, router, _, _ := quotaSetupFixture(t)
	body := setupBody(t, router)
	body["limits"] = map[string]string{"five-hour-points": "100", "weekly-points": "200"}
	body["allowed_models"] = []string{"glm-5.3"}
	setupRequest(t, router, "setup", body, http.StatusOK)
	p, _ := h.cfg.QuotaPolicy("glm-coding-plan")
	if p.FiveHourPoints.String() != "100" || p.WeeklyPoints.String() != "200" || len(p.AllowedModels) != 1 {
		t.Fatal("lower ceilings or selected model were not applied")
	}
	revision := policyRevision(t, router, "glm-coding-plan")
	raw, _ := json.Marshal(map[string]any{"expected_revision": revision, "policy": map[string]string{"weekly-points": "150"}})
	policyCall(t, router, http.MethodPatch, "/policies/glm-coding-plan", string(raw), http.StatusOK)
	p, _ = h.cfg.QuotaPolicy("glm-coding-plan")
	if p.WeeklyPoints.String() != "150" {
		t.Fatal("existing manual policy API regressed")
	}
}

func TestQuotaSetupUnknownUpstreamDoesNotSave(t *testing.T) {
	h, router, _, _ := quotaSetupFixture(t)
	helps.RegisterManagedUpstreamRefresher("glm-coding-plan", func(context.Context, *config.Config, *coreauth.Auth, config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		return helps.ManagedUpstreamState{}, errors.New("verified quota adapter unavailable")
	})
	before := quotaConfigRevision(h.cfg)
	preview := setupRequest(t, router, "preview", map[string]any{"connection_id": "setup-glm"}, http.StatusOK)
	if string(preview["verified"]) != "false" || string(preview["capacity"]) != "{}" {
		t.Fatal("unknown upstream state invented capacities")
	}
	setupRequest(t, router, "setup", setupBody(t, router), http.StatusConflict)
	if quotaConfigRevision(h.cfg) != before {
		t.Fatal("unknown upstream state changed configuration")
	}
}

func TestQuotaSetupMissingCapacityAndStaleEvidenceRemainUnavailable(t *testing.T) {
	for _, stale := range []bool{false, true} {
		name := "missing capacity"
		if stale {
			name = "stale evidence"
		}
		t.Run(name, func(t *testing.T) {
			h, router, _, reset := quotaSetupFixture(t)
			helps.RegisterManagedUpstreamRefresher("glm-coding-plan", func(_ context.Context, _ *config.Config, _ *coreauth.Auth, p config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
				state := helps.ManagedUpstreamState{Provider: "glm-coding-plan", AccountID: p.AccountID, PoolID: p.PoolID,
					Source: "isolated-test-adapter", ObservedAt: time.Now().UTC(), WeeklyReset: reset, Allowed: true}
				if stale {
					amount := quotameter.Amount(100 * quotameter.Scale)
					state.FiveHourCapacity, state.WeeklyCapacity = &amount, &amount
					state.ObservedAt = time.Now().Add(-time.Hour)
				}
				return state, nil
			})
			before := quotaConfigRevision(h.cfg)
			preview := setupRequest(t, router, "preview", map[string]any{"connection_id": "setup-glm"}, http.StatusOK)
			if string(preview["verified"]) != "false" || string(preview["capacity"]) != "{}" {
				t.Fatal("missing capacity or stale evidence appeared usable")
			}
			setupRequest(t, router, "setup", setupBody(t, router), http.StatusConflict)
			if quotaConfigRevision(h.cfg) != before {
				t.Fatal("unverified setup changed configuration")
			}
		})
	}
}

func TestQuotaSetupRejectsExistingLegacyResponsibility(t *testing.T) {
	h, router, path, _ := quotaSetupFixture(t)
	legacyPath := filepath.Join(t.TempDir(), "legacy.ndjson")
	if err := os.WriteFile(legacyPath, []byte("legacy-financial-responsibility\n"), 0600); err != nil {
		t.Fatal(err)
	}
	settings := map[string]any{"enabled": false, "five-hour-points": "100", "weekly-points": "200", "allowed-models": []any{"glm-5.3"}, "storage": map[string]any{"path": legacyPath}}
	node, err := yamlNodeFromJSONObject(settings)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := pluginInstanceConfigFromNode(node)
	if err != nil {
		t.Fatal(err)
	}
	ensurePluginConfigMap(h.cfg)
	h.cfg.Plugins.Configs["glm-key-quota"] = entry
	h.runtimeConfig = h.cfg.CloneForRuntime()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	resp := setupRequest(t, router, "setup", setupBody(t, router), http.StatusConflict)
	if string(resp["code"]) != `"quota.binding_conflict"` {
		t.Fatalf("expected quota.binding_conflict code on legacy ledger conflict, got %s", resp["code"])
	}
	if !strings.Contains(string(resp["error"]), "previous ledger is nonempty") {
		t.Fatalf("expected legacy ledger error detail, got %s", resp["error"])
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("legacy responsibility rejection changed saved configuration")
	}
	content, err := os.ReadFile(legacyPath)
	if err != nil || string(content) != "legacy-financial-responsibility\n" {
		t.Fatal("legacy responsibility was changed")
	}
}

func TestQuotaSetupPreservesExistingJournalBinding(t *testing.T) {
	h, router, _, _ := quotaSetupFixture(t)
	setupRequest(t, router, "setup", setupBody(t, router), http.StatusOK)
	p, _ := h.cfg.QuotaPolicy("glm-coding-plan")
	path := filepath.Join(t.TempDir(), "existing.ndjson")
	if err := os.WriteFile(path, []byte("existing-financial-responsibility\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p.LedgerPath = path
	p.PoolID = "existing-package-pool"
	if err := quotaSetupSetPolicy(h.cfg, "glm-key-quota", p); err != nil {
		t.Fatal(err)
	}
	h.runtimeConfig = h.cfg.CloneForRuntime()
	setupRequest(t, router, "setup", setupBody(t, router), http.StatusOK)
	updated, _ := h.cfg.QuotaPolicy("glm-coding-plan")
	if updated.PoolID != p.PoolID || updated.LedgerPath != path || updated.AccountID != p.AccountID {
		t.Fatal("existing binding was replaced")
	}
	manager := h.authManager
	if _, err := manager.Register(context.Background(), &coreauth.Auth{ID: "replacement", Provider: "glm-coding-plan", Status: coreauth.StatusActive}); err != nil {
		t.Fatal(err)
	}
	body := setupBody(t, router)
	body["connection_id"] = "replacement"
	setupRequest(t, router, "setup", body, http.StatusConflict)
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "existing-financial-responsibility\n" {
		t.Fatal("existing journal was changed")
	}
}

func codexSetupFixture(t *testing.T, verified bool) (*Handler, *gin.Engine, time.Time) {
	t.Helper()
	h, router, _, reset := quotaSetupFixture(t)
	if _, err := h.authManager.Register(context.Background(), &coreauth.Auth{ID: "setup-codex", Provider: "codex", Label: "Codex account", Status: coreauth.StatusActive}); err != nil {
		t.Fatal(err)
	}
	helps.RegisterManagedUpstreamRefresher("codex", func(_ context.Context, _ *config.Config, _ *coreauth.Auth, p config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		if !verified {
			return helps.ManagedUpstreamState{}, errors.New("no verified read-only quota adapter is available for this connection")
		}
		return helps.ManagedUpstreamState{Provider: "codex", AccountID: p.AccountID, PoolID: p.PoolID,
			Source: "isolated-codex-status", ObservedAt: time.Now().UTC(), WeeklyReset: reset, Allowed: true, UsedPercent: 42, WeeklyUsedPercent: "41.25"}, nil
	})
	t.Cleanup(func() { helps.RegisterManagedUpstreamRefresher("codex", nil) })
	return h, router, reset
}

func codexSetupCall(t *testing.T, router *gin.Engine, suffix string, extra map[string]any, status int) map[string]json.RawMessage {
	t.Helper()
	body := map[string]any{"connection_id": "setup-codex"}
	if suffix == "setup" {
		body["expected_revision"] = policyRevision(t, router, "codex")
	}
	for key, value := range extra {
		body[key] = value
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return policyCall(t, router, http.MethodPost, "/policies/codex/"+suffix, string(raw), status)
}

func TestQuotaSetupCodexUsesManualWeeklyBudgetWithPercentOnlyStatus(t *testing.T) {
	h, router, _ := codexSetupFixture(t, true)
	preview := codexSetupCall(t, router, "preview", nil, http.StatusOK)
	if string(preview["verified"]) != "true" || string(preview["manual_budget_required"]) != "true" || string(preview["capacity"]) != "{}" {
		t.Fatalf("Codex percentage became an inferred Credits total: %+v", preview)
	}
	if string(preview["weekly_used_percent"]) != `"41.25"` {
		t.Fatalf("unexpected official weekly percentage: %s", preview["weekly_used_percent"])
	}
	response := codexSetupCall(t, router, "setup", map[string]any{"limits": map[string]string{"weekly-credits": "123.456789123"}}, http.StatusOK)
	if string(response["upstream_verified"]) != "true" || string(response["manual_budget_required"]) != "true" {
		t.Fatal("manual budget and verified status were not distinguished")
	}
	p, err := h.cfg.QuotaPolicy("codex")
	if err != nil || p.WeeklyCredits.String() != "123.456789123" || !p.WeeklyAnchor.IsZero() {
		t.Fatalf("budget changed or monitored period was written into config: %v", err)
	}
	if string(response["active"]) != "false" {
		t.Fatal("saving a budget incorrectly activated the isolated account")
	}
	capacity := quotameter.Amount(quotameter.Scale)
	if len(quotaSetupCapacity("codex", helps.ManagedUpstreamState{WeeklyCapacity: &capacity, UsedPercent: 42})) != 0 {
		t.Fatal("Codex preview exposed an upstream Credits total")
	}
}

func TestQuotaSetupCodexFreeUsesLocalWeekWithoutInventingUpstreamReset(t *testing.T) {
	h, router, _ := codexSetupFixture(t, false)
	auth, _ := h.authManager.GetByID("setup-codex")
	auth.Attributes = map[string]string{"plan_type": "free"}
	auth.Metadata = map[string]any{"access_token": "fixture-token", "account_id": "fixture-workspace"}
	if _, err := h.authManager.Update(context.Background(), auth); err != nil {
		t.Fatal(err)
	}
	var pool string
	helps.RegisterManagedUpstreamRefresher("codex", func(_ context.Context, _ *config.Config, _ *coreauth.Auth, p config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		pool = p.PoolID
		return helps.ManagedUpstreamState{Provider: "codex", AccountID: p.AccountID, PoolID: p.PoolID,
			Source: "https://chatgpt.com/backend-api/wham/usage", ObservedAt: time.Now().UTC(), Allowed: true,
			CodexNoWeeklyWindow: true, QuotaScope: "fixture-workspace"}, nil
	})
	t.Cleanup(func() {
		helps.InvalidateManagedUpstreamState("codex", auth.ID, pool)
		if err := helps.CloseManagedQuotaLedgers(); err != nil {
			t.Error(err)
		}
	})
	preview := codexSetupCall(t, router, "preview", nil, http.StatusOK)
	if string(preview["verified"]) != "true" || string(preview["codex_no_weekly_window"]) != "true" || string(preview["weekly_reset"]) != "null" {
		t.Fatalf("Free status or reset was displayed incorrectly: %+v", preview)
	}
	response := codexSetupCall(t, router, "setup", map[string]any{"limits": map[string]string{"weekly-credits": "20"}}, http.StatusOK)
	if string(response["upstream_verified"]) != "true" || string(response["reason_code"]) == `"quota.not_ready"` && strings.Contains(string(response["reason"]), "本地统计周期尚未就绪") {
		t.Fatalf("Free quota could not be saved: %+v", response)
	}
	if !helps.MonitoredCodexOAuth(h.cfg, auth) {
		t.Fatal("saved Free connection cannot use managed admission")
	}
}

func TestQuotaSetupCodexUnverifiedStatusSavesWithoutInventedEvidence(t *testing.T) {
	h, router, reset := codexSetupFixture(t, false)
	auth, _ := h.authManager.GetByID("setup-codex")
	p, err := quotaSetupPolicy(h.cfg, "codex", "codex-key-quota", auth)
	if err != nil {
		t.Fatal(err)
	}
	if err := helps.ObserveManagedUpstreamState(helps.ManagedUpstreamState{Provider: "codex", AccountID: p.AccountID, PoolID: p.PoolID,
		Source: "earlier-account-status", ObservedAt: time.Now().Add(-time.Second), WeeklyReset: reset, Allowed: true}); err != nil {
		t.Fatal(err)
	}
	preview := codexSetupCall(t, router, "preview", nil, http.StatusOK)
	if string(preview["verified"]) != "false" || string(preview["manual_budget_required"]) != "true" || string(preview["capacity"]) != "{}" {
		t.Fatal("unsupported account status appeared verified")
	}
	response := codexSetupCall(t, router, "setup", map[string]any{"limits": map[string]string{"weekly-credits": "500"}}, http.StatusOK)
	if string(response["active"]) != "false" || string(response["upstream_verified"]) != "false" || len(response["saved_revision"]) == 0 {
		t.Fatal("unverified manual save was rejected or claimed activation")
	}
	p, err = h.cfg.QuotaPolicy("codex")
	if err != nil || p.WeeklyCredits.String() != "500" || !p.WeeklyAnchor.IsZero() {
		t.Fatal("manual save invented a weekly boundary or changed the requested budget")
	}
	if _, exists := visibleQuotaPolicy(h.cfg, "codex-key-quota")["weekly-anchor"]; exists {
		t.Fatal("an unknown weekly anchor was persisted")
	}
	view, err := helps.ReadManagedQuotaState("codex", h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	upstream, ok := view.Upstream.(helps.ManagedUpstreamState)
	if !ok || !upstream.ObservedAt.IsZero() || upstream.Source != "" || upstream.Allowed {
		t.Fatal("unverified manual save retained or fabricated upstream permission")
	}
}

func TestQuotaSetupCodexRequiresExplicitPositiveWeeklyCredits(t *testing.T) {
	for _, limits := range []map[string]string{nil, {}, {"weekly-credits": "0"}, {"weekly-credits": "-1"}, {"weekly-credits": "1.0000000001"}, {"monthly-credits": "100"}} {
		t.Run(fmt.Sprint(limits), func(t *testing.T) {
			h, router, _ := codexSetupFixture(t, false)
			before := quotaConfigRevision(h.cfg)
			codexSetupCall(t, router, "setup", map[string]any{"limits": limits}, http.StatusBadRequest)
			if quotaConfigRevision(h.cfg) != before {
				t.Fatal("invalid manual Credits changed configuration")
			}
		})
	}
}

func TestQuotaSetupCodexPreservesBindingAndOldManualAPI(t *testing.T) {
	h, router, _ := codexSetupFixture(t, true)
	codexSetupCall(t, router, "setup", map[string]any{"limits": map[string]string{"weekly-credits": "100"}}, http.StatusOK)
	p, _ := h.cfg.QuotaPolicy("codex")
	ledger := filepath.Join(t.TempDir(), "codex-existing.ndjson")
	if err := os.WriteFile(ledger, []byte("existing-codex-responsibility\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p.LedgerPath, p.PoolID = ledger, "existing-codex-pool"
	if err := quotaSetupSetPolicy(h.cfg, "codex-key-quota", p); err != nil {
		t.Fatal(err)
	}
	h.runtimeConfig = h.cfg.CloneForRuntime()
	helps.RegisterManagedUpstreamRefresher("codex", func(context.Context, *config.Config, *coreauth.Auth, config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		return helps.ManagedUpstreamState{}, errors.New("upstream status unavailable")
	})
	codexSetupCall(t, router, "setup", map[string]any{"limits": map[string]string{"weekly-credits": "200"}}, http.StatusOK)
	updated, _ := h.cfg.QuotaPolicy("codex")
	if updated.AccountID != p.AccountID || updated.PoolID != p.PoolID || updated.LedgerPath != ledger || !updated.WeeklyAnchor.Equal(p.WeeklyAnchor) {
		t.Fatal("unverified budget save replaced an existing binding or anchor")
	}
	if _, err := h.authManager.Register(context.Background(), &coreauth.Auth{ID: "other-codex", Provider: "codex", Status: coreauth.StatusActive}); err != nil {
		t.Fatal(err)
	}
	codexSetupCall(t, router, "setup", map[string]any{"connection_id": "other-codex", "limits": map[string]string{"weekly-credits": "200"}}, http.StatusConflict)
	raw, _ := json.Marshal(map[string]any{"expected_revision": policyRevision(t, router, "codex"), "policy": map[string]string{"weekly-credits": "250"}})
	policyCall(t, router, http.MethodPatch, "/policies/codex", string(raw), http.StatusOK)
	updated, _ = h.cfg.QuotaPolicy("codex")
	if updated.WeeklyCredits.String() != "250" {
		t.Fatal("existing manual policy API stopped accepting weekly Credits")
	}
	content, err := os.ReadFile(ledger)
	if err != nil || string(content) != "existing-codex-responsibility\n" {
		t.Fatal("Codex financial responsibility changed")
	}
}

func TestQuotaSetupCodexManualBudgetWarnsAboutAllocationSum(t *testing.T) {
	h, router, _ := codexSetupFixture(t, false)
	codexSetupCall(t, router, "setup", map[string]any{"limits": map[string]string{"weekly-credits": "100"}}, http.StatusOK)
	h.cfg.Clients[0].Quotas.Codex = &config.CodexClientQuota{WeeklyCredits: quotameter.Amount(50 * quotameter.Scale)}
	response := codexSetupCall(t, router, "setup", map[string]any{"limits": map[string]string{"weekly-credits": "40"}}, http.StatusOK)
	p, _ := h.cfg.QuotaPolicy("codex")
	assessment := decodeQuotaAssessment(t, response)
	if p.WeeklyCredits.String() != "40" || len(assessment.Warnings) != 1 ||
		assessment.Warnings[0].Code != "quota.allocations_exceed_local" || assessment.Warnings[0].Excess.String() != "10" ||
		assessment.UpstreamVerified || assessment.Dimensions[0].UpstreamCapacity != nil {
		t.Fatalf("manual budget reduction did not save with only a local warning: %+v", assessment)
	}
}

func TestNamedCompatibilityProviderHasIndependentQuotaPolicy(t *testing.T) {
	h, r, _, _ := quotaSetupFixture(t)
	h.cfg.OpenAICompatibility = []config.OpenAICompatibility{{Name: "CustomGLM", BaseURL: "https://open.bigmodel.cn/api/coding/paas/v4", Prefix: "work", Models: []config.OpenAICompatibilityModel{{Name: "glm-5.3"}}}}
	response := policyCall(t, r, http.MethodGet, "/policies/openai-compatible-customglm", "", http.StatusOK)
	if string(response["provider"]) != `"openai-compatible-customglm"` {
		t.Fatalf("lost named provider identity: %s", response["provider"])
	}
}

func TestNamedCompatibilityQuotaSetupAndAllocationRemainInSelectedProvider(t *testing.T) {
	h, r, _, _ := quotaSetupFixture(t)
	h.cfg.OpenAICompatibility = []config.OpenAICompatibility{
		{Name: "One", Prefix: "one", BaseURL: "https://open.bigmodel.cn/api/coding/paas/v4", Models: []config.OpenAICompatibilityModel{{Name: "glm-5.3"}}},
		{Name: "Two", Prefix: "two", BaseURL: "https://open.bigmodel.cn/api/coding/paas/v4", Models: []config.OpenAICompatibilityModel{{Name: "glm-5.3"}}},
	}
	auth, _ := h.authManager.GetByID("setup-glm")
	auth.Provider = "openai-compatible-one"
	auth.Attributes["provider_key"], auth.Attributes["compat_name"], auth.Attributes["quota_account_id"] = "openai-compatible-one", "One", "openai-compatible-one"
	if _, err := h.authManager.Update(context.Background(), auth); err != nil {
		t.Fatal(err)
	}
	h.authManager.SetConfig(h.cfg)
	scope := "/policies/openai-compatible-one"
	response := policyCall(t, r, http.MethodGet, scope, "", http.StatusOK)
	var revision string
	_ = json.Unmarshal(response["revision"], &revision)
	raw, _ := json.Marshal(map[string]any{"expected_revision": revision, "connection_id": "setup-glm"})
	response = policyCall(t, r, http.MethodPost, scope+"/setup", string(raw), http.StatusOK)
	_ = json.Unmarshal(response["revision"], &revision)
	raw, _ = json.Marshal(map[string]any{"expected_revision": revision, "clients": []any{map[string]any{"id": "owner", "policy": map[string]string{"five-hour-points": "10", "weekly-points": "20"}}}})
	policyCall(t, r, http.MethodPatch, scope, string(raw), http.StatusOK)
	one, err := h.cfg.ProjectCompatibilityPool("openai-compatible-one")
	if err != nil {
		t.Fatal(err)
	}
	two, err := h.cfg.ProjectCompatibilityPool("openai-compatible-two")
	if err != nil {
		t.Fatal(err)
	}
	if one.Clients[0].Quotas.GLM == nil || one.Clients[0].Quotas.GLM.WeeklyPoints.String() != "20" || two.Clients[0].Quotas.GLM != nil || h.cfg.Clients[0].Quotas.GLM != nil {
		t.Fatal("named API allocation escaped selected pool")
	}
	p, _ := one.QuotaPolicy("glm-coding-plan")
	q, _ := two.QuotaPolicy("glm-coding-plan")
	if p.PoolID == q.PoolID || p.AccountID == q.AccountID || p.LedgerPath == q.LedgerPath {
		t.Fatal("independent API provider accounting identity was merged")
	}
}

func TestProviderQuotaPolicyIncludesConfiguredConnectionsWhenUnbound(t *testing.T) {
	h, router, _, _ := quotaSetupFixture(t)
	if _, err := h.authManager.Register(context.Background(), &coreauth.Auth{
		ID:         "setup-deepseek",
		Provider:   "deepseek",
		Label:      "deepseek",
		Status:     coreauth.StatusActive,
		Attributes: map[string]string{"api_key": "local-deepseek-secret", "base_url": "https://api.deepseek.com"},
	}); err != nil {
		t.Fatal(err)
	}
	registry.GetGlobalRegistry().RegisterClient("setup-deepseek", "deepseek", []*registry.ModelInfo{{ID: "deepseek-chat"}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient("setup-deepseek") })

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/policies/deepseek", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /policies/deepseek: %d: %s", rec.Code, rec.Body.String())
	}
	for _, forbidden := range []string{"local-deepseek-secret", "local-client-test-secret", "api_key", "base_url"} {
		if strings.Contains(rec.Body.String(), forbidden) {
			t.Fatalf("policy response leaked %s", forbidden)
		}
	}
	var payload struct {
		ConfiguredConnections []quotaSetupConnection `json:"configured_connections"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.ConfiguredConnections) != 1 {
		t.Fatalf("expected 1 configured connection, got %+v", payload.ConfiguredConnections)
	}
	conn := payload.ConfiguredConnections[0]
	if conn.ID != "setup-deepseek" || conn.Label != "deepseek" || conn.Disabled || conn.Selected {
		t.Fatalf("unexpected configured connection: %+v", conn)
	}
	if len(conn.Models) != 1 || conn.Models[0] != "deepseek-chat" {
		t.Fatalf("unexpected configured connection models: %+v", conn.Models)
	}
}

func TestQuotaSetupRefreshUpstreamOperation(t *testing.T) {
	h, router, _, reset := quotaSetupFixture(t)

	// Unbound provider returns 409 quota.not_ready.
	unbound := setupRequest(t, router, "setup", map[string]any{"operation": refreshUpstreamQuotaOperation}, http.StatusConflict)
	if string(unbound["code"]) != `"quota.not_ready"` {
		t.Fatalf("unexpected unbound code: %s", unbound["code"])
	}

	// Extra fields with operation are rejected with 400.
	setupRequest(t, router, "setup", map[string]any{"operation": refreshUpstreamQuotaOperation, "connection_id": "setup-glm"}, http.StatusBadRequest)

	// Bind the connection first.
	setupRequest(t, router, "setup", setupBody(t, router), http.StatusOK)

	// Successful manual upstream refresh returns 200 with refreshed=true.
	refreshCalls := 0
	helps.RegisterManagedUpstreamRefresher("glm-coding-plan", func(_ context.Context, _ *config.Config, _ *coreauth.Auth, p config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		refreshCalls++
		five, weekly := quotameter.Amount(28000*quotameter.Scale), quotameter.Amount(90000*quotameter.Scale)
		return helps.ManagedUpstreamState{
			Provider: "glm-coding-plan", AccountID: p.AccountID, PoolID: p.PoolID,
			Source: "isolated-test-adapter", ObservedAt: time.Now().UTC(), WeeklyReset: reset, Allowed: true,
			FiveHourCapacity: &five, WeeklyCapacity: &weekly,
		}, nil
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/policies/glm-coding-plan/setup", strings.NewReader(`{"operation":"refresh-upstream"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh-upstream status %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control no-store, got %q", rec.Header().Get("Cache-Control"))
	}
	var okResp map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &okResp); err != nil {
		t.Fatal(err)
	}
	if string(okResp["refreshed"]) != "true" || refreshCalls != 1 {
		t.Fatalf("expected refreshed=true and 1 call, got refreshed=%s calls=%d", okResp["refreshed"], refreshCalls)
	}
	if _, hasErr := okResp["refresh_error"]; hasErr {
		t.Fatalf("unexpected refresh_error on success: %s", okResp["refresh_error"])
	}

	// Failing manual upstream refresh returns 200 with refreshed=false and refresh_error.
	helps.RegisterManagedUpstreamRefresher("glm-coding-plan", func(context.Context, *config.Config, *coreauth.Auth, config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		return helps.ManagedUpstreamState{}, errors.New("upstream quota endpoint unavailable")
	})
	failResp := setupRequest(t, router, "setup", map[string]any{"operation": refreshUpstreamQuotaOperation}, http.StatusOK)
	if string(failResp["refreshed"]) != "false" {
		t.Fatalf("expected refreshed=false, got %s", failResp["refreshed"])
	}
	if !strings.Contains(string(failResp["refresh_error"]), "upstream quota endpoint unavailable") {
		t.Fatalf("missing refresh_error: %s", failResp["refresh_error"])
	}
	_ = h
}

func TestProviderQuotaPolicyAutoRefreshesStaleUpstreamWithCooldown(t *testing.T) {
	h, router, _, reset := quotaSetupFixture(t)
	setupRequest(t, router, "setup", setupBody(t, router), http.StatusOK)

	p, err := h.cfg.QuotaPolicy("glm-coding-plan")
	if err != nil {
		t.Fatal(err)
	}
	key := "glm-coding-plan:" + p.AccountID + ":" + p.PoolID

	refreshed := false
	refreshCalls := 0
	failUpstream := true
	helps.RegisterManagedUpstreamRefresher("glm-coding-plan", func(_ context.Context, _ *config.Config, _ *coreauth.Auth, policy config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		refreshCalls++
		if failUpstream {
			return helps.ManagedUpstreamState{}, errors.New("temporary upstream failure")
		}
		refreshed = true
		five, weekly := quotameter.Amount(28000*quotameter.Scale), quotameter.Amount(90000*quotameter.Scale)
		return helps.ManagedUpstreamState{
			Provider: "glm-coding-plan", AccountID: policy.AccountID, PoolID: policy.PoolID,
			Source: "isolated-test-adapter", ObservedAt: time.Now().UTC(), WeeklyReset: reset, Allowed: true,
			FiveHourCapacity: &five, WeeklyCapacity: &weekly,
		}, nil
	})
	h.SetQuotaPolicyState(func(context.Context, string, *config.Config) (QuotaRuntimeState, error) {
		if refreshed {
			return QuotaRuntimeState{Applied: true, Active: true}, nil
		}
		return QuotaRuntimeState{Applied: true, Active: false, Reason: quotaUpstreamUnverifiedReason}, nil
	})

	// First GET attempts refresh, fails, and records cooldown.
	first := policyCall(t, router, http.MethodGet, "/policies/glm-coding-plan", "", http.StatusOK)
	if string(first["active"]) != "false" || refreshCalls != 1 {
		t.Fatalf("expected active=false and 1 refresh attempt, got active=%s calls=%d", first["active"], refreshCalls)
	}

	// Second GET within 30s cooldown skips upstream refresh.
	second := policyCall(t, router, http.MethodGet, "/policies/glm-coding-plan", "", http.StatusOK)
	if string(second["active"]) != "false" || refreshCalls != 1 {
		t.Fatalf("expected cooldown to skip second refresh, got active=%s calls=%d", second["active"], refreshCalls)
	}

	// Expire cooldown deterministically and allow upstream to succeed.
	h.setQuotaRefreshCooldown(key, time.Now().Add(-quotaAutoRefreshCooldown-time.Second))
	failUpstream = false

	third := policyCall(t, router, http.MethodGet, "/policies/glm-coding-plan", "", http.StatusOK)
	if string(third["active"]) != "true" || refreshCalls != 2 {
		t.Fatalf("expected auto-refresh to activate policy, got active=%s calls=%d", third["active"], refreshCalls)
	}
	if h.inQuotaRefreshCooldown(key, time.Now()) {
		t.Fatal("expected successful auto-refresh to clear cooldown")
	}
}

func TestSaveConfigAndSnapshotLockedTransitionReturnsBindingConflictCode(t *testing.T) {
	h, _, _, _ := quotaSetupFixture(t)
	legacyPath := filepath.Join(t.TempDir(), "deepseek-legacy.ndjson")
	if err := os.WriteFile(legacyPath, []byte("legacy-deepseek-entry\n"), 0600); err != nil {
		t.Fatal(err)
	}
	legacySettings := map[string]any{
		"enabled": false,
		"storage": map[string]any{"path": legacyPath},
	}
	node, err := yamlNodeFromJSONObject(legacySettings)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := pluginInstanceConfigFromNode(node)
	if err != nil {
		t.Fatal(err)
	}
	ensurePluginConfigMap(h.cfg)
	h.cfg.Plugins.Configs["deepseek-key-quota"] = entry
	h.runtimeConfig = h.cfg.CloneForRuntime()

	nextPolicy := config.ProviderQuotaPolicy{
		Enabled:    true,
		AccountID:  "deepseek-account",
		PoolID:     "deepseek-pool",
		LedgerPath: filepath.Join(t.TempDir(), "managed-deepseek.ndjson"),
	}
	if err := quotaSetupSetPolicy(h.cfg, "deepseek-key-quota", nextPolicy); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	h.mu.Lock()
	_, saved := h.saveConfigAndSnapshotLocked(c)
	h.mu.Unlock()

	if saved {
		t.Fatal("expected saveConfigAndSnapshotLocked to reject transition with nonempty legacy ledger")
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected HTTP 409, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.Code != "quota.binding_conflict" {
		t.Fatalf("expected code quota.binding_conflict, got %q (body: %s)", payload.Code, rec.Body.String())
	}
	if !strings.Contains(payload.Error, "previous ledger is nonempty") {
		t.Fatalf("expected ledger detail in error, got %q", payload.Error)
	}
}

func TestApplyDefaultDeepSeekCalendarAndValidation(t *testing.T) {
	shanghai := time.FixedZone("Asia/Shanghai", 8*3600)
	in2026 := time.Date(2026, 6, 15, 12, 0, 0, 0, shanghai)

	// Populates verified 2026 calendar when unset and now is within 2026 coverage.
	var p config.ProviderQuotaPolicy
	applyDefaultDeepSeekCalendar(&p, in2026)
	if p.CalendarVersion != "cn-holidays-2026-guobanfa-2025-7" {
		t.Fatalf("unexpected calendar version: %q", p.CalendarVersion)
	}
	if p.CalendarSource != "https://www.gov.cn (Guobanfa Mingdian [2025] No. 7)" {
		t.Fatalf("unexpected calendar source: %q", p.CalendarSource)
	}
	if !p.CalendarCovers(time.Date(2026, 1, 1, 0, 0, 0, 0, shanghai)) || !p.CalendarCovers(time.Date(2026, 12, 31, 23, 59, 59, 0, shanghai)) {
		t.Fatalf("default 2026 calendar did not cover full 2026 Beijing year: from=%v until=%v", p.CalendarValidFrom, p.CalendarValidUntil)
	}
	if p.CalendarCovers(time.Date(2025, 12, 31, 23, 59, 59, 0, shanghai)) || p.CalendarCovers(time.Date(2027, 1, 1, 0, 0, 0, 0, shanghai)) {
		t.Fatalf("default 2026 calendar leaked outside 2026 Beijing year: from=%v until=%v", p.CalendarValidFrom, p.CalendarValidUntil)
	}
	if len(p.Holidays) != 33 {
		t.Fatalf("expected 33 statutory holidays in 2026, got %d", len(p.Holidays))
	}

	// Persisted policy passes ValidateClients cleanly.
	h, _, _, _ := quotaSetupFixture(t)
	p.Enabled = true
	p.AccountID = "deepseek-account"
	p.PoolID = "deepseek-pool"
	p.LedgerPath = filepath.Join(t.TempDir(), "deepseek.ndjson")
	p.Reservation = quotameter.Amount(quotameter.Scale / 100)
	p.AccountProtection.StateTTLSeconds = 60
	if err := quotaSetupSetPolicy(h.cfg, deepSeekQuotaPluginID, p); err != nil {
		t.Fatalf("quotaSetupSetPolicy failed: %v", err)
	}
	if err := h.cfg.ValidateClients(); err != nil {
		t.Fatalf("ValidateClients rejected default 2026 DeepSeek calendar: %v", err)
	}
	reloaded, err := h.cfg.QuotaPolicy("deepseek")
	if err != nil {
		t.Fatalf("QuotaPolicy reload failed: %v", err)
	}
	if !reloaded.CalendarCovers(in2026) || len(reloaded.Holidays) != 33 {
		t.Fatalf("reloaded DeepSeek calendar lost coverage or holidays: %+v", reloaded)
	}

	// Preserves any explicit custom user-configured calendar.
	customFrom := time.Date(2025, 12, 31, 16, 0, 0, 0, time.UTC)
	customUntil := time.Date(2026, 6, 30, 16, 0, 0, 0, time.UTC)
	custom := config.ProviderQuotaPolicy{
		CalendarVersion:    "custom-company-2026",
		CalendarSource:     "https://internal.example/calendar",
		CalendarValidFrom:  customFrom,
		CalendarValidUntil: customUntil,
		Holidays:           []string{"2026-01-01"},
	}
	applyDefaultDeepSeekCalendar(&custom, in2026)
	if custom.CalendarVersion != "custom-company-2026" || custom.CalendarSource != "https://internal.example/calendar" ||
		!custom.CalendarValidFrom.Equal(customFrom) || !custom.CalendarValidUntil.Equal(customUntil) || len(custom.Holidays) != 1 {
		t.Fatalf("explicit custom calendar was overwritten: %+v", custom)
	}

	// Does not populate when now falls outside the 2026 coverage window.
	for _, outside := range []time.Time{
		time.Date(2025, 12, 31, 23, 59, 59, 0, shanghai),
		time.Date(2027, 1, 1, 0, 0, 0, 0, shanghai),
	} {
		var outPolicy config.ProviderQuotaPolicy
		applyDefaultDeepSeekCalendar(&outPolicy, outside)
		if outPolicy.CalendarVersion != "" || len(outPolicy.Holidays) != 0 {
			t.Fatalf("calendar populated for out-of-range time %v: %+v", outside, outPolicy)
		}
	}

	// quotaSetupPolicy wires DeepSeek calendar defaults into setup policies.
	auth := &coreauth.Auth{ID: "setup-deepseek", Provider: "deepseek", Status: coreauth.StatusActive}
	freshCfg := h.cfg.CloneForRuntime()
	delete(freshCfg.Plugins.Configs, deepSeekQuotaPluginID)
	derived, err := quotaSetupPolicy(freshCfg, "deepseek", deepSeekQuotaPluginID, auth)
	if err != nil {
		t.Fatalf("quotaSetupPolicy(deepseek) failed: %v", err)
	}
	now := time.Now()
	inDefault2026 := !now.Before(time.Date(2025, 12, 31, 16, 0, 0, 0, time.UTC)) && now.Before(time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC))
	if inDefault2026 {
		if !derived.CalendarCovers(now) || derived.CalendarVersion != "cn-holidays-2026-guobanfa-2025-7" {
			t.Fatalf("quotaSetupPolicy did not populate 2026 DeepSeek calendar: %+v", derived)
		}
		if err := quotaSetupSetPolicy(freshCfg, deepSeekQuotaPluginID, derived); err != nil {
			t.Fatalf("quotaSetupSetPolicy(derived) failed: %v", err)
		}
		if err := freshCfg.ValidateClients(); err != nil {
			t.Fatalf("ValidateClients failed on quotaSetupPolicy output: %v", err)
		}
	}
}

func TestQuotaSetupDeepSeekLocalCeiling(t *testing.T) {
	h, router, path, _ := quotaSetupFixture(t)
	if _, err := h.authManager.Register(context.Background(), &coreauth.Auth{
		ID: "setup-deepseek", Provider: "deepseek", Label: "DeepSeek account", Status: coreauth.StatusActive,
		Attributes: map[string]string{"api_key": "local-deepseek-secret", "base_url": "https://api.deepseek.com"},
	}); err != nil {
		t.Fatal(err)
	}
	helps.RegisterManagedUpstreamRefresher("deepseek", func(_ context.Context, _ *config.Config, _ *coreauth.Auth, p config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		bal := quotameter.Amount(250 * quotameter.Scale)
		return helps.ManagedUpstreamState{
			Provider: "deepseek", AccountID: p.AccountID, PoolID: p.PoolID,
			Source: "isolated-deepseek-adapter", ObservedAt: time.Now().UTC(), Allowed: true, Remaining: &bal,
		}, nil
	})
	t.Cleanup(func() { helps.RegisterManagedUpstreamRefresher("deepseek", nil) })

	dsSetup := func(extra map[string]any, status int) map[string]json.RawMessage {
		t.Helper()
		body := map[string]any{
			"expected_revision": policyRevision(t, router, "deepseek"),
			"connection_id":     "setup-deepseek",
		}
		for k, v := range extra {
			body[k] = v
		}
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		return policyCall(t, router, http.MethodPost, "/policies/deepseek/setup", string(raw), status)
	}

	// Reject zero, negative, and unknown keys for DeepSeek limits.
	for _, invalid := range []map[string]string{
		{"limit-cny": "0"},
		{"limit-cny": "-10"},
		{"limit-cny": "1.0000000001"},
		{"weekly-points": "100"},
	} {
		dsSetup(map[string]any{"limits": invalid}, http.StatusBadRequest)
	}

	// Save a positive limit-cny and verify it is persisted and returned in policy["limit-cny"].
	resp := dsSetup(map[string]any{"limits": map[string]string{"limit-cny": "88.5"}}, http.StatusOK)
	var policyMap map[string]any
	if err := json.Unmarshal(resp["policy"], &policyMap); err != nil {
		t.Fatalf("decode policy: %v", err)
	}
	if policyMap["limit-cny"] != "88.5" {
		t.Fatalf("expected policy[limit-cny]=88.5, got %v", policyMap["limit-cny"])
	}
	loaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := loaded.QuotaPolicy("deepseek")
	if err != nil || p.LimitCNY.String() != "88.5" {
		t.Fatalf("reloaded DeepSeek LimitCNY mismatch: %+v err=%v", p, err)
	}

	// Re-saving without limits clears limit-cny and omits it from visible policy.
	clearedResp := dsSetup(nil, http.StatusOK)
	var clearedPolicy map[string]any
	if err := json.Unmarshal(clearedResp["policy"], &clearedPolicy); err != nil {
		t.Fatalf("decode cleared policy: %v", err)
	}
	if _, exists := clearedPolicy["limit-cny"]; exists {
		t.Fatalf("expected limit-cny to be omitted after clearing, got %v", clearedPolicy["limit-cny"])
	}
	loaded, err = config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err = loaded.QuotaPolicy("deepseek")
	if err != nil || p.LimitCNY != 0 {
		t.Fatalf("expected LimitCNY=0 after clearing, got %+v err=%v", p, err)
	}
}

func TestGLMQuotaSetupSyncsWeeklyAnchorAfterUpstreamReset(t *testing.T) {
	h, router, path, initialReset := quotaSetupFixture(t)
	setupRequest(t, router, "setup", setupBody(t, router), http.StatusOK)

	// Out-of-window upstream reset (>7d from ObservedAt) must be rejected before saving config.yaml.
	badReset := time.Now().UTC().Truncate(time.Second).Add(9 * 24 * time.Hour)
	five, weekly := quotameter.Amount(28000*quotameter.Scale), quotameter.Amount(140000*quotameter.Scale)
	helps.RegisterManagedUpstreamRefresher("glm-coding-plan", func(_ context.Context, _ *config.Config, _ *coreauth.Auth, p config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		return helps.ManagedUpstreamState{
			Provider: "glm-coding-plan", AccountID: p.AccountID, PoolID: p.PoolID,
			Source: "isolated-test-adapter", ObservedAt: time.Now().UTC(), WeeklyReset: badReset, Allowed: true,
			FiveHourCapacity: &five, WeeklyCapacity: &weekly,
		}, nil
	})
	badResp := setupRequest(t, router, "setup", setupBody(t, router), http.StatusConflict)
	if string(badResp["code"]) != `"quota.binding_conflict"` {
		t.Fatalf("expected quota.binding_conflict on out-of-window GLM reset, got %s", badResp["code"])
	}

	// Valid manual reset on GLM upstream console (reset started 30s ago -> WeeklyReset ~ now + 7d - 30s).
	newReset := time.Now().UTC().Truncate(time.Second).Add(7*24*time.Hour - 30*time.Second)
	helps.RegisterManagedUpstreamRefresher("glm-coding-plan", func(_ context.Context, _ *config.Config, _ *coreauth.Auth, p config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		return helps.ManagedUpstreamState{
			Provider: "glm-coding-plan", AccountID: p.AccountID, PoolID: p.PoolID,
			Source: "isolated-test-adapter", ObservedAt: time.Now().UTC(), WeeklyReset: newReset, Allowed: true,
			FiveHourCapacity: &five, WeeklyCapacity: &weekly,
		}, nil
	})

	setupRequest(t, router, "setup", setupBody(t, router), http.StatusOK)

	loaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := loaded.QuotaPolicy("glm-coding-plan")
	if err != nil {
		t.Fatal(err)
	}
	wantAnchor := newReset.Add(-7 * 24 * time.Hour)
	if !p.WeeklyAnchor.Equal(wantAnchor) || p.WeeklyAnchor.Equal(initialReset.Add(-7*24*time.Hour)) {
		t.Fatalf("GLM setup did not sync WeeklyAnchor after upstream reset: got=%s want=%s", p.WeeklyAnchor, wantAnchor)
	}
	_ = h
}
