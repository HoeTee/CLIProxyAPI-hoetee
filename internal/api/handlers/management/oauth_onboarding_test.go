package management

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	codexauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	sdkauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"gopkg.in/yaml.v3"
)

func onboardingFixture(t *testing.T) (*Handler, *gin.Engine, map[string]context.Context) {
	t.Helper()
	h, router := namedCodexFixture(t)
	h.tokenStore = sdkauth.NewFileTokenStore()
	h.SetPostAuthPersistHook(func(ctx context.Context, auth *coreauth.Auth) error {
		_, err := h.authManager.Register(coreauth.WithSkipPersist(ctx), auth)
		return err
	})
	contexts := map[string]context.Context{}
	router.GET("/start", h.OAuthProviderOnboarding(func(c *gin.Context) {
		state := fmt.Sprintf("onboarding-%d", len(contexts)+1)
		ctx := h.registerOAuthSession(PopulateAuthContext(context.Background(), c), state, c.Query("protocol"))
		contexts[state] = ctx
		t.Cleanup(func() { CancelOAuthSession(state); releaseOAuthProviderReservation(state) })
		c.JSON(http.StatusOK, gin.H{"state": state})
	}))
	router.GET("/status", h.GetAuthStatus)
	router.PATCH("/fields", h.PatchAuthFileFields)
	return h, router, contexts
}

