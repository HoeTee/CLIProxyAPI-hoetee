package cliproxy

import (
	"context"
	"errors"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/config"
	"testing"
)

func TestOAuthInstanceOwnsPublishedModelsAndPendingCannotPublish(t *testing.T) {
	s := &Service{cfg: &config.Config{}}
	id := "oauth-profile-model-owner"
	a := &coreauth.Auth{ID: id, Provider: "claude", Metadata: map[string]any{"provider_id": coreauth.NewOAuthProviderID("claude", id), "provider_name": "Workspace", "access_token": "fixture"}}
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id) })
	s.registerResolvedModelsForAuth(a, "claude", []*ModelInfo{{ID: "workspace-model"}})
	scopes := registry.GetGlobalRegistry().GetModelProviderScopes("workspace-model")
	if len(scopes) != 1 || scopes[0].Owner != a.OAuthProviderID() || scopes[0].Provider != "claude" {
		t.Fatalf("instance owner/executor protocol was not preserved: %+v", scopes)
	}
	a.Metadata["provider_setup_pending"] = true
	s.registerResolvedModelsForAuth(a, "claude", []*ModelInfo{{ID: "workspace-model"}})
	if len(registry.GetGlobalRegistry().GetModelsForClient(id)) != 0 {
		t.Fatal("unfinished OAuth onboarding advertised callable models")
	}
}

func TestOAuthInstanceRegistrationConflictReachesOnboarding(t *testing.T) {
	manager := coreauth.NewManager(nil, nil, nil)
	s := &Service{cfg: &config.Config{}, coreManager: manager}
	first := &coreauth.Auth{ID: "oauth-onboarding-owner", Provider: "claude", Status: coreauth.StatusActive, Metadata: map[string]any{"provider_id": coreauth.NewOAuthProviderID("claude", "onboarding-first"), "provider_name": "First company", "access_token": "fixture"}}
	second := &coreauth.Auth{ID: "oauth-onboarding-conflict", Provider: "claude", Status: coreauth.StatusActive, Metadata: map[string]any{"provider_id": coreauth.NewOAuthProviderID("claude", "onboarding-second"), "provider_name": "Second company", "access_token": "fixture"}}
	hook := s.runtimeAuthSyncHook()
	t.Cleanup(func() {
		registry.GetGlobalRegistry().UnregisterClient(first.ID)
		registry.GetGlobalRegistry().UnregisterClient(second.ID)
	})
	if err := hook(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	var conflict *registry.ModelNamespaceConflictError
	if err := hook(context.Background(), second); !errors.As(err, &conflict) || conflict.Owner != "First company" {
		t.Fatalf("onboarding conflict must identify previous provider: %v", err)
	}
	if len(registry.GetGlobalRegistry().GetModelsForClient(second.ID)) != 0 {
		t.Fatal("conflicting provider published models")
	}
	second.Prefix = "second-company"
	if err := hook(context.Background(), second); err != nil {
		t.Fatalf("corrected prefix did not recover onboarding: %v", err)
	}
	if len(registry.GetGlobalRegistry().GetModelsForClient(second.ID)) == 0 {
		t.Fatal("corrected provider has no models")
	}
}

func TestOAuthInstanceRegistrationHonorsPersistedCreationOrder(t *testing.T) {
	s := &Service{cfg: &config.Config{}}
	first := &coreauth.Auth{ID: "z-first", Provider: "claude", Metadata: map[string]any{"provider_id": coreauth.NewOAuthProviderID("claude", "z-first"), "provider_created_order": float64(1)}}
	second := &coreauth.Auth{ID: "a-second", Provider: "claude", Metadata: map[string]any{"provider_id": coreauth.NewOAuthProviderID("claude", "a-second"), "provider_created_order": float64(2)}}
	groups := s.modelRegistrationAuthGroups([]*coreauth.Auth{second, first})
	if len(groups) != 2 || groups[0].auths[0].ID != first.ID {
		t.Fatalf("provider creation order lost on restart: %+v", groups)
	}
}
