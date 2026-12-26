package cliproxy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

type liveCatalogTestTransport func(*http.Request) (int, string)

func (f liveCatalogTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	status, data := f(r)
	return &http.Response{Request: r, StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(data))}, nil
}

func TestLiveCodexCatalogScopesModelsAndRetainsTheLastVerifiedSnapshot(t *testing.T) {
	cfg := &config.Config{AuthDir: t.TempDir()}
	manager := coreauth.NewManager(nil, nil, nil)
	defer manager.StopAutoRefresh()
	const personal = "codex-live-fixture-personal"
	const team = "codex-live-fixture-team"
	if err := cfg.SetCodexPools(map[string]config.CodexQuotaPool{
		"codex-pool-personal": {Name: "Personal", ProviderQuotaPolicy: config.ProviderQuotaPolicy{AccountID: personal, CreatedOrder: 1}},
		"codex-pool-team":     {Name: "Team", ProviderQuotaPolicy: config.ProviderQuotaPolicy{AccountID: team, CreatedOrder: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	auth := func(id, prefix string) *coreauth.Auth {
		a := &coreauth.Auth{ID: id, Provider: "codex", Prefix: prefix, Status: coreauth.StatusActive,
			Attributes: map[string]string{"plan_type": "unrecognized-new-plan"},
			Metadata:   map[string]any{"account_id": prefix, "access_token": "fixture-" + prefix},
		}
		if _, err := manager.Register(coreauth.WithSkipPersist(context.Background()), a); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { GlobalModelRegistry().UnregisterClient(id) })
		return a
	}
	personalAuth := auth(personal, "personal")
	auth(team, "team")
	var releaseAttempts int
	var failedRelease bool
	var failedPersonal bool
	var conflictingTeam bool
	rt := liveCatalogTestTransport(func(r *http.Request) (int, string) {
		switch r.URL.Host {
		case "api.github.com":
			releaseAttempts++
			if failedRelease {
				return 503, ""
			}
			return 200, `{"tag_name":"rust-v0.200.1","draft":false,"prerelease":false}`
		case "registry.npmjs.org":
			return 503, ""
		case "chatgpt.com":
			if r.URL.Query().Get("client_version") != "0.200.1" {
				t.Fatal("unexpected client version")
			}
			scope := r.Header.Get("ChatGPT-Account-ID")
			if scope == "" || r.Header.Get("Authorization") != "Bearer fixture-"+scope {
				t.Fatal("request did not isolate auth by workspace")
			}
			if scope == "personal" && failedPersonal {
				return 503, ""
			}
			if scope == "team" && conflictingTeam {
				return 200, `{"models":[{"slug":"gpt-fixture-shared","visibility":"list"},{"slug":"new-model","visibility":"list"}]}`
			}
			return 200, fmt.Sprintf(`{"models":[{"slug":"gpt-fixture-shared","visibility":"list"},{"slug":"%s-exclusive","visibility":"list"}]}`, scope)
		default:
			t.Fatalf("unexpected network request %s", r.URL.Host)
			return 500, ""
		}
	})
	ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", rt)
	s := &Service{cfg: cfg, coreManager: manager, codexCatalog: &codexCatalogRuntime{ctx: ctx, entries: make(map[string]*codexCatalogEntry)}}
	if err := s.RefreshCodexOAuthCatalog(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if releaseAttempts != 1 {
		t.Fatalf("refresh used %d release requests for two credentials", releaseAttempts)
	}
	r := registry.GetGlobalRegistry()
	for id, prefix := range map[string]string{personal: "personal", team: "team"} {
		if got := r.ClientRouteModel(id, prefix+"-gpt-fixture-shared"); got != "gpt-fixture-shared" || len(r.GetModelsForClient(id)) != 2 {
			t.Fatalf("%s didn't publish its two validated workspace models", prefix)
		}
	}
	failedRelease, failedPersonal = true, true
	if err := s.RefreshCodexOAuthCatalog(ctx, ""); err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("account fetch failure was not surfaced: %v", err)
	}
	if r.ClientRouteModel(personal, "personal-gpt-fixture-shared") == "" || r.ClientRouteModel(team, "team-gpt-fixture-shared") == "" {
		t.Fatal("failed upstream refresh discarded a verified catalog")
	}
	path := catalogStatePath(cfg, personal, "personal")
	if disk := readCodexCatalog(path, true); disk.Release.Source != codex.GitHubLatestRelease || len(disk.Models) != 2 {
		t.Fatalf("expected restart snapshot, got %+v", disk)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	GlobalModelRegistry().UnregisterClient(personal)
	restarted := &Service{cfg: cfg, coreManager: manager, codexCatalog: &codexCatalogRuntime{ctx: stopped, entries: make(map[string]*codexCatalogEntry)}}
	restarted.registerModelsForAuth(ctx, personalAuth)
	if r.ClientRouteModel(personal, "personal-gpt-fixture-shared") != "gpt-fixture-shared" {
		t.Fatal("startup did not restore the verified raw route under its existing prefix")
	}

	teamAuth, _ := manager.GetByID(team)
	teamAuth.Prefix = "personal"
	if _, err := manager.Update(coreauth.WithSkipPersist(ctx), teamAuth); err != nil {
		t.Fatal(err)
	}
	conflictingTeam = true
	if err := s.RefreshCodexOAuthCatalog(ctx, team); err == nil || !strings.Contains(err.Error(), "codex-pool-personal") {
		t.Fatalf("expected collision with the first provider, got %v", err)
	}
	teamPath := catalogStatePath(cfg, team, "team")
	if disk := readCodexCatalog(teamPath, true); len(disk.Models) != 2 || disk.Models[1].Slug != "team-exclusive" {
		t.Fatalf("conflict replaced last active restart snapshot: %+v", disk)
	}
}

func TestCodexOAuthSelectedModelsAllowlistAndLegacyFallback(t *testing.T) {
	ctx := context.Background()
	authDir := t.TempDir()
	const authID = "codex-select-oauth.json"
	cfg := &config.Config{AuthDir: authDir}
	if err := cfg.SetCodexPools(map[string]config.CodexQuotaPool{
		"codex-pool-select": {Name: "Select Pool", ProviderQuotaPolicy: config.ProviderQuotaPolicy{AccountID: authID, CreatedOrder: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	manager := coreauth.NewManager(nil, nil, nil)
	defer manager.StopAutoRefresh()
	auth := &coreauth.Auth{
		ID:       authID,
		FileName: authID,
		Provider: "codex",
		Prefix:   "sel",
		Attributes: map[string]string{
			"excluded_models": "gpt-excluded",
		},
		Metadata: map[string]any{
			"account_id":      "acct-select",
			"access_token":    "token-select",
			"excluded_models": []string{"gpt-excluded"},
		},
	}
	if _, err := manager.Register(coreauth.WithSkipPersist(ctx), auth); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { GlobalModelRegistry().UnregisterClient(authID) })

	path := catalogStatePath(cfg, authID, "acct-select")
	snap := codexCatalogSnapshot{
		Release:   codex.CatalogVersion{Version: "0.114.0", Source: codex.GitHubLatestRelease},
		FetchedAt: time.Now().UTC(),
		Models: []codex.CatalogModel{
			{Slug: "gpt-alpha", DisplayName: "GPT Alpha", Visibility: "list", ContextWindow: 128000},
			{Slug: "gpt-beta", DisplayName: "GPT Beta", Visibility: "list", ContextWindow: 256000},
			{Slug: "gpt-excluded", DisplayName: "GPT Excluded", Visibility: "list", ContextWindow: 128000},
		},
	}
	if err := saveCodexCatalog(path, snap); err != nil {
		t.Fatal(err)
	}

	stopped, cancel := context.WithCancel(ctx)
	cancel()
	s := &Service{cfg: cfg, coreManager: manager, codexCatalog: &codexCatalogRuntime{ctx: stopped, entries: make(map[string]*codexCatalogEntry)}}
	r := registry.GetGlobalRegistry()

	// Legacy behavior: no selected_models -> publish full upstream catalog minus legacy excluded_models.
	s.registerModelsForAuth(ctx, auth)
	if len(r.GetModelsForClient(authID)) != 2 || r.ClientRouteModel(authID, "sel-gpt-alpha") != "gpt-alpha" || r.ClientRouteModel(authID, "sel-gpt-beta") != "gpt-beta" {
		t.Fatalf("legacy Codex credential did not keep full catalog minus excluded: %+v", r.GetModelsForClient(authID))
	}

	// Explicit selection: publish only selected models (including previously excluded and custom entries).
	auth.Attributes["selected_models"] = "gpt-excluded,custom-codex-v1"
	auth.Metadata["selected_models"] = []string{"gpt-excluded", "custom-codex-v1"}
	if _, err := manager.Update(coreauth.WithSkipPersist(ctx), auth); err != nil {
		t.Fatal(err)
	}
	s.registerModelsForAuth(ctx, auth)
	gotModels := r.GetModelsForClient(authID)
	if len(gotModels) != 2 || r.ClientRouteModel(authID, "sel-gpt-excluded") != "gpt-excluded" || r.ClientRouteModel(authID, "sel-custom-codex-v1") != "custom-codex-v1" || r.ClientRouteModel(authID, "sel-gpt-alpha") != "" {
		t.Fatalf("selected_models allowlist was not enforced cleanly: %+v", gotModels)
	}

	// Snapshot lookup still exposes the complete upstream candidate catalog (all 3 models).
	catalogModels, release, fetchedAt, ok := s.CodexOAuthCatalogSnapshot(authID)
	if !ok || len(catalogModels) != 3 || release != "0.114.0" || fetchedAt.IsZero() {
		t.Fatalf("CodexOAuthCatalogSnapshot = (%d models, %q, %v, %v), want 3 models v0.114.0", len(catalogModels), release, fetchedAt, ok)
	}

	// Clearing selected_models reverts to legacy full-catalog behavior.
	delete(auth.Attributes, "selected_models")
	delete(auth.Metadata, "selected_models")
	if _, err := manager.Update(coreauth.WithSkipPersist(ctx), auth); err != nil {
		t.Fatal(err)
	}
	s.registerModelsForAuth(ctx, auth)
	if len(r.GetModelsForClient(authID)) != 2 || r.ClientRouteModel(authID, "sel-gpt-alpha") != "gpt-alpha" || r.ClientRouteModel(authID, "sel-gpt-excluded") != "" {
		t.Fatalf("clearing selected_models did not restore legacy full catalog: %+v", r.GetModelsForClient(authID))
	}
}

func TestCodexPublicModelsKeepCanonicalCatalog(t *testing.T) {
	a := &coreauth.Auth{Provider: "codex", Prefix: "team"}
	coreauth.SetOAuthModelAliasesAttribute(a, []config.OAuthModelAlias{{Name: "raw", Alias: "writer"}})
	catalog := codexCatalogModelInfo([]codex.CatalogModel{{Slug: "raw", DisplayName: "raw"}})
	models := codexPublicModels(&config.Config{}, a, catalog)
	if len(models) != 1 || models[0].ID != "team-writer" || models[0].MetadataModelID != "raw" || models[0].RouteModelID != "writer" || catalog[0].ID != "raw" {
		t.Fatalf("catalog routes %+v", models)
	}
}