func onboardingStart(t *testing.T, router *gin.Engine, protocol, name, prefix, authID string, expected int) string {
	t.Helper()
	query := url.Values{"protocol": {protocol}, "provider_name": {name}, "prefix": {prefix}}
	if authID != "" {
		query.Set("auth_id", authID)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/start?"+query.Encode(), nil))
	if response.Code != expected {
		t.Fatalf("start %s returned %d, want %d: %s", protocol, response.Code, expected, response.Body.String())
	}
	var data struct{ State string }
	_ = json.Unmarshal(response.Body.Bytes(), &data)
	return data.State
}

func TestOAuthOnboardingAllProtocolsUsesExactSessionAndSavedProvider(t *testing.T) {
	for _, protocol := range []string{"claude", "codex", "antigravity", "xai", "meta", "kimi", "kimi-ai", "devin", "gemini-cli", "fixture-plugin"} {
		t.Run(protocol, func(t *testing.T) {
			h, router, contexts := onboardingFixture(t)
			state := onboardingStart(t, router, protocol, "Provider "+protocol, "instance-"+protocol, "", http.StatusOK)
			record := &coreauth.Auth{ID: protocol + "-new.json", FileName: protocol + "-new.json", Provider: protocol, Metadata: map[string]any{"type": protocol, "access_token": "fixture-sensitive-token", "auth_kind": "oauth"}}
			if protocol == "codex" {
				record.Metadata["id_token"] = codexIdentityToken("new-workspace", "new-member", "unknown")
				record.Metadata["account_id"] = "new-workspace"
			}
			path, err := h.saveTokenRecord(contexts[state], record)
			if err != nil {
				t.Fatalf("save provider: %v", err)
			}
			CompleteOAuthSession(state)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/status?state="+state, nil))
			var status struct {
				Status, AuthID, ProviderID, ProviderName string
			}
			var raw map[string]any
			_ = json.Unmarshal(response.Body.Bytes(), &raw)
			status.Status, _ = raw["status"].(string)
			status.AuthID, _ = raw["auth_id"].(string)
			status.ProviderID, _ = raw["provider_id"].(string)
			status.ProviderName, _ = raw["provider_name"].(string)
			if status.Status != "ok" || status.AuthID != record.ID || status.ProviderID == "" || status.ProviderName != "Provider "+protocol || strings.Contains(response.Body.String(), "fixture-sensitive-token") {
				t.Fatalf("status lost exact credential correlation: %s", response.Body.String())
			}
			payload, errRead := os.ReadFile(path)
			if errRead != nil {
				t.Fatal(errRead)
			}
			var stored map[string]any
			_ = json.Unmarshal(payload, &stored)
			if stored["provider_name"] != status.ProviderName || stored["provider_id"] != status.ProviderID || stored["prefix"] != "instance-"+protocol || stored["access_token"] != "fixture-sensitive-token" {
				t.Fatal("saved credential did not retain token and configured identity")
			}
			if protocol == "codex" {
				pools, _ := h.cfg.CodexPools()
				if len(pools) != 1 || pools[status.ProviderID].AccountID != record.ID || pools[status.ProviderID].WeeklyCredits != 0 {
					t.Fatal("Codex onboarding did not create an independent, unallocated quota pool")
				}
			}
		})
	}
}

type onboardingQuotaContract struct{ pluginapi.ClientQuotaPlugin }

func (onboardingQuotaContract) QuotaContractVersion() int { return quotameter.ContractVersion }

func TestOAuthOnboardingCodexWithLegacyLedger(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		repair, custom, ready bool
	}{
		{name: "historical default ledger", ready: true},
		{name: "recover saved credential", repair: true, custom: true, ready: true},
		{name: "current charge in custom ledger", custom: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			h, router, contexts := onboardingFixture(t)
			start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
			chargeAt := start
			if tc.ready {
				chargeAt = start.Add(-time.Second)
			}
			cfg := h.cfg.CloneForRuntime()
			if tc.custom {
				var raw yaml.Node
				if err := raw.Encode(map[string]any{"storage": map[string]string{"path": "archive/usage.ndjson"}}); err != nil {
					t.Fatal(err)
				}
				cfg.Plugins.Configs["codex-key-quota"] = config.PluginInstanceConfig{Raw: raw}
			}
			h.SetConfig(cfg)
			path, err := cfg.LegacyQuotaLedgerPath("codex")
			if err != nil {
				t.Fatal(err)
			}
			if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			history := fmt.Sprintf("{\"time\":%q,\"request_id\":\"historical\",\"client_id\":\"owner\",\"model\":\"gpt-6.1-sol\",\"input_tokens\":303,\"cache_read_tokens\":0,\"cache_write_tokens\":0,\"output_tokens\":13,\"price\":{\"input\":2,\"cached_input\":0.1,\"cache_write\":2.5,\"output\":10,\"coefficient\":1},\"cost_usd\":0.000736}\n", chargeAt.Format(time.RFC3339))
			if err = os.WriteFile(path, []byte(history), 0600); err != nil {
				t.Fatal(err)
			}
			helps.SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return onboardingQuotaContract{} })
			t.Cleanup(func() { helps.SetManagedQuotaPluginLookup(nil) })
			helps.RegisterManagedUpstreamRefresher("codex", func(_ context.Context, _ *config.Config, _ *coreauth.Auth, p config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
				return helps.ManagedUpstreamState{Provider: "codex", AccountID: p.AccountID, PoolID: p.PoolID,
					Source: "https://chatgpt.com/backend-api/wham/usage", QuotaScope: "new-workspace", WeeklyWindowSeconds: 604800,
					ObservedAt: time.Now().UTC(), WeeklyReset: start.Add(7 * 24 * time.Hour), Allowed: true}, nil
			})
			const authID = "new-business.json"
			record := &coreauth.Auth{ID: authID, FileName: authID, Provider: "codex", Metadata: map[string]any{
				"type": "codex", "access_token": "fixture-token", "account_id": "new-workspace",
				"id_token": codexIdentityToken("new-workspace", "member", "team"),
			}}
			if tc.repair {
				record.Metadata["provider_setup_pending"] = true
				savedPath, errSave := h.saveTokenRecord(t.Context(), record)
				if errSave != nil {
					t.Fatal(errSave)
				}
				pending, errRead := os.ReadFile(savedPath)
				if errRead != nil {
					t.Fatal(errRead)
				}
				h.authManager.SetStore(h.tokenStoreWithBaseDir())
				h.SetConfigReloadHook(func(_ context.Context, next *config.Config) {
					disk, errRead := os.ReadFile(savedPath)
					if errRead != nil || string(disk) != string(pending) {
						t.Errorf("reload saw an intermediate credential profile: %v", errRead)
					}
					h.SetConfig(next)
				})
				policyCall(t, router, http.MethodPatch, "/fields", `{"name":"new-business.json","provider_name":"Business","prefix":"company"}`, http.StatusOK)
				h.SetConfigReloadHook(func(_ context.Context, next *config.Config) { h.SetConfig(next) })
				disk, errRead := os.ReadFile(savedPath)
				if errRead != nil {
					t.Fatal(errRead)
				}
				var saved map[string]any
				if err = json.Unmarshal(disk, &saved); err != nil {
					t.Fatal(err)
				}
				if saved["provider_setup_pending"] == true || saved["provider_name"] != "Business" || saved["access_token"] != "fixture-token" {
					t.Fatal("completed credential profile was not persisted with its original token")
				}
			} else {
				state := onboardingStart(t, router, "codex", "Business", "company", "", http.StatusOK)
				if _, err = h.saveTokenRecord(contexts[state], record); err != nil {
					t.Fatalf("authorization saved but new provider setup failed: %v", err)
				}
				CompleteOAuthSession(state)
				response := policyCall(t, router, http.MethodGet, "/status?state="+state, "", http.StatusOK)
				if string(response["status"]) != `"ok"` || string(response["auth_id"]) != `"new-business.json"` {
					t.Fatalf("authorization status = %s, credential = %s", response["status"], response["auth_id"])
				}
			}
			auth, exists := h.authManager.GetByID(authID)
			if !exists || auth.OAuthProviderSetupPending() || auth.Prefix != "company" {
				t.Fatal("saved OAuth provider did not become visible under its own prefix")
			}
			id, policy, err := h.cfg.CodexPolicyForAccount(authID)
			if err != nil || id != auth.OAuthProviderID() || policy.Enabled || policy.WeeklyCredits != 0 {
				t.Fatalf("expected an independent unconfigured pool: %s %v", id, err)
			}
			if _, err = os.Stat(policy.LedgerPath); !os.IsNotExist(err) {
				t.Fatalf("onboarding touched the financial journal: %v", err)
			}
			namedBudget(t, router, id, authID, "10")
			view, err := h.cfg.ProjectCodexPool(id)
			if err != nil {
				t.Fatal(err)
			}
			quota, err := helps.ReadManagedQuotaState("codex", view)
			if err != nil || quota.Active != tc.ready {
				t.Fatalf("quota active = %v, want %v, reason = %s, error = %v", quota.Active, tc.ready, quota.Reason, err)
			}
			if !tc.ready && !strings.Contains(quota.Reason, "explicit migration review") {
				t.Fatalf("current legacy charges were not identified as the reason for pausing usage: %s", quota.Reason)
			}
			if kept, errRead := os.ReadFile(path); errRead != nil || string(kept) != history {
				t.Fatalf("legacy ledger changed: %v", errRead)
			}
		})
	}
}

