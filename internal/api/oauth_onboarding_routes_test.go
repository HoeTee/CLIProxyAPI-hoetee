package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func TestOAuthStartRoutesRejectUnnamedProviderDraftBeforeAuthentication(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		AuthDir: dir,
		RemoteManagement: config.RemoteManagement{
			AllowRemote: true,
			SecretKey:   "onboarding-route-fixture",
		},
	}
	server := NewServer(cfg, coreauth.NewManager(nil, nil, nil), sdkaccess.NewManager(), filepath.Join(dir, "config.yaml"), WithLocalManagementPassword("onboarding-route-fixture"))
	t.Cleanup(func() {
		if err := server.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	t.Run("cancel routes", func(t *testing.T) {
		for method, path := range map[string]string{
			http.MethodPost:   "/v0/management/codex-plan/auth/cancel",
			http.MethodDelete: "/v0/management/oauth-session?state=absent",
		} {
			request := httptest.NewRequest(method, path, strings.NewReader(`{"state":"absent"}`))
			request.RemoteAddr = "127.0.0.1:12345"
			request.Header.Set("Authorization", "Bearer onboarding-route-fixture")
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			server.engine.ServeHTTP(response, request)
			if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"cancelled":false`) {
				t.Fatalf("%s %s returned %d %s", method, path, response.Code, response.Body.String())
			}
		}
	})
	for _, provider := range []string{"anthropic", "codex", "antigravity", "kimi", "kimi-ai", "xai", "devin", "meta"} {
		t.Run(provider, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/v0/management/"+provider+"-auth-url?provider_name=%20", nil)
			request.RemoteAddr = "127.0.0.1:12345"
			request.Header.Set("Authorization", "Bearer onboarding-route-fixture")
			response := httptest.NewRecorder()
			server.engine.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("unnamed OAuth provider reached authentication: HTTP %d %s", response.Code, response.Body.String())
			}
		})
	}
}
