package management

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func TestOAuthPluginSourceProfileUpdatesAllChildrenAndPersists(t *testing.T) {
	h, path, providerID := oauthPluginProfileFixture(t, true)
	calls := []string{}
	h.postAuthPersistHook = func(_ context.Context, a *coreauth.Auth) error { calls = append(calls, a.ID); return nil }
	patch := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Request = httptest.NewRequest(http.MethodPatch, "/v0/management/auth-files/fields", strings.NewReader(body))
		h.PatchAuthFileFields(ctx)
		return rec
	}
	rec := patch(`{"name":"source.json","provider_name":"Renamed company","prefix":"new-company","excluded_models":["blocked-model"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("source update: %d %s", rec.Code, rec.Body.String())
	}
	if len(calls) != 2 {
		t.Fatalf("published children = %v", calls)
	}
	for _, a := range h.authManager.List() {
		if a.OAuthProviderID() != providerID || a.OAuthProviderName() != "Renamed company" || a.Prefix != "new-company" || a.OAuthProviderSetupPending() || a.Attributes["excluded_models"] != "blocked-model" {
			t.Fatalf("child not configured: %+v", a)
		}
	}
	stored := readOAuthPluginProfile(t, path)
	if stored["provider_id"] != providerID || stored["prefix"] != "new-company" || stored["access_token"] != "original-token" || stored["refresh_token"] != "original-refresh" {
		t.Fatalf("source metadata/tokens changed: %+v", stored)
	}
	rec = patch(`{"name":"child-one","provider_name":"Forbidden edit"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("direct child edit accepted: %d %s", rec.Code, rec.Body.String())
	}
}

func TestOAuthPluginSourceProfileConflictRestoresUsableProfileWithoutRevertingTokens(t *testing.T) {
	h, path, providerID := oauthPluginProfileFixture(t, false)
	h.postAuthPersistHook = func(_ context.Context, a *coreauth.Auth) error {
		if a.Prefix != "bad" {
			return nil
		}
		stored := readOAuthPluginProfile(t, path)
		stored["access_token"] = "newer-token"
		raw, _ := json.Marshal(stored)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return errors.New("model is occupied by another company")
	}
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPatch, "/v0/management/auth-files/fields", strings.NewReader(`{"name":"source.json","provider_name":"New name","prefix":"bad"}`))
	h.PatchAuthFileFields(ctx)
	if rec.Code != http.StatusConflict {
		t.Fatalf("conflict = %d %s", rec.Code, rec.Body.String())
	}
	for _, a := range h.authManager.List() {
		if a.OAuthProviderID() != providerID || a.OAuthProviderName() != "Company" || a.Prefix != "company" || a.OAuthProviderSetupPending() {
			t.Fatalf("old usable profile not restored: %+v", a)
		}
	}
	stored := readOAuthPluginProfile(t, path)
	if stored["provider_name"] != "Company" || stored["prefix"] != "company" || stored["access_token"] != "newer-token" {
		t.Fatalf("rollback lost previous profile or new tokens: %+v", stored)
	}
}

func oauthPluginProfileFixture(t *testing.T, pending bool) (*Handler, string, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "source.json")
	id := coreauth.NewOAuthProviderID("gemini-cli", "source.json")
	metadata := map[string]any{"type": "gemini-cli", "access_token": "original-token", "refresh_token": "original-refresh", "provider_id": id, "provider_name": "Company", "provider_created_order": float64(1), "prefix": "company"}
	if pending {
		metadata["provider_setup_pending"] = true
	}
	raw, _ := json.Marshal(metadata)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	manager := coreauth.NewManager(nil, nil, nil)
	for _, childID := range []string{"child-one", "child-two"} {
		auth := pluginVirtualAuthForTest(dir, "source.json", childID)
		auth.FileName = childID + ".json"
		auth.Prefix = "company"
		auth.Metadata = map[string]any{}
		for key, value := range metadata {
			auth.Metadata[key] = value
		}
		if _, err := manager.Register(context.Background(), auth); err != nil {
			t.Fatal(err)
		}
	}
	return NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: dir}, manager), path, id
}

func readOAuthPluginProfile(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	metadata := map[string]any{}
	if err := json.Unmarshal(raw, &metadata); err != nil {
		t.Fatal(err)
	}
	return metadata
}

func TestOAuthPluginSourceProfileMigratesLegacyChildrenTogether(t *testing.T) {
	h, path, _ := oauthPluginProfileFixture(t, false)
	source := readOAuthPluginProfile(t, path)
	for _, key := range []string{"provider_id", "provider_name", "provider_created_order"} {
		delete(source, key)
	}
	raw, _ := json.Marshal(source)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	reg := registry.GetGlobalRegistry()
	for _, a := range h.authManager.List() {
		for _, key := range []string{"provider_id", "provider_name", "provider_created_order"} {
			delete(a.Metadata, key)
		}
		if _, err := h.authManager.Update(context.Background(), a); err != nil {
			t.Fatal(err)
		}
		if err := reg.RegisterClientScoped(a.ID, a.Provider, a.Provider, []*registry.ModelInfo{{ID: "company-plugin-model"}}); err != nil {
			t.Fatal(err)
		}
		id := a.ID
		t.Cleanup(func() { reg.UnregisterClient(id) })
	}
	h.postAuthPersistHook = func(_ context.Context, a *coreauth.Auth) error {
		return reg.RegisterClientScoped(a.ID, a.Provider, a.OAuthProviderID(), []*registry.ModelInfo{{ID: a.Prefix + "-plugin-model"}})
	}
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPatch, "/v0/management/auth-files/fields", strings.NewReader(`{"name":"source.json","provider_name":"Migrated company","prefix":"company"}`))
	h.PatchAuthFileFields(ctx)
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy source children conflicted with themselves: %d %s", rec.Code, rec.Body.String())
	}
	scopes := reg.GetModelProviderScopes("company-plugin-model")
	if len(scopes) != 1 || scopes[0].Owner == "gemini-cli" {
		t.Fatalf("source owner not migrated: %+v", scopes)
	}
}