func TestOAuthOnboardingReservesNamesAndPrefixesUntilAuthorizationEnds(t *testing.T) {
	_, router, _ := onboardingFixture(t)
	onboardingStart(t, router, "claude", "", "", "", http.StatusBadRequest)
	first := onboardingStart(t, router, "claude", "Shared name", "team", "", http.StatusOK)
	onboardingStart(t, router, "codex", "shared NAME", "other", "", http.StatusConflict)
	onboardingStart(t, router, "codex", "Other name", "team", "", http.StatusConflict)
	CancelOAuthSession(first)
	onboardingStart(t, router, "codex", "Shared name", "team", "", http.StatusOK)
}

func TestOAuthOnboardingRejectsConfiguredNamesBeforeStartingAuthorization(t *testing.T) {
	h, router, contexts := onboardingFixture(t)
	h.cfg.OpenAICompatibility = []config.OpenAICompatibility{{Name: "Existing API", BaseURL: "https://example.test/v1"}}
	onboardingStart(t, router, "claude", "existing api", "new", "", http.StatusConflict)
	if len(contexts) != 0 {
		t.Fatal("conflicting authorization was started")
	}
}

func TestOAuthOnboardingRetainsTokensAndExactResultWhenActivationFails(t *testing.T) {
	h, router, contexts := onboardingFixture(t)
	h.SetPostAuthPersistHook(func(context.Context, *coreauth.Auth) error { return errors.New("fixture model namespace conflict") })
	state := onboardingStart(t, router, "claude", "New Claude", "new", "", http.StatusOK)
	record := &coreauth.Auth{ID: "new-claude.json", FileName: "new-claude.json", Provider: "claude", Metadata: map[string]any{"type": "claude", "access_token": "fixture-token"}}
	path, err := h.saveTokenRecord(contexts[state], record)
	if err == nil {
		t.Fatal("activation failure was reported as successful onboarding")
	}
	SetOAuthSessionError(state, oauthProviderSaveError(contexts[state], err))
	response := oauthOnboardingStatusResponse(state, "error", "activation failed")
	if response["auth_id"] != record.ID || response["provider_setup_required"] != true {
		t.Fatal("partial failure lost the saved credential")
	}
	payload, errRead := os.ReadFile(path)
	if errRead != nil {
		t.Fatal("valid authenticated tokens were deleted after activation failed")
	}
	var stored map[string]any
	_ = json.Unmarshal(payload, &stored)
	if stored["access_token"] != "fixture-token" || stored["provider_setup_pending"] != true {
		t.Fatal("partial credential was not retained in a non-callable pending state")
	}
}

func TestOAuthProviderFieldsAutomaticallyAdoptExistingCodexPool(t *testing.T) {
	h, router, _ := onboardingFixture(t)
	namedBudget(t, router, "codex", "personal-oauth", "10")
	namedChange(t, router, http.MethodPatch, "/policies/codex", map[string]any{"clients": []any{map[string]any{"id": "owner", "policy": map[string]string{"weekly-credits": "7"}}}}, http.StatusOK)
	before, _ := h.cfg.QuotaPolicy("codex")
	policyCall(t, router, http.MethodPatch, "/fields", `{"name":"personal-oauth","provider_name":"Personal renamed","prefix":"personal"}`, http.StatusOK)
	after, _ := h.cfg.QuotaPolicy("codex")
	if after.AccountID != before.AccountID || after.LedgerPath != before.LedgerPath || after.WeeklyCredits != before.WeeklyCredits || after.ProviderName != "Personal renamed" || h.cfg.Clients[0].Quotas.Codex.WeeklyCredits.String() != "7" {
		t.Fatal("single OAuth settings save changed existing financial identity")
	}
	policyCall(t, router, http.MethodPatch, "/fields", `{"name":"business-oauth","provider_name":"Business named","prefix":"business"}`, http.StatusOK)
	pools, _ := h.cfg.CodexPools()
	if len(pools) != 1 {
		t.Fatal("saving an imported OAuth name required an additional provider creation call")
	}
}

