package management

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/pluginhost"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

type onboardingMultiSourceParser struct{ testAuthProvider }

func (p *onboardingMultiSourceParser) ParseAuth(_ context.Context, req pluginapi.AuthParseRequest) (pluginapi.AuthParseResponse, error) {
	return pluginapi.AuthParseResponse{Handled: true, Auths: []pluginapi.AuthData{
		{Provider: req.Provider, ID: "onboarding-project-one", FileName: "project-one.json", Metadata: map[string]any{"project_id": "one"}},
		{Provider: req.Provider, ID: "onboarding-project-two", FileName: "project-two.json", Metadata: map[string]any{"project_id": "two"}},
	}}, nil
}

func TestOAuthOnboardingFreshPluginSourcePublishesBothChildren(t *testing.T) {
	h, router, contexts := onboardingFixture(t)
	host := pluginhost.New()
	host.RegisterPluginForTest("onboarding-source-fixture", pluginapi.Plugin{Capabilities: pluginapi.Capabilities{
		AuthProvider: &onboardingMultiSourceParser{testAuthProvider{identifier: "fixture-multi"}},
	}})
	h.SetPluginHost(host)
	reg := registry.GetGlobalRegistry()
	registered := map[string]bool{}
	h.SetPostAuthPersistHook(func(_ context.Context, auth *coreauth.Auth) error {
		if auth == nil || !coreauth.IsPluginVirtualAuth(auth) {
			t.Fatal("source onboarding published an unsynthesized or nil credential")
		}
		registered[auth.ID] = true
		return reg.RegisterClientScoped(auth.ID, auth.Provider, auth.OAuthProviderID(), []*registry.ModelInfo{{ID: auth.Prefix + "-fixture-model"}})
	})
	t.Cleanup(func() {
		for id := range registered {
			reg.UnregisterClient(id)
		}
	})
	state := onboardingStart(t, router, "fixture-multi", "Independent source", "source", "", http.StatusOK)
	record := &coreauth.Auth{ID: "plugin-source.json", FileName: "plugin-source.json", Provider: "fixture-multi",
		Metadata: map[string]any{"type": "fixture-multi", "access_token": "fixture-source-token"}}
	path, err := h.saveTokenRecord(contexts[state], record)
	if err != nil {
		t.Fatalf("onboard source: %v", err)
	}
	if len(registered) != 2 {
		t.Fatalf("published %d children; want both parsed credentials", len(registered))
	}
	for id := range registered {
		auth, exists := h.authManager.GetByID(id)
		if !exists || auth.OAuthProviderID() != record.OAuthProviderID() || auth.OAuthProviderName() != "Independent source" || auth.Prefix != "source" || auth.OAuthProviderSetupPending() {
			t.Fatal("parsed child lost its shared source identity")
		}
	}
	CompleteOAuthSession(state)
	result := oauthOnboardingStatusResponse(state, "ok", "")
	if result["auth_id"] != "plugin-source.json" || result["provider_id"] != record.OAuthProviderID() {
		t.Fatal("completion did not identify the saved source credential")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil || saved["access_token"] != "fixture-source-token" || saved["provider_name"] != "Independent source" {
		t.Fatal("source tokens or profile were lost")
	}
}
