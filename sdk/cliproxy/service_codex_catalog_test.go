package cliproxy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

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