func TestOAuthCodexReauthorizationPreservesPoolAcrossPlanFilenameChange(t *testing.T) {
	h, router, contexts := onboardingFixture(t)
	namedBudget(t, router, "codex", "personal-oauth", "10")
	policyCall(t, router, http.MethodPatch, "/fields", `{"name":"personal-oauth","provider_name":"Existing Personal","prefix":"personal"}`, http.StatusOK)
	before, _ := h.cfg.QuotaPolicy("codex")
	state := onboardingStart(t, router, "codex", "Existing Personal", "personal", "personal-oauth", http.StatusOK)
	record := &coreauth.Auth{ID: "changed-plan-name.json", FileName: "changed-plan-name.json", Provider: "codex", Storage: &codexauth.CodexTokenStorage{IDToken: codexIdentityToken("personal-oauth", "member", "plus"), AccessToken: "new-token", AccountID: "personal-oauth", Type: "codex"}}
	path, err := h.saveTokenRecord(contexts[state], record)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := h.cfg.QuotaPolicy("codex")
	pools, _ := h.cfg.CodexPools()
	if record.ID != "personal-oauth" || filepath.Base(path) != "personal-oauth" || before.PoolID != after.PoolID || before.LedgerPath != after.LedgerPath || before.WeeklyCredits != after.WeeklyCredits || len(pools) != 0 {
		t.Fatal("reauthorization created another financial identity")
	}
}

func TestOAuthReauthorizationActivationConflictPreservesExistingProvider(t *testing.T) {
	h, router, contexts := onboardingFixture(t)
	namedBudget(t, router, "codex", "personal-oauth", "10")
	policyCall(t, router, http.MethodPatch, "/fields", `{"name":"personal-oauth","provider_name":"Existing Personal","prefix":"personal"}`, http.StatusOK)
	before, _ := h.cfg.QuotaPolicy("codex")
	state := onboardingStart(t, router, "codex", "Renamed Personal", "candidate", "personal-oauth", http.StatusOK)
	h.SetPostAuthPersistHook(func(ctx context.Context, auth *coreauth.Auth) error {
		if auth.Prefix == "candidate" {
			return errors.New("fixture actual discovered model conflict")
		}
		_, err := h.authManager.Register(coreauth.WithSkipPersist(ctx), auth)
		return err
	})
	record := &coreauth.Auth{ID: "new-plan-file.json", FileName: "new-plan-file.json", Provider: "codex", Storage: &codexauth.CodexTokenStorage{IDToken: codexIdentityToken("personal-oauth", "member", "plus"), AccessToken: "refreshed-token", AccountID: "personal-oauth", Type: "codex"}}
	path, err := h.saveTokenRecord(contexts[state], record)
	if err == nil {
		t.Fatal("conflicting profile was reported as configured")
	}
	after, _ := h.cfg.QuotaPolicy("codex")
	current, exists := h.authManager.GetByID("personal-oauth")
	if !exists || current.OAuthProviderSetupPending() || current.OAuthProviderName() != "Existing Personal" || current.Prefix != "personal" || after.ProviderName != before.ProviderName || after.WeeklyCredits != before.WeeklyCredits || after.PoolID != before.PoolID || after.LedgerPath != before.LedgerPath {
		t.Fatal("failed reauthorization disabled or changed an existing provider")
	}
	data, errRead := os.ReadFile(path)
	if errRead != nil {
		t.Fatal(errRead)
	}
	var saved map[string]any
	_ = json.Unmarshal(data, &saved)
	if saved["access_token"] != "refreshed-token" || saved["provider_name"] != "Existing Personal" || saved["prefix"] != "personal" || saved["provider_setup_pending"] == true {
		t.Fatal("reauthorization did not retain refreshed tokens under the usable original profile")
	}
}

