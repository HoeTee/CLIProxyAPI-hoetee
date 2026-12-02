package management

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func TestProviderInventoryUsesSavedConnectionsAndExistingAuthFiles(t *testing.T) {
	const (
		removedID    = "codex-pool-removed"
		remainingID  = "codex-pool-remaining"
		configuredID = "openai-compatible-stable"
	)
	dir := t.TempDir()
	cfg := &config.Config{AuthDir: dir, OpenAICompatibility: []config.OpenAICompatibility{{
		Name: "Renamed compatible provider", ProviderID: configuredID, BaseURL: "https://fixture.invalid/v1", Disabled: true,
	}}}
	pools := map[string]config.CodexQuotaPool{
		removedID:   {Name: "Removed", ProviderQuotaPolicy: config.ProviderQuotaPolicy{AccountID: "removed-account", PoolID: "removed-ledger"}},
		remainingID: {Name: "Remaining", ProviderQuotaPolicy: config.ProviderQuotaPolicy{AccountID: "remaining-account", PoolID: "remaining-ledger"}},
	}
	if err := cfg.SetCodexPools(pools); err != nil {
		t.Fatal(err)
	}
	loadedPools, err := cfg.CodexPools()
	if err != nil {
		t.Fatal(err)
	}
	manager := coreauth.NewManager(nil, nil, nil)
	for _, account := range []string{"removed", "remaining", "pending"} {
		path := filepath.Join(dir, account+".json")
		if err := os.WriteFile(path, []byte(`{"type":"codex","access_token":"local-test-fixture"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		disabled := account == "remaining"
		if _, err := manager.Register(t.Context(), &coreauth.Auth{
			ID: account + "-auth", Provider: "codex", FileName: account + ".json", Status: coreauth.StatusActive, Disabled: disabled,
			Attributes: map[string]string{coreauth.AttributePath: path, coreauth.AttributeSourceBackend: coreauth.AuthSourceFile, "quota_account_id": account + "-account"},
			Metadata:   map[string]any{"access_token": "local-test-fixture", "provider_setup_pending": account == "pending"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	h := NewHandlerWithoutConfigFilePath(cfg, manager)
	router := gin.New()
	router.GET("/provider-overview", h.GetProviderOverview)
	router.GET("/usage-board/providers", h.GetUsageBoardProviders)
	router.GET("/auth-files", h.ListAuthFiles)
	checks := func(wantProviders map[string]string, wantFiles []string) {
		t.Helper()
		for _, endpoint := range []string{"/provider-overview", "/usage-board/providers"} {
			response := policyCall(t, router, http.MethodGet, endpoint, "", http.StatusOK)
			var rows []UsageBoardProvider
			if err := json.Unmarshal(response["providers"], &rows); err != nil {
				t.Fatal(err)
			}
			statuses := map[string]string{}
			for _, row := range rows {
				statuses[row.ID] = row.Status
			}
			if !reflect.DeepEqual(statuses, wantProviders) {
				t.Errorf("%s returned inventories %+v, want %+v", endpoint, statuses, wantProviders)
			}
		}
		response := policyCall(t, router, http.MethodGet, "/auth-files?page=1&page_size=10", "", http.StatusOK)
		var files []struct{ ID string }
		if err := json.Unmarshal(response["files"], &files); err != nil {
			t.Fatal(err)
		}
		ids := make([]string, 0, len(files))
		for _, row := range files {
			ids = append(ids, row.ID)
		}
		if !reflect.DeepEqual(ids, wantFiles) {
			t.Errorf("auth files returned %v, want %v", ids, wantFiles)
		}
	}
	checks(map[string]string{removedID: "active", remainingID: "disabled", configuredID: "disabled"}, []string{"pending-auth", "remaining-auth", "removed-auth"})
	if err := os.Remove(filepath.Join(dir, "removed.json")); err != nil {
		t.Fatal(err)
	}
	checks(map[string]string{remainingID: "disabled", configuredID: "disabled"}, []string{"pending-auth", "remaining-auth"})
	stored, err := cfg.CodexPools()
	if err != nil || !reflect.DeepEqual(stored, loadedPools) {
		t.Fatalf("deleting an auth changed an accounting policy: %+v, %v", stored, err)
	}
}