func TestOAuthPluginMultiCredentialFailureRetainsEachSourcePending(t *testing.T) {
	h, router, contexts := onboardingFixture(t)
	state := onboardingStart(t, router, "fixture-plugin", "Multi credential", "multi", "", http.StatusOK)
	records := []*coreauth.Auth{
		{ID: "source-a.json", FileName: "source-a.json", Provider: "fixture-plugin", Metadata: map[string]any{"type": "fixture-plugin", "access_token": "fixture-a"}},
		{ID: "source-b.json", FileName: "source-b.json", Provider: "fixture-plugin", Metadata: map[string]any{"type": "fixture-plugin", "access_token": "fixture-b"}},
	}
	if err := h.savePluginLoginRecords(contexts[state], records); err == nil {
		t.Fatal("distinct credentials silently received one shared provider name")
	}
	status := oauthOnboardingStatusResponse(state, "error", "configure each source")
	if ids, ok := status["auth_ids"].([]string); !ok || len(ids) != 2 || status["provider_setup_required"] != true {
		t.Fatal("saved source identities lost from recoverable status")
	}
	for _, record := range records {
		data, err := os.ReadFile(filepath.Join(h.cfg.AuthDir, record.FileName))
		if err != nil {
			t.Fatal("authenticated source deleted after partial setup")
		}
		var saved map[string]any
		_ = json.Unmarshal(data, &saved)
		if saved["provider_setup_pending"] != true || saved["provider_name"] != nil {
			t.Fatal("unconfigured plugin source was published as callable")
		}
	}
}

func TestOAuthReauthorizationPrepareConflictKeepsOriginalProfile(t *testing.T) {
	h, router, contexts := onboardingFixture(t)
	namedBudget(t, router, "codex", "personal-oauth", "10")
	policyCall(t, router, http.MethodPatch, "/fields", `{"name":"personal-oauth","provider_name":"Existing Personal","prefix":"personal"}`, http.StatusOK)
	state := onboardingStart(t, router, "codex", "Requested rename", "personal", "personal-oauth", http.StatusOK)
	h.cfg.OpenAICompatibility = append(h.cfg.OpenAICompatibility, config.OpenAICompatibility{Name: "Requested rename", Prefix: "unrelated", BaseURL: "https://example.test"})
	record := &coreauth.Auth{ID: "personal-oauth", FileName: "personal-oauth", Provider: "codex", Metadata: map[string]any{"type": "codex", "access_token": "latest-token", "id_token": codexIdentityToken("personal-oauth", "member", "plus"), "account_id": "personal-oauth"}}
	path, err := h.saveTokenRecord(contexts[state], record)
	if err == nil {
		t.Fatal("final name conflict was accepted")
	}
	current, _ := h.authManager.GetByID("personal-oauth")
	if current.OAuthProviderSetupPending() || current.Prefix != "personal" || current.OAuthProviderName() != "Existing Personal" {
		t.Fatal("final prepare conflict damaged existing provider")
	}
	data, errRead := os.ReadFile(path)
	if errRead != nil || !strings.Contains(string(data), "latest-token") {
		t.Fatal("refreshed tokens were lost after profile validation failure")
	}
}

func TestOAuthParallelSessionsKeepDistinctSavedResults(t *testing.T) {
	h, router, contexts := onboardingFixture(t)
	first := onboardingStart(t, router, "claude", "First", "first", "", http.StatusOK)
	second := onboardingStart(t, router, "claude", "Second", "second", "", http.StatusOK)
	for _, row := range []struct{ state, id string }{{second, "second.json"}, {first, "first.json"}} {
		record := &coreauth.Auth{ID: row.id, FileName: row.id, Provider: "claude", Metadata: map[string]any{"type": "claude", "access_token": "fixture-token"}}
		if _, err := h.saveTokenRecord(contexts[row.state], record); err != nil {
			t.Fatal(err)
		}
		CompleteOAuthSession(row.state)
	}
	if oauthOnboardingStatusResponse(first, "ok", "")["auth_id"] != "first.json" || oauthOnboardingStatusResponse(second, "ok", "")["auth_id"] != "second.json" {
		t.Fatal("completion order changed credential-to-session correlation")
	}
}

func TestOAuthFailedLegacyBoundCodexSetupKeepsUsablePool(t *testing.T) {
	h, router, contexts := onboardingFixture(t)
	namedBudget(t, router, "codex", "personal-oauth", "10")
	before, _ := h.cfg.QuotaPolicy("codex")
	state := onboardingStart(t, router, "codex", "Attempted rename", "candidate", "personal-oauth", http.StatusOK)
	h.SetPostAuthPersistHook(func(ctx context.Context, auth *coreauth.Auth) error {
		if auth.Prefix == "candidate" {
			return errors.New("fixture model conflict")
		}
		_, err := h.authManager.Register(coreauth.WithSkipPersist(ctx), auth)
		return err
	})
	record := &coreauth.Auth{ID: "personal-oauth", FileName: "personal-oauth", Provider: "codex", Metadata: map[string]any{"type": "codex", "access_token": "refreshed-legacy-token", "id_token": codexIdentityToken("personal-oauth", "member", "plus"), "account_id": "personal-oauth"}}
	if _, err := h.saveTokenRecord(contexts[state], record); err == nil {
		t.Fatal("namespace conflict was accepted")
	}
	after, _ := h.cfg.QuotaPolicy("codex")
	current, _ := h.authManager.GetByID("personal-oauth")
	if current.OAuthProviderSetupPending() || current.Prefix != "" || after.WeeklyCredits != before.WeeklyCredits || after.PoolID != before.PoolID || after.LedgerPath != before.LedgerPath || current.OAuthProviderID() != "codex" {
		t.Fatal("first failed profile setup disabled an existing legacy Codex pool")
	}
}

func TestOAuthTargetMismatchBeforeAnyWrite(t *testing.T) {
	for _, tc := range []struct{ name, provider, workspace, member string }{
		{"provider", "claude", "personal-oauth", "member"}, {"workspace", "codex", "other", "member"},
		{"member", "codex", "personal-oauth", "other"}, {"account", "codex", "business-oauth", "member"},
		{"deleted", "codex", "personal-oauth", "member"}, {"missing claims", "codex", "", ""},
		{"replaced on disk", "codex", "personal-oauth", "member"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, router, contexts := onboardingFixture(t)
			state := onboardingStart(t, router, "codex", "Existing", "", "personal-oauth", 200)
			if tc.name == "deleted" {
				h.authManager.Remove(t.Context(), "personal-oauth")
			}
			if tc.name == "replaced on disk" {
				target, _ := h.authManager.GetByID("personal-oauth")
				path := filepath.Join(h.cfg.AuthDir, target.ID)
				target.Attributes = map[string]string{"path": path}
				if err := os.MkdirAll(h.cfg.AuthDir, 0700); err != nil {
					t.Fatal(err)
				}
				data, _ := json.Marshal(map[string]string{"type": "codex", "id_token": codexIdentityToken("other", "member", "plus")})
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := h.authManager.Update(coreauth.WithSkipPersist(t.Context()), target); err != nil {
					t.Fatal(err)
				}
			}
			store := &pluginLoginRollbackStore{}
			h.tokenStore = store
			h.postAuthHook = func(context.Context, *coreauth.Auth) error { t.Fatal("unexpected hook"); return nil }
			record := &coreauth.Auth{ID: "personal-oauth", FileName: "personal-oauth", Provider: tc.provider, Metadata: map[string]any{"id_token": codexIdentityToken(tc.workspace, tc.member, "plus"), "account_id": tc.workspace, "access_token": "fresh"}}
			path, err := h.saveTokenRecord(contexts[state], record)
			if path != "" || !errors.Is(err, errOAuthTargetMismatch) || len(store.saved) != 0 || len(store.deleted) != 0 || oauthOnboardingStatusResponse(state, "error", "")["auth_id"] != nil {
				t.Fatalf("path=%s err=%v writes=%v deletes=%v", path, err, store.saved, store.deleted)
			}
		})
	}
}

func startBoundLogin(t *testing.T, r *gin.Engine, contexts map[string]context.Context, protocol, id string) context.Context {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/start?protocol="+protocol+"&auth_id="+url.QueryEscape(id), nil))
	var result struct{ State string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || contexts[result.State] == nil {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	return contexts[result.State]
}

func TestOAuthTargetOnlyPreservesProfileAndAllocations(t *testing.T) {
	h, r, contexts := onboardingFixture(t)
	provider := namedCreate(t, r, "personal-oauth", "Personal")
	namedBudget(t, r, provider.ID, "personal-oauth", "100")
	namedChange(t, r, http.MethodPatch, "/policies/"+provider.ID, map[string]any{"clients": []any{map[string]any{"id": "owner", "policy": map[string]string{"weekly-credits": "40"}}}}, 200)
	h.cfg.Clients[0].AllowedProviders = []string{provider.ID}
	target, _ := h.authManager.GetByID("personal-oauth")
	target.Prefix, target.Disabled = "saved", true
	profile := map[string]any{"provider_name": "Personal", "provider_id": provider.ID, "prefix": "saved", "priority": float64(9), "disabled": true, "disable_cooling": true, "selected_models": []any{"model"}, "model_aliases": map[string]any{"model": "alias"}}
	for key, value := range profile {
		target.Metadata[key] = value
	}
	target.FileName = target.ID
	if _, err := h.tokenStoreWithBaseDir().Save(coreauth.WithAuthCreationIntent(t.Context()), target); err != nil {
		t.Fatal(err)
	}
	if _, err := h.authManager.Update(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	rotations := 0
	h.authManager.SetCredentialRotationHook(func(*config.Config, *coreauth.Auth) { rotations++ })
	pools, _ := h.cfg.CodexPools()
	before := h.cfg.CloneForRuntime()
	ctx := startBoundLogin(t, r, contexts, "codex", target.ID)
	record := &coreauth.Auth{ID: "different.json", FileName: "different.json", Provider: "codex", Storage: &codexauth.CodexTokenStorage{IDToken: codexIdentityToken(target.ID, "member", "plus"), AccountID: target.ID, AccessToken: "fresh", Type: "codex"}}
	path, err := h.saveTokenRecord(ctx, record)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	var saved map[string]any
	if err != nil || json.Unmarshal(data, &saved) != nil || saved["access_token"] != "fresh" || filepath.Base(path) != target.ID {
		t.Fatal("credential not replaced in place")
	}
	for key, value := range profile {
		if !reflect.DeepEqual(saved[key], value) {
			t.Errorf("profile field %s changed", key)
		}
	}
	after, _ := h.cfg.CodexPools()
	if rotations != 1 {
		t.Fatalf("interactive rotations=%d", rotations)
	}
	if !reflect.DeepEqual(pools, after) || !reflect.DeepEqual(before.Clients, h.cfg.Clients) {
		t.Fatal("quota pool, ledger, permissions or allocations changed")
	}
}

func TestKimiTargetReplacesOriginalFilename(t *testing.T) {
	for _, provider := range []string{"kimi", "kimi-ai"} {
		t.Run(provider, func(t *testing.T) {
			h, r, contexts := onboardingFixture(t)
			target := &coreauth.Auth{ID: "original.json", FileName: "original.json", Provider: provider, Metadata: map[string]any{"type": provider, "access_token": "old", "user_id": "member", "provider_name": "Saved"}}
			if _, err := h.authManager.Register(t.Context(), target); err != nil {
				t.Fatal(err)
			}
			ctx := startBoundLogin(t, r, contexts, provider, target.ID)
			token := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)) + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"user_id":"member"}`)) + ".c2ln"
			incoming := &coreauth.Auth{ID: "timestamp.json", FileName: "timestamp.json", Provider: provider, Metadata: map[string]any{"type": provider, "access_token": token}}
			path, err := h.saveTokenRecord(ctx, incoming)
			if err != nil || filepath.Base(path) != target.ID || incoming.ID != target.ID || incoming.OAuthProviderName() != "Saved" {
				t.Fatalf("path=%s id=%s err=%v", path, incoming.ID, err)
			}
			if _, err := os.Stat(filepath.Join(h.cfg.AuthDir, "timestamp.json")); !os.IsNotExist(err) {
				t.Fatal("unrelated timestamp file created")
			}
		})
	}
}

func TestKimiTargetRequiresMatchingIdentityBeforeAnyWrite(t *testing.T) {
	for _, provider := range []string{"kimi", "kimi-ai"} {
		for _, tc := range []struct{ name, before, after string }{
			{"unverifiable", "", ""}, {"missing old", "", "a"}, {"missing new", "a", ""}, {"different", "a", "b"}, {"different member", "a", "a"},
		} {
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				h, router, contexts := onboardingFixture(t)
				record := func(account string) *coreauth.Auth {
					return &coreauth.Auth{ID: "original.json", FileName: "original.json", Provider: provider,
						Metadata: map[string]any{"type": provider, "provider_name": "Saved", "device_id": "shared", "workspace_id": "shared", "access_token": "opaque", "account_id": account}}
				}
				target := record(tc.before)
				incoming := record(tc.after)
				if tc.name == "different member" {
					target.Metadata["user_id"], incoming.Metadata["user_id"] = "one", "two"
				}
				if _, err := h.authManager.Register(t.Context(), target); err != nil {
					t.Fatal(err)
				}
				ctx := startBoundLogin(t, router, contexts, provider, target.ID)
				store := &pluginLoginRollbackStore{}
				h.tokenStore = store
				h.postAuthHook = func(context.Context, *coreauth.Auth) error { t.Fatal("unexpected write hook"); return nil }
				path, err := h.saveTokenRecord(ctx, incoming)
				if path != "" || !errors.Is(err, errOAuthTargetMismatch) || !strings.Contains(oauthProviderSaveError(ctx, err), "new credential") || len(store.saved)+len(store.deleted) != 0 {
					t.Fatalf("path=%s err=%v writes=%v deletes=%v", path, err, store.saved, store.deleted)
				}
			})
		}
	}
}

func TestOAuthAndPlanCancelReleaseOnlyTheirOwnNames(t *testing.T) {
	h, router, _ := onboardingFixture(t)
	router.DELETE("/oauth-session", h.CancelAuthSession)
	router.POST("/codex-plan/auth/start", h.StartPlanSignIn)
	router.POST("/codex-plan/auth/cancel", h.CancelPlanSignIn)
	const body = `{"manual_callback":true,"provider_name":"Pending","model_prefix":"pending"}`
	start := func() string {
		result := policyCall(t, router, http.MethodPost, "/codex-plan/auth/start", body, 200)
		var state string
		if json.Unmarshal(result["state"], &state) != nil || state == "" {
			t.Fatal("missing Plan state")
		}
		t.Cleanup(func() { releaseOAuthProviderReservation(state) })
		return state
	}
	state := start()
	onboardingStart(t, router, "codex", "Pending", "pending", "", 409)
	cancel := func(state string) bool {
		result := policyCall(t, router, http.MethodPost, "/codex-plan/auth/cancel", `{"state":"`+state+`"}`, 200)
		return string(result["cancelled"]) == "true"
	}
	if !cancel(state) || cancel(state) {
		t.Fatal("Plan cancellation must succeed once")
	}
	ordinary := onboardingStart(t, router, "codex", "Pending", "pending", "", 200)
	if cancel(ordinary) {
		t.Fatal("Plan cancelled ordinary OAuth")
	}
	policyCall(t, router, http.MethodPost, "/codex-plan/auth/start", body, 409)
	policyCall(t, router, http.MethodDelete, "/oauth-session?state="+ordinary, "", 200)
	if IsOAuthSessionPending(ordinary, "codex") || !cancel(start()) {
		t.Fatal("ordinary cancellation did not release the session and provider name")
	}
}

func TestOAuthTargetedReloginSupersedesPendingSessionForSameAuthID(t *testing.T) {
	h, r, contexts := onboardingFixture(t)
	target := &coreauth.Auth{
		ID:       "codex-recreational.json",
		FileName: "codex-recreational.json",
		Provider: "codex",
		Metadata: map[string]any{
			"type":          "codex",
			"provider_name": "codex-recreational",
			"email":         "owner@example.com",
		},
	}
	if _, err := h.authManager.Register(t.Context(), target); err != nil {
		t.Fatal(err)
	}

	firstCtx := startBoundLogin(t, r, contexts, "codex", target.ID)
	firstState, _ := firstCtx.Value(oauthOnboardingStateKey{}).(string)
	if !IsOAuthSessionPending(firstState, "codex") {
		t.Fatalf("expected first session %q to be pending", firstState)
	}

	// Re-starting authorization for the same auth_id must supersede the old session instead of returning 409.
	secondCtx := startBoundLogin(t, r, contexts, "codex", target.ID)
	secondState, _ := secondCtx.Value(oauthOnboardingStateKey{}).(string)
	if secondState == "" || secondState == firstState {
		t.Fatalf("expected distinct second state, got first=%q second=%q", firstState, secondState)
	}
	if IsOAuthSessionPending(firstState, "codex") {
		t.Fatalf("expected superseded first session %q to be cancelled", firstState)
	}
	if err := guardOAuthSessionPendingForSave(firstState, "codex"); !errors.Is(err, errOAuthSessionNotPending) {
		t.Fatalf("guardOAuthSessionPendingForSave(first) = %v, want errOAuthSessionNotPending", err)
	}
	if !IsOAuthSessionPending(secondState, "codex") {
		t.Fatalf("expected second session %q to remain pending", secondState)
	}

	// A different authorization attempting to claim the same provider name must still receive 409 Conflict.
	onboardingStart(t, r, "codex", "codex-recreational", "", "", http.StatusConflict)

	// Another targeted credential attempting to reuse the same provider name must also receive 409 Conflict.
	other := &coreauth.Auth{
		ID:       "codex-other.json",
		FileName: "codex-other.json",
		Provider: "codex",
		Metadata: map[string]any{
			"type":          "codex",
			"provider_name": "codex-other",
			"email":         "other@example.com",
		},
	}
	if _, err := h.authManager.Register(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	onboardingStart(t, r, "codex", "codex-recreational", "", other.ID, http.StatusConflict)
}

func TestOAuthRequestCodexTokenReleasesReservationWhenCallbackSetupFails(t *testing.T) {
	h, _, _ := onboardingFixture(t)
	h.cfg.Port = 0 // Force managementCallbackURL to fail after registerOAuthSession.
	target := &coreauth.Auth{
		ID:       "codex-recreational.json",
		FileName: "codex-recreational.json",
		Provider: "codex",
		Metadata: map[string]any{
			"type":          "codex",
			"provider_name": "codex-recreational",
			"email":         "owner@example.com",
		},
	}
	if _, err := h.authManager.Register(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.GET("/codex-auth-url", h.OAuthProviderOnboarding(h.RequestCodexToken))

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/codex-auth-url?auth_id="+url.QueryEscape(target.ID)+"&is_webui=true", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d body=%s, want 500", rec.Code, rec.Body.String())
	}
	oauthProviderReservations.Lock()
	remaining := len(oauthProviderReservations.drafts)
	oauthProviderReservations.Unlock()
	if remaining != 0 {
		t.Fatalf("expected reservation to be released after callback setup failure, got %d remaining", remaining)
	}
}
